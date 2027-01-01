package models

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/carpenike/replog/internal/importers"
)

// validRepTypes are the allowed values for rep_type.
var validRepTypes = map[string]bool{
	"reps":      true,
	"seconds":   true,
	"each_side": true,
}

// ValidateImportData checks parsed data for quality issues and returns warnings.
// Warnings do not prevent import but are surfaced in the upload response so
// the user can review them before committing.
func ValidateImportData(pf *importers.ParsedFile) []ValidationWarning {
	var warnings []ValidationWarning
	today := time.Now().Format("2006-01-02")

	for _, w := range pf.Workouts {
		date := normalizeDate(w.Date)
		if date > today {
			warnings = append(warnings, ValidationWarning{
				Entity:  "workout",
				Field:   "date",
				Message: fmt.Sprintf("Workout on %s is in the future", date),
			})
		}

		for _, s := range w.Sets {
			if s.Weight != nil && *s.Weight < 0 {
				warnings = append(warnings, ValidationWarning{
					Entity:  "set",
					Field:   "weight",
					Message: fmt.Sprintf("Negative weight (%.1f) for %s on %s", *s.Weight, s.Exercise, date),
				})
			}
			if s.Reps < 0 {
				warnings = append(warnings, ValidationWarning{
					Entity:  "set",
					Field:   "reps",
					Message: fmt.Sprintf("Negative reps (%d) for %s on %s", s.Reps, s.Exercise, date),
				})
			}
			if s.RPE != nil && (*s.RPE < 0 || *s.RPE > 10) {
				warnings = append(warnings, ValidationWarning{
					Entity:  "set",
					Field:   "rpe",
					Message: fmt.Sprintf("RPE %.1f out of range (0-10) for %s on %s", *s.RPE, s.Exercise, date),
				})
			}
			if s.RepType != "" && !validRepTypes[s.RepType] {
				warnings = append(warnings, ValidationWarning{
					Entity:  "set",
					Field:   "rep_type",
					Message: fmt.Sprintf("Unknown rep type %q for %s on %s", s.RepType, s.Exercise, date),
				})
			}
			if s.SetType != "" && !ValidSetType(s.SetType) {
				warnings = append(warnings, ValidationWarning{
					Entity:  "set",
					Field:   "set_type",
					Message: fmt.Sprintf("Unknown set type %q for %s on %s; it imports as a working set", s.SetType, s.Exercise, date),
				})
			}
		}
	}

	for _, tm := range pf.TrainingMaxes {
		if tm.Weight < 0 {
			warnings = append(warnings, ValidationWarning{
				Entity:  "training_max",
				Field:   "weight",
				Message: fmt.Sprintf("Negative training max (%.1f) for %s", tm.Weight, tm.Exercise),
			})
		}
	}

	for _, bw := range pf.BodyWeights {
		if bw.Weight <= 0 {
			warnings = append(warnings, ValidationWarning{
				Entity:  "body_weight",
				Field:   "weight",
				Message: fmt.Sprintf("Invalid body weight (%.1f) on %s", bw.Weight, bw.Date),
			})
		}
	}

	for _, ex := range pf.Exercises {
		if ex.DemoURL != nil && strings.TrimSpace(*ex.DemoURL) != "" && importDemoURL(ex.DemoURL) == "" {
			warnings = append(warnings, ValidationWarning{
				Entity:  "exercise",
				Field:   "demo_url",
				Message: fmt.Sprintf("The video link for %s is not a YouTube or Vimeo video; the exercise imports without it", ex.Name),
			})
		}
	}

	return warnings
}

