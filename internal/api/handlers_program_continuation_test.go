package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/carpenike/replog/internal/models"
)

// Assigning a new version through the coach route keeps the position the
// logged session already established. Assigning a different lineage starts
// at week 1 day 1.
func TestAssignProgram_SameLineageKeepsPosition(t *testing.T) {
	env := setupTest(t)
	coach := env.createUser(t, "coach", true, false)
	athlete := env.createAthlete(t, "Ryan", coach.ID)
	cookies := env.loginAs(t, coach)
	first := env.createProgramTemplate(t, "Phase One", 8, 3)
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(loc).Format("2006-01-02")

	assign := func(templateID int64) AthleteProgram {
		t.Helper()
		body := fmt.Sprintf(`{"template_id":%d,"start_date":"2020-01-06","schedule":"[1,3,5]"}`, templateID)
		rr := env.do(t, "POST", fmt.Sprintf("/api/athletes/%d/programs", athlete.ID), body, cookies)
		requireStatus(t, rr, http.StatusCreated)
		var got AthleteProgram
		decodeJSON(t, rr, &got)
		return got
	}
	position := func() CoachPositionResponse {
		t.Helper()
		rr := env.do(t, "GET", fmt.Sprintf("/api/athletes/%d/coach/position", athlete.ID), nil, cookies)
		requireStatus(t, rr, http.StatusOK)
		var got CoachPositionResponse
		decodeJSON(t, rr, &got)
		return got
	}

	active := assign(first.ID)
	if _, err := models.CreateWorkoutOnDay(context.Background(), env.DB, athlete.ID, today, "", active.ID, 5, 1); err != nil {
		t.Fatal(err)
	}
	before := position()
	if before.Week == nil || *before.Week != 5 || before.Day == nil || *before.Day != 1 {
		t.Fatalf("before = %+v", before)
	}

	var secondID int64
	if err := env.DB.QueryRow(
		`INSERT INTO program_templates (name, num_weeks, num_days, is_loop, lineage_id, version)
		 VALUES ('Phase One', 8, 3, 1, ?, 2) RETURNING id`, first.ID,
	).Scan(&secondID); err != nil {
		t.Fatal(err)
	}
	replaced := assign(secondID)
	var linked int64
	if err := env.DB.QueryRow(`SELECT assignment_id FROM workouts WHERE athlete_id = ?`, athlete.ID).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	if linked != replaced.ID {
		t.Fatalf("workout assignment = %d, want %d", linked, replaced.ID)
	}
	after := position()
	if after.Week == nil || before.Week == nil || *after.Week != *before.Week || after.Day == nil || before.Day == nil || *after.Day != *before.Day {
		t.Fatalf("position changed from %+v to %+v", before, after)
	}
	if (before.NextSession == nil) != (after.NextSession == nil) {
		t.Fatalf("next session presence changed: before %+v after %+v", before.NextSession, after.NextSession)
	}
	if before.NextSession != nil && (after.NextSession.Date != before.NextSession.Date || after.NextSession.Week != before.NextSession.Week || after.NextSession.Day != before.NextSession.Day) {
		t.Fatalf("next session changed from %+v to %+v", before.NextSession, after.NextSession)
	}

	other := env.createProgramTemplate(t, "Off Season", 4, 3)
	fresh := assign(other.ID)
	if err := env.DB.QueryRow(`SELECT assignment_id FROM workouts WHERE athlete_id = ?`, athlete.ID).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	if linked != replaced.ID || linked == fresh.ID {
		t.Fatalf("different lineage moved the workout to %d (fresh %d)", linked, fresh.ID)
	}
	reset := position()
	if reset.Week == nil || *reset.Week != 1 || reset.Day == nil || *reset.Day != 1 {
		t.Fatalf("different lineage position = %+v", reset)
	}
}
