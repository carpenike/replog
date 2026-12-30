package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/carpenike/replog/internal/models"
)

// An imported 8-week weekly cycle that stores only week 1, assigned from
// Thursday 2026-11-05 on Mon/Wed/Fri: Monday 2026-12-28 is in Week 9
// (ADR 031). The data is made up.

// extendedLifts is each day's one lift, so a test can tell the days apart.
var extendedLifts = map[int]string{1: "Test Squat", 2: "Test Hinge", 3: "Test Press"}

func weeklyProgramJSON(name string, weeks int, reps int) string {
	var days []string
	for d := 1; d <= 3; d++ {
		days = append(days, fmt.Sprintf(`{"label":"Day %d","order":%d,"blocks":[{"type":"straight","order":1,"exercises":[{"name":%q,"order":1,"sets":3,"reps_min":%d,"reps_max":%d}]}]}`, d, d, extendedLifts[d], reps, reps))
	}
	w := ""
	if weeks > 0 {
		w = fmt.Sprintf(`"weeks":%d,`, weeks)
	}
	return fmt.Sprintf(`{"name":%q,"source":"s","author":"a",%s"cycle":{"repeat":"weekly","weekdays":[1,3,5]},"days":[%s]}`, name, w, strings.Join(days, ","))
}

type extendedFixture struct {
	env        *testEnv
	coach      *models.User
	athlete    *models.Athlete
	token      string
	templateID int64
	program    *models.AthleteProgram
	lift       map[int]int64
	coachPath  string
}

func newExtendedFixture(t *testing.T, weeks int) *extendedFixture {
	t.Helper()
	env := setupTest(t)
	coach := env.createUser(t, "coach", true, false)
	athlete := env.createAthlete(t, "Sample Athlete", coach.ID)
	fx := &extendedFixture{env: env, coach: coach, athlete: athlete, token: env.coachServiceToken(t, coach.ID), lift: map[int]int64{},
		coachPath: fmt.Sprintf("/api/athletes/%d/coach", athlete.ID)}
	for d, name := range extendedLifts {
		fx.lift[d] = env.createExercise(t, name).ID
	}
	fx.templateID = importProgram(t, env, fx.coachPath, fx.token, athlete.ID, weeklyProgramJSON("Sample Cycle", weeks, 5)).TemplateID
	fx.program = fx.assignImported(t, fx.templateID, 1, "2026-11-05")
	return fx
}

func (fx *extendedFixture) assignImported(t *testing.T, templateID int64, version int, start string) *models.AthleteProgram {
	t.Helper()
	ap, _, err := models.AssignImportedProgram(context.Background(), fx.env.DB, fx.athlete.ID, templateID, version, start)
	if err != nil {
		t.Fatal(err)
	}
	return ap
}

// assignInBrowser goes through the same route the web app uses.
func (fx *extendedFixture) assignInBrowser(t *testing.T, templateID int64, start string) int64 {
	t.Helper()
	rr := fx.env.do(t, "POST", fmt.Sprintf("/api/athletes/%d/programs", fx.athlete.ID),
		fmt.Sprintf(`{"template_id":%d,"start_date":%q,"schedule":"[1,3,5]"}`, templateID, start), fx.env.loginAs(t, fx.coach))
	requireStatus(t, rr, http.StatusCreated)
	var got AthleteProgram
	decodeJSON(t, rr, &got)
	return got.ID
}

func (fx *extendedFixture) log(t *testing.T, assignmentID int64, date string, week, day int) {
	t.Helper()
	if _, err := models.CreateWorkoutOnDay(context.Background(), fx.env.DB, fx.athlete.ID, date, "", assignmentID, week, day); err != nil {
		t.Fatal(err)
	}
}

func (fx *extendedFixture) body(day int, extra map[string]any) map[string]any {
	body := map[string]any{
		"date": "2026-12-28", "assignment_id": fx.program.ID, "template_id": fx.templateID, "template_version": 1,
		"sets": []map[string]any{{"exercise_id": fx.lift[day], "reps": 5, "weight_lbs": 135, "set_order": 1}},
	}
	for k, v := range extra {
		body[k] = v
	}
	return body
}