// ExecuteImport performs the import in a single transaction. It creates new
// entities as specified by the mapping, then imports all data.
func ExecuteImport(ctx context.Context, db *sql.DB, athleteID, coachID int64, ms *importers.MappingState) (*ImportResult, error) {
	pf := ms.Parsed
	result := &ImportResult{}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("models: begin import tx: %w", err)
	}
	defer tx.Rollback()

	// Phase 1: Create new equipment (RepLog JSON only).
	equipmentIDMap := make(map[string]int64)
	for _, m := range ms.Equipment {
		if m.MappedID > 0 {
			equipmentIDMap[strings.ToLower(m.ImportName)] = m.MappedID
		} else if m.Create {
			desc := ""
			for _, pe := range pf.Equipment {
				if strings.EqualFold(pe.Name, m.ImportName) && pe.Description != nil {
					desc = *pe.Description
					break
				}
			}
			id, err := insertEquipment(ctx, tx, m.ImportName, desc)
			if err != nil {
				return nil, fmt.Errorf("models: import create equipment %q: %w", m.ImportName, err)
			}
			equipmentIDMap[strings.ToLower(m.ImportName)] = id
			result.EquipmentCreated++
		}
	}

	// Phase 2: Create new exercises.
	exerciseIDMap := make(map[string]int64)
	for _, m := range ms.Exercises {
		if m.MappedID > 0 {
			exerciseIDMap[strings.ToLower(m.ImportName)] = m.MappedID
		} else if m.Create {
			pe := findParsedExercise(pf.Exercises, m.ImportName)
			tier := ""
			formNotes := ""
			demoURL := ""
			restSeconds := 0
			featured := false
			if pe != nil {
				if pe.Tier != nil {
					tier = *pe.Tier
				}
				if pe.FormNotes != nil {
					formNotes = *pe.FormNotes
				}
				demoURL = importDemoURL(pe.DemoURL)
				if pe.RestSeconds != nil {
					restSeconds = *pe.RestSeconds
				}
				featured = pe.Featured
			}
			id, err := insertExercise(ctx, tx, m.ImportName, tier, formNotes, demoURL, restSeconds, featured)
			if err != nil {
				return nil, fmt.Errorf("models: import create exercise %q: %w", m.ImportName, err)
			}
			exerciseIDMap[strings.ToLower(m.ImportName)] = id
			result.ExercisesCreated++

			// Wire up equipment dependencies if this is a RepLog JSON import.
			if pe != nil {
				for _, eq := range pe.Equipment {
					eqID, ok := equipmentIDMap[strings.ToLower(eq.Name)]
					if ok {
						if err := insertExerciseEquipment(ctx, tx, id, eqID, eq.Optional); err != nil {
							return nil, fmt.Errorf("models: import exercise equipment link: %w", err)
						}
					}
				}
				// Movement-pattern tags (ADR 016 Phase 1) — optional, additive.
				for _, pattern := range pe.MovementPatterns {
					if pattern == "" {
						continue
					}
					if err := insertExerciseMovementPattern(ctx, tx, id, pattern); err != nil {
						return nil, fmt.Errorf("models: import movement-pattern tag %q for %q: %w", pattern, m.ImportName, err)
					}
				}
			}
		}
	}

	// Phase 3: Athlete equipment inventory (RepLog JSON only).
	for _, eqName := range pf.AthleteEquipment {
		eqID, ok := equipmentIDMap[strings.ToLower(eqName)]
		if ok {
			if err := insertAthleteEquipment(ctx, tx, athleteID, eqID); err != nil {
				log.Printf("models: insert athlete equipment (athlete=%d, eq=%d): %v", athleteID, eqID, err)
			}
		}
	}

	// Phase 4: Assignments (RepLog JSON only).
	for _, a := range pf.Assignments {
		exID, ok := exerciseIDMap[strings.ToLower(a.Exercise)]
		if !ok {
			continue
		}
		targetReps := 0
		if a.TargetReps != nil {
			targetReps = *a.TargetReps
		}
		if err := insertAssignment(ctx, tx, athleteID, exID, targetReps, a.Active); err != nil {
			// Skip duplicates silently.
			if !isUniqueViolation(err) {
				return nil, fmt.Errorf("models: import assignment for %q: %w", a.Exercise, err)
			}
			result.AssignmentsSkipped++
			continue
		}
		result.AssignmentsCreated++
	}

	// Phase 5: Training maxes (RepLog JSON only).
	for _, tm := range pf.TrainingMaxes {
		exID, ok := exerciseIDMap[strings.ToLower(tm.Exercise)]
		if !ok {
			continue
		}
		date := normalizeDate(tm.EffectiveDate)
		notes := ""
		if tm.Notes != nil {
			notes = *tm.Notes
		}
		if err := insertTrainingMax(ctx, tx, athleteID, exID, tm.Weight, date, notes); err != nil {
			// Skip duplicates.
			if !isUniqueViolation(err) {
				return nil, fmt.Errorf("models: import training max: %w", err)
			}
			result.TrainingMaxesSkipped++
			continue
		}
		result.TrainingMaxesCreated++
	}

	// Phase 6: Body weights (RepLog JSON only).
	for _, bw := range pf.BodyWeights {
		date := normalizeDate(bw.Date)
		notes := ""
		if bw.Notes != nil {
			notes = *bw.Notes
		}
		if err := insertBodyWeight(ctx, tx, athleteID, date, bw.Weight, notes); err != nil {
			if !isUniqueViolation(err) {
				return nil, fmt.Errorf("models: import body weight: %w", err)
			}
			result.BodyWeightsSkipped++
			continue
		}
		result.BodyWeightsCreated++
	}

	// Phase 7: Workouts + sets.
	for _, w := range pf.Workouts {
		date := normalizeDate(w.Date)

		// Skip if workout already exists on this date.
		_, err := getWorkoutByAthleteDateTx(ctx, tx, athleteID, date)
		if err == nil {
			result.WorkoutsSkipped++
			continue
		}

		notes := ""
		if w.Notes != nil {
			notes = *w.Notes
		}

		workoutID, err := insertWorkout(ctx, tx, athleteID, date, notes, 0)
		if err != nil {
			if isUniqueViolation(err) {
				result.WorkoutsSkipped++
				continue
			}
			return nil, fmt.Errorf("models: import workout on %s: %w", date, err)
		}
		result.WorkoutsCreated++

		// Sets.
		for _, s := range w.Sets {
			exID, ok := exerciseIDMap[strings.ToLower(s.Exercise)]
			if !ok {
				continue
			}
			weight := 0.0
			if s.Weight != nil {
				weight = *s.Weight
			}
			rpe := 0.0
			if s.RPE != nil {
				rpe = *s.RPE
			}
			sNotes := ""
			if s.Notes != nil {
				sNotes = *s.Notes
			}
			repType := s.RepType
			if repType == "" {
				repType = "reps"
			}
			setType := s.SetType
			if !ValidSetType(setType) {
				setType = SetTypeWorking
			}
			if err := insertSet(ctx, tx, workoutID, exID, s.SetNumber, s.Reps, weight, rpe, repType, s.Category, sNotes, setType); err != nil {
				return nil, fmt.Errorf("models: import set: %w", err)
			}
			result.SetsCreated++
		}

		// Review (RepLog JSON only).
		if w.Review != nil && coachID > 0 {
			rNotes := ""
			if w.Review.Notes != nil {
				rNotes = *w.Review.Notes
			}
			if err := insertReview(ctx, tx, workoutID, coachID, w.Review.Status, rNotes); err != nil {
				return nil, fmt.Errorf("models: import review: %w", err)
			}
			result.ReviewsCreated++
		}
	}

	// Phase 8: Programs (RepLog JSON only).
	for _, prog := range pf.Programs {
		var templateID int64
		var ok bool

		// Look up program in mapping state.
		for _, m := range ms.Programs {
			if strings.EqualFold(m.ImportName, prog.Template.Name) {
				if m.MappedID > 0 {
					templateID = m.MappedID
					ok = true
				} else if m.Create {
					// Create the program template.
					id, err := insertProgramTemplate(ctx, tx, prog.Template, nil)
					if err != nil {
						return nil, fmt.Errorf("models: import program template %q: %w", prog.Template.Name, err)
					}
					templateID = id
					ok = true

					// Prescribed sets.
					for _, ps := range prog.Template.PrescribedSets {
						exID, exOK := exerciseIDMap[strings.ToLower(ps.Exercise)]
						if !exOK {
							continue
						}
						if err := insertPrescribedSet(ctx, tx, templateID, exID, ps); err != nil {
							return nil, fmt.Errorf("models: import prescribed set: %w", err)
						}
					}

					// Progression rules.
					for _, pr := range prog.Template.ProgressionRules {
						exID, exOK := exerciseIDMap[strings.ToLower(pr.Exercise)]
						if !exOK {
							continue
						}
						if err := insertProgressionRule(ctx, tx, templateID, exID, pr.Increment); err != nil {
							return nil, fmt.Errorf("models: import progression rule: %w", err)
						}
					}
				}
				break
			}
		}

		if !ok || templateID == 0 {
			continue
		}

		notes := ""
		if prog.Notes != nil {
			notes = *prog.Notes
		}
		goal := ""
		if prog.Goal != nil {
			goal = *prog.Goal
		}
		role := ""
		if prog.Role != nil {
			role = *prog.Role
		}
		schedule := ""
		if prog.Schedule != nil {
			schedule = *prog.Schedule
		}
		startDate := normalizeDate(prog.StartDate)
		if err := insertAthleteProgram(ctx, tx, athleteID, templateID, startDate, notes, goal, role, schedule, prog.Active); err != nil {
			if !isUniqueViolation(err) {
				return nil, fmt.Errorf("models: import athlete program: %w", err)
			}
			result.ProgramsSkipped++
		} else {
			result.ProgramsCreated++
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("models: commit import: %w", err)
	}

	return result, nil
}

