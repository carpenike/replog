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

var (
	// ErrProgramAlreadyActive is returned when assigning a primary program to an athlete who already has one.
	ErrProgramAlreadyActive = errors.New("athlete already has an active primary program")
	// ErrScheduleConflict is returned when a supplemental's schedule overlaps with an existing assignment.
	ErrScheduleConflict = errors.New("schedule conflicts with an existing active program")
	// ErrInvalidSchedule is returned for malformed or unusable weekday schedules.
	ErrInvalidSchedule = errors.New("invalid program schedule")
	// ErrInvalidProgramRole is returned for values outside the schema's role enum.
	ErrInvalidProgramRole = errors.New("invalid program role")
)

// AthleteProgram links an athlete to a program template.
type AthleteProgram struct {
	ID            int64
	AthleteID     int64
	TemplateID    int64
	StartDate     string // DATE as YYYY-MM-DD
	Active        bool
	DeactivatedAt sql.NullTime
	Role          string         // "primary" or "supplemental"
	Schedule      sql.NullString // JSON array of ISO weekday numbers, e.g. "[2,4]"
	Notes         sql.NullString
	Goal          sql.NullString // short-term cycle goal
	CreatedAt     time.Time
	UpdatedAt     time.Time

	// Joined fields.
	TemplateName string
	NumWeeks     int
	NumDays      int
	IsLoop       bool
	// ExtendsPastWeeks is true when weeks keep counting past NumWeeks on
	// week 1's prescription (templateExtendsSQL, ADR 031). NumWeeks stays
	// the planned length.
	ExtendsPastWeeks bool
	// CalendarStart is the start date week 1 is counted from on a program
	// that extends: StartDate, or the start of the first same-lineage
	// assignment when this one carried sessions from before it began.
	CalendarStart string
}

// ScheduleDays parses the Schedule JSON into a slice of weekday numbers (1=Mon..7=Sun).
// Returns nil if Schedule is NULL (catch-all primary).
func (ap *AthleteProgram) ScheduleDays() []int {
	if !ap.Schedule.Valid || ap.Schedule.String == "" {
		return nil
	}
	var days []int
	if err := json.Unmarshal([]byte(ap.Schedule.String), &days); err != nil {
		return nil
	}
	return days
}

// parseScheduleDays validates a JSON array of distinct ISO weekdays.
func parseScheduleDays(schedule string) ([]int, error) {
	var days []int
	if err := json.Unmarshal([]byte(schedule), &days); err != nil {
		return nil, fmt.Errorf("%w: must be a JSON array of ISO weekdays: %v", ErrInvalidSchedule, err)
	}
	if len(days) == 0 {
		return nil, fmt.Errorf("%w: select at least one weekday or omit schedule", ErrInvalidSchedule)
	}

	seen := make(map[int]struct{}, len(days))
	for _, day := range days {
		if day < 1 || day > 7 {
			return nil, fmt.Errorf("%w: weekdays must be between 1 (Monday) and 7 (Sunday)", ErrInvalidSchedule)
		}
		if _, ok := seen[day]; ok {
			return nil, fmt.Errorf("%w: weekdays must not repeat", ErrInvalidSchedule)
		}
		seen[day] = struct{}{}
	}

	return days, nil
}

// validateProgramAssignment validates the role and optional weekday schedule.
// An omitted schedule leaves a primary program flexible, preserving existing
// assignment semantics.
func validateProgramAssignment(role, schedule string) ([]int, error) {
	if role != "primary" && role != "supplemental" {
		return nil, fmt.Errorf("%w: must be primary or supplemental", ErrInvalidProgramRole)
	}
	if schedule == "" {
		return nil, nil
	}
	return parseScheduleDays(schedule)
}

