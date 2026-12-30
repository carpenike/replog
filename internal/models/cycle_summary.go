package models

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// TMSuggestion represents a suggested training max bump for one exercise after a cycle.
type TMSuggestion struct {
	ExerciseID   int64
	ExerciseName string
	CurrentTM    float64 // current training max weight
	Increment    float64 // from progression rule
	SuggestedTM  float64 // current + increment
	AMRAPResults []AMRAPResult
}

// IncrementLabel returns a formatted increment (e.g. "10", "5", "2.5").
func (s *TMSuggestion) IncrementLabel() string {
	if s.Increment == float64(int(s.Increment)) {
		return fmt.Sprintf("%.0f", s.Increment)
	}
	return fmt.Sprintf("%.1f", s.Increment)
}

// AMRAPResult records what an athlete hit on an AMRAP set during a cycle.
type AMRAPResult struct {
	Week         int
	Day          int
	Reps         int
	Weight       float64
	ExerciseName string
	WorkoutDate  string
}

// CycleSummary holds the review data for a completed (or current) cycle.
type CycleSummary struct {
	Program     *AthleteProgram
	CycleNumber int
	Suggestions []*TMSuggestion
	AllAMRAPs   []AMRAPResult
	CycleStart  string // YYYY-MM-DD of first workout in the cycle
	CycleEnd    string // YYYY-MM-DD of last workout in the cycle
}

// GetCycleSummary produces TM bump suggestions for an athlete's last completed cycle.
// It looks at the previous cycle (the one before the current position) and joins
// progression rules with AMRAP results and current training maxes.
// A program that extends past its planned weeks has one cycle, the planned
// one: later weeks are not new cycles and bring no new suggestions (ADR 031).
// If program is nil, returns nil.
func GetCycleSummary(ctx context.Context, db *sql.DB, program *AthleteProgram, today time.Time) (*CycleSummary, error) {
	if program == nil {
		return nil, nil
	}

	todayStr := today.Format("2006-01-02")

	cycleLength := program.NumWeeks * program.NumDays
	if cycleLength == 0 {
		return nil, fmt.Errorf("models: program has zero cycle length")
	}

	var reviewCycle int
	var cycleWorkoutDates []string
	var err error
	if program.ExtendsPastWeeks {
		reviewCycle = 1
		cycleWorkoutDates, err = plannedCycleDates(ctx, db, program, todayStr)
	} else {
		reviewCycle, cycleWorkoutDates, err = lastCycleDates(ctx, db, program.ID, cycleLength, todayStr)
	}
	if err != nil {
		return nil, err
	}
	if len(cycleWorkoutDates) == 0 {
		return nil, nil // no completed cycle to review
	}

	cycleStart := cycleWorkoutDates[0]
	cycleEnd := cycleWorkoutDates[len(cycleWorkoutDates)-1]

	// Get AMRAP results: workout_sets that correspond to AMRAP prescribed sets
	// (prescribed_sets.reps IS NULL) during the reviewed cycle's date range.
	amrapRows, err := db.QueryContext(ctx,
		`SELECT e.id, e.name, ws.reps, ws.weight, w.date, ps.week, ps.day
		 FROM workout_sets ws
		 JOIN workouts w ON w.id = ws.workout_id
		 JOIN exercises e ON e.id = ws.exercise_id
		 JOIN prescribed_sets ps ON ps.exercise_id = ws.exercise_id
		     AND ps.template_id = ?
		     AND ps.reps IS NULL
		 WHERE w.assignment_id = ?
		   AND date(w.date) >= date(?)
		   AND date(w.date) <= date(?)
		   AND ws.weight IS NOT NULL
		   AND `+countedSet+`
		 ORDER BY e.name COLLATE NOCASE, w.date, ws.set_number DESC
		 LIMIT 100`,
		program.TemplateID, program.ID, cycleStart, cycleEnd,
	)
	if err != nil {
		return nil, fmt.Errorf("models: get AMRAP results: %w", err)
	}

	// Deduplicate: for each exercise+date, keep only the heaviest set (first due to ORDER BY).
	type amrapKey struct {
		exerciseID int64
		date       string
	}
	seen := make(map[amrapKey]bool)
	var amraps []AMRAPResult
	amrapByExercise := make(map[int64][]AMRAPResult)

	for amrapRows.Next() {
		var (
			exID   int64
			exName string
			reps   int
			weight sql.NullFloat64
			date   string
			week   int
			day    int
		)
		if err := amrapRows.Scan(&exID, &exName, &reps, &weight, &date, &week, &day); err != nil {
			amrapRows.Close()
			return nil, fmt.Errorf("models: scan AMRAP result: %w", err)
		}

		key := amrapKey{exID, normalizeDate(date)}
		if seen[key] {
			continue
		}
		seen[key] = true

		ar := AMRAPResult{
			Week:         week,
			Day:          day,
			Reps:         reps,
			Weight:       weight.Float64,
			ExerciseName: exName,
			WorkoutDate:  normalizeDate(date),
		}
		amraps = append(amraps, ar)
		amrapByExercise[exID] = append(amrapByExercise[exID], ar)
	}
	amrapRows.Close()
	if err := amrapRows.Err(); err != nil {
		return nil, fmt.Errorf("models: AMRAP rows: %w", err)
	}

	// Get progression rules for this template.
	rules, err := ListProgressionRules(ctx, db, program.TemplateID)
	if err != nil {
		return nil, err
	}

	// Get current training maxes.
	tms, err := ListCurrentTrainingMaxes(ctx, db, program.AthleteID)
	if err != nil {
		return nil, err
	}
	tmMap := make(map[int64]float64)
	for _, tm := range tms {
		// The planned cycle is the only one an extending program has, so its
		// review stays open. A max set since then already answers it.
		if program.ExtendsPastWeeks && dayOnly(tm.EffectiveDate) > cycleEnd {
			continue
		}
		tmMap[tm.ExerciseID] = tm.Weight
	}

	// Build suggestions for each exercise that has a progression rule + current TM.
	var suggestions []*TMSuggestion
	for _, rule := range rules {
		currentTM, hasTM := tmMap[rule.ExerciseID]
		if !hasTM {
			continue // no TM set — skip suggestion
		}

		suggestions = append(suggestions, &TMSuggestion{
			ExerciseID:   rule.ExerciseID,
			ExerciseName: rule.ExerciseName,
			CurrentTM:    currentTM,
			Increment:    rule.Increment,
			SuggestedTM:  currentTM + rule.Increment,
			AMRAPResults: amrapByExercise[rule.ExerciseID],
		})
	}

	return &CycleSummary{
		Program:     program,
		CycleNumber: reviewCycle,
		Suggestions: suggestions,
		AllAMRAPs:   amraps,
		CycleStart:  cycleStart,
		CycleEnd:    cycleEnd,
	}, nil
}

