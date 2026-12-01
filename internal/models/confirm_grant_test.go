package models

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestConfirmGrant_StoredSingleUse(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	user, err := CreateUser(ctx, db, "coach", "", "password123", "coach@example.com", true, false, sql.NullInt64{})
	if err != nil {
		t.Fatal(err)
	}
	athlete, err := CreateAthlete(ctx, db, "Ryan", "", "", "", "", "", "", sql.NullInt64{Int64: user.ID, Valid: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	other, err := CreateAthlete(ctx, db, "Other", "", "", "", "", "", "", sql.NullInt64{Int64: user.ID, Valid: true}, false)
	if err != nil {
		t.Fatal(err)
	}

	program := CoachProgram{
		Name:   "Phase One",
		Source: "sheet",
		Days:   []CoachDay{{Label: "Lower", Order: 1, Week: 1, Number: 1, Equipment: []string{"bar"}}},
	}
	token, hash, err := NewConfirmToken("rlprog_")
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveConfirmGrant(ctx, db, ConfirmGrantProgramImport, user.ID, athlete.ID, hash, program, time.Now().Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var leaked int
	if err := db.QueryRow(`SELECT COUNT(*) FROM confirm_grants WHERE token_hash = ? OR payload LIKE ?`, token, "%"+token+"%").Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Fatal("plaintext token was stored")
	}
	var stored int
	if err := db.QueryRow(`SELECT COUNT(*) FROM confirm_grants WHERE token_hash = ?`, hash).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Fatalf("grant rows = %d, want 1", stored)
	}

	if _, status, err := ConsumeConfirmGrant[CoachProgram](ctx, db, ConfirmGrantProgramImport, user.ID, other.ID, token, time.Now()); err != nil || status != ConfirmGrantMismatch {
		t.Fatalf("wrong athlete = %v %v", status, err)
	}
	if _, status, err := ConsumeConfirmGrant[BackfillPlan](ctx, db, ConfirmGrantSessionBackfill, user.ID, athlete.ID, token, time.Now()); err != nil || status != ConfirmGrantMismatch {
		t.Fatalf("wrong kind = %v %v", status, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM confirm_grants WHERE token_hash = ?`, hash).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Fatal("mismatch consumed the grant")
	}

	got, status, err := ConsumeConfirmGrant[CoachProgram](ctx, db, ConfirmGrantProgramImport, user.ID, athlete.ID, token, time.Now())
	if err != nil || status != ConfirmGrantOK {
		t.Fatalf("consume = %v %v", status, err)
	}
	if got.Name != "Phase One" || len(got.Days) != 1 || got.Days[0].Label != "Lower" || len(got.Days[0].Equipment) != 1 {
		t.Fatalf("round trip = %+v", got)
	}
	if _, status, err := ConsumeConfirmGrant[CoachProgram](ctx, db, ConfirmGrantProgramImport, user.ID, athlete.ID, token, time.Now()); err != nil || status != ConfirmGrantMissing {
		t.Fatalf("replay = %v %v", status, err)
	}

	backfillToken, backfillHash, err := NewConfirmToken("rlbf_")
	if err != nil {
		t.Fatal(err)
	}
	plan := BackfillPlan{
		AthleteID: athlete.ID,
		Date:      "2026-11-06",
		Notes:     "moved from the old log",
		Sets:      []BackfillSet{{SetOrder: 1, ExerciseID: 9, ExerciseName: "Squat", SetNumber: 1, Reps: 5, RepType: "reps", SetType: "working"}},
	}
	if err := SaveConfirmGrant(ctx, db, ConfirmGrantSessionBackfill, user.ID, athlete.ID, backfillHash, plan, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, status, err := ConsumeConfirmGrant[BackfillPlan](ctx, db, ConfirmGrantSessionBackfill, user.ID, athlete.ID, backfillToken, time.Now()); err != nil || status != ConfirmGrantMissing {
		t.Fatalf("expired = %v %v", status, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM confirm_grants WHERE token_hash = ?`, backfillHash).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 0 {
		t.Fatal("expired grant was kept")
	}
}