// --- Transaction-level insert helpers ---

func insertEquipment(ctx context.Context, tx *sql.Tx, name, description string) (int64, error) {
	var descVal sql.NullString
	if description != "" {
		descVal = sql.NullString{String: description, Valid: true}
	}
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO equipment (name, description) VALUES (?, ?) RETURNING id`, name, descVal).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func insertExercise(ctx context.Context, tx *sql.Tx, name, tier, formNotes, demoURL string, restSeconds int, featured bool) (int64, error) {
	var tierVal, notesVal, demoVal sql.NullString
	var restVal sql.NullInt64
	if tier != "" {
		tierVal = sql.NullString{String: tier, Valid: true}
	}
	if formNotes != "" {
		notesVal = sql.NullString{String: formNotes, Valid: true}
	}
	if demoURL != "" {
		demoVal = sql.NullString{String: demoURL, Valid: true}
	}
	if restSeconds > 0 {
		restVal = sql.NullInt64{Int64: int64(restSeconds), Valid: true}
	}
	featuredInt := 0
	if featured {
		featuredInt = 1
	}
	var id int64
	err := tx.QueryRowContext(ctx,
		`INSERT INTO exercises (name, tier, form_notes, demo_url, rest_seconds, featured) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
		name, tierVal, notesVal, demoVal, restVal, featuredInt,
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func insertExerciseEquipment(ctx context.Context, tx *sql.Tx, exerciseID, equipmentID int64, optional bool) error {
	_, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO exercise_equipment (exercise_id, equipment_id, optional) VALUES (?, ?, ?)`,
		exerciseID, equipmentID, optional,
	)
	return err
}

// insertExerciseMovementPattern records one Dan John pattern tag for an exercise
// (ADR 016 Phase 1). Idempotent — relies on the table's composite PRIMARY KEY
// to dedupe re-seeds. Invalid pattern strings are rejected by the migration's
// CHECK constraint; the caller is expected to validate up-front but we surface
// the error if validation slips.
func insertExerciseMovementPattern(ctx context.Context, tx *sql.Tx, exerciseID int64, pattern string) error {
	_, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO exercise_movement_patterns (exercise_id, pattern) VALUES (?, ?)`,
		exerciseID, pattern,
	)
	return err
}

