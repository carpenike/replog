# ADR 030 — Confirm grants stored in SQLite

> Status: **Accepted** · Date: 2026-12-01

## Context

Program-import preview tokens (ADR 024) and session-backfill preview
tokens (ADR 027) lived in maps on the handler. The plaintext was not
stored; the map was keyed by the SHA-256 hash, and confirm deleted the
entry. A second process, or a restart, did not have the entry. An import
could preview successfully and then fail confirm because the token was
gone.

Session-note and exercise alias/rename tokens use the same pattern. This
decision covers the two grants whose loss was observed: program import
and session backfill.

## Decision

Migration `0029` adds `confirm_grants`. A preview inserts the hash, the
kind (`program_import` or `session_backfill`), the user, the athlete, the
JSON payload, and an expiry 15 minutes out. The plaintext is returned
once and is not written. Confirm deletes the row when the kind, user, and
athlete match and the grant has not expired. A mismatch leaves the row.
Two confirms of the same token: one delete succeeds, the other finds
nothing. Expired rows are deleted on use and when a new grant is saved.

Session-note and exercise alias/rename tokens stay process-local.

## Consequences

- A preview issued by one process can be confirmed by another, until it
  expires or is used.
- The payload is the normalized program or the backfill plan. Confirm
  still writes only what that payload authorizes.
- Restart no longer drops an in-flight program import or backfill.
