package models

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// Replacing the active assignment with another version of the same lineage
// keeps the week and day that the logged sessions already established.
// A different lineage starts at week 1 day 1. Training maxes and the
// template rows are left alone.
func TestReplaceProgram_SameLineageKeepsPosition(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	athlete, err := CreateAthlete(ctx, db, "Ryan", "", "", "", "", "", "", sql.NullInt64{}, false)
	if err != nil {
		t.Fatal(err)
	}
	squat, err := CreateExercise(ctx, db, "Back Squat", "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SetTrainingMax(ctx, db, athlete.ID, squat.ID, 315, "2026-11-05", ""); err != nil {
		t.Fatal(err)
	}

	v1 := mustTemplate(t, ctx, db, &athlete.ID, "Phase One", 8, 3, true)
	mustImportRow(t, db, v1, `[1,3,5]`)
	first, _, err := AssignImportedProgram(ctx, db, athlete.ID, v1, 1, "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateWorkoutOnDay(ctx, db, athlete.ID, "2026-11-30", "", first.ID, 5, 1); err != nil {
		t.Fatal(err)
	}

	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	before, err := CoachProgramPosition(ctx, db, athlete.ID, "2026-12-01", loc)
	if err != nil {
		t.Fatal(err)
	}
	if !before.HasProgram || before.Week != 5 || before.Day != 2 || before.Next == nil || before.Next.Date != "2026-12-02" || before.Next.Week != 5 || before.Next.Day != 2 {
		t.Fatalf("before = week %d day %d next %+v", before.Week, before.Day, before.Next)
	}

	v2 := mustTemplateVersion(t, db, &athlete.ID, "Phase One", v1, 2, 8, 3)
	mustImportRow(t, db, v2, `[1,3,5]`)
	second, _, err := AssignImportedProgram(ctx, db, athlete.ID, v2, 2, "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	after, err := CoachProgramPosition(ctx, db, athlete.ID, "2026-12-01", loc)
	if err != nil {
		t.Fatal(err)
	}
	if after.ProgramID != second.ID || after.Week != 5 || after.Day != 2 || after.Next == nil || after.Next.Date != "2026-12-02" || after.Next.Week != 5 || after.Next.Day != 2 {
		t.Fatalf("after = program %d week %d day %d next %+v", after.ProgramID, after.Week, after.Day, after.Next)
	}

	var linkedTo int64
	var week, day int
	if err := db.QueryRow(`SELECT assignment_id, program_week, program_day FROM workouts WHERE athlete_id = ?`, athlete.ID).Scan(&linkedTo, &week, &day); err != nil {
		t.Fatal(err)
	}
	if linkedTo != second.ID || week != 5 || day != 1 {
		t.Fatalf("relinked workout = assignment %d week %d day %d, want assignment %d week 5 day 1", linkedTo, week, day, second.ID)
	}
	var tm float64
	if err := db.QueryRow(`SELECT weight FROM training_maxes WHERE athlete_id = ? AND exercise_id = ?`, athlete.ID, squat.ID).Scan(&tm); err != nil {
		t.Fatal(err)
	}
	if tm != 315 {
		t.Fatalf("training max = %v, want 315", tm)
	}
	var weeks, version int
	if err := db.QueryRow(`SELECT num_weeks, version FROM program_templates WHERE id = ?`, v1).Scan(&weeks, &version); err != nil {
		t.Fatal(err)
	}
	if weeks != 8 || version != 1 {
		t.Fatalf("template v1 = weeks %d version %d", weeks, version)
	}

	// A later version still sees the original session.
	v3 := mustTemplateVersion(t, db, &athlete.ID, "Phase One", v1, 3, 8, 3)
	mustImportRow(t, db, v3, `[1,3,5]`)
	third, _, err := AssignImportedProgram(ctx, db, athlete.ID, v3, 3, "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	chained, err := CoachProgramPosition(ctx, db, athlete.ID, "2026-12-01", loc)
	if err != nil {
		t.Fatal(err)
	}
	if chained.Week != 5 || chained.Day != 2 {
		t.Fatalf("v3 position = week %d day %d", chained.Week, chained.Day)
	}

	// Logging the carried day on the new assignment advances past it.
	if _, err := CreateWorkoutOnDay(ctx, db, athlete.ID, "2026-12-02", "", third.ID, 5, 2); err != nil {
		t.Fatal(err)
	}
	week, day, source, err := NextProgramDay(ctx, db, third, "2026-12-04")
	if err != nil || week != 5 || day != 3 || source != DaySourceNext {
		t.Fatalf("advanced = W%d D%d %s %v", week, day, source, err)
	}

	other := mustTemplate(t, ctx, db, &athlete.ID, "Off Season", 4, 3, false)
	mustImportRow(t, db, other, `[1,3,5]`)
	fresh, _, err := AssignImportedProgram(ctx, db, athlete.ID, other, 1, "2026-11-05")
	if err != nil {
		t.Fatal(err)
	}
	var leftBehind int
	if err := db.QueryRow(`SELECT COUNT(*) FROM workouts WHERE athlete_id = ? AND assignment_id = ?`, athlete.ID, third.ID).Scan(&leftBehind); err != nil {
		t.Fatal(err)
	}
	if leftBehind != 2 {
		t.Fatalf("workouts left on lineage assignment = %d, want 2", leftBehind)
	}
	reset, err := CoachProgramPosition(ctx, db, athlete.ID, "2026-12-01", loc)
	if err != nil {
		t.Fatal(err)
	}
	if reset.ProgramID != fresh.ID || reset.Week != 1 || reset.Day != 1 || reset.Next == nil || reset.Next.Week != 1 || reset.Next.Day != 1 {
		t.Fatalf("different lineage = program %d week %d day %d next %+v", reset.ProgramID, reset.Week, reset.Day, reset.Next)
	}

	if _, err := db.ExecContext(ctx, `DELETE FROM athletes WHERE id = ?`, athlete.ID); err != nil {
		t.Fatalf("delete athlete with a continuation chain: %v", err)
	}
}

// Sessions with no stored day still carry their count across a same-lineage
// replacement, which is the pre-ADR-028 fallback.
func TestReplaceProgram_SameLineageKeepsCountedPosition(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	athlete, err := CreateAthlete(ctx, db, "Counted", "", "", "", "", "", "", sql.NullInt64{}, false)
	if err != nil {
		t.Fatal(err)
	}
	v1 := mustTemplate(t, ctx, db, nil, "Counted Block", 4, 3, false)
	first, err := AssignProgram(ctx, db, athlete.ID, v1, "2026-11-02", "", "", "primary", "[1,3,5]")
	if err != nil {
		t.Fatal(err)
	}
	for _, date := range []string{"2026-11-02", "2026-11-04", "2026-11-06", "2026-11-09"} {
		if _, err := CreateWorkout(ctx, db, athlete.ID, date, "", first.ID); err != nil {
			t.Fatal(err)
		}
	}
	week, day, source, err := NextProgramDay(ctx, db, first, "2026-11-11")
	if err != nil || week != 2 || day != 2 || source != DaySourceCount {
		t.Fatalf("before = W%d D%d %s %v", week, day, source, err)
	}

	v2 := mustTemplateVersion(t, db, nil, "Counted Block", v1, 2, 4, 3)
	second, err := ReplaceProgram(ctx, db, athlete.ID, v2, "2026-11-02", "", "", "primary", "[1,3,5]")
	if err != nil {
		t.Fatal(err)
	}
	second, err = GetAthleteProgramByID(ctx, db, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	week, day, source, err = NextProgramDay(ctx, db, second, "2026-11-11")
	if err != nil || week != 2 || day != 2 || source != DaySourceCount {
		t.Fatalf("after = W%d D%d %s %v", week, day, source, err)
	}

	other := mustTemplate(t, ctx, db, nil, "Different Block", 4, 3, false)
	fresh, err := ReplaceProgram(ctx, db, athlete.ID, other, "2026-11-02", "", "", "primary", "[1,3,5]")
	if err != nil {
		t.Fatal(err)
	}
	fresh, err = GetAthleteProgramByID(ctx, db, fresh.ID)
	if err != nil {
		t.Fatal(err)
	}
	week, day, source, err = NextProgramDay(ctx, db, fresh, "2026-11-11")
	if err != nil || week != 1 || day != 1 || source != DaySourceCount {
		t.Fatalf("different lineage = W%d D%d %s %v", week, day, source, err)
	}
}

func mustTemplate(t *testing.T, ctx context.Context, db *sql.DB, athleteID *int64, name string, weeks, days int, loop bool) int64 {
	t.Helper()
	tpl, err := CreateProgramTemplate(ctx, db, athleteID, name, "", weeks, days, loop, "")
	if err != nil {
		t.Fatal(err)
	}
	return tpl.ID
}

func mustTemplateVersion(t *testing.T, db *sql.DB, athleteID *int64, name string, rootID int64, version, weeks, days int) int64 {
	t.Helper()
	var id int64
	err := db.QueryRow(
		`INSERT INTO program_templates (athlete_id, name, num_weeks, num_days, is_loop, lineage_id, version)
		 VALUES (?, ?, ?, ?, 1, ?, ?) RETURNING id`,
		athleteID, name, weeks, days, rootID, version,
	).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mustImportRow(t *testing.T, db *sql.DB, templateID int64, weekdays string) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO program_imports (template_id, source_name, author, repeat_cycle, schedule_weekdays, locked)
		 VALUES (?, 'Phase', 'Coach', 'weekly', ?, 1)`,
		templateID, weekdays,
	)
	if err != nil {
		t.Fatal(err)
	}
}
