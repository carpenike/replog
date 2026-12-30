package models

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"
)

// Where a session's program week/day came from (ADR 028).
const (
	// DaySourceStored: the session row carries program_week/program_day.
	DaySourceStored = "stored"
	// DaySourceNext: no stored day on this date; the day after the latest
	// earlier linked session that has one.
	DaySourceNext = "next_after_stored"
	// DaySourceCount: no stored day to build on; counted from the linked
	// sessions before this date (the behaviour before ADR 028).
	DaySourceCount = "count"
)

// ProgramDayError is an invalid program week/day. Field is program_week or
// program_day.
type ProgramDayError struct {
	Field   string
	Message string
}

func (e *ProgramDayError) Error() string { return e.Field + " " + e.Message }

// templateExtendsSQL is true for a template whose weeks keep counting past
// num_weeks (ADR 031): an imported weekly cycle, planned for more than one
// week, that stores week 1's prescribed sets only (the shape TemplateWeekFor
// repeats). It expects program_templates aliased as pt, and is the only
// place eligibility is decided. is_loop is not part of it: importing any
// weekly cycle sets that flag.
const templateExtendsSQL = `(pt.num_weeks > 1
		 AND EXISTS (SELECT 1 FROM program_imports pi WHERE pi.template_id = pt.id AND pi.repeat_cycle = '` + cycleWeekly + `')
		 AND COALESCE((SELECT MAX(ps.week) FROM prescribed_sets ps WHERE ps.template_id = pt.id), 0) = 1)`

// programSlot is the 0-based position a date holds on an assignment, and how
// it was found.
type programSlot struct {
	// Position is the index within one cycle, or from Week 1 Day 1 with no
	// wrap for a program that extends past its planned weeks.
	Position      int
	Completed     int  // linked resistance sessions dated before the date
	HasWorkout    bool // a linked session exists on the date
	CycleComplete bool // a non-loop program has finished its cycle
	Source        string
}

// slotFor finds the program position date holds on program. A linked
// session on the date with a stored day wins; otherwise the day after the
// latest earlier linked session with a stored day; otherwise the count of
// linked sessions before the date. A program that extends past its planned
// weeks goes on to the next week instead of wrapping or completing (ADR 031).
func slotFor(ctx context.Context, db *sql.DB, program *AthleteProgram, date string) (programSlot, error) {
	var slot programSlot
	cycle := program.NumWeeks * program.NumDays
	if cycle == 0 {
		return slot, fmt.Errorf("models: program has zero cycle length")
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM workouts WHERE assignment_id = ? AND date(date) < date(?)`,
		program.ID, date,
	).Scan(&slot.Completed); err != nil {
		return slot, fmt.Errorf("models: count workouts for prescription: %w", err)
	}

	var todayID sql.NullInt64
	var todayWeek, todayDay sql.NullInt64
	err := db.QueryRowContext(ctx,
		`SELECT id, program_week, program_day FROM workouts
		  WHERE assignment_id = ? AND date(date) = date(?)
		  ORDER BY (discipline = 'resistance') DESC, id LIMIT 1`,
		program.ID, date,
	).Scan(&todayID, &todayWeek, &todayDay)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return slot, fmt.Errorf("models: check today workout: %w", err)
	}
	slot.HasWorkout = todayID.Valid
	if pos, ok := storedPosition(program, todayWeek, todayDay); ok {
		slot.Position, slot.Source = pos, DaySourceStored
		return slot, nil
	}

	var lastWeek, lastDay sql.NullInt64
	err = db.QueryRowContext(ctx,
		`SELECT program_week, program_day FROM workouts
		  WHERE assignment_id = ? AND date(date) < date(?)
		  ORDER BY date(date) DESC, id DESC LIMIT 1`,
		program.ID, date,
	).Scan(&lastWeek, &lastDay)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return slot, fmt.Errorf("models: latest linked workout: %w", err)
	}
	if pos, ok := storedPosition(program, lastWeek, lastDay); ok {
		next := pos + 1
		if next >= cycle && !program.ExtendsPastWeeks {
			next = 0
			slot.CycleComplete = !program.IsLoop
		}
		slot.Position, slot.Source = next, DaySourceNext
		return slot, nil
	}

	if program.ExtendsPastWeeks && lastWeek.Valid && lastDay.Valid && lastDay.Int64 > int64(program.NumDays) {
		// Carried from a version with more days a week: that week is over.
		slot.Position, slot.Source = int(lastWeek.Int64)*program.NumDays, DaySourceNext
		return slot, nil
	}

	slot.Source = DaySourceCount
	if program.ExtendsPastWeeks {
		slot.Position = slot.Completed
		return slot, nil
	}
	slot.Position = slot.Completed % cycle
	slot.CycleComplete = !program.IsLoop && slot.Completed > 0 && slot.Position == 0
	return slot, nil
}

// storedPosition is the 0-based position of a stored week/day, when both are
// set and still inside the template. A program that extends past its planned
// weeks has no last week.
func storedPosition(program *AthleteProgram, week, day sql.NullInt64) (int, bool) {
	if !week.Valid || !day.Valid {
		return 0, false
	}
	w, d := int(week.Int64), int(day.Int64)
	if w < 1 || d < 1 || d > program.NumDays || (w > program.NumWeeks && !program.ExtendsPastWeeks) {
		return 0, false
	}
	return (w-1)*program.NumDays + (d - 1), true
}

// NextProgramDay is the week/day a new linked session on date would count
// as when the caller does not choose one.
func NextProgramDay(ctx context.Context, db *sql.DB, program *AthleteProgram, date string) (week, day int, source string, err error) {
	slot, err := slotFor(ctx, db, program, date)
	if err != nil {
		return 0, 0, "", err
	}
	return slot.Position/program.NumDays + 1, slot.Position%program.NumDays + 1, slot.Source, nil
}

// TemplateWeekFor is the template week whose prescribed sets a program week
// uses. A template that stores only week 1 (an imported weekly cycle) repeats
// that week, so week 3 of an 8-week weekly cycle reads week 1's days.
func TemplateWeekFor(ctx context.Context, q queryer, templateID int64, week int) (int, error) {
	var hasWeek bool
	var maxWeek sql.NullInt64
	if err := q.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(week = ?), 0), MAX(week) FROM prescribed_sets WHERE template_id = ?`,
		week, templateID,
	).Scan(&hasWeek, &maxWeek); err != nil {
		return 0, fmt.Errorf("models: template %d weeks: %w", templateID, err)
	}
	if !hasWeek && maxWeek.Valid && maxWeek.Int64 == 1 {
		return 1, nil
	}
	return week, nil
}

