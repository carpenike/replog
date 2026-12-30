# ADR 029 — Same-lineage replacement keeps program position

> Status: **Accepted** · Date: 2026-12-01 · Successor link added 2026-12-30 by [ADR 031](031-extended-weekly-cycles.md)

## Context

Program position is the stored week and day on the workouts linked to the
current assignment, or the count of those workouts when no day is stored
(ADR 028). `slotFor` filters `workouts.assignment_id`. Assigning a program
deactivates the active row and inserts a new one. The workouts stay on the
old row, so the new assignment has no sessions and reads Week 1 Day 1.

That is what happened to athlete 1 on 2026-12-01. Assignment 2 (template
14, version 2, lineage 13) replaced assignment 1. The 11 logged sessions
stayed on assignment 1. Position fell back to Week 1 Day 1 by count. The
live repair moved those rows: `UPDATE workouts SET assignment_id = 2
WHERE athlete_id = 1 AND assignment_id = 1`.

Reading every historical assignment of the lineage would also keep the
position, including after a different program had been assigned in
between. A return to the lineage would then resume the old cycle.

## Decision

When `ReplaceProgram` replaces the active assignment with another version
of the same lineage, for the same athlete and role, the same transaction
moves that assignment's workouts onto the new row:

```sql
UPDATE workouts
   SET assignment_id = ?
 WHERE athlete_id = ?
   AND assignment_id IN (/* the replaced same-lineage assignments */);
```

`program_week` and `program_day` stay as logged. Training maxes and
program templates are not updated. A different lineage does not move
workouts, so the new assignment starts at Week 1 Day 1. `slotFor` still
counts one assignment. Both the browser assign route and
`AssignImportedProgram` go through `ReplaceProgram`.

## Consequences

- Plan-vs-done, the coach position, and the cycle count follow the
  carried sessions because they follow `assignment_id`.
- The deactivated assignment no longer has those sessions. History still
  shows the stored week and day. The assignment records the row that took
  them (`successor_id`), so a late backfill naming it follows them (ADR 031).
- A later assignment of a different lineage starts empty. Assigning this
  lineage again after that also starts empty, because the active row being
  replaced is the other lineage.