func (fx *extendedFixture) preview(t *testing.T, body map[string]any) CoachBackfillPreviewResponse {
	t.Helper()
	rr := fx.env.serveBearer(t, "POST", fx.coachPath+"/sessions/backfill/preview", fx.token, asJSON(t, body), nil)
	requireStatus(t, rr, http.StatusOK)
	var p CoachBackfillPreviewResponse
	decodeJSON(t, rr, &p)
	return p
}

func (fx *extendedFixture) confirm(t *testing.T, p CoachBackfillPreviewResponse) CoachBackfillConfirmResponse {
	t.Helper()
	if p.PreviewToken == nil {
		t.Fatalf("no token: %+v", p.Warnings)
	}
	rr := fx.env.serveBearer(t, "POST", fx.coachPath+"/sessions/backfill/confirm", fx.token, asJSON(t, map[string]any{"preview_token": *p.PreviewToken, "confirm": true}), nil)
	requireStatus(t, rr, http.StatusCreated)
	var c CoachBackfillConfirmResponse
	decodeJSON(t, rr, &c)
	return c
}

func (fx *extendedFixture) requireStored(t *testing.T, sessionID, assignmentID int64, week, day int) {
	t.Helper()
	if n := countRows(t, fx.env, `SELECT COUNT(*) FROM workouts WHERE id = ? AND assignment_id = ? AND program_week = ? AND program_day = ?`, sessionID, assignmentID, week, day); n != 1 {
		t.Fatalf("session %d is not assignment %d Week %d Day %d", sessionID, assignmentID, week, day)
	}
}

func (fx *extendedFixture) next(t *testing.T, assignmentID int64, date string) (int, int) {
	t.Helper()
	ctx := context.Background()
	ap, err := models.GetAthleteProgramByID(ctx, fx.env.DB, assignmentID)
	if err != nil {
		t.Fatal(err)
	}
	week, day, _, err := models.NextProgramDay(ctx, fx.env.DB, ap, date)
	if err != nil {
		t.Fatal(err)
	}
	return week, day
}

func (fx *extendedFixture) createWorkout(t *testing.T, body map[string]any) Workout {
	t.Helper()
	rr := fx.env.serveBearer(t, "POST", fmt.Sprintf("/api/athletes/%d/workouts", fx.athlete.ID), fx.token, asJSON(t, body), nil)
	requireStatus(t, rr, http.StatusCreated)
	var w Workout
	decodeJSON(t, rr, &w)
	return w
}

func (fx *extendedFixture) prescription(t *testing.T, query string) PrescriptionResponse {
	t.Helper()
	rr := fx.env.serveBearer(t, "GET", fmt.Sprintf("/api/athletes/%d/prescription%s", fx.athlete.ID, query), fx.token, nil, nil)
	requireStatus(t, rr, http.StatusOK)
	var p PrescriptionResponse
	decodeJSON(t, rr, &p)
	return p
}