// maxExtendedWeek is the last week accepted on a program that extends past
// its planned weeks. It keeps week x days inside 32 bits.
func maxExtendedWeek(program *AthleteProgram) int {
	return math.MaxInt32 / max(program.NumDays, 1)
}

// ValidateProgramDay checks week/day are inside program's template and that
// the template has prescribed sets for that day (after TemplateWeekFor). A
// program that extends past its planned weeks accepts any later week.
func ValidateProgramDay(ctx context.Context, db *sql.DB, program *AthleteProgram, version, week, day int) error {
	lastWeek := program.NumWeeks
	if program.ExtendsPastWeeks {
		lastWeek = maxExtendedWeek(program)
	}
	if program.ExtendsPastWeeks && week < 1 {
		return &ProgramDayError{"program_week", fmt.Sprintf("must be 1 or later for template %d", program.TemplateID)}
	}
	if week < 1 || week > lastWeek {
		return &ProgramDayError{"program_week", fmt.Sprintf("must be 1 to %d for template %d", lastWeek, program.TemplateID)}
	}
	if day < 1 || day > program.NumDays {
		return &ProgramDayError{"program_day", fmt.Sprintf("must be 1 to %d for template %d", program.NumDays, program.TemplateID)}
	}
	tw, err := TemplateWeekFor(ctx, db, program.TemplateID, week)
	if err != nil {
		return err
	}
	var n int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM prescribed_sets WHERE template_id = ? AND week = ? AND day = ?`,
		program.TemplateID, tw, day,
	).Scan(&n); err != nil {
		return fmt.Errorf("models: template day: %w", err)
	}
	if n == 0 {
		return &ProgramDayError{"program_day", fmt.Sprintf("does not exist: template %d version %d has no Week %d Day %d", program.TemplateID, version, week, day)}
	}
	return nil
}

// CalendarProgramWeek is the program week date falls in, counting Monday to
// Sunday weeks from the week the assignment starts in (a Thursday start
// makes that Monday–Sunday week 1). Past the last planned week, a program
// that extends keeps counting (from CalendarStart, so a replacement that
// carried sessions goes on from their weeks), any other loop wraps, and a
// non-loop returns 0. A date before the start returns 0.
func CalendarProgramWeek(program *AthleteProgram, date string) int {
	start, err1 := time.Parse("2006-01-02", dayOnly(program.StartDate))
	d, err2 := time.Parse("2006-01-02", date)
	if err1 != nil || err2 != nil || program.NumWeeks < 1 || d.Before(start) {
		return 0
	}
	if program.ExtendsPastWeeks && program.CalendarStart != "" {
		if first, err := time.Parse("2006-01-02", dayOnly(program.CalendarStart)); err == nil {
			start = first
		}
	}
	monday := start.AddDate(0, 0, -(isoWeekday(start) - 1))
	week := int(d.Sub(monday).Hours()/24)/7 + 1
	if week > program.NumWeeks && !program.ExtendsPastWeeks {
		if !program.IsLoop {
			return 0
		}
		week = (week-1)%program.NumWeeks + 1
	}
	return week
}

// ProgramDayLabelFor is the "Week N Day D" label for a week/day.
func ProgramDayLabelFor(week, day int) string {
	if week < 1 || day < 1 {
		return ""
	}
	return fmt.Sprintf("Week %d Day %d", week, day)
}
