# ADR 031 — Weekly cycles count past their planned length

> Status: **Accepted** · Date: 2026-12-30

## Context

An imported weekly cycle can be planned for more than one week and store
only week 1's sets; every later week repeats them (ADR 028). Athletes keep
training on it after the last planned week. RepLog refused the next week
(`must be 1 to 8`), and a session with only a `program_day` was read as
Week 1 again, so it could not be recorded as what it was.

## Decision

A program **extends** when all of these hold. `templateExtendsSQL` in
`internal/models/program_day.go` is the only place this is decided, and
every assignment read carries the result as `ExtendsPastWeeks`:

- its template has a `program_imports` row with `repeat_cycle = 'weekly'`;
- its prescribed sets exist for week 1 only;
- `num_weeks > 1`.

It applies to assignments that already exist. No template, `num_weeks`, or
workout is rewritten, and `num_weeks` still means the planned length.

For a program that extends:

- After the last planned day comes day 1 of the next week. It does not wrap
  and `cycle_complete` is never set. This holds after a stored day and when
  counting sessions.
- Any later week is accepted, on week 1's prescription, in backfill, live
  logging, and `GET /prescription`. Week 0, a negative week, a day the
  template does not have, and a week past `2^31-1 / num_days` are refused.
  A week or day sent as 0 is refused for every program; leave it out to get
  the default.
- `program_day` without `program_week` takes the real calendar week.
- `cycle_number` is 1. Progress stops at 100% of the planned total.
- The cycle review covers the planned cycle, which ends at the first session
  on the last planned day or beyond it. Later sessions are not a new cycle.
  Because the review stays open, a training max set after the planned weeks
  ended removes that exercise's suggestion.
- `GET /prescription` returns `extends_past_planned_weeks` and
  `last_week_option`. The picker lists weeks through one past the latest of
  the planned length, the default week, and the calendar week.

**Loops.** `is_loop` is not part of the check, in either direction.
Importing any weekly cycle sets `is_loop`, so excluding loops would exclude
the programs this is for. One-week loops, generated or imported, are left
out by `num_weeks > 1`: they return to Week 1 Day 1 and increment
`cycle_number`, as before. Programs with their own sets for each week,
looping or not, are unchanged.

**Same-lineage replacement** (ADR 029). Carried sessions keep their stored
week and day.

- Onto another version that extends, the next session follows the stored day,
  whatever either planned length is. If the new version has fewer days a week
  than the carried day, the next session is day 1 of the next week.
- Onto a fixed version that does not contain the carried week, history still
  shows the stored week. The template has no such day, so the position falls
  back to the count of sessions, as for any stored day outside the template.
  The coach can pick the day.
- `program_day` without `program_week` counts calendar weeks from the start
  of the first assignment in the chain when the new one carried sessions from
  before its own start date, so it agrees with the next session. It counts
  from the new start date when nothing was carried, and onto a program that
  does not extend.

**Late backfill.** An assignment can be named in a backfill whether or not
it is active (ADR 027). A different program assigned since does not matter.
A same-lineage replacement does: it took the sessions, and one more on the
old row would be split from them. `ReplaceProgram` therefore records the new
row in `athlete_programs.successor_id` (migration 0030) in the transaction
that moves the sessions. Backfill checks the date, version, schedule, and
day against the assignment asked for, then stores the session on the last
successor. Preview shows it (`assignment_id`, `requested_assignment_id`, and
the `moved_to_successor` warning). Confirm follows the chain again inside
its transaction, so a replacement between the two is handled, and returns
the `assignment_id` it used. Only a same-lineage replacement records a
successor, so the chain never reaches another program. Reactivating an
assignment clears its successor: it is in use again, though sessions already
moved stay where they are. Deleting one links its predecessors to its own
successor.

## Consequences

- The coach decides when a weekly cycle ends, by assigning the next program.
- Replacements made before migration 0030 have no successor. A backfill
  naming one of those assignments stays on it.
- If a one-week imported loop should also count Week 1, 2, 3, that is a
  separate decision.
