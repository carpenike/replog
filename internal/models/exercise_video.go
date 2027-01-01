package models

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Actions a previewed form-video change can take.
const (
	VideoActionSet       = "set"
	VideoActionReplace   = "replace"
	VideoActionClear     = "clear"
	VideoActionUnchanged = "unchanged"
)

// ExerciseVideoChange is one checked form-video change. Planning writes nothing.
type ExerciseVideoChange struct {
	ExerciseID   int64
	ExerciseName string
	Current      sql.NullString // the stored value, compared again on apply
	Video        *DemoVideo     // nil clears the link
	Action       string
}

// NewURL is the link the change stores, or nil when it clears it.
func (c ExerciseVideoChange) NewURL() *string {
	if c.Video == nil {
		return nil
	}
	link := c.Video.URL()
	return &link
}

// CurrentURL is the stored link, or nil when there is none.
func (c ExerciseVideoChange) CurrentURL() *string {
	if c.Current.String == "" {
		return nil
	}
	link := c.Current.String
	return &link
}

// PlanExerciseVideo compares video with the exercise's stored link.
func PlanExerciseVideo(ctx context.Context, q queryer, exerciseID int64, video *DemoVideo) (*ExerciseVideoChange, error) {
	change := &ExerciseVideoChange{ExerciseID: exerciseID, Video: video}
	err := q.QueryRowContext(ctx, `SELECT name, demo_url FROM exercises WHERE id = ?`, exerciseID).
		Scan(&change.ExerciseName, &change.Current)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("models: plan exercise %d video: %w", exerciseID, err)
	}
	next, current := "", change.Current.String
	if video != nil {
		next = video.URL()
	}
	switch {
	case next == current:
		change.Action = VideoActionUnchanged
	case next == "":
		change.Action = VideoActionClear
	case current == "":
		change.Action = VideoActionSet
	default:
		change.Action = VideoActionReplace
	}
	return change, nil
}

// ApplyExerciseVideos writes every change in one transaction, or none. Each
// stored link must still be the one the preview read, or it returns
// ErrExerciseChanged. Only exercises.demo_url is written.
func ApplyExerciseVideos(ctx context.Context, db *sql.DB, changes []ExerciseVideoChange) ([]CoachCatalogExercise, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, c := range changes {
		next := c.Current
		if c.Action != VideoActionUnchanged {
			next = sql.NullString{}
			if link := c.NewURL(); link != nil {
				next = sql.NullString{String: *link, Valid: true}
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE exercises SET demo_url = ? WHERE id = ? AND demo_url IS ?`, next, c.ExerciseID, c.Current)
		if err != nil {
			return nil, fmt.Errorf("models: set exercise %d video: %w", c.ExerciseID, err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return nil, fmt.Errorf("models: set exercise %d video: %w", c.ExerciseID, err)
		} else if n != 1 {
			return nil, ErrExerciseChanged
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := make([]CoachCatalogExercise, 0, len(changes))
	for _, c := range changes {
		row, err := loadCoachExercise(ctx, db, c.ExerciseID)
		if err != nil {
			return nil, err
		}
		out = append(out, *row)
	}
	return out, nil
}
