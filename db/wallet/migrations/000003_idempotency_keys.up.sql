BEGIN;
-- One row per idempotency key: the proof that a request ran, and the response
-- we sent, so a retry gets the same answer instead of running again.
CREATE TABLE idempotency_keys(
    -- who sent the key: clients choose keys, so they're only unique per caller
    scope TEXT NOT NULL,
    key TEXT NOT NULL,
    fingerprint bytea NOT NULL,
    status TEXT NOT NULL DEFAULT 'in_progress' check (status in ('in_progress', 'completed')),
    -- the response we sent, 
    response_code integer,
    response_body bytea,
    created_at timestamptz NOT NULL DEFAULT NOW(),
    -- when a request last claimed the key: a claim that's too old was abandoned
    locked_at timestamptz NOT NULL DEFAULT NOW(),
    completed_at timestamptz,
    expires_at timestamptz,
    PRIMARY KEY (scope, key),
    -- a completed row must have a response.
    check (
        (status = 'completed') = (
            response_code is not null
            and response_body is not null
        )
    )
);
-- The clean up job delete expired keys, the oldest first
CREATE INDEX idempotency_keys_expires_at_idx ON idempotency_keys (expires_at);
COMMIT;
