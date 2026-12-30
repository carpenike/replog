package models

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
)

// Actions of a WeightSuggestion.
const (
	// SuggestAddWeight: every working set reached the top of the rep range.
	SuggestAddWeight = "add_weight"
	// SuggestAddReps: at least one set was in the range, not all at the top.
	SuggestAddReps = "add_reps"
	// SuggestReachRange: no set reached the bottom of the range.
	SuggestReachRange = "reach_range"
)

// The step added when every set reached the top of the range. One step fits
// every increment in the written rule: 2.5 kg / 5 lb is inside both the
// upper-body (1-2.5 kg, 2.5-5 lb) and lower-body (2.5-5 kg, 5-10 lb) barbell
// ranges, and is the usual gap between dumbbells and machine stops.
const (
	suggestStepKg  = 2.5
	suggestStepLbs = 5.0
	lbsPerKg       = 2.20462 // same factor as web/src/lib/plates.ts
)

// WeightSuggestion is a weight for one prescribed exercise, worked out from
// the athlete's last session of it by the program's own double progression
// rule (ADR 032). It is advice: nothing stores it, and it never changes the
// program or a training max.
type WeightSuggestion struct {
	Weight     float64 // in the logging unit
	Action     string  // SuggestAddWeight, SuggestAddReps, or SuggestReachRange
	LastWeight float64 // the working weight it is based on
	LastDate   string  // YYYY-MM-DD of that session
}

// AddWeightSuggestions fills Suggestion on the lines of rx that qualify. It
// does nothing unless the program day's instructions state the double
// progression rule: the coach's program decides how to progress, not RepLog.
// Only sessions before date (YYYY-MM-DD) count, so a suggestion does not
// move while today's sets are logged. unit is the logging unit.
func AddWeightSuggestions(ctx context.Context, db *sql.DB, rx *Prescription, date, unit string) error {
	if rx == nil || rx.Program == nil {
		return nil
	}
	week, err := TemplateWeekFor(ctx, db, rx.Program.TemplateID, rx.CurrentWeek)
	if err != nil {
		return err
	}
	var instructions sql.NullString
	err = db.QueryRowContext(ctx,
		`SELECT instructions FROM program_days WHERE template_id = ? AND week = ? AND day_number = ?`,
		rx.Program.TemplateID, week, rx.CurrentDay,
	).Scan(&instructions)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("models: program day instructions: %w", err)
	}
	if !statesDoubleProgression(instructions.String) {
		return nil
	}

	var setup *PlateSetup
	for _, line := range rx.Lines {
		target, ok := doubleProgressionTarget(line.Sets)
		if !ok {
			continue
		}
		last, err := lastSessionFor(ctx, db, rx.Program, line.ExerciseID, rx.CurrentDay, date)
		if err != nil {
			return err
		}
		if last == nil {
			continue
		}
		s := suggestFrom(target, last)
		if s == nil {
			continue
		}
		if s.Action == SuggestAddWeight {
			if setup == nil {
				if setup, err = GetPlateSetup(ctx, db, rx.Program.AthleteID); err != nil {
					return err
				}
			}
			onBar, err := loadsOnBar(ctx, db, line, s.LastWeight, setup, unit)
			if err != nil {
				return err
			}
			s.Weight = nextWeight(s.LastWeight, unit, onBar, setup.BarUnit)
		}
		line.Suggestion = s
	}
	return nil
}

// statesDoubleProgression reports whether a program day's instructions tell
// the athlete to add reps first and weight second.
func statesDoubleProgression(instructions string) bool {
	text := strings.ToLower(instructions)
	return strings.Contains(text, "double progression") || strings.Contains(text, "reps first, then weight")
}

// progressionTarget is what one exercise's working sets share.
type progressionTarget struct {
	sets, repsMin, repsMax int
	maxRPE                 float64 // hardest RPE inside the prescribed RIR; 10 when none
}

// doubleProgressionTarget reads the shared rep range of the working sets. ok
// is false when the rule has nothing to work with: a load or percentage is
// already prescribed, there is no range, the sets differ, or they are not
// counted in reps.
func doubleProgressionTarget(sets []*PrescribedSet) (progressionTarget, bool) {
	t := progressionTarget{maxRPE: 10}
	for _, s := range sets {
		if s.NonWorking {
			continue
		}
		if s.Percentage.Valid || s.AbsoluteWeight.Valid || !s.Reps.Valid || !s.RepsMax.Valid ||
			s.RepsMax.Int64 <= s.Reps.Int64 || (s.RepType != "reps" && s.RepType != "each_side") {
			return t, false
		}
		lo, hi := int(s.Reps.Int64), int(s.RepsMax.Int64)
		if t.sets > 0 && (lo != t.repsMin || hi != t.repsMax) {
			return t, false
		}
		t.repsMin, t.repsMax = lo, hi
		if s.RIRMin.Valid {
			t.maxRPE = min(t.maxRPE, 10-float64(s.RIRMin.Int64))
		}
		t.sets++
	}
	return t, t.sets > 0
}

type loggedSet struct {
	weight  float64
	reps    int
	rpe     sql.NullFloat64
	setType string
}

type loggedSession struct {
	date    string
	sameDay bool // logged on the program day being suggested for
	sets    []loggedSet
}

