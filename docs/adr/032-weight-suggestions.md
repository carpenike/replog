# ADR 032 — Suggested weights from the last session

> Status: **Accepted** · Date: 2026-12-30

## Context

A coach program can prescribe sets, a rep range, and reps in reserve with no
load, and tell the athlete in the day's instructions to progress by *double
progression*: add reps first, then weight. RepLog showed the last session's
sets and left the athlete to work out the weight.

ADR 007 says the app never automates coaching. Here the coach has already
decided how to progress and written it in the program; RepLog only does the
arithmetic, and the athlete decides whether to use it.

## Decision

`GET /athletes/{id}/prescription` can return `suggestion` on a line: a
weight, why, and the session it came from. `internal/models/weight_suggestion.go`
is the only place the rule lives. `GET /athletes/{id}/coach/position` returns
the same suggestion on each `next_session` exercise, for coach agents.

**When there is one.** All of these hold:

- the program day's instructions contain "double progression" or "reps
  first, then weight". A program that does not say so gets no suggestions;
- the working sets share one rep range counted in reps, and prescribe no
  percentage or fixed load;
- the athlete has logged the exercise with a weight before today. Bodyweight
  work without a logged load gets none.

**Which session.** The latest one on the same program day of the template,
because another day can prescribe the same exercise in a different range. If
there is none, the latest session with the exercise. Warm-ups never count,
and neither do today's sets.

**The rule.** The working weight is the heaviest one with a set inside the
range.

| Last session | Suggestion |
| --- | --- |
| Every prescribed set at the top of the range | one step more (`add_weight`) |
| Otherwise | the same weight (`add_reps`) |
| No set reached the bottom of the range | the same weight (`reach_range`) |

A set logged harder than the prescribed reps in reserve (by RPE, or marked as
taken to failure) does not count as reaching the top. A set with no RPE does.
RepLog never suggests less than last time: the written rule has no such step,
so that stays with the coach.

**One step** is 2.5 kg or 5 lb. That is inside the usual upper-body
(1–2.5 kg, 2.5–5 lb) and lower-body (2.5–5 kg, 5–10 lb) barbell increments, so
RepLog does not need to classify lifts. A lift on the bar steps in the bar's
unit from the plate setup, so 110 lb on a kg bar (50 kg) goes to 115.7 lb
(52.5 kg). Required equipment says what is on the bar, then the name; with
neither, a weight that matches a round total in the bar's unit is taken as
the bar.

**Advice only.** Nothing is stored. `target_weight`, training maxes, and the
program are unchanged. The session screen leaves the weight empty until the
athlete taps **Use** or types one, and a swapped exercise shows none.

## Consequences

- Detection reads the coach's words. A program that means double progression
  but says it another way gets nothing until its instructions say so.
- Dumbbells and machines are assumed to go up by 5 lb or 2.5 kg.
- A long break is not treated specially; the session date is shown.
