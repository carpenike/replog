# ADR 033 — Form videos on exercises

> Status: **Accepted** · Date: 2027-01-01

## Context

`exercises.demo_url` has existed since migration `0001`, and the workout
screen embeds a YouTube or Vimeo link from it. Three things were wrong. The
server stored any string, and the exercise page put that string in an `href`.
The player dropped the start time. Coach agents could neither read nor set
the link.

## Decision

**One video per exercise.** There is no video per workout, program line, or
athlete. An exercise is shared, so a change reaches every athlete who does it,
children included. Only a coach or admin can write one, and the coach preview
says `applies_to: all_athletes`. RepLog never picks a video: a person does
(ADR 007).

**Links are parsed and rebuilt, never fetched.** `models.ParseDemoURL` is the
only parser on the server. It compares the whole host, so a lookalike, a port,
or user info is refused, keeps the video id and a start time of 0 to 36000
seconds, and builds the stored link itself. A new or changed link that does
not parse is a 400 on `demo_url`. A value equal to the stored one is left
alone, so an old link does not block editing the cues. Imports drop a bad link,
keep the exercise, and report it in the upload warnings.

**Coach agents preview, then confirm.**
`POST /athletes/{id}/coach/exercise-videos/preview` checks 1 to 20 YouTube
links, writes nothing, and returns a one-time token. `.../confirm` applies all
of them in one transaction and writes only `demo_url`. It refuses with 409 if
any of those links changed after the preview. The gate is the one for aliases
and renames (ADR 026), and so is the token: 15 minutes, single use, hash only,
bound to the user and athlete, in process memory. It is not a row in
`confirm_grants` (ADR 030), whose `kind` CHECK would need a table rebuild. A
restart between preview and confirm means previewing again.

`PUT /exercises/{id}` is not the agent's route, because it replaces the whole
row and a caller that omits the cues or rest would erase them.

## Consequences

- No migration. Rows written earlier keep their value until the link is
  changed; the web app shows them through `parseDemoVideo`, which drops
  anything that is not http or https.
- An embedded player can lead on to other videos. `rel=0` only keeps
  suggestions to the same channel. The coach watching the video before
  choosing it is the control.
- A rollback to an earlier image still plays stored links, from the beginning.
