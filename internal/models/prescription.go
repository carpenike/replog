package models

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"
)

// ResolveAssignment determines which active program assignment applies for the given
// athlete on the given date, using timezone-aware weekday resolution.
//
// Resolution order (first match wins):
//  1. Supplemental with schedule that includes today's weekday.
//  2. Primary with schedule that includes today's weekday.
//  3. Primary with no schedule (catch-all).
//  4. nil — no assignment matches (ad-hoc workout day).
func ResolveAssignment(ctx context.Context, db *sql.DB, athleteID int64, date time.Time, tz string) (*AthleteProgram, error) {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("models: resolve assignment: invalid timezone %q: %w", tz, err)
	}

	// Determine ISO weekday (1=Mon..7=Sun) in the athlete's local timezone.
	localDate := date.In(loc)
	goWeekday := localDate.Weekday() // Sunday=0, Monday=1, ..., Saturday=6
	isoWeekday := int(goWeekday)
	if isoWeekday == 0 {
		isoWeekday = 7 // Sunday → 7
	}

	assignments, err := ListActiveProgramAssignments(ctx, db, athleteID)
	if err != nil {
		return nil, err
	}

	var primaryCatchAll *AthleteProgram
	for _, ap := range assignments {
		days := ap.ScheduleDays()
		if days == nil {
			// No schedule — this is a catch-all. Only primaries can be catch-all.
			if ap.Role == "primary" {
				primaryCatchAll = ap
			}
			continue
		}
		for _, d := range days {
			if d == isoWeekday {
				return ap, nil // First scheduled match wins (supplementals come first).
			}
		}
	}

	// No scheduled match — fall back to catch-all primary.
	return primaryCatchAll, nil
}

// PrescriptionLine represents one exercise's prescription for today,
// with sets collapsed into a summary and target weight calculated from TM.
type PrescriptionLine struct {
	ExerciseName string
	ExerciseID   int64
	Sets         []*PrescribedSet
	TrainingMax  *float64 // nil if no TM set
	TargetWeight *float64 // calculated from percentage * TM
	Percentage   *float64 // from the prescribed set
	// GroupKey is the superset/circuit group of the line's first grouped
	// set (A, B, ...); empty when the exercise is not grouped.
	GroupKey sql.NullString
	// Suggestion is set by AddWeightSuggestions; nil otherwise.
	Suggestion *WeightSuggestion
}

// PercentageLabel returns a formatted string like "75%" or empty if nil.
func (pl *PrescriptionLine) PercentageLabel() string {
	if pl.Percentage == nil {
		return ""
	}
	return fmt.Sprintf("%.0f%%", *pl.Percentage)
}

// TargetWeightLabel returns a formatted string like "185.0" or empty if nil.
// Returns "BW" when the weight is zero (bodyweight exercise).
func (pl *PrescriptionLine) TargetWeightLabel() string {
	if pl.TargetWeight == nil {
		return ""
	}
	if *pl.TargetWeight == 0 {
		return "BW"
	}
	return fmt.Sprintf("%.1f", *pl.TargetWeight)
}

// SetsSummary returns a compact summary like "3×5" or "5/3/1+".
func (pl *PrescriptionLine) SetsSummary() string {
	if len(pl.Sets) == 0 {
		return ""
	}

	// Check if all sets have the same reps.
	allSame := true
	firstReps := pl.Sets[0].RepsLabel()
	for _, s := range pl.Sets[1:] {
		if s.RepsLabel() != firstReps {
			allSame = false
			break
		}
	}

	if allSame {
		repsLabel := pl.Sets[0].RepsLabel()
		return fmt.Sprintf("%d×%s", len(pl.Sets), repsLabel)
	}

	// Different reps per set — list them.
	result := ""
	for i, s := range pl.Sets {
		if i > 0 {
			result += "/"
		}
		result += s.RepsLabel()
	}
	return result
}

// Prescription holds today's training prescription for an athlete.
type Prescription struct {
	Program     *AthleteProgram
	CurrentWeek int
	CurrentDay  int
	CycleNumber int
	Lines       []*PrescriptionLine
	HasWorkout  bool   // true if athlete already has a workout logged today
	TodayDate   string // YYYY-MM-DD

	// Progress tracking within the current cycle.
	CompletedInCycle int     // workouts completed in the current cycle
	TotalInCycle     int     // total workouts in a full cycle (weeks × days)
	ProgressPercent  float64 // 0-100

	// CycleComplete is true when a non-loop program has finished all workouts
	// in its cycle and is awaiting coach review before advancing.
	CycleComplete bool

	// LastWeekOption is the last week to offer when choosing a program day.
	// It is the planned length, or for a program that extends past it the
	// week after the latest of the planned length, the default week, and
	// today's calendar week. It does not depend on the day chosen.
	LastWeekOption int

	// DaySource says where CurrentWeek/CurrentDay came from: DaySourceStored,
	// DaySourceNext, DaySourceCount, or "chosen" (GetPrescriptionForDay).
	DaySource string
}

// GetPrescription calculates training prescription for an athlete using a specific assignment.
// The program day is the one stored on the date's linked session; otherwise the
// day after the latest earlier session with a stored day; otherwise the count
// of linked sessions before the date (ADR 028). The cycle repeats when all
// weeks×days are exhausted, except on a program that extends past its planned
// weeks, which goes on to the next week (ADR 031). If program is nil, returns nil (no prescription).
func GetPrescription(ctx context.Context, db *sql.DB, program *AthleteProgram, today time.Time) (*Prescription, error) {
	if program == nil {
		return nil, nil // No assignment resolved.
	}
	todayStr := today.Format("2006-01-02")
	slot, err := slotFor(ctx, db, program, todayStr)
	if err != nil {
		return nil, err
	}
	return buildPrescription(ctx, db, program, todayStr, slot, lastWeekOption(program, todayStr, slot))
}

