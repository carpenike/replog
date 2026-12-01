package models

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Confirm-grant kinds. The plaintext token is never stored.
const (
	ConfirmGrantProgramImport   = "program_import"
	ConfirmGrantSessionBackfill = "session_backfill"
)

// ConfirmGrantStatus is the result of presenting a confirm token.
type ConfirmGrantStatus int

const (
	// ConfirmGrantMissing means the token is unknown, expired, or already used.
	ConfirmGrantMissing ConfirmGrantStatus = iota
	// ConfirmGrantMismatch means the token exists but is for another user,
	// athlete, or kind. It is not consumed.
	ConfirmGrantMismatch
	// ConfirmGrantOK means the token matched and was deleted.
	ConfirmGrantOK
)

// SaveConfirmGrant stores one single-use grant. tokenHash is the SHA-256
// hex from NewConfirmToken. expires is stored as UTC RFC3339.
func SaveConfirmGrant(ctx context.Context, db *sql.DB, kind string, userID, athleteID int64, tokenHash string, payload any, expires time.Time) error {
	if tokenHash == "" || kind == "" {
		return fmt.Errorf("models: confirm grant is missing a hash or kind")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("models: encode confirm grant: %w", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("models: confirm grant begin: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM confirm_grants WHERE expires_at <= ?`,
		time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		return fmt.Errorf("models: purge confirm grants: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO confirm_grants (token_hash, kind, user_id, athlete_id, payload, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		tokenHash, kind, userID, athleteID, string(body), expires.UTC().Format(time.RFC3339),
	); err != nil {
		return fmt.Errorf("models: save confirm grant: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("models: confirm grant commit: %w", err)
	}
	return nil
}

// ConsumeConfirmGrant returns the stored payload and deletes the row when
// kind, user, and athlete match and the grant has not expired. A mismatch
// leaves the row in place. Two callers racing on the same token: one
// deletes it, the other gets ConfirmGrantMissing.
func ConsumeConfirmGrant[T any](ctx context.Context, db *sql.DB, kind string, userID, athleteID int64, token string, now time.Time) (T, ConfirmGrantStatus, error) {
	var zero T
	if strings.TrimSpace(token) == "" {
		return zero, ConfirmGrantMissing, nil
	}
	hash := HashConfirmToken(token)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, ConfirmGrantMissing, fmt.Errorf("models: confirm grant begin: %w", err)
	}
	defer tx.Rollback()

	var gotKind string
	var gotUser, gotAthlete int64
	var payload, exp string
	err = tx.QueryRowContext(ctx,
		`SELECT kind, user_id, athlete_id, payload, expires_at FROM confirm_grants WHERE token_hash = ?`,
		hash,
	).Scan(&gotKind, &gotUser, &gotAthlete, &payload, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, ConfirmGrantMissing, nil
	}
	if err != nil {
		return zero, ConfirmGrantMissing, fmt.Errorf("models: read confirm grant: %w", err)
	}
	expires, parseErr := time.Parse(time.RFC3339, exp)
	if parseErr != nil || !expires.After(now) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM confirm_grants WHERE token_hash = ?`, hash); err != nil {
			return zero, ConfirmGrantMissing, fmt.Errorf("models: delete expired confirm grant: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return zero, ConfirmGrantMissing, fmt.Errorf("models: commit expired confirm grant: %w", err)
		}
		return zero, ConfirmGrantMissing, nil
	}
	if gotKind != kind || gotUser != userID || gotAthlete != athleteID {
		return zero, ConfirmGrantMismatch, nil
	}
	var dest T
	if err := json.Unmarshal([]byte(payload), &dest); err != nil {
		return zero, ConfirmGrantMissing, fmt.Errorf("models: decode confirm grant: %w", err)
	}
	res, err := tx.ExecContext(ctx,
		`DELETE FROM confirm_grants WHERE token_hash = ? AND kind = ? AND user_id = ? AND athlete_id = ?`,
		hash, kind, userID, athleteID,
	)
	if err != nil {
		return zero, ConfirmGrantMissing, fmt.Errorf("models: consume confirm grant: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return zero, ConfirmGrantMissing, fmt.Errorf("models: consume confirm grant rows: %w", err)
	}
	if n != 1 {
		return zero, ConfirmGrantMissing, nil
	}
	if err := tx.Commit(); err != nil {
		return zero, ConfirmGrantMissing, fmt.Errorf("models: commit confirm grant: %w", err)
	}
	return dest, ConfirmGrantOK, nil
}
