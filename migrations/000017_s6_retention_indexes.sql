-- +goose Up
-- 保留期清理按时间窗口扫描，补充对应索引避免全表扫描。
CREATE INDEX IF NOT EXISTS idx_mw_audit_timestamp ON mw_audit(timestamp);
CREATE INDEX IF NOT EXISTS idx_mw_action_execution_created_at ON mw_action_execution(created_at);
CREATE INDEX IF NOT EXISTS idx_mw_outbox_published_at ON mw_outbox(published_at) WHERE published_at IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_mw_outbox_published_at;
DROP INDEX IF EXISTS idx_mw_action_execution_created_at;
DROP INDEX IF EXISTS idx_mw_audit_timestamp;