func TestExtendedWeeks_BackfillWeek9(t *testing.T) {
	for name, given := range map[string]map[string]any{
		"week and day": {"program_week": 9, "program_day": 1},
		"day only":     {"program_day": 1},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newExtendedFixture(t, 8)
			fx.log(t, fx.program.ID, "2026-12-23", 8, 2) // Week 8 Day 3 is skipped
			p := fx.preview(t, fx.body(1, given))
			if !p.CanConfirm || len(p.Warnings) != 0 || p.Program.Week != 9 || p.Program.Day != 1 || p.Program.ProgramDayLabel != "Week 9 Day 1" || p.Program.RequestedAssignmentID != nil {
				t.Fatalf("preview = %+v %+v", p.Program, p.Warnings)
			}
			c := fx.confirm(t, p)
			if *c.ProgramWeek != 9 || *c.ProgramDay != 1 {
				t.Fatalf("confirm = %+v", c)
			}
			fx.requireStored(t, c.SessionID, fx.program.ID, 9, 1)

			// A second session that day is still a duplicate.
			if again := fx.preview(t, fx.body(1, given)); again.CanConfirm || again.PreviewToken != nil || again.Duplicate == nil {
				t.Fatalf("duplicate = %+v", again)
			}

			// History, plan-vs-done, and the template.
			sessions, _, err := models.ListCoachSessions(context.Background(), fx.env.DB, fx.athlete.ID, "2026-12-28", "2026-12-28", 0, 0)
			if err != nil || len(sessions) != 1 || sessions[0].Week != 9 || sessions[0].Day != 1 || sessions[0].ProgramDayLabel != "Week 9 Day 1" {
				t.Fatalf("history = %+v %v", sessions, err)
			}
			rr := fx.env.serveBearer(t, "GET", fx.coachPath+"/week?week_start=2026-12-28", fx.token, nil, nil)
			requireStatus(t, rr, http.StatusOK)
			var week CoachWeekResponse
			decodeJSON(t, rr, &week)
			if len(week.Days) != 3 {
				t.Fatalf("week = %+v", week)
			}
			mon, wed := week.Days[0], week.Days[1]
			if *mon.Week != 9 || *mon.Day != 1 || mon.Status != "done" || mon.PlannedExercises != 1 || mon.LoggedExercises != 1 || mon.ProgramDay == nil || mon.ProgramDay.Label != "Day 1" {
				t.Fatalf("Monday = %+v", mon)
			}
			if *wed.Week != 9 || *wed.Day != 2 || wed.ProgramDay == nil || wed.ProgramDay.Label != "Day 2" {
				t.Fatalf("Wednesday = %+v", wed)
			}
			loc, err := time.LoadLocation("America/New_York")
			if err != nil {
				t.Fatal(err)
			}
			row, err := models.ComplianceWeek(context.Background(), fx.env.DB, fx.athlete.ID, "", "2026-12-28", "2026-12-29", loc)
			if err != nil || row.Days[0].ProgramDayLabel != "Week 9 Day 1" || row.Days[2].ProgramDayLabel != "Week 9 Day 2" {
				t.Fatalf("compliance = %+v %v", row, err)
			}
			if n := countRows(t, fx.env, `SELECT COUNT(*) FROM program_templates WHERE id = ? AND num_weeks = 8`, fx.templateID); n != 1 {
				t.Fatal("num_weeks changed")
			}
			if n := countRows(t, fx.env, `SELECT COUNT(*) FROM prescribed_sets WHERE template_id = ? AND week <> 1`, fx.templateID); n != 0 {
				t.Fatal("the template gained weeks")
			}
		})
	}
}

func TestExtendedWeeks_NextDayGoesOn(t *testing.T) {
	fx := newExtendedFixture(t, 8)
	ctx := context.Background()
	for _, c := range []struct{ week, day, nextWeek, nextDay int }{{8, 3, 9, 1}, {9, 3, 10, 1}, {9, 1, 9, 2}} {
		fx.log(t, fx.program.ID, "2026-12-25", c.week, c.day)
		if w, d := fx.next(t, fx.program.ID, "2026-12-28"); w != c.nextWeek || d != c.nextDay {
			t.Fatalf("after Week %d Day %d: Week %d Day %d", c.week, c.day, w, d)
		}
		if p := fx.preview(t, fx.body(1, nil)); p.Program.Week != c.nextWeek || p.Program.Day != c.nextDay || p.Program.ProgramDaySource != "derived" || hasWarning(p, "cycle_complete") {
			t.Fatalf("derived backfill = %+v %+v", p.Program, p.Warnings)
		}
		if _, err := fx.env.DB.Exec(`DELETE FROM workouts`); err != nil {
			t.Fatal(err)
		}
	}

	// Count only: no session has a stored day.
	start, _ := time.Parse("2006-01-02", "2026-11-05")
	date := func(i int) string { return start.AddDate(0, 0, i).Format("2006-01-02") }
	for i := 0; i < 27; i++ {
		if _, err := models.CreateWorkout(ctx, fx.env.DB, fx.athlete.ID, date(i), "", fx.program.ID); err != nil {
			t.Fatal(err)
		}
	}
	for n, want := range map[int][2]int{23: {8, 3}, 24: {9, 1}, 27: {10, 1}} {
		if w, d := fx.next(t, fx.program.ID, date(n)); w != want[0] || d != want[1] {
			t.Fatalf("after %d counted sessions: Week %d Day %d, want %v", n, w, d, want)
		}
	}
	sessions, _, err := models.ListCoachSessions(ctx, fx.env.DB, fx.athlete.ID, date(24), date(26), 0, 0)
	if err != nil || len(sessions) != 3 || sessions[0].ProgramDayLabel != "Week 9 Day 3" || sessions[2].Week != 9 || sessions[2].Day != 1 {
		t.Fatalf("counted history = %+v %v", sessions, err)
	}
}

