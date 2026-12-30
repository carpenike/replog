package models

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestGetCycleSummary_NoProgramReturnsNil(t *testing.T) {
	db := testDB(t)

	_, _ = CreateAthlete(context.Background(), db, "Test", "", "", "", "", "", "", sql.NullInt64{}, true)

	summary, err := GetCycleSummary(context.Background(), db, nil, time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if summary != nil {
		t.Error("expected nil summary when no program assigned")
	}
}

func TestGetCycleSummary_NoCycleCompletedReturnsNil(t *testing.T) {
	db := testDB(t)

	a, _ := CreateAthlete(context.Background(), db, "Test", "", "", "", "", "", "", sql.NullInt64{}, true)
	tmpl, _ := CreateProgramTemplate(context.Background(), db, nil, "531", "", 3, 4, false, "")
	ap, _ := AssignProgram(context.Background(), db, a.ID, tmpl.ID, "2026-01-01", "", "", "primary", "")

	// No workouts logged — still in cycle 1.
	summary, err := GetCycleSummary(context.Background(), db, ap, mustParseDate("2026-02-01"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if summary != nil {
		t.Error("expected nil summary when no cycle completed")
	}
}

func TestGetCycleSummary_AfterFirstCycle(t *testing.T) {
	db := testDB(t)

	a, _ := CreateAthlete(context.Background(), db, "Test", "", "", "", "", "", "", sql.NullInt64{}, true)
	squat, _ := CreateExercise(context.Background(), db, "Squat", "", "", "", 0)
	bench, _ := CreateExercise(context.Background(), db, "Bench Press", "", "", "", 0)

	// Create a 3-week × 2-day program (6 workouts per cycle).
	tmpl, _ := CreateProgramTemplate(context.Background(), db, nil, "531", "", 3, 2, false, "")
	ap, _ := AssignProgram(context.Background(), db, a.ID, tmpl.ID, "2026-01-01", "", "", "primary", "")

	// Add AMRAP prescribed sets (reps=NULL) on week 3 day 1.
	CreatePrescribedSet(context.Background(), db, tmpl.ID, squat.ID, 3, 1, 1, nil, ptrFloat(95), nil, 0, "", "")
	CreatePrescribedSet(context.Background(), db, tmpl.ID, bench.ID, 3, 1, 2, nil, ptrFloat(95), nil, 0, "", "")

	// Add some non-AMRAP sets.
	five := 5
	CreatePrescribedSet(context.Background(), db, tmpl.ID, squat.ID, 1, 1, 1, &five, ptrFloat(65), nil, 0, "", "")

	// Add progression rules.
	SetProgressionRule(context.Background(), db, tmpl.ID, squat.ID, 10.0)
	SetProgressionRule(context.Background(), db, tmpl.ID, bench.ID, 5.0)

	// Set training maxes.
	SetTrainingMax(context.Background(), db, a.ID, squat.ID, 300, "2026-01-01", "")
	SetTrainingMax(context.Background(), db, a.ID, bench.ID, 200, "2026-01-01", "")

	// Log 6 workouts to complete cycle 1.
	dates := []string{
		"2026-01-02", "2026-01-03", "2026-01-06", "2026-01-07", "2026-01-09", "2026-01-10",
	}
	for _, d := range dates {
		w, err := CreateWorkout(context.Background(), db, a.ID, d, "", ap.ID)
		if err != nil {
			t.Fatalf("create workout %s: %v", d, err)
		}

		// On the 5th workout (week 3, day 1 in the cycle), log AMRAP results.
		if d == "2026-01-09" {
			AddSet(context.Background(), db, w.ID, squat.ID, 5, 285, 0, "reps", "", "") // 5 reps at 95%
			AddSet(context.Background(), db, w.ID, bench.ID, 3, 190, 0, "reps", "", "") // 3 reps at 95%
		}
	}

	// Get cycle summary — should show the completed first cycle.
	summary, err := GetCycleSummary(context.Background(), db, ap, mustParseDate("2026-01-15"))
	if err != nil {
		t.Fatalf("get cycle summary: %v", err)
	}
	if summary == nil {
		t.Fatal("expected non-nil summary after completing a cycle")
		return
	}

	if summary.CycleNumber != 1 {
		t.Errorf("expected cycle 1, got %d", summary.CycleNumber)
	}

	if len(summary.Suggestions) != 2 {
		t.Fatalf("expected 2 suggestions, got %d", len(summary.Suggestions))
	}

	// Suggestions should be ordered by exercise name (Bench Press, Squat).
	benchSuggestion := summary.Suggestions[0]
	squatSuggestion := summary.Suggestions[1]

	if benchSuggestion.ExerciseName != "Bench Press" {
		t.Errorf("expected first suggestion to be Bench Press, got %q", benchSuggestion.ExerciseName)
	}
	if benchSuggestion.CurrentTM != 200 {
		t.Errorf("expected bench current TM 200, got %f", benchSuggestion.CurrentTM)
	}
	if benchSuggestion.SuggestedTM != 205 {
		t.Errorf("expected bench suggested TM 205, got %f", benchSuggestion.SuggestedTM)
	}
	if benchSuggestion.Increment != 5.0 {
		t.Errorf("expected bench increment 5.0, got %f", benchSuggestion.Increment)
	}

	if squatSuggestion.ExerciseName != "Squat" {
		t.Errorf("expected second suggestion to be Squat, got %q", squatSuggestion.ExerciseName)
	}
	if squatSuggestion.CurrentTM != 300 {
		t.Errorf("expected squat current TM 300, got %f", squatSuggestion.CurrentTM)
	}
	if squatSuggestion.SuggestedTM != 310 {
		t.Errorf("expected squat suggested TM 310, got %f", squatSuggestion.SuggestedTM)
	}

	// Check AMRAP results are populated.
	if len(summary.AllAMRAPs) == 0 {
		t.Error("expected AMRAP results in summary")
	}
}

func TestGetCycleSummary_NoTMSkipsExercise(t *testing.T) {
	db := testDB(t)

	a, _ := CreateAthlete(context.Background(), db, "Test", "", "", "", "", "", "", sql.NullInt64{}, true)
	squat, _ := CreateExercise(context.Background(), db, "Squat", "", "", "", 0)

	tmpl, _ := CreateProgramTemplate(context.Background(), db, nil, "531", "", 1, 2, false, "")
	ap, _ := AssignProgram(context.Background(), db, a.ID, tmpl.ID, "2026-01-01", "", "", "primary", "")

	// Progression rule but no TM set.
	SetProgressionRule(context.Background(), db, tmpl.ID, squat.ID, 10.0)

	// Complete one cycle (2 workouts).
	CreateWorkout(context.Background(), db, a.ID, "2026-01-02", "", ap.ID)
	CreateWorkout(context.Background(), db, a.ID, "2026-01-03", "", ap.ID)

	summary, err := GetCycleSummary(context.Background(), db, ap, mustParseDate("2026-01-10"))
	if err != nil {
		t.Fatalf("get cycle summary: %v", err)
	}
	if summary == nil {
		t.Fatal("expected non-nil summary")
		return
	}

	if len(summary.Suggestions) != 0 {
		t.Errorf("expected 0 suggestions (no TM), got %d", len(summary.Suggestions))
	}
}

func TestTMSuggestion_IncrementLabel(t *testing.T) {
	tests := []struct {
		increment float64
		want      string
	}{
		{5.0, "5"},
		{10.0, "10"},
		{2.5, "2.5"},
	}

	for _, tt := range tests {
		s := &TMSuggestion{Increment: tt.increment}
		if got := s.IncrementLabel(); got != tt.want {
			t.Errorf("IncrementLabel(%f) = %q, want %q", tt.increment, got, tt.want)
		}
	}
}

// A program that extends past its planned weeks has one reviewable cycle: the
// planned weeks. Later sessions neither move the review nor renew a
// suggestion the coach already answered (ADR 031).
func TestGetCycleSummary_ExtendedWeeksKeepPlannedCycle(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	a, _ := CreateAthlete(ctx, db, "Test", "", "", "", "", "", "", sql.NullInt64{}, true)
	squat, _ := CreateExercise(ctx, db, "Squat", "", "", "", 0)
	tmpl := mustTemplate(t, ctx, db, &a.ID, "Weekly", 2, 2, true)
	mustImportRow(t, db, tmpl, "[1,3]")
	for day := 1; day <= 2; day++ {
		if _, err := CreatePrescribedSet(ctx, db, tmpl, squat.ID, 1, day, 1, nil, ptrFloat(85), nil, 0, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	SetProgressionRule(ctx, db, tmpl, squat.ID, 10)
	SetTrainingMax(ctx, db, a.ID, squat.ID, 300, "2026-01-01", "")
	ap, err := AssignProgram(ctx, db, a.ID, tmpl, "2026-01-05", "", "", "primary", "")
	if err != nil || !ap.ExtendsPastWeeks {
		t.Fatalf("assignment = %+v %v", ap, err)
	}
	log := func(date string, week, day int) {
		t.Helper()
		if _, err := CreateWorkoutOnDay(ctx, db, a.ID, date, "", ap.ID, week, day); err != nil {
			t.Fatal(err)
		}
	}
	summary := func(today string) *CycleSummary {
		t.Helper()
		s, err := GetCycleSummary(ctx, db, ap, mustParseDate(today))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	log("2026-01-05", 1, 1)
	log("2026-01-07", 1, 2)
	log("2026-01-12", 2, 1)
	if s := summary("2026-01-15"); s != nil {
		t.Fatalf("before the planned end = %+v", s)
	}
	// Week 2 Day 2 is skipped. Eight more sessions would be two more cycles.
	for i, d := range []string{"2026-01-19", "2026-01-21", "2026-01-26", "2026-01-28", "2026-02-02", "2026-02-04", "2026-02-09", "2026-02-11"} {
		log(d, 3+i/2, 1+i%2)
	}
	s := summary("2026-02-15")
	if s == nil || s.CycleNumber != 1 || s.CycleStart != "2026-01-05" || s.CycleEnd != "2026-01-12" || len(s.Suggestions) != 1 || s.Suggestions[0].SuggestedTM != 310 {
		t.Fatalf("planned cycle = %+v", s)
	}
	SetTrainingMax(ctx, db, a.ID, squat.ID, 310, "2026-01-20", "Cycle review bump")
	if s = summary("2026-02-15"); s == nil || len(s.Suggestions) != 0 {
		t.Fatalf("after the bump = %+v", s)
	}
	// Repeating a planned week later does not bring the suggestion back.
	log("2026-02-16", 1, 2)
	if s = summary("2026-02-20"); s == nil || s.CycleEnd != "2026-01-12" || len(s.Suggestions) != 0 {
		t.Fatalf("after repeating week 1 = %+v", s)
	}
}
