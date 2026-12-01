-- +goose Up

-- Preview/confirm tokens for program import and session backfill (ADR 030).
-- Only the SHA-256 hex of the token is stored. Confirm deletes the row.
-- expires_at is UTC RFC3339. A second replica can confirm a token the
-- first replica issued.
CREATE TABLE confirm_grants (
    token_hash  TEXT     PRIMARY KEY,
    kind        TEXT     NOT NULL CHECK (kind IN ('program_import', 'session_backfill')),
    user_id     INTEGER  NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    athlete_id  INTEGER  NOT NULL REFERENCES athletes(id) ON DELETE CASCADE,
    payload     TEXT     NOT NULL,
    expires_at  TEXT     NOT NULL,
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX idx_confirm_grants_expires ON confirm_grants(expires_at);

-- +goose Down

DROP TABLE IF EXISTS confirm_grants;
