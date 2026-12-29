-- +goose Up
-- 000030: 授权资源键放宽为文本 —— DMS 权限点（dms.read/dms.write/dms.finalize/dms.admin）
-- 以子系统键 dms 作为 resourceId（见 ADR-052 / S9-001），而 mw_grant.resource_id 原来
-- 是 UUID 外键指向 mw_resource。真实后端联调发现：以 "dms" 调用 Decide 时 PostgreSQL
-- 报类型错，导致 DMS 强制权限（METAWEAVE_DMS_ENFORCE_PERMISSIONS=true）下所有判定失败、
-- Web 端权限探测 500 并被按拒绝处理。
--
-- 资源键语义：metadata 资源仍是其 UUID 文本（既有数据原样保留），子系统权限使用稳定键
-- （如 dms）。同时去掉外键，避免 dms 之类子系统键无处安放。
-- +goose StatementBegin
ALTER TABLE mw_grant DROP CONSTRAINT IF EXISTS mw_grant_resource_id_fkey;
ALTER TABLE mw_grant ALTER COLUMN resource_id TYPE TEXT USING resource_id::text;
-- +goose StatementEnd

-- +goose Down
-- 回退会移除无法映射回 metadata 资源的子系统授权（如 dms）。
-- +goose StatementBegin
DELETE FROM mw_grant WHERE resource_id !~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$';
ALTER TABLE mw_grant ALTER COLUMN resource_id TYPE UUID USING resource_id::uuid;
ALTER TABLE mw_grant ADD CONSTRAINT mw_grant_resource_id_fkey FOREIGN KEY (resource_id) REFERENCES mw_resource(id) ON DELETE CASCADE;
-- +goose StatementEnd