func insertAthleteEquipment(ctx context.Context, tx *sql.Tx, athleteID, equipmentID int64) error {
	_, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO athlete_equipment (athlete_id, equipment_id) VALUES (?, ?)`,
		athleteID, equipmentID,
	)
	return err
}

func insertAssignment(ctx context.Context, tx *sql.Tx, athleteID, exerciseID int64, targetReps int, active bool) error {
	var trVal sql.NullInt64
	if targetReps > 0 {
		trVal = sql.NullInt64{Int64: int64(targetReps), Valid: true}
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO athlete_exercises (athlete_id, exercise_id, target_reps, active) VALUES (?, ?, ?, ?)`,
		athleteID, exerciseID, trVal, active,
	)
	return err
}

func insertTrainingMax(ctx context.Context, tx *sql.Tx, athleteID, exerciseID int64, weight float64, date, notes string) error {
	var notesVal sql.NullString
	if notes != "" {
		notesVal = sql.NullString{String: notes, Valid: true}
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO training_maxes (athlete_id, exercise_id, weight, effective_date, notes) VALUES (?, ?, ?, ?, ?)`,
		athleteID, exerciseID, weight, date, notesVal,
	)
	return err
}

func insertBodyWeight(ctx context.Context, tx *sql.Tx, athleteID int64, date string, weight float64, notes string) error {
	var notesVal sql.NullString
	if notes != "" {
		notesVal = sql.NullString{String: notes, Valid: true}
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO body_weights (athlete_id, date, weight, notes) VALUES (?, ?, ?, ?)`,
		athleteID, date, weight, notesVal,
	)
	return err
}

