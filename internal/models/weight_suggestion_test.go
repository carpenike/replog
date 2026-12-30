package models

import (
	"context"
	"database/sql"
	"testing"
)

// All numbers and names here are made up.

func session(sameDay bool, sets ...loggedSet) *loggedSession {
	for i := range sets {
		if sets[i].setType == "" {
			sets[i].setType = SetTypeWorking
		}
	}
	return &loggedSession{date: "2026-01-05", sameDay: sameDay, sets: sets}
}

func TestSuggestFrom(t *testing.T) {
	target := progressionTarget{sets: 3, repsMin: 5, repsMax: 8, maxRPE: 9}
	set := func(w float64, reps int) loggedSet { return loggedSet{weight: w, reps: reps} }
	hard := loggedSet{weight: 100, reps: 8, rpe: sql.NullFloat64{Float64: 10, Valid: true}}
	cases := []struct {
		name   string
		last   *loggedSession
		action string // "" = no suggestion
		weight float64
	}{
		{"all at the top", session(true, set(100, 8), set(100, 9), set(100, 8)), SuggestAddWeight, 100},
		{"one short of the top", session(true, set(100, 8), set(100, 8), set(100, 7)), SuggestAddReps, 100},
		{"one big set is not all sets", session(true, set(100, 5), set(100, 5), set(100, 12)), SuggestAddReps, 100},
		{"too few sets", session(true, set(100, 8), set(100, 8)), SuggestAddReps, 100},
		{"extra back-off set", session(true, set(100, 8), set(100, 8), set(100, 8), set(80, 6)), SuggestAddWeight, 100},
		{"heavy miss, then in range", session(true, set(120, 3), set(100, 8), set(100, 8), set(100, 8)), SuggestAddWeight, 100},
		{"harder than prescribed", session(true, set(100, 8), set(100, 8), hard), SuggestAddReps, 100},
		{"set to failure", session(true, set(100, 8), set(100, 8), loggedSet{weight: 100, reps: 8, setType: SetTypeFailure}), SuggestAddReps, 100},
		{"below the range", session(true, set(100, 4), set(100, 4), set(100, 3)), SuggestReachRange, 100},
		{"below the range on another day", session(false, set(100, 4), set(100, 4), set(100, 3)), "", 0},
		{"in range on another day", session(false, set(100, 6), set(100, 6), set(100, 6)), SuggestAddReps, 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := suggestFrom(target, tc.last)
			if tc.action == "" {
				if got != nil {
					t.Fatalf("got %+v, want none", got)
				}
				return
			}
			if got == nil || got.Action != tc.action || got.Weight != tc.weight {
				t.Fatalf("got %+v, want %s at %v", got, tc.action, tc.weight)
			}
		})
	}
}

func TestNextWeight(t *testing.T) {
	cases := []struct {
		weight  float64
		unit    string
		onBar   bool
		barUnit string
		want    float64
	}{
		{110, "lbs", true, "kg", 115.7}, // 50 kg -> 52.5 kg
		{287, "lbs", true, "kg", 292.1}, // 130 kg -> 132.5 kg
		{110, "lbs", true, "lbs", 115},  // lb plates
		{25, "lbs", false, "kg", 30},    // dumbbells, whatever the bar is
		{50, "kg", true, "kg", 52.5},
		{20, "kg", false, "lbs", 22.5},
		{61.2, "kg", true, "lbs", 63.5}, // 135 lb -> 140 lb
	}
	for _, tc := range cases {
		got := nextWeight(tc.weight, tc.unit, tc.onBar, tc.barUnit)
		if got != tc.want {
			t.Errorf("nextWeight(%v %s, bar=%v %s) = %v, want %v", tc.weight, tc.unit, tc.onBar, tc.barUnit, got, tc.want)
		}
	}
}

func TestDoubleProgressionTarget(t *testing.T) {
	n := func(v int64) sql.NullInt64 { return sql.NullInt64{Int64: v, Valid: true} }
	ranged := func() *PrescribedSet {
		return &PrescribedSet{Reps: n(8), RepsMax: n(12), RIRMin: n(1), RepType: "reps"}
	}
	warm := &PrescribedSet{Reps: n(5), NonWorking: true, RepType: "reps"}
	got, ok := doubleProgressionTarget([]*PrescribedSet{warm, ranged(), ranged()})
	if !ok || got != (progressionTarget{sets: 2, repsMin: 8, repsMax: 12, maxRPE: 9}) {
		t.Fatalf("target = %+v, %v", got, ok)
	}
	bad := map[string]func(*PrescribedSet){
		"fixed reps":  func(s *PrescribedSet) { s.RepsMax = sql.NullInt64{} },
		"amrap":       func(s *PrescribedSet) { s.Reps = sql.NullInt64{} },
		"percentage":  func(s *PrescribedSet) { s.Percentage = sql.NullFloat64{Float64: 75, Valid: true} },
		"fixed load":  func(s *PrescribedSet) { s.AbsoluteWeight = sql.NullFloat64{Float64: 50, Valid: true} },
		"timed":       func(s *PrescribedSet) { s.RepType = "seconds" },
		"mixed range": func(s *PrescribedSet) { s.RepsMax = n(15) },
	}
	for name, change := range bad {
		s := ranged()
		change(s)
		if _, ok := doubleProgressionTarget([]*PrescribedSet{ranged(), s}); ok {
			t.Errorf("%s: got a target", name)
		}
	}
	if _, ok := doubleProgressionTarget([]*PrescribedSet{warm}); ok {
		t.Error("warm-ups only: got a target")
	}
}

func TestLoadsOnBar(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	setup := DefaultPlateSetup(1)
	bar, err := CreateEquipment(ctx, db, "Barbell", "")
	if err != nil {
		t.Fatal(err)
	}
	cables, err := CreateEquipment(ctx, db, "Test Cables", "")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		equipment int64
		weight    float64
		want      bool
	}{
		{"Test Squat", bar.ID, 201, true},
		{"Test Barbell Pulldown", cables.ID, 110, false}, // equipment beats the name
		{"Barbell Test Press", 0, 201, true},
		{"Test DB Row", 0, 110, false},
		{"Test Supported Row", 0, 110, true}, // 50 kg
		{"Test Raise", 0, 30, false},         // lighter than the bar
	}
	for _, tc := range cases {
		ex, err := CreateExercise(ctx, db, tc.name, "", "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if tc.equipment != 0 {
			if err := AddExerciseEquipment(ctx, db, ex.ID, tc.equipment, false); err != nil {
				t.Fatal(err)
			}
		}
		got, err := loadsOnBar(ctx, db, &PrescriptionLine{ExerciseID: ex.ID, ExerciseName: tc.name}, tc.weight, setup, "lbs")
		if err != nil || got != tc.want {
			t.Errorf("%s at %v = %v, %v; want %v", tc.name, tc.weight, got, err, tc.want)
		}
	}
}