// lastCycleDates returns the last completed cycle's number and session dates,
// counting cycleLength sessions per cycle. No dates means none is complete.
func lastCycleDates(ctx context.Context, db *sql.DB, assignmentID int64, cycleLength int, today string) (int, []string, error) {
	var completed int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM workouts WHERE assignment_id = ? AND date(date) < date(?)`,
		assignmentID, today,
	).Scan(&completed); err != nil {
		return 0, nil, fmt.Errorf("models: count workouts for cycle summary: %w", err)
	}
	cycle := completed / cycleLength
	if cycle < 1 {
		return 0, nil, nil
	}
	rows, err := db.QueryContext(ctx,
		`SELECT date(date) FROM workouts
		 WHERE assignment_id = ?
		 ORDER BY date(date)
		 LIMIT ? OFFSET ?`,
		assignmentID, cycleLength, (cycle-1)*cycleLength,
	)
	if err != nil {
		return 0, nil, fmt.Errorf("models: get cycle workouts: %w", err)
	}
	defer rows.Close()
	var dates []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return 0, nil, fmt.Errorf("models: scan cycle workout date: %w", err)
		}
		dates = append(dates, d)
	}
	if err := rows.Err(); err != nil {
		return 0, nil, fmt.Errorf("models: cycle workout rows: %w", err)
	}
	return cycle, dates, nil
}

// plannedCycleDates returns the dates before today of the sessions in the
// planned cycle of a program that extends past it. The cycle ends at the
// first session on the last planned day or beyond it; before that there is
// nothing to review. A planned week repeated later does not reopen it. A session's position is its
// stored day, or its place in the count when none is stored (ADR 028).
func plannedCycleDates(ctx context.Context, db *sql.DB, program *AthleteProgram, today string) ([]string, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT date(date), program_week, program_day FROM workouts
		 WHERE assignment_id = ? AND date(date) < date(?)
		 ORDER BY date(date), id`,
		program.ID, today,
	)
	if err != nil {
		return nil, fmt.Errorf("models: get planned cycle workouts: %w", err)
	}
	defer rows.Close()
	planned := program.NumWeeks * program.NumDays
	var dates []string
	complete := false
	for seq := 0; !complete && rows.Next(); seq++ {
		var d string
		var week, day sql.NullInt64
		if err := rows.Scan(&d, &week, &day); err != nil {
			return nil, fmt.Errorf("models: scan planned cycle workout: %w", err)
		}
		pos, ok := storedPosition(program, week, day)
		if !ok {
			pos = seq
		}
		if pos < planned {
			dates = append(dates, d)
		}
		complete = pos >= planned-1
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("models: planned cycle workout rows: %w", err)
	}
	if !complete {
		return nil, nil
	}
	return dates, nil
}
