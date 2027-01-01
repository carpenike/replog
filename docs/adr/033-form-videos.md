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

**Search asks YouTube only when a coach does.** `GET /exercises/{id}/form-videos`
serves the web picker, for a coach or admin session, and
`GET /athletes/{id}/coach/exercises/{exerciseID}/form-videos` serves coach
agents, behind the coach write gate so an athlete can't spend the quota. Both
return up to ten videos in YouTube's order, each with its view count and upload
date. RepLog does not score them. In the picker a coach may reorder the results
by a fact YouTube supplies (views, length or upload date); the default is still
YouTube's order. That happens in the browser on the results already loaded,
because asking YouTube for another order would spend another search.

- `internal/youtube` calls one fixed host and follows no redirect. The key
  (`REPLOG_YOUTUBE_API_KEY`, optional) goes in a header, because Go's URL
  errors print the whole address.
- Only the search text is sent, by default the exercise name and "proper
  form". Never an athlete's name, id, note or load.
- Titles and channels are written by strangers. They are cleaned, capped at
  120 characters and shown as plain text. Descriptions, tags and comments are
  not requested. None of it is stored: Google limits how long API data may be
  kept, so only the chosen link reaches the database.
- Google allows about 100 searches a day. Searches run on a button press, are
  remembered for 24 hours (in memory only), and are limited to 10 a minute per user. When the
  quota is spent, RepLog stops calling until midnight Pacific and answers 429
  with that time. No key, a refused key and no answer are each a 503 that says
  so, never an empty list.
- With a key, the preview also looks each video up. A missing, private,
  age-restricted or non-embeddable video, or a start past its end, is a bad
  item. If YouTube can't be asked, the preview still succeeds with `check`
  `unchecked` and a reason.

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