func TestExtendedWeeks_LiveLogging(t *testing.T) {
	fx := newExtendedFixture(t, 8)
	fx.log(t, fx.program.ID, "2026-12-23", 8, 2)
	w := fx.createWorkout(t, map[string]any{"date": "2026-12-28", "program_day": 1}) // week from the calendar
	fx.requireStored(t, w.ID, fx.program.ID, 9, 1)
	w = fx.createWorkout(t, map[string]any{"date": "2026-12-30", "from_prescription": true}) // next day
	fx.requireStored(t, w.ID, fx.program.ID, 9, 2)
	if n := countRows(t, fx.env, `SELECT COUNT(*) FROM workout_sets WHERE workout_id = ? AND exercise_id = ?`, w.ID, fx.lift[2]); n != 3 {
		t.Fatalf("seeded %d of Day 2's sets", n)
	}
	w = fx.createWorkout(t, map[string]any{"date": "2027-01-01", "from_prescription": true, "program_week": 9, "program_day": 3})
	fx.requireStored(t, w.ID, fx.program.ID, 9, 3)
	if n := countRows(t, fx.env, `SELECT COUNT(*) FROM workout_sets WHERE workout_id = ? AND exercise_id = ?`, w.ID, fx.lift[3]); n != 3 {
		t.Fatalf("seeded %d of Day 3's sets", n)
	}
	w = fx.createWorkout(t, map[string]any{"date": "2027-01-04", "link_program": true})
	fx.requireStored(t, w.ID, fx.program.ID, 10, 1)
	w = fx.createWorkout(t, map[string]any{"date": "2027-01-06", "program_week": 11, "program_day": 2})
	fx.requireStored(t, w.ID, fx.program.ID, 11, 2)
}

func TestExtendedWeeks_Validation(t *testing.T) {
	fx := newExtendedFixture(t, 8)
	for _, c := range []struct {
		extra map[string]any
		field string
	}{
		{map[string]any{"program_week": -1, "program_day": 1}, "program_week"},
		{map[string]any{"program_week": 0, "program_day": 1}, "program_week"},
		{map[string]any{"program_day": 0}, "program_day"},
		{map[string]any{"program_week": 9}, "program_day"},
		{map[string]any{"program_week": 9, "program_day": 4}, "program_day"},
		{map[string]any{"program_week": 1 << 40, "program_day": 1}, "program_week"},
	} {
		rr := fx.env.serveBearer(t, "POST", fx.coachPath+"/sessions/backfill/preview", fx.token, asJSON(t, fx.body(1, c.extra)), nil)
		requireStatus(t, rr, http.StatusBadRequest)
		var e struct {
			Details map[string]string `json:"details"`
		}
		decodeJSON(t, rr, &e)
		if _, ok := e.Details[c.field]; !ok {
			t.Fatalf("%v: %s", c.extra, rr.Body.String())
		}
		live := map[string]any{"date": "2026-12-28"}
		for k, v := range c.extra {
			live[k] = v
		}
		requireStatus(t, fx.env.serveBearer(t, "POST", fmt.Sprintf("/api/athletes/%d/workouts", fx.athlete.ID), fx.token, asJSON(t, live), nil), http.StatusBadRequest)
	}
	if _, err := fx.env.DB.Exec(`UPDATE athlete_programs SET schedule = NULL WHERE id = ?`, fx.program.ID); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"?week=0&day=1", "?week=-1&day=1", "?week=9", "?week=9&day=4"} {
		requireStatus(t, fx.env.serveBearer(t, "GET", fmt.Sprintf("/api/athletes/%d/prescription%s", fx.athlete.ID, q), fx.token, nil, nil), http.StatusBadRequest)
	}
	if n := countRows(t, fx.env, `SELECT COUNT(*) FROM workouts`); n != 0 {
		t.Fatalf("%d refused sessions were written", n)
	}
	for _, week := range []int{0, -1} {
		if err := models.ValidateProgramDay(context.Background(), fx.env.DB, fx.program, 1, week, 1); err == nil {
			t.Fatalf("week %d accepted", week)
		}
	}
}

