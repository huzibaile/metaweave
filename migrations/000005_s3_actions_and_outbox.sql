-- +goose Up
-- +goose StatementBegin

CREATE TABLE IF NOT EXISTS mw_action (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL,
    resource_id UUID NOT NULL REFERENCES mw_resource(id) ON DELETE RESTRICT,
    permission TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_mw_action_resource ON mw_action(resource_id);

CREATE TABLE IF NOT EXISTS mw_action_execution (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    action_id UUID NOT NULL REFERENCES mw_action(id) ON DELETE RESTRICT,
    idempotency_key TEXT NOT NULL DEFAULT '',
    principal_id TEXT NOT NULL DEFAULT '',
    input JSONB NOT NULL DEFAULT '{}'::jsonb,
    status TEXT NOT NULL,
    result JSONB NOT NULL DEFAULT '{}'::jsonb,
    error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Idempotency is enforced only for non-empty keys; an empty key means the
-- caller opted out of idempotency and every call executes.
CREATE UNIQUE INDEX IF NOT EXISTS uq_mw_action_execution_key
    ON mw_action_execution(action_id, idempotency_key)
    WHERE idempotency_key <> '';

CREATE INDEX IF NOT EXISTS idx_mw_action_execution_action ON mw_action_execution(action_id);

CREATE TABLE IF NOT EXISTS mw_outbox (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_type TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ,
    attempts INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_mw_outbox_unpublished ON mw_outbox(occurred_at) WHERE published_at IS NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS mw_outbox;
DROP TABLE IF EXISTS mw_action_execution;
DROP TABLE IF EXISTS mw_action;

-- +goose StatementEnd
