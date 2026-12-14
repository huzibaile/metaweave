-- +goose Up
-- +goose StatementBegin

-- 受控 AI：动作契约与调用记录。

CREATE TABLE IF NOT EXISTS mw_ai_action (
    id                    uuid PRIMARY KEY,
    name                  text NOT NULL UNIQUE,
    description           text NOT NULL DEFAULT '',
    package_id            uuid REFERENCES mw_package (id) ON DELETE CASCADE,
    prompt_version        text NOT NULL,
    prompt_template       text NOT NULL,
    capability            text NOT NULL,
    input_schema          jsonb NOT NULL,
    output_schema         jsonb NOT NULL,
    tools                 jsonb NOT NULL DEFAULT '[]'::jsonb,
    permission            text NOT NULL,
    resource_id           uuid NOT NULL REFERENCES mw_resource (id) ON DELETE CASCADE,
    data_classification   text NOT NULL DEFAULT 'internal'
                          CHECK (data_classification IN ('public', 'internal', 'sensitive')),
    requires_confirmation boolean NOT NULL DEFAULT false,
    max_context_tokens    integer NOT NULL DEFAULT 4096
                          CHECK (max_context_tokens BETWEEN 256 AND 32768),
    timeout_millis        integer NOT NULL DEFAULT 15000
                          CHECK (timeout_millis BETWEEN 1000 AND 60000),
    max_retries           integer NOT NULL DEFAULT 1
                          CHECK (max_retries BETWEEN 0 AND 3),
    quota_per_minute      integer NOT NULL DEFAULT 60
                          CHECK (quota_per_minute BETWEEN 1 AND 6000),
    fallback              text NOT NULL DEFAULT 'manual'
                          CHECK (fallback IN ('manual', 'default_value', 'reject')),
    enabled               boolean NOT NULL DEFAULT true,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS mw_ai_action_package_idx
    ON mw_ai_action (package_id, created_at DESC);

CREATE INDEX IF NOT EXISTS mw_ai_action_resource_idx
    ON mw_ai_action (resource_id, created_at DESC);

CREATE TABLE IF NOT EXISTS mw_ai_invocation (
    id              uuid PRIMARY KEY,
    action_id       uuid NOT NULL REFERENCES mw_ai_action (id) ON DELETE CASCADE,
    action_name     text NOT NULL,
    principal_id    text NOT NULL,
    idempotency_key text,
    provider        text NOT NULL DEFAULT '',
    model           text NOT NULL DEFAULT '',
    prompt_version  text NOT NULL,
    input_hash      text NOT NULL,
    output          jsonb,
    status          text NOT NULL
                    CHECK (status IN ('succeeded', 'failed', 'degraded', 'denied')),
    degraded        boolean NOT NULL DEFAULT false,
    error           text NOT NULL DEFAULT '',
    latency_millis  integer NOT NULL DEFAULT 0 CHECK (latency_millis >= 0),
    input_tokens    integer NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens   integer NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    created_at      timestamptz NOT NULL DEFAULT now()
);

-- 幂等键只在同一动作内唯一，空键允许重复（无幂等要求的调用）。
CREATE UNIQUE INDEX IF NOT EXISTS mw_ai_invocation_idempotency_idx
    ON mw_ai_invocation (action_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX IF NOT EXISTS mw_ai_invocation_action_idx
    ON mw_ai_invocation (action_id, created_at DESC);

CREATE INDEX IF NOT EXISTS mw_ai_invocation_created_idx
    ON mw_ai_invocation (created_at DESC);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS mw_ai_invocation;
DROP TABLE IF EXISTS mw_ai_action;
-- +goose StatementEnd
