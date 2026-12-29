-- +goose Up
-- 受控 DSL 动作与有界异步 Job（DEF-022）。
-- DSL/input 只保存已通过静态校验的声明式数据，不保存可执行代码、脚本地址或文件路径。
-- idempotency_key 为空串时写入 NULL：NULL 不参与唯一约束，因此未提供幂等键的提交永不合并。
CREATE TABLE mw_automation_job (
    id                uuid PRIMARY KEY,
    principal_id      text NOT NULL CHECK (btrim(principal_id) <> ''),
    idempotency_key   text,
    name              text NOT NULL,
    dsl               jsonb NOT NULL,
    input             jsonb NOT NULL DEFAULT '{}'::jsonb,
    request_hash      text NOT NULL DEFAULT '',
    status            text NOT NULL DEFAULT 'queued'
                      CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'canceled')),
    attempt           integer NOT NULL DEFAULT 0 CHECK (attempt >= 0),
    max_attempts      integer NOT NULL DEFAULT 1 CHECK (max_attempts BETWEEN 1 AND 3),
    timeout_ms        bigint NOT NULL DEFAULT 15000 CHECK (timeout_ms BETWEEN 1 AND 60000),
    progress          integer NOT NULL DEFAULT 0 CHECK (progress BETWEEN 0 AND 100),
    result            jsonb,
    error             text NOT NULL DEFAULT '',
    cancel_requested  boolean NOT NULL DEFAULT false,
    worker_id         text NOT NULL DEFAULT '',
    lease_expires_at  timestamptz,
    available_at      timestamptz NOT NULL DEFAULT now(),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    started_at        timestamptz,
    finished_at       timestamptz,
    CONSTRAINT mw_automation_job_attempt_bounds CHECK (attempt <= max_attempts),
    CONSTRAINT mw_automation_job_idempotency_len CHECK (idempotency_key IS NULL OR char_length(idempotency_key) <= 128)
);

-- 同一主体的非空幂等键唯一；空值/缺失不合并请求。
CREATE UNIQUE INDEX mw_automation_job_idempotency_idx
    ON mw_automation_job (principal_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL AND idempotency_key <> '';

-- 全局领取：按状态、可执行时间、创建顺序。
CREATE INDEX mw_automation_job_claim_idx
    ON mw_automation_job (status, available_at, created_at, id);

-- 本人列表与配额检查：按主体和创建时间倒序。
CREATE INDEX mw_automation_job_owner_created_idx
    ON mw_automation_job (principal_id, created_at DESC, id DESC);

-- 每主体 5 个在途 Job 的配额检查与活跃数统计使用部分索引。
CREATE INDEX mw_automation_job_active_owner_idx
    ON mw_automation_job (principal_id)
    WHERE status IN ('queued', 'running');

-- 租约回收只扫描 running。
CREATE INDEX mw_automation_job_lease_idx
    ON mw_automation_job (lease_expires_at)
    WHERE status = 'running';

-- +goose Down
DROP INDEX IF EXISTS mw_automation_job_lease_idx;
DROP INDEX IF EXISTS mw_automation_job_active_owner_idx;
DROP INDEX IF EXISTS mw_automation_job_owner_created_idx;
DROP INDEX IF EXISTS mw_automation_job_claim_idx;
DROP INDEX IF EXISTS mw_automation_job_idempotency_idx;
DROP TABLE IF EXISTS mw_automation_job;