// The prescription, coach position, and next session agree on the extended
// week and read week 1's day. These read today's date.
func TestExtendedWeeks_PrescriptionAndPosition(t *testing.T) {
	fx := newExtendedFixture(t, 8)
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(loc)
	// Every weekday scheduled, and today is in calendar week 9.
	start := dateAtMonday(today).AddDate(0, 0, -56).Format(dateLayout)
	if _, err := fx.env.DB.Exec(`UPDATE athlete_programs SET start_date = ?, schedule = '[1,2,3,4,5,6,7]' WHERE id = ?`, start, fx.program.ID); err != nil {
		t.Fatal(err)
	}
	fx.log(t, fx.program.ID, today.AddDate(0, 0, -2).Format(dateLayout), 8, 3)

	p := fx.prescription(t, "")
	if p.CurrentWeek != 9 || p.CurrentDay != 1 || p.CycleNumber != 1 || p.NumWeeks != 8 || !p.ExtendsPastPlannedWeeks || p.LastWeekOption != 10 || len(p.Lines) != 1 || p.Lines[0].ExerciseID != fx.lift[1] {
		t.Fatalf("default = %+v", p)
	}
	// Choosing an earlier week keeps the options.
	if p = fx.prescription(t, "?week=2&day=3"); p.CurrentWeek != 2 || p.LastWeekOption != 10 || p.Lines[0].ExerciseID != fx.lift[3] {
		t.Fatalf("earlier week = %+v", p)
	}
	if p = fx.prescription(t, "?week=9&day=2"); p.CurrentWeek != 9 || p.CurrentDay != 2 || p.Lines[0].ExerciseID != fx.lift[2] {
		t.Fatalf("week 9 day 2 = %+v", p)
	}
	if p = fx.prescription(t, "?day=3"); p.CurrentWeek != 9 || p.CurrentDay != 3 {
		t.Fatalf("day only = %+v", p)
	}

	rr := fx.env.do(t, "GET", fmt.Sprintf("/api/whiteboard?athletes=%d", fx.athlete.ID), nil, fx.env.loginAs(t, fx.coach))
	requireStatus(t, rr, http.StatusOK)
	var board WhiteboardResponse
	decodeJSON(t, rr, &board)
	if len(board.Athletes) != 1 || board.Athletes[0].CurrentWeek != 9 || board.Athletes[0].CurrentDay != 1 || len(board.Athletes[0].Lines) != 1 || board.Athletes[0].Lines[0].ExerciseID != fx.lift[1] {
		t.Fatalf("whiteboard = %+v", board.Athletes)
	}

	rr = fx.env.serveBearer(t, "GET", fx.coachPath+"/position", fx.token, nil, nil)
	requireStatus(t, rr, http.StatusOK)
	var pos CoachPositionResponse
	decodeJSON(t, rr, &pos)
	if *pos.Week != 9 || *pos.Day != 1 || pos.CycleComplete || *pos.CycleNumber != 1 || pos.ProgramDay == nil || pos.ProgramDay.Label != "Day 1" {
		t.Fatalf("position = %+v", pos)
	}
	if pos.NextSession == nil || pos.NextSession.Week != 9 || pos.NextSession.Day != 1 || len(pos.NextSession.Exercises) != 1 || pos.NextSession.Exercises[0].ExerciseID != fx.lift[1] || pos.NextSession.Exercises[0].Prescription == nil {
		t.Fatalf("next session = %+v", pos.NextSession)
	}

	rx, err := models.GetPrescription(context.Background(), fx.env.DB, fx.program, today)
	if err != nil || rx.ProgressPercent != 100 || rx.TotalInCycle != 24 || rx.CompletedInCycle != 24 || rx.CycleComplete {
		t.Fatalf("progress = %+v %v", rx, err)
	}
}

// One-week loops still wrap and count cycles, imported or not.
func TestExtendedWeeks_OneWeekLoopsStillWrap(t *testing.T) {
	check := func(t *testing.T, fx *extendedFixture, ap *models.AthleteProgram) {
		t.Helper()
		if ap.ExtendsPastWeeks {
			t.Fatal("a one-week loop must not extend")
		}
		for i, date := range []string{"2026-11-06", "2026-11-09", "2026-11-11"} {
			fx.log(t, ap.ID, date, 1, i+1)
		}
		noon := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
		rx, err := models.GetPrescription(context.Background(), fx.env.DB, ap, noon)
		if err != nil || rx.CurrentWeek != 1 || rx.CurrentDay != 1 || rx.CycleNumber != 2 || rx.CycleComplete || rx.LastWeekOption != 1 {
			t.Fatalf("after one lap = %+v %v", rx, err)
		}
		if err := models.ValidateProgramDay(context.Background(), fx.env.DB, ap, 1, 2, 1); err == nil {
			t.Fatal("week 2 accepted")
		}
	}
	t.Run("imported, weeks omitted", func(t *testing.T) {
		fx := newExtendedFixture(t, 0)
		check(t, fx, fx.program)
	})
	t.Run("not imported", func(t *testing.T) {
		fx := newExtendedFixture(t, 8)
		id := fx.fixedTemplate(t, "Generated Loop", 1, true, 0)
		check(t, fx, fx.assign(t, id, "2026-11-05"))
	})
}

