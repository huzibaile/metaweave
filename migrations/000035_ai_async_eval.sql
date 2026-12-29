-- +goose Up
-- AI 异步慢任务（DEF-049）：持久化队列、租约与有界重试。
-- 输入负载只在排队/执行期间保留，进入终态后擦除为 NULL，避免审计表成为敏感输入副本。
CREATE TABLE mw_ai_async_job (
    id               uuid PRIMARY KEY,
    action_id        uuid NOT NULL REFERENCES mw_ai_action (id) ON DELETE CASCADE,
    action_name      text NOT NULL,
    principal_id     text NOT NULL,
    idempotency_key  text,
    status           text NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed')),
    attempts         integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts     integer NOT NULL CHECK (max_attempts BETWEEN 1 AND 4),
    confirmed        boolean NOT NULL DEFAULT false,
    input_hash       text NOT NULL DEFAULT '',
    input_payload    jsonb,
    invocation_id    uuid REFERENCES mw_ai_invocation (id) ON DELETE SET NULL,
    lease_owner      text NOT NULL DEFAULT '',
    lease_expires_at timestamptz,
    available_at     timestamptz NOT NULL DEFAULT now(),
    last_error       text NOT NULL DEFAULT '',
    input_tokens     integer NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens    integer NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    started_at       timestamptz,
    finished_at      timestamptz
);

CREATE UNIQUE INDEX mw_ai_async_job_idempotency_idx
    ON mw_ai_async_job (action_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX mw_ai_async_job_claim_idx
    ON mw_ai_async_job (status, available_at, created_at);

CREATE INDEX mw_ai_async_job_created_idx
    ON mw_ai_async_job (created_at DESC);

-- AI 评测运行留存（DEF-049）：按日/版本/套件保留汇总与完整报告。
CREATE TABLE mw_ai_eval_run (
    id               uuid PRIMARY KEY,
    suite            text NOT NULL,
    capability       text NOT NULL,
    version          text NOT NULL,
    provider         text NOT NULL DEFAULT '',
    model            text NOT NULL DEFAULT '',
    started_at       timestamptz NOT NULL,
    total            integer NOT NULL CHECK (total >= 0),
    passed           integer NOT NULL CHECK (passed >= 0),
    failed           integer NOT NULL CHECK (failed >= 0),
    pass_rate        double precision NOT NULL CHECK (pass_rate >= 0 AND pass_rate <= 1),
    avg_latency_ms   bigint NOT NULL DEFAULT 0 CHECK (avg_latency_ms >= 0),
    input_tokens     bigint NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens    bigint NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    cost_micro_usd   bigint NOT NULL DEFAULT 0 CHECK (cost_micro_usd >= 0),
    report           jsonb NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX mw_ai_eval_run_trend_idx
    ON mw_ai_eval_run (suite, started_at DESC);

CREATE INDEX mw_ai_eval_run_version_idx
    ON mw_ai_eval_run (suite, version, started_at DESC);

-- +goose Down
DROP INDEX IF EXISTS mw_ai_eval_run_version_idx;
DROP INDEX IF EXISTS mw_ai_eval_run_trend_idx;
DROP TABLE IF EXISTS mw_ai_eval_run;
DROP INDEX IF EXISTS mw_ai_async_job_created_idx;
DROP INDEX IF EXISTS mw_ai_async_job_claim_idx;
DROP INDEX IF EXISTS mw_ai_async_job_idempotency_idx;
DROP TABLE IF EXISTS mw_ai_async_job;