// lastSessionFor returns the weighted working sets of the exercise from its
// latest session before date, or nil. A session on the same program day of
// this template wins over a later one elsewhere, because another day can
// prescribe the same exercise in a different rep range.
func lastSessionFor(ctx context.Context, db *sql.DB, program *AthleteProgram, exerciseID int64, day int, date string) (*loggedSession, error) {
	rows, err := db.QueryContext(ctx,
		`WITH last AS (
		    SELECT w.id, date(w.date) AS day,
		           COALESCE(w.program_day = ? AND ap.template_id = ?, 0) AS same_day
		      FROM workouts w
		      LEFT JOIN athlete_programs ap ON ap.id = w.assignment_id
		     WHERE w.athlete_id = ? AND date(w.date) < date(?)
		       AND EXISTS (SELECT 1 FROM workout_sets ws
		                    WHERE ws.workout_id = w.id AND ws.exercise_id = ? AND ws.weight > 0
		                      AND ws.rep_type IN ('reps', 'each_side') AND `+countedSet+`)
		     ORDER BY same_day DESC, date(w.date) DESC, w.id DESC LIMIT 1)
		 SELECT last.day, last.same_day, ws.weight, ws.reps, ws.rpe, ws.set_type
		   FROM last JOIN workout_sets ws ON ws.workout_id = last.id
		  WHERE ws.exercise_id = ? AND ws.weight > 0
		    AND ws.rep_type IN ('reps', 'each_side') AND `+countedSet,
		day, program.TemplateID, program.AthleteID, date, exerciseID, exerciseID)
	if err != nil {
		return nil, fmt.Errorf("models: last session for exercise %d: %w", exerciseID, err)
	}
	defer rows.Close()
	var out *loggedSession
	for rows.Next() {
		if out == nil {
			out = &loggedSession{}
		}
		var s loggedSet
		if err := rows.Scan(&out.date, &out.sameDay, &s.weight, &s.reps, &s.rpe, &s.setType); err != nil {
			return nil, fmt.Errorf("models: scan last session set: %w", err)
		}
		out.sets = append(out.sets, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("models: iterate last session sets: %w", err)
	}
	return out, nil
}

// suggestFrom applies reps first, then weight. The working weight is the
// heaviest one with a set inside the range, so back-off sets and a single
// over-heavy attempt do not decide it. It holds that weight until every
// prescribed set reaches the top of the range within the prescribed effort.
// It never suggests less than last time: the rule has no back-off step.
func suggestFrom(t progressionTarget, last *loggedSession) *WeightSuggestion {
	var working, heaviest float64
	for _, s := range last.sets {
		heaviest = max(heaviest, s.weight)
		if s.reps >= t.repsMin {
			working = max(working, s.weight)
		}
	}
	if working == 0 {
		if !last.sameDay {
			return nil // a heavier day's sets say nothing about this range
		}
		return &WeightSuggestion{Weight: heaviest, Action: SuggestReachRange, LastWeight: heaviest, LastDate: last.date}
	}
	atTop := 0
	for _, s := range last.sets {
		tooHard := (s.rpe.Valid && s.rpe.Float64 > t.maxRPE) || (s.setType == SetTypeFailure && t.maxRPE < 10)
		if s.weight >= working && s.reps >= t.repsMax && !tooHard {
			atTop++
		}
	}
	out := &WeightSuggestion{Weight: working, Action: SuggestAddReps, LastWeight: working, LastDate: last.date}
	if atTop >= t.sets {
		out.Action = SuggestAddWeight // the caller picks the next weight
	}
	return out
}

// nextWeight is one step above weight, in the logging unit. A lift on a kg
// bar steps in kg, so a log kept in lb still lands on plates that exist:
// 110 lb is 50 kg, and the next weight is 52.5 kg, or 115.7 lb.
func nextWeight(weight float64, unit string, onBar bool, barUnit string) float64 {
	stepUnit := unit
	if onBar {
		stepUnit = barUnit
	}
	switch {
	case stepUnit == unit && unit == PlateUnitKg:
		return weight + suggestStepKg
	case stepUnit == unit:
		return weight + suggestStepLbs
	case stepUnit == PlateUnitKg:
		return roundTenth((roundToNearest(weight/lbsPerKg, 0.5) + suggestStepKg) * lbsPerKg)
	default:
		return roundTenth((roundToNearest(weight*lbsPerKg, 1) + suggestStepLbs) / lbsPerKg)
	}
}

// roundTenth divides last, so 115.7 is the closest float and prints as 115.7.
func roundTenth(v float64) float64 {
	return math.Round(v*10) / 10
}

// loadsOnBar reports whether an exercise is loaded with plates on the bar.
// Its required equipment decides, then its name. With neither, a weight that
// matches a round total in the bar's unit is taken as a loaded bar.
func loadsOnBar(ctx context.Context, db *sql.DB, line *PrescriptionLine, weight float64, setup *PlateSetup, unit string) (bool, error) {
	equipment, err := ListExerciseEquipment(ctx, db, line.ExerciseID)
	if err != nil {
		return false, err
	}
	required := false
	for _, e := range equipment {
		if e.Optional {
			continue
		}
		required = true
		if strings.EqualFold(e.EquipmentName, "Barbell") {
			return true, nil
		}
	}
	if required {
		return false, nil
	}
	name := " " + strings.ToLower(line.ExerciseName) + " "
	if strings.Contains(name, "barbell") {
		return true, nil
	}
	for _, other := range []string{"dumbbell", " db ", "kettlebell", " kb ", "cable", "machine", "band", "smith"} {
		if strings.Contains(name, other) {
			return false, nil
		}
	}
	if unit == setup.BarUnit {
		return false, nil // the step is the same either way
	}
	inBarUnit, bar, step := weight/lbsPerKg, setup.BarWeight, suggestStepKg
	if setup.BarUnit == PlateUnitLbs {
		inBarUnit, step = weight*lbsPerKg, suggestStepLbs
	}
	const tolerance = 0.25
	return inBarUnit >= bar-tolerance && math.Abs(inBarUnit-roundToNearest(inBarUnit, step)) <= tolerance, nil
}