// AssignProgram assigns a program template to an athlete.
// role must be "primary" or "supplemental". schedule is a JSON weekday array (e.g. "[2,4]") or empty.
// Only one active primary is allowed. Supplemental schedules are validated against existing assignments.
func AssignProgram(ctx context.Context, db *sql.DB, athleteID, templateID int64, startDate, notes, goal, role, schedule string) (*AthleteProgram, error) {
	if role == "" {
		role = "primary"
	}
	if _, err := validateProgramAssignment(role, schedule); err != nil {
		return nil, err
	}
	if err := assignableTemplate(ctx, db, templateID); err != nil {
		return nil, err
	}

	var notesVal sql.NullString
	if notes != "" {
		notesVal = sql.NullString{String: notes, Valid: true}
	}
	var goalVal sql.NullString
	if goal != "" {
		goalVal = sql.NullString{String: goal, Valid: true}
	}
	var scheduleVal sql.NullString
	if schedule != "" {
		scheduleVal = sql.NullString{String: schedule, Valid: true}
	}

	// Validate schedule conflicts for supplemental programs.
	if role == "supplemental" && schedule != "" {
		if err := validateScheduleConflict(ctx, db, athleteID, schedule, 0); err != nil {
			return nil, err
		}
	}

	var id int64
	err := db.QueryRowContext(ctx,
		`INSERT INTO athlete_programs (athlete_id, template_id, start_date, role, schedule, notes, goal) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		athleteID, templateID, startDate, role, scheduleVal, notesVal, goalVal,
	).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrProgramAlreadyActive
		}
		return nil, fmt.Errorf("models: assign program to athlete %d: %w", athleteID, err)
	}

	return GetAthleteProgramByID(ctx, db, id)
}

// validateScheduleConflict checks that the proposed schedule doesn't overlap with any
// existing active assignment. excludeID is an assignment ID to skip (0 to skip none).
func validateScheduleConflict(ctx context.Context, db *sql.DB, athleteID int64, schedule string, excludeID int64) error {
	proposedDays, err := parseScheduleDays(schedule)
	if err != nil {
		return err
	}

	existing, err := ListActiveProgramAssignments(ctx, db, athleteID)
	if err != nil {
		return err
	}

	for _, ap := range existing {
		if ap.ID == excludeID {
			continue
		}
		existingDays := ap.ScheduleDays()
		for _, ed := range existingDays {
			for _, pd := range proposedDays {
				if ed == pd {
					return ErrScheduleConflict
				}
			}
		}
	}
	return nil
}

// ReplaceProgram atomically deactivates active assignments in the requested
// role and creates the replacement. When the replacement is another version
// of the same lineage, workouts linked to the replaced assignment move to
// the new row in the same transaction (ADR 029), so position keeps counting
// those sessions. A different lineage leaves them where they are and starts
// at week 1 day 1. Validation runs before the transaction so a malformed
// request can never strand an athlete without their current plan.
func ReplaceProgram(ctx context.Context, db *sql.DB, athleteID, templateID int64, startDate, notes, goal, role, schedule string) (*AthleteProgram, error) {
	if role == "" {
		role = "primary"
	}
	proposedDays, err := validateProgramAssignment(role, schedule)
	if err != nil {
		return nil, err
	}
	if err := assignableTemplate(ctx, db, templateID); err != nil {
		return nil, err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("models: replace program begin tx: %w", err)
	}
	defer tx.Rollback()

	// Captured before deactivation. A different lineage returns none, so
	// its sessions stay on the old assignment.
	relinkFrom, err := sameLineageAssignmentIDs(ctx, tx, athleteID, templateID, role)
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE athlete_programs
		 SET active = 0, deactivated_at = CURRENT_TIMESTAMP
		 WHERE athlete_id = ? AND active = 1 AND role = ?`,
		athleteID, role,
	); err != nil {
		return nil, fmt.Errorf("models: deactivate active %s program for athlete %d: %w", role, athleteID, err)
	}

	if role == "supplemental" && len(proposedDays) > 0 {
		if err := validateScheduleConflictInTx(ctx, tx, athleteID, proposedDays); err != nil {
			return nil, err
		}
	}

	var notesVal sql.NullString
	if notes != "" {
		notesVal = sql.NullString{String: notes, Valid: true}
	}
	var goalVal sql.NullString
	if goal != "" {
		goalVal = sql.NullString{String: goal, Valid: true}
	}
	var scheduleVal sql.NullString
	if schedule != "" {
		scheduleVal = sql.NullString{String: schedule, Valid: true}
	}

	var id int64
	err = tx.QueryRowContext(ctx,
		`INSERT INTO athlete_programs (athlete_id, template_id, start_date, role, schedule, notes, goal)
		 VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		athleteID, templateID, startDate, role, scheduleVal, notesVal, goalVal,
	).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrProgramAlreadyActive
		}
		return nil, fmt.Errorf("models: replace program for athlete %d: %w", athleteID, err)
	}
	if err := relinkWorkouts(ctx, tx, athleteID, id, relinkFrom); err != nil {
		return nil, err
	}
	// A late backfill naming the replaced row follows its sessions (ADR 031).
	for _, from := range relinkFrom {
		if _, err := tx.ExecContext(ctx,
			`UPDATE athlete_programs SET successor_id = ? WHERE id = ? AND athlete_id = ?`, id, from, athleteID,
		); err != nil {
			return nil, fmt.Errorf("models: record successor of assignment %d: %w", from, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("models: replace program commit: %w", err)
	}
	return GetAthleteProgramByID(ctx, db, id)
}

func validateScheduleConflictInTx(ctx context.Context, tx *sql.Tx, athleteID int64, proposedDays []int) error {
	rows, err := tx.QueryContext(ctx,
		`SELECT schedule
		 FROM athlete_programs
		 WHERE athlete_id = ? AND active = 1 AND schedule IS NOT NULL`,
		athleteID,
	)
	if err != nil {
		return fmt.Errorf("models: list active schedules for athlete %d: %w", athleteID, err)
	}
	defer rows.Close()

	for rows.Next() {
		var schedule sql.NullString
		if err := rows.Scan(&schedule); err != nil {
			return fmt.Errorf("models: scan active schedule: %w", err)
		}
		existingDays, err := parseScheduleDays(schedule.String)
		if err != nil {
			// Preserve the existing resolver's behavior for legacy malformed
			// schedules: they do not claim a weekday.
			continue
		}
		for _, existingDay := range existingDays {
			for _, proposedDay := range proposedDays {
				if existingDay == proposedDay {
					return ErrScheduleConflict
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("models: iterate active schedules: %w", err)
	}
	return nil
}

// sameLineageAssignmentIDs lists active assignments in role whose template
// shares a lineage with templateID. A different lineage returns none.
func sameLineageAssignmentIDs(ctx context.Context, q queryer, athleteID, templateID int64, role string) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT ap.id
		  FROM athlete_programs ap
		  JOIN program_templates cur ON cur.id = ap.template_id
		  JOIN program_templates nxt ON nxt.id = ?
		 WHERE ap.athlete_id = ?
		   AND ap.active = 1
		   AND ap.role = ?
		   AND COALESCE(cur.lineage_id, cur.id) = COALESCE(nxt.lineage_id, nxt.id)
		 ORDER BY ap.id`,
		templateID, athleteID, role,
	)
	if err != nil {
		return nil, fmt.Errorf("models: same-lineage assignments for athlete %d: %w", athleteID, err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("models: scan same-lineage assignment: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("models: same-lineage assignment rows: %w", err)
	}
	return ids, nil
}

// relinkWorkouts moves sessions from the replaced same-lineage assignments
// onto the new assignment. program_week and program_day stay as logged.
func relinkWorkouts(ctx context.Context, tx *sql.Tx, athleteID, newAssignmentID int64, from []int64) error {
	if len(from) == 0 {
		return nil
	}
	args := make([]any, 0, 2+len(from))
	args = append(args, newAssignmentID, athleteID)
	var placeholders strings.Builder
	for i, id := range from {
		if i > 0 {
			placeholders.WriteByte(',')
		}
		placeholders.WriteByte('?')
		args = append(args, id)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE workouts SET assignment_id = ? WHERE athlete_id = ? AND assignment_id IN (`+placeholders.String()+`)`,
		args...,
	); err != nil {
		return fmt.Errorf("models: relink workouts to assignment %d: %w", newAssignmentID, err)
	}
	return nil
}

// successorAssignmentID follows recorded same-lineage replacements from id to
// the assignment that holds its sessions now, or returns id when there is
// none. ReplaceProgram records a successor only when it moves the sessions,
// so the chain never enters another lineage. A successor is always a newer
// row, so the walk ends.
func successorAssignmentID(ctx context.Context, q queryer, id int64) (int64, error) {
	var last int64
	if err := q.QueryRowContext(ctx, `
		WITH RECURSIVE chain(id) AS (
		    SELECT ?
		    UNION
		    SELECT ap.successor_id FROM athlete_programs ap JOIN chain ON ap.id = chain.id
		     WHERE ap.successor_id IS NOT NULL
		)
		SELECT MAX(id) FROM chain`, id,
	).Scan(&last); err != nil {
		return 0, fmt.Errorf("models: successor of assignment %d: %w", id, err)
	}
	return last, nil
}

// scanAthleteProgram scans a row into an AthleteProgram (shared by all query functions).
func scanAthleteProgram(scanner interface{ Scan(...any) error }) (*AthleteProgram, error) {
	ap := &AthleteProgram{}
	err := scanner.Scan(&ap.ID, &ap.AthleteID, &ap.TemplateID, &ap.StartDate, &ap.Active,
		&ap.DeactivatedAt, &ap.Role, &ap.Schedule, &ap.Notes, &ap.Goal,
		&ap.CreatedAt, &ap.UpdatedAt, &ap.TemplateName, &ap.NumWeeks, &ap.NumDays, &ap.IsLoop, &ap.ExtendsPastWeeks, &ap.CalendarStart)
	return ap, err
}

// athleteProgramColumns is the shared SELECT list for athlete_programs queries.
const athleteProgramColumns = `ap.id, ap.athlete_id, ap.template_id, ap.start_date, ap.active,
		        ap.deactivated_at, ap.role, ap.schedule, ap.notes, ap.goal,
		        ap.created_at, ap.updated_at, pt.name, pt.num_weeks, pt.num_days, pt.is_loop,
		        ` + templateExtendsSQL + `,
		        ` + calendarStartSQL

// calendarStartSQL is the start date calendar weeks count from. A same-
// lineage replacement that took over earlier sessions goes on from their
// weeks (ADR 029), so its calendar week does too: it counts from the first
// assignment in the successor chain. Only programs that extend read it.
const calendarStartSQL = `CASE WHEN EXISTS (
		            SELECT 1 FROM workouts w WHERE w.assignment_id = ap.id AND date(w.date) < date(ap.start_date))
		        THEN (WITH RECURSIVE chain(id) AS (
		                  SELECT ap.id
		                  UNION
		                  SELECT prev.id FROM athlete_programs prev JOIN chain ON prev.successor_id = chain.id
		              )
		              SELECT MIN(date(c.start_date)) FROM athlete_programs c JOIN chain ON chain.id = c.id)
		        ELSE date(ap.start_date) END`

// GetAthleteProgramByID retrieves an athlete program by primary key.
func GetAthleteProgramByID(ctx context.Context, db *sql.DB, id int64) (*AthleteProgram, error) {
	row := db.QueryRowContext(ctx,
		`SELECT `+athleteProgramColumns+`
		 FROM athlete_programs ap
		 JOIN program_templates pt ON pt.id = ap.template_id
		 WHERE ap.id = ?`,
		id,
	)
	ap, err := scanAthleteProgram(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("models: athlete program %d not found", id)
		}
		return nil, fmt.Errorf("models: get athlete program %d: %w", id, err)
	}
	return ap, nil
}

// GetActiveProgram returns the current active primary program for an athlete, or nil if none.
func GetActiveProgram(ctx context.Context, db *sql.DB, athleteID int64) (*AthleteProgram, error) {
	row := db.QueryRowContext(ctx,
		`SELECT `+athleteProgramColumns+`
		 FROM athlete_programs ap
		 JOIN program_templates pt ON pt.id = ap.template_id
		 WHERE ap.athlete_id = ? AND ap.active = 1 AND ap.role = 'primary'`,
		athleteID,
	)
	ap, err := scanAthleteProgram(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil // No active primary program is not an error.
		}
		return nil, fmt.Errorf("models: get active program for athlete %d: %w", athleteID, err)
	}
	return ap, nil
}

// ListActiveProgramAssignments returns all active program assignments for an athlete
// (primary + supplementals), ordered by role then created_at.
func ListActiveProgramAssignments(ctx context.Context, db *sql.DB, athleteID int64) ([]*AthleteProgram, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT `+athleteProgramColumns+`
		 FROM athlete_programs ap
		 JOIN program_templates pt ON pt.id = ap.template_id
		 WHERE ap.athlete_id = ? AND ap.active = 1
		 ORDER BY CASE ap.role WHEN 'primary' THEN 0 ELSE 1 END, ap.created_at`,
		athleteID,
	)
	if err != nil {
		return nil, fmt.Errorf("models: list active assignments for %d: %w", athleteID, err)
	}
	defer rows.Close()

	var programs []*AthleteProgram
	for rows.Next() {
		ap, err := scanAthleteProgram(rows)
		if err != nil {
			return nil, fmt.Errorf("models: scan active assignment: %w", err)
		}
		programs = append(programs, ap)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("models: iterate active assignments: %w", err)
	}
	return programs, nil
}

// ListAthletePrograms returns all program assignments for an athlete,
// ordered by start_date descending (most recent first). Includes both
// active and deactivated programs.
func ListAthletePrograms(ctx context.Context, db *sql.DB, athleteID int64) ([]*AthleteProgram, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT `+athleteProgramColumns+`
		 FROM athlete_programs ap
		 JOIN program_templates pt ON pt.id = ap.template_id
		 WHERE ap.athlete_id = ?
		 ORDER BY ap.start_date DESC, ap.created_at DESC`,
		athleteID,
	)
	if err != nil {
		return nil, fmt.Errorf("models: list athlete programs for %d: %w", athleteID, err)
	}
	defer rows.Close()

	var programs []*AthleteProgram
	for rows.Next() {
		ap, err := scanAthleteProgram(rows)
		if err != nil {
			return nil, fmt.Errorf("models: scan athlete program: %w", err)
		}
		programs = append(programs, ap)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("models: iterate athlete programs: %w", err)
	}
	return programs, nil
}

// DeactivateProgram deactivates an athlete's program.
func DeactivateProgram(ctx context.Context, db *sql.DB, athleteProgramID int64) error {
	_, err := db.ExecContext(ctx,
		`UPDATE athlete_programs SET active = 0, deactivated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		athleteProgramID,
	)
	if err != nil {
		return fmt.Errorf("models: deactivate athlete program %d: %w", athleteProgramID, err)
	}
	return nil
}

// ReactivateProgram reactivates a deactivated athlete program assignment. It
// is in use again, so backfills naming it stay on it: its successor is
// cleared.
func ReactivateProgram(ctx context.Context, db *sql.DB, athleteProgramID int64) error {
	_, err := db.ExecContext(ctx,
		`UPDATE athlete_programs SET active = 1, deactivated_at = NULL, successor_id = NULL WHERE id = ?`,
		athleteProgramID,
	)
	if err != nil {
		return fmt.Errorf("models: reactivate athlete program %d: %w", athleteProgramID, err)
	}
	return nil
}

// DeleteAthleteProgram removes an athlete program assignment entirely. Rows
// it succeeded point past it to its own successor, if any.
func DeleteAthleteProgram(ctx context.Context, db *sql.DB, athleteProgramID int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("models: delete athlete program begin tx: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE athlete_programs
		    SET successor_id = (SELECT gone.successor_id FROM athlete_programs gone WHERE gone.id = ?)
		  WHERE successor_id = ?`, athleteProgramID, athleteProgramID,
	); err != nil {
		return fmt.Errorf("models: bypass deleted assignment %d: %w", athleteProgramID, err)
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM athlete_programs WHERE id = ?`, athleteProgramID)
	if err != nil {
		return fmt.Errorf("models: delete athlete program %d: %w", athleteProgramID, err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("models: delete athlete program commit: %w", err)
	}
	return nil
}