func insertWorkout(ctx context.Context, tx *sql.Tx, athleteID int64, date, notes string, assignmentID int64) (int64, error) {
	var notesVal sql.NullString
	if notes != "" {
		notesVal = sql.NullString{String: notes, Valid: true}
	}
	var assignVal sql.NullInt64
	if assignmentID > 0 {
		assignVal = sql.NullInt64{Int64: assignmentID, Valid: true}
	}
	var id int64
	err := tx.QueryRowContext(ctx,
		`INSERT INTO workouts (athlete_id, date, assignment_id, notes) VALUES (?, ?, ?, ?) RETURNING id`,
		athleteID, date, assignVal, notesVal,
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func getWorkoutByAthleteDateTx(ctx context.Context, tx *sql.Tx, athleteID int64, date string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM workouts WHERE athlete_id = ? AND date = ?`, athleteID, date).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func insertSet(ctx context.Context, tx *sql.Tx, workoutID, exerciseID int64, setNumber, reps int, weight, rpe float64, repType, category, notes, setType string) error {
	var weightVal sql.NullFloat64
	if weight > 0 {
		weightVal = sql.NullFloat64{Float64: weight, Valid: true}
	}
	var rpeVal sql.NullFloat64
	if rpe > 0 {
		rpeVal = sql.NullFloat64{Float64: rpe, Valid: true}
	}
	var notesVal sql.NullString
	if notes != "" {
		notesVal = sql.NullString{String: notes, Valid: true}
	}
	if category == "" {
		category = "main"
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO workout_sets (workout_id, exercise_id, set_number, reps, weight, rpe, rep_type, category, notes, set_type) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		workoutID, exerciseID, setNumber, reps, weightVal, rpeVal, repType, category, notesVal, setType,
	)
	return err
}

func insertReview(ctx context.Context, tx *sql.Tx, workoutID, coachID int64, status, notes string) error {
	var notesVal sql.NullString
	if notes != "" {
		notesVal = sql.NullString{String: notes, Valid: true}
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO workout_reviews (workout_id, coach_id, status, notes) VALUES (?, ?, ?, ?)`,
		workoutID, coachID, status, notesVal,
	)
	return err
}

func insertProgramTemplate(ctx context.Context, tx *sql.Tx, pt importers.ParsedProgramTemplate, athleteID *int64) (int64, error) {
	var descVal sql.NullString
	if pt.Description != nil && *pt.Description != "" {
		descVal = sql.NullString{String: *pt.Description, Valid: true}
	}
	isLoopInt := 0
	if pt.IsLoop {
		isLoopInt = 1
	}
	var audVal sql.NullString
	if pt.Audience != nil && *pt.Audience != "" {
		audVal = sql.NullString{String: *pt.Audience, Valid: true}
	}
	var id int64
	err := tx.QueryRowContext(ctx,
		`INSERT INTO program_templates (athlete_id, name, description, num_weeks, num_days, is_loop, audience) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		athleteID, pt.Name, descVal, pt.NumWeeks, pt.NumDays, isLoopInt, audVal,
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func insertPrescribedSet(ctx context.Context, tx *sql.Tx, templateID, exerciseID int64, ps importers.ParsedPrescribedSet) error {
	var repsVal sql.NullInt64
	if ps.Reps != nil {
		repsVal = sql.NullInt64{Int64: int64(*ps.Reps), Valid: true}
	}
	var pctVal sql.NullFloat64
	if ps.Percentage != nil {
		pctVal = sql.NullFloat64{Float64: *ps.Percentage, Valid: true}
	}
	var absWeightVal sql.NullFloat64
	if ps.AbsoluteWeight != nil {
		absWeightVal = sql.NullFloat64{Float64: *ps.AbsoluteWeight, Valid: true}
	}
	var restSecondsVal sql.NullInt64
	if ps.RestSeconds != nil {
		restSecondsVal = sql.NullInt64{Int64: int64(*ps.RestSeconds), Valid: true}
	}
	var notesVal sql.NullString
	if ps.Notes != nil && *ps.Notes != "" {
		notesVal = sql.NullString{String: *ps.Notes, Valid: true}
	}
	repType := ps.RepType
	if repType == "" {
		repType = "reps"
	}
	var rpeVal sql.NullFloat64
	if ps.PrescribedRPE != nil && *ps.PrescribedRPE >= 1 && *ps.PrescribedRPE <= 10 {
		rpeVal = sql.NullFloat64{Float64: *ps.PrescribedRPE, Valid: true}
	}
	var labelVal sql.NullString
	if ps.GroupLabel != nil && strings.TrimSpace(*ps.GroupLabel) != "" {
		labelVal = sql.NullString{String: strings.TrimSpace(*ps.GroupLabel), Valid: true}
	}
	var groupKeyVal sql.NullString
	if ps.GroupKey != nil {
		if key := NormalizeGroupKey(*ps.GroupKey); key != "" && ValidGroupKey(key) {
			groupKeyVal = sql.NullString{String: key, Valid: true}
		}
	}
	// Out-of-range detail is dropped rather than failing the whole import.
	repsMax := ps.RepsMax
	if repsMax != nil && (*repsMax < 0 || (ps.Reps != nil && *repsMax < *ps.Reps)) {
		repsMax = nil
	}
	rirMin, rirMax := ps.RIRMin, ps.RIRMax
	if field, _ := validRIR(rirMin, rirMax); field != "" {
		rirMin, rirMax = nil, nil
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO prescribed_sets
		    (template_id, exercise_id, week, day, set_number, reps, percentage, absolute_weight, rest_seconds, sort_order, rep_type, notes,
		     prescribed_rpe, group_label, reps_max, rir_min, rir_max, non_working, group_key)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		templateID, exerciseID, ps.Week, ps.Day, ps.SetNumber, repsVal, pctVal, absWeightVal, restSecondsVal, ps.SortOrder, repType, notesVal,
		rpeVal, labelVal, sqlInt(repsMax), sqlInt(rirMin), sqlInt(rirMax), boolToInt(ps.NonWorking), groupKeyVal,
	)
	return err
}

func insertProgressionRule(ctx context.Context, tx *sql.Tx, templateID, exerciseID int64, increment float64) error {
	_, err := tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO progression_rules (template_id, exercise_id, increment) VALUES (?, ?, ?)`,
		templateID, exerciseID, increment,
	)
	return err
}

func insertAthleteProgram(ctx context.Context, tx *sql.Tx, athleteID, templateID int64, startDate, notes, goal, role, schedule string, active bool) error {
	if role == "" {
		role = "primary"
	}
	if _, err := validateProgramAssignment(role, schedule); err != nil {
		return err
	}
	var notesVal sql.NullString
	if notes != "" {
		notesVal = sql.NullString{String: notes, Valid: true}
	}
	var goalVal sql.NullString
	if goal != "" {
		goalVal = sql.NullString{String: goal, Valid: true}
	}
	var scheduleVal sql.NullString
	if schedule != "" {
		scheduleVal = sql.NullString{String: schedule, Valid: true}
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO athlete_programs (athlete_id, template_id, start_date, role, schedule, active, notes, goal) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		athleteID, templateID, startDate, role, scheduleVal, active, notesVal, goalVal,
	)
	return err
}

func findParsedExercise(exercises []importers.ParsedExercise, name string) *importers.ParsedExercise {
	for _, e := range exercises {
		if strings.EqualFold(e.Name, name) {
			return &e
		}
	}
	return nil
}

// --- Catalog Import (global — no athlete) ---

// CatalogImportResult summarizes what was imported.
type CatalogImportResult struct {
	ExercisesCreated   int
	EquipmentCreated   int
	ProgramsCreated    int
	ProgramsAssigned   int
	PrescribedSets     int
	ProgressionRules   int
	ExerciseEquipLinks int
	CreatedTemplateIDs []int64 // template IDs created, for post-import exercise auto-assignment
}

// ExecuteCatalogImport creates equipment, exercises, and program templates
// from a parsed catalog file.
//
// athleteID scopes new program templates: nil = global (visible to all
// coaches), non-nil = athlete-specific (program_templates.athlete_id set).
//
// autoAssign controls what happens AFTER the template is created when
// athleteID is non-nil. When true, the importer also deactivates the
// athlete's current active primary program and inserts a new active
// athlete_programs row — today's file-upload import behavior. When false,
// only the template is created and the athlete's programs are left alone
// — the "approve-as-draft" path the AI Coach uses so the coach can edit
// before explicitly assigning via POST /athletes/{id}/programs (ADR 007,
// HOF-001 #13). The flag is a no-op when athleteID is nil.
func ExecuteCatalogImport(ctx context.Context, db *sql.DB, ms *importers.MappingState, athleteID *int64, autoAssign bool) (*CatalogImportResult, error) {
	if ms == nil {
		return nil, fmt.Errorf("models: catalog import called with nil MappingState")
	}
	if ms.Parsed == nil {
		return nil, fmt.Errorf("models: catalog import called with nil MappingState.Parsed (caller forgot to set it)")
	}
	pf := ms.Parsed
	result := &CatalogImportResult{}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("models: begin catalog import tx: %w", err)
	}
	defer tx.Rollback()

	// Phase 1: Equipment.
	equipmentIDMap := make(map[string]int64)
	for _, m := range ms.Equipment {
		if m.MappedID > 0 {
			equipmentIDMap[strings.ToLower(m.ImportName)] = m.MappedID
			continue
		}
		if !m.Create {
			continue
		}
		desc := ""
		for _, pe := range pf.Equipment {
			if strings.EqualFold(pe.Name, m.ImportName) {
				if pe.Description != nil {
					desc = *pe.Description
				}
				break
			}
		}
		id, err := insertEquipment(ctx, tx, m.ImportName, desc)
		if err != nil {
			if isUniqueViolation(err) {
				continue
			}
			return nil, fmt.Errorf("models: catalog import equipment %q: %w", m.ImportName, err)
		}
		equipmentIDMap[strings.ToLower(m.ImportName)] = id
		result.EquipmentCreated++
	}

	// Phase 2: Exercises + equipment dependencies.
	exerciseIDMap := make(map[string]int64)
	for _, m := range ms.Exercises {
		if m.MappedID > 0 {
			exerciseIDMap[strings.ToLower(m.ImportName)] = m.MappedID
			continue
		}
		if !m.Create {
			continue
		}

		pe := findParsedExercise(pf.Exercises, m.ImportName)
		if pe == nil {
			continue
		}

		tier := ""
		formNotes := ""
		demoURL := importDemoURL(pe.DemoURL)
		restSeconds := 0
		if pe.Tier != nil {
			tier = *pe.Tier
		}
		if pe.FormNotes != nil {
			formNotes = *pe.FormNotes
		}
		if pe.RestSeconds != nil {
			restSeconds = *pe.RestSeconds
		}

		id, err := insertExercise(ctx, tx, pe.Name, tier, formNotes, demoURL, restSeconds, pe.Featured)
		if err != nil {
			if isUniqueViolation(err) {
				continue
			}
			return nil, fmt.Errorf("models: catalog import exercise %q: %w", pe.Name, err)
		}
		exerciseIDMap[strings.ToLower(pe.Name)] = id
		result.ExercisesCreated++

		// Wire equipment dependencies.
		for _, eq := range pe.Equipment {
			eqID, ok := equipmentIDMap[strings.ToLower(eq.Name)]
			if !ok {
				continue
			}
			if err := insertExerciseEquipment(ctx, tx, id, eqID, eq.Optional); err != nil {
				return nil, fmt.Errorf("models: catalog import exercise-equipment link: %w", err)
			}
			result.ExerciseEquipLinks++
		}

		// Wire movement-pattern tags (ADR 016 Phase 1). Optional — omitted
		// field on the parsed entity means no tag rows. Pattern strings
		// are validated by the CHECK constraint on the table.
		for _, pattern := range pe.MovementPatterns {
			if pattern == "" {
				continue
			}
			if err := insertExerciseMovementPattern(ctx, tx, id, pattern); err != nil {
				return nil, fmt.Errorf("models: catalog import movement-pattern tag %q for %q: %w", pattern, pe.Name, err)
			}
		}
	}

	// Backfill the exercise map with the *existing* catalog so programs can
	// reference exercises by name without re-declaring them in the import's
	// top-level exercises[] array. AI-coach drafts (and hand-written catalog
	// files) routinely list exercises only inside prescribed_sets /
	// progression_rules; without this fallback every such row is silently
	// skipped and the program imports empty.
	exRows, err := tx.QueryContext(ctx, `SELECT id, name FROM exercises`)
	if err != nil {
		return nil, fmt.Errorf("models: catalog import load existing exercises: %w", err)
	}
	for exRows.Next() {
		var exID int64
		var exName string
		if err := exRows.Scan(&exID, &exName); err != nil {
			exRows.Close()
			return nil, fmt.Errorf("models: catalog import scan existing exercise: %w", err)
		}
		key := strings.ToLower(exName)
		if _, ok := exerciseIDMap[key]; !ok {
			exerciseIDMap[key] = exID
		}
	}
	if err := exRows.Err(); err != nil {
		exRows.Close()
		return nil, fmt.Errorf("models: catalog import iterate existing exercises: %w", err)
	}
	exRows.Close()

	// Phase 3: Program templates + prescribed sets + progression rules.
	for _, m := range ms.Programs {
		if m.MappedID > 0 || !m.Create {
			continue
		}

		// Find parsed program template.
		var pt *importers.ParsedProgramTemplate
		for _, prog := range pf.Programs {
			if strings.EqualFold(prog.Template.Name, m.ImportName) {
				pt = &prog.Template
				break
			}
		}
		if pt == nil {
			continue
		}

		templateID, err := insertProgramTemplate(ctx, tx, *pt, athleteID)
		if err != nil {
			if isUniqueViolation(err) {
				continue
			}
			return nil, fmt.Errorf("models: catalog import program template %q: %w", pt.Name, err)
		}
		result.ProgramsCreated++
		result.CreatedTemplateIDs = append(result.CreatedTemplateIDs, templateID)

		// Assign the program to the athlete when scoped to one AND the
		// caller opted in. AI-coach drafts pass autoAssign=false so the
		// template lands unassigned and the coach reviews/edits/assigns
		// explicitly (ADR 007, HOF-001 #13).
		if athleteID != nil && autoAssign {
			// Deactivate any currently active primary program first (unique index enforces one active primary).
			_, _ = tx.ExecContext(ctx, `UPDATE athlete_programs SET active = 0 WHERE athlete_id = ? AND active = 1 AND role = 'primary'`, *athleteID)

			startDate := time.Now().Format("2006-01-02")
			if err := insertAthleteProgram(ctx, tx, *athleteID, templateID, startDate, "", "", "primary", "", true); err != nil {
				return nil, fmt.Errorf("models: catalog import assign program %q to athlete %d: %w", pt.Name, *athleteID, err)
			}
			result.ProgramsAssigned++
		}

		// Prescribed sets.
		for _, ps := range pt.PrescribedSets {
			exID, ok := exerciseIDMap[strings.ToLower(ps.Exercise)]
			if !ok {
				log.Printf("models: catalog import skipped prescribed set for unknown exercise %q in template %q", ps.Exercise, pt.Name)
				continue
			}
			if err := insertPrescribedSet(ctx, tx, templateID, exID, ps); err != nil {
				return nil, fmt.Errorf("models: catalog import prescribed set: %w", err)
			}
			result.PrescribedSets++
		}

		// Progression rules.
		for _, pr := range pt.ProgressionRules {
			exID, ok := exerciseIDMap[strings.ToLower(pr.Exercise)]
			if !ok {
				log.Printf("models: catalog import skipped progression rule for unknown exercise %q in template %q", pr.Exercise, pt.Name)
				continue
			}
			if err := insertProgressionRule(ctx, tx, templateID, exID, pr.Increment); err != nil {
				return nil, fmt.Errorf("models: catalog import progression rule: %w", err)
			}
			result.ProgressionRules++
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("models: commit catalog import: %w", err)
	}

	return result, nil
}