// lastWeekOption fills Prescription.LastWeekOption from the default slot.
func lastWeekOption(program *AthleteProgram, date string, slot programSlot) int {
	if !program.ExtendsPastWeeks {
		return program.NumWeeks
	}
	return max(program.NumWeeks, slot.Position/program.NumDays+1, CalendarProgramWeek(program, date)) + 1
}

// GetPrescriptionForDay is the prescription for an explicit program
// week/day on today, for a caller choosing the day before a session starts.
func GetPrescriptionForDay(ctx context.Context, db *sql.DB, program *AthleteProgram, today time.Time, week, day int) (*Prescription, error) {
	if program == nil {
		return nil, nil
	}
	todayStr := today.Format("2006-01-02")
	slot, err := slotFor(ctx, db, program, todayStr)
	if err != nil {
		return nil, err
	}
	lastWeek := lastWeekOption(program, todayStr, slot)
	slot.Position = (week-1)*program.NumDays + (day - 1)
	slot.CycleComplete = false
	slot.Source = "chosen"
	return buildPrescription(ctx, db, program, todayStr, slot, lastWeek)
}

func buildPrescription(ctx context.Context, db *sql.DB, program *AthleteProgram, todayStr string, slot programSlot, lastWeek int) (*Prescription, error) {
	cycleLength := program.NumWeeks * program.NumDays
	if cycleLength == 0 {
		return nil, fmt.Errorf("models: program has zero cycle length")
	}
	position := slot.Position
	completedWorkouts := slot.Completed
	hasWorkout := slot.HasWorkout
	cycleNumber := (completedWorkouts / cycleLength) + 1
	if program.ExtendsPastWeeks {
		cycleNumber = 1 // extra weeks belong to the one planned cycle
	}
	cycleComplete := slot.CycleComplete

	currentWeek := (position / program.NumDays) + 1
	currentDay := (position % program.NumDays) + 1

	// Get prescribed sets for this week/day (a week-1-only template repeats week 1).
	templateWeek, err := TemplateWeekFor(ctx, db, program.TemplateID, currentWeek)
	if err != nil {
		return nil, err
	}
	sets, err := ListPrescribedSetsForDay(ctx, db, program.TemplateID, templateWeek, currentDay)
	if err != nil {
		return nil, err
	}

	// Get current training maxes for the athlete.
	tms, err := ListCurrentTrainingMaxes(ctx, db, program.AthleteID)
	if err != nil {
		return nil, err
	}

	// Build a map of exercise_id → training max weight.
	tmMap := make(map[int64]float64)
	for _, tm := range tms {
		tmMap[tm.ExerciseID] = tm.Weight
	}

	// Group sets by exercise and calculate target weights.
	lineMap := make(map[int64]*PrescriptionLine)
	var lineOrder []int64
	for _, s := range sets {
		// Compute per-set target weight from percentage × training max,
		// or use absolute_weight for fixed-weight prescriptions.
		if s.Percentage.Valid {
			if tm, ok := tmMap[s.ExerciseID]; ok {
				target := roundToNearest(s.Percentage.Float64/100*tm, 2.5)
				s.TargetWeight = &target
			}
		} else if s.AbsoluteWeight.Valid {
			w := s.AbsoluteWeight.Float64
			s.TargetWeight = &w
		}

		line, exists := lineMap[s.ExerciseID]
		if !exists {
			line = &PrescriptionLine{
				ExerciseName: s.ExerciseName,
				ExerciseID:   s.ExerciseID,
			}
			lineMap[s.ExerciseID] = line
			lineOrder = append(lineOrder, s.ExerciseID)
		}
		line.Sets = append(line.Sets, s)
		if !line.GroupKey.Valid && s.GroupKey.Valid {
			line.GroupKey = s.GroupKey
		}

		// Set line-level percentage and target weight from the first set that has them.
		if s.Percentage.Valid && line.Percentage == nil {
			pct := s.Percentage.Float64
			line.Percentage = &pct
			if tm, ok := tmMap[s.ExerciseID]; ok {
				line.TrainingMax = &tm
				target := roundToNearest(pct/100*tm, 2.5)
				line.TargetWeight = &target
			}
		} else if s.AbsoluteWeight.Valid && line.TargetWeight == nil {
			w := s.AbsoluteWeight.Float64
			line.TargetWeight = &w
		}
	}

	// Build ordered lines slice.
	lines := make([]*PrescriptionLine, 0, len(lineOrder))
	for _, eid := range lineOrder {
		lines = append(lines, lineMap[eid])
	}

	// Calculate progress within the current cycle.
	// position is a 0-based index within the cycle. Weeks past the planned
	// length keep the planned total, so progress stays at 100%.
	completedInCycle := min(position, cycleLength)
	progressPct := 0.0
	if cycleLength > 0 {
		progressPct = float64(completedInCycle) / float64(cycleLength) * 100
	}

	return &Prescription{
		Program:          program,
		CurrentWeek:      currentWeek,
		CurrentDay:       currentDay,
		CycleNumber:      cycleNumber,
		Lines:            lines,
		HasWorkout:       hasWorkout,
		TodayDate:        todayStr,
		CompletedInCycle: completedInCycle,
		TotalInCycle:     cycleLength,
		ProgressPercent:  progressPct,
		CycleComplete:    cycleComplete,
		LastWeekOption:   lastWeek,
		DaySource:        slot.Source,
	}, nil
}

// roundToNearest rounds v to the nearest increment (e.g. 2.5 for plates).
func roundToNearest(v, increment float64) float64 {
	return math.Round(v/increment) * increment
}