// fixedTemplate stores its own sets for every week. lineage 0 is a new one.
func (fx *extendedFixture) fixedTemplate(t *testing.T, name string, weeks int, loop bool, lineage int64) int64 {
	t.Helper()
	ctx := context.Background()
	tpl, err := models.CreateProgramTemplate(ctx, fx.env.DB, nil, name, "", weeks, 3, loop, "")
	if err != nil {
		t.Fatal(err)
	}
	if lineage != 0 {
		if _, err := fx.env.DB.Exec(`UPDATE program_templates SET lineage_id = ?, version = 9 WHERE id = ?`, lineage, tpl.ID); err != nil {
			t.Fatal(err)
		}
	}
	reps := 5
	for w := 1; w <= weeks; w++ {
		for d := 1; d <= 3; d++ {
			if _, err := models.CreatePrescribedSet(ctx, fx.env.DB, tpl.ID, fx.lift[d], w, d, 1, &reps, nil, nil, 0, "reps", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	return tpl.ID
}

func (fx *extendedFixture) assign(t *testing.T, templateID int64, start string) *models.AthleteProgram {
	t.Helper()
	ap, err := models.ReplaceProgram(context.Background(), fx.env.DB, fx.athlete.ID, templateID, start, "", "", "primary", "[1,3,5]")
	if err != nil {
		t.Fatal(err)
	}
	return ap
}

// An import row does not extend a program whose weeks have their own sets.
func TestExtendedWeeks_FixedProgramsUnchanged(t *testing.T) {
	ctx := context.Background()
	for _, loop := range []bool{true, false} {
		t.Run(fmt.Sprintf("loop=%v", loop), func(t *testing.T) {
			fx := newExtendedFixture(t, 8)
			id := fx.fixedTemplate(t, "Distinct Weeks", 2, loop, 0)
			if _, err := fx.env.DB.Exec(`INSERT INTO program_imports (template_id, source_name, author, repeat_cycle, schedule_weekdays, locked) VALUES (?, 's', 'a', 'weekly', '[1,3,5]', 1)`, id); err != nil {
				t.Fatal(err)
			}
			ap := fx.assign(t, id, "2026-11-05")
			if ap.ExtendsPastWeeks {
				t.Fatal("extends")
			}
			if err := models.ValidateProgramDay(ctx, fx.env.DB, ap, 1, 3, 1); err == nil || !strings.Contains(err.Error(), "must be 1 to 2") {
				t.Fatalf("week 3 = %v", err)
			}
			wantWeek := 0
			if loop {
				wantWeek = 1
			}
			if got := models.CalendarProgramWeek(ap, "2026-11-16"); got != wantWeek {
				t.Fatalf("calendar week = %d, want %d", got, wantWeek)
			}
			fx.log(t, ap.ID, "2026-11-13", 2, 3)
			rx, err := models.GetPrescription(ctx, fx.env.DB, ap, time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC))
			if err != nil || rx.CurrentWeek != 1 || rx.CurrentDay != 1 || rx.CycleComplete == loop || rx.LastWeekOption != 2 {
				t.Fatalf("after the last day = %+v %v", rx, err)
			}
		})
	}
}

func TestExtendedWeeks_SameLineageCarriesWeek9(t *testing.T) {
	for _, route := range []string{"browser", "import"} {
		t.Run(route, func(t *testing.T) {
			fx := newExtendedFixture(t, 8)
			fx.log(t, fx.program.ID, "2026-12-28", 9, 1)
			v2 := importProgram(t, fx.env, fx.coachPath, fx.token, fx.athlete.ID, weeklyProgramJSON("Sample Cycle", 4, 6))
			if v2.Version != 2 {
				t.Fatalf("version = %d", v2.Version)
			}
			var next int64
			if route == "browser" {
				next = fx.assignInBrowser(t, v2.TemplateID, "2026-12-29")
			} else {
				next = fx.assignImported(t, v2.TemplateID, 2, "2026-12-29").ID
			}
			if n := countRows(t, fx.env, `SELECT COUNT(*) FROM workouts WHERE assignment_id = ? AND program_week = 9 AND program_day = 1`, next); n != 1 {
				t.Fatal("the Week 9 session was not carried unchanged")
			}
			if w, d := fx.next(t, next, "2026-12-30"); w != 9 || d != 2 {
				t.Fatalf("continues at Week %d Day %d", w, d)
			}
			// The calendar week goes on from the carried weeks as well.
			w := fx.createWorkout(t, map[string]any{"date": "2026-12-30", "program_day": 2})
			fx.requireStored(t, w.ID, next, 9, 2)
		})
	}
}

// A fixed version of the lineage has no Week 9. The session keeps its stored
// day; the position falls back to the count of sessions, as it always has
// for a stored day the template does not contain.
func TestExtendedWeeks_SameLineageFixedReplacement(t *testing.T) {
	for _, route := range []string{"browser", "import"} {
		t.Run(route, func(t *testing.T) {
			fx := newExtendedFixture(t, 8)
			fx.log(t, fx.program.ID, "2026-12-28", 9, 1)
			templateID := fx.fixedTemplate(t, "Sample Cycle Fixed", 4, false, fx.templateID)
			var fixed int64
			if route == "browser" {
				fixed = fx.assignInBrowser(t, templateID, "2026-12-29")
			} else {
				if _, err := fx.env.DB.Exec(`UPDATE program_templates SET athlete_id = ? WHERE id = ?`, fx.athlete.ID, templateID); err != nil {
					t.Fatal(err)
				}
				if _, err := fx.env.DB.Exec(`INSERT INTO program_imports (template_id, source_name, author, schedule_weekdays, locked) VALUES (?, 's', 'a', '[1,3,5]', 1)`, templateID); err != nil {
					t.Fatal(err)
				}
				fixed = fx.assignImported(t, templateID, 9, "2026-12-29").ID
			}
			sessions, _, err := models.ListCoachSessions(context.Background(), fx.env.DB, fx.athlete.ID, "2026-12-28", "2026-12-28", 0, 0)
			if err != nil || len(sessions) != 1 || sessions[0].ProgramDayLabel != "Week 9 Day 1" {
				t.Fatalf("history = %+v %v", sessions, err)
			}
			if n := countRows(t, fx.env, `SELECT COUNT(*) FROM workouts WHERE assignment_id = ? AND program_week = 9`, fixed); n != 1 {
				t.Fatal("stored week changed")
			}
			if w, d := fx.next(t, fixed, "2026-12-30"); w != 1 || d != 2 { // one session counted
				t.Fatalf("position = Week %d Day %d", w, d)
			}
		})
	}
}

// A session logged between preview and confirm still blocks the confirm.
func TestExtendedWeeks_DuplicateAtConfirm(t *testing.T) {
	fx := newExtendedFixture(t, 8)
	p := fx.preview(t, fx.body(1, map[string]any{"program_day": 1}))
	fx.log(t, fx.program.ID, "2026-12-28", 9, 1)
	rr := fx.env.serveBearer(t, "POST", fx.coachPath+"/sessions/backfill/confirm", fx.token, asJSON(t, map[string]any{"preview_token": *p.PreviewToken, "confirm": true}), nil)
	requireStatus(t, rr, http.StatusConflict)
}

func TestExtendedWeeks_BackfillAfterDifferentProgram(t *testing.T) {
	for _, when := range []string{"before preview", "between preview and confirm"} {
		t.Run(when, func(t *testing.T) {
			fx := newExtendedFixture(t, 8)
			fx.log(t, fx.program.ID, "2026-12-23", 8, 2)
			other := importProgram(t, fx.env, fx.coachPath, fx.token, fx.athlete.ID, weeklyProgramJSON("Next Block", 6, 8)).TemplateID
			var next int64
			if when == "before preview" {
				next = fx.assignInBrowser(t, other, "2027-01-04")
			}
			p := fx.preview(t, fx.body(1, map[string]any{"program_day": 1}))
			if next == 0 {
				next = fx.assignInBrowser(t, other, "2027-01-04")
			}
			c := fx.confirm(t, p)
			if p.Program.AssignmentID != fx.program.ID || p.Program.RequestedAssignmentID != nil || *c.AssignmentID != fx.program.ID {
				t.Fatalf("assignment: preview %+v confirm %+v", p.Program, c)
			}
			fx.requireStored(t, c.SessionID, fx.program.ID, 9, 1)
			if w, d := fx.next(t, next, "2027-01-04"); w != 1 || d != 1 {
				t.Fatalf("new program starts at Week %d Day %d", w, d)
			}
			if n := countRows(t, fx.env, `SELECT COUNT(*) FROM athlete_programs WHERE active = 1 AND id = ?`, next); n != 1 {
				t.Fatal("the new program is not the active one")
			}
			if n := countRows(t, fx.env, `SELECT COUNT(*) FROM athlete_programs WHERE active = 1`); n != 1 {
				t.Fatal("the old assignment was reactivated")
			}
		})
	}
}

// A same-lineage replacement takes the sessions with it, so a late backfill
// follows them, through several versions but never into another program.
func TestExtendedWeeks_LateBackfillFollowsLineage(t *testing.T) {
	version := func(fx *extendedFixture, n int) int64 {
		return importProgram(t, fx.env, fx.coachPath, fx.token, fx.athlete.ID, weeklyProgramJSON("Sample Cycle", 8, 5+n)).TemplateID
	}
	t.Run("before preview", func(t *testing.T) {
		fx := newExtendedFixture(t, 8)
		fx.log(t, fx.program.ID, "2026-12-23", 8, 2)
		v2 := fx.assignImported(t, version(fx, 2), 2, "2027-01-04")
		v3 := fx.assignImported(t, version(fx, 3), 3, "2027-01-04")
		other := fx.assign(t, fx.fixedTemplate(t, "Other", 4, false, 0), "2027-01-04")

		// Nothing sent: the day after Week 8 Day 2, read where it is now.
		if p := fx.preview(t, fx.body(3, nil)); p.Program.Week != 8 || p.Program.Day != 3 {
			t.Fatalf("derived = %+v", p.Program)
		}
		// The date is before v3 starts; it is checked against the old assignment.
		p := fx.preview(t, fx.body(1, map[string]any{"program_day": 1}))
		if p.Program.AssignmentID != v3.ID || p.Program.TemplateVersion != 3 || p.Program.RequestedAssignmentID == nil || *p.Program.RequestedAssignmentID != fx.program.ID || p.Program.Week != 9 || !hasWarning(p, "moved_to_successor") {
			t.Fatalf("preview = %+v %+v", p.Program, p.Warnings)
		}
		c := fx.confirm(t, p)
		fx.requireStored(t, c.SessionID, v3.ID, 9, 1)
		if w, d := fx.next(t, other.ID, "2027-01-04"); w != 1 || d != 1 {
			t.Fatalf("other program = Week %d Day %d", w, d)
		}

		// Deleting the middle version keeps the link; reactivating the first
		// one makes it the destination again.
		if err := models.DeleteAthleteProgram(context.Background(), fx.env.DB, v2.ID); err != nil {
			t.Fatal(err)
		}
		late := map[string]any{"date": "2026-12-21", "program_day": 1}
		if p := fx.preview(t, fx.body(1, late)); p.Program.AssignmentID != v3.ID {
			t.Fatalf("after deleting v2 = %+v", p.Program)
		}
		if err := models.DeactivateProgram(context.Background(), fx.env.DB, other.ID); err != nil {
			t.Fatal(err)
		}
		if err := models.ReactivateProgram(context.Background(), fx.env.DB, fx.program.ID); err != nil {
			t.Fatal(err)
		}
		if p := fx.preview(t, fx.body(1, late)); p.Program.AssignmentID != fx.program.ID || p.Program.RequestedAssignmentID != nil {
			t.Fatalf("after reactivating = %+v", p.Program)
		}
	})
	t.Run("between preview and confirm", func(t *testing.T) {
		fx := newExtendedFixture(t, 8)
		fx.log(t, fx.program.ID, "2026-12-23", 8, 2)
		p := fx.preview(t, fx.body(1, map[string]any{"program_day": 1}))
		v2 := fx.assignImported(t, version(fx, 2), 2, "2027-01-04")
		c := fx.confirm(t, p)
		if *c.AssignmentID != v2.ID {
			t.Fatalf("confirm = %+v", c)
		}
		fx.requireStored(t, c.SessionID, v2.ID, 9, 1)
	})
}
