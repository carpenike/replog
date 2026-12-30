package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/carpenike/replog/internal/models"
)

// Suggested weights on GET /prescription (ADR 032). The data is made up.

func suggestionProgramJSON(name, instructions string) string {
	day := func(n int, lo, hi int) string {
		return fmt.Sprintf(`{"label":"Day %d","order":%d,"instructions":%q,"blocks":[{"type":"straight","order":1,"exercises":[{"name":"Test Barbell Press","order":1,"sets":3,"reps_min":%d,"reps_max":%d,"rir_min":1,"rir_max":2}]}]}`, n, n, instructions, lo, hi)
	}
	return fmt.Sprintf(`{"name":%q,"source":"s","author":"a","weeks":8,"cycle":{"repeat":"weekly","weekdays":[1,4]},"days":[%s,%s]}`, name, day(1, 5, 8), day(2, 8, 12))
}

func TestPrescriptionWeightSuggestion(t *testing.T) {
	const rule = "Use double progression (reps first, then weight)."
	ctx := context.Background()
	setup := func(t *testing.T, instructions string) (*testEnv, *models.User, *models.Athlete, *models.AthleteProgram, int64) {
		t.Helper()
		env := setupTest(t)
		coach := env.createUser(t, "coach", true, false)
		athlete := env.createAthlete(t, "Sample Athlete", coach.ID)
		lift := env.createExercise(t, "Test Barbell Press").ID
		path := fmt.Sprintf("/api/athletes/%d/coach", athlete.ID)
		templateID := importProgram(t, env, path, env.coachServiceToken(t, coach.ID), athlete.ID, suggestionProgramJSON("Sample Cycle", instructions)).TemplateID
		ap, _, err := models.AssignImportedProgram(ctx, env.DB, athlete.ID, templateID, 1, time.Now().AddDate(0, 0, -28).Format("2006-01-02"))
		if err != nil {
			t.Fatal(err)
		}
		// The route only prescribes on scheduled weekdays; run on any day.
		if _, err := env.DB.ExecContext(ctx, `UPDATE athlete_programs SET schedule = NULL WHERE id = ?`, ap.ID); err != nil {
			t.Fatal(err)
		}
		return env, coach, athlete, ap, lift
	}
	logDay := func(t *testing.T, env *testEnv, ap *models.AthleteProgram, lift int64, daysAgo, week, day int, weight float64, reps ...int) {
		t.Helper()
		w, err := models.CreateWorkoutOnDay(ctx, env.DB, ap.AthleteID, time.Now().AddDate(0, 0, -daysAgo).Format("2006-01-02"), "", ap.ID, week, day)
		if err != nil {
			t.Fatal(err)
		}
		// A heavy warm-up must not count.
		if _, err := models.AddSetWithType(ctx, env.DB, w.ID, lift, 1, weight*2, 0, "reps", "main", "", models.SetTypeWarmup); err != nil {
			t.Fatal(err)
		}
		for _, r := range reps {
			if _, err := models.AddSet(ctx, env.DB, w.ID, lift, r, weight, 0, "reps", "main", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	get := func(t *testing.T, env *testEnv, coach *models.User, athleteID int64, query string) *WeightSuggestionResponse {
		t.Helper()
		rr := env.do(t, "GET", fmt.Sprintf("/api/athletes/%d/prescription%s", athleteID, query), "", env.loginAs(t, coach))
		requireStatus(t, rr, http.StatusOK)
		var p PrescriptionResponse
		decodeJSON(t, rr, &p)
		if len(p.Lines) != 1 {
			t.Fatalf("lines = %+v", p.Lines)
		}
		for _, s := range p.Lines[0].Sets {
			if s.TargetWeight != nil {
				t.Fatalf("a suggestion changed the prescribed weight: %+v", s)
			}
		}
		return p.Lines[0].Suggestion
	}

	t.Run("uses the same program day, not a later one with another range", func(t *testing.T) {
		env, coach, athlete, ap, lift := setup(t, rule)
		if got := get(t, env, coach, athlete.ID, "?week=2&day=1"); got != nil {
			t.Fatalf("no history: %+v", got)
		}
		logDay(t, env, ap, lift, 10, 1, 1, 110, 8, 8, 8)
		logDay(t, env, ap, lift, 7, 1, 2, 88, 10, 9, 8)
		got := get(t, env, coach, athlete.ID, "?week=2&day=1")
		if got == nil || got.Action != models.SuggestAddWeight || got.LastWeight != 110 || got.Weight != 115.7 {
			t.Fatalf("day 1 = %+v", got)
		}
		got = get(t, env, coach, athlete.ID, "?week=2&day=2")
		if got == nil || got.Action != models.SuggestAddReps || got.Weight != 88 {
			t.Fatalf("day 2 = %+v", got)
		}
		if n := countRows(t, env, `SELECT COUNT(*) FROM training_maxes`); n != 0 {
			t.Fatalf("training maxes = %d", n)
		}
	})

	t.Run("today's sets do not move it", func(t *testing.T) {
		env, coach, athlete, ap, lift := setup(t, rule)
		logDay(t, env, ap, lift, 7, 1, 1, 110, 8, 8, 7)
		// Tomorrow by the server's clock is never before the user's today.
		logDay(t, env, ap, lift, -1, 2, 1, 200, 8, 8, 8)
		got := get(t, env, coach, athlete.ID, "?week=2&day=1")
		if got == nil || got.Weight != 110 || got.Action != models.SuggestAddReps {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("a program without the rule gets none", func(t *testing.T) {
		env, coach, athlete, ap, lift := setup(t, "Follow the plan.")
		logDay(t, env, ap, lift, 7, 1, 1, 110, 8, 8, 8)
		if got := get(t, env, coach, athlete.ID, "?week=2&day=1"); got != nil {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("the coach's next session carries the same suggestion", func(t *testing.T) {
		env, coach, athlete, ap, lift := setup(t, rule)
		logDay(t, env, ap, lift, 10, 1, 1, 110, 8, 8, 8)
		logDay(t, env, ap, lift, 7, 1, 2, 88, 10, 9, 8)
		rr := env.serveBearer(t, "GET", fmt.Sprintf("/api/athletes/%d/coach/position", athlete.ID), env.coachServiceToken(t, coach.ID), "", nil)
		requireStatus(t, rr, http.StatusOK)
		var pos CoachPositionResponse
		decodeJSON(t, rr, &pos)
		if pos.NextSession == nil || len(pos.NextSession.Exercises) != 1 {
			t.Fatalf("next = %+v", pos.NextSession)
		}
		ex := pos.NextSession.Exercises[0]
		s := ex.Suggestion
		if s == nil || s.Load.Value == nil || *s.Load.Value != 115.7 || s.Load.Unit != "lb" ||
			s.Action != models.SuggestAddWeight || s.LastLoad.Value == nil || *s.LastLoad.Value != 110 {
			t.Fatalf("suggestion = %+v", s)
		}
		for _, set := range ex.Sets {
			if set.Load.Value != nil {
				t.Fatalf("a suggestion became a prescribed load: %+v", set)
			}
		}
	})
}
