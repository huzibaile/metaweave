-- +goose Up
-- 文档软删除时同步处置其流程实例，恢复时重新开放。
ALTER TABLE mw_workflow_instance ADD COLUMN IF NOT EXISTS disposed_at TIMESTAMPTZ;
ALTER TABLE mw_workflow_instance ADD COLUMN IF NOT EXISTS dispose_reason TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_mw_workflow_instance_disposed_document
    ON mw_workflow_instance(document_id) WHERE disposed_at IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_mw_workflow_instance_disposed_document;
ALTER TABLE mw_workflow_instance DROP COLUMN IF EXISTS dispose_reason;
ALTER TABLE mw_workflow_instance DROP COLUMN IF EXISTS disposed_at;
