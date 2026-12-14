-- +goose Up
-- 已发布结构进入删除流程前先标记 deprecated，至少保留一个版本；
-- 删除仅在升级清单显式声明且数据校验通过后执行。
ALTER TABLE mw_resource ADD COLUMN IF NOT EXISTS deprecated BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE mw_field ADD COLUMN IF NOT EXISTS deprecated BOOLEAN NOT NULL DEFAULT false;

-- 字段删除时同步清理物理列映射（物理表与 JSONB 数据保留，
-- 供回滚与审计使用）；否则 RESTRICT 外键会阻止元数据删除。
ALTER TABLE mw_table_column DROP CONSTRAINT IF EXISTS mw_table_column_field_id_fkey;
ALTER TABLE mw_table_column ADD CONSTRAINT mw_table_column_field_id_fkey
    FOREIGN KEY (field_id) REFERENCES mw_field (id) ON DELETE CASCADE;

-- 删除资源时同步清理物理表映射；文档表仍为 RESTRICT，
-- 由安装服务在删除前校验零文档。
ALTER TABLE mw_resource_table DROP CONSTRAINT IF EXISTS mw_resource_table_resource_id_fkey;
ALTER TABLE mw_resource_table ADD CONSTRAINT mw_resource_table_resource_id_fkey
    FOREIGN KEY (resource_id) REFERENCES mw_resource (id) ON DELETE CASCADE;

-- +goose Down
ALTER TABLE mw_resource_table DROP CONSTRAINT IF EXISTS mw_resource_table_resource_id_fkey;
ALTER TABLE mw_resource_table ADD CONSTRAINT mw_resource_table_resource_id_fkey
    FOREIGN KEY (resource_id) REFERENCES mw_resource (id) ON DELETE RESTRICT;
ALTER TABLE mw_table_column DROP CONSTRAINT IF EXISTS mw_table_column_field_id_fkey;
ALTER TABLE mw_table_column ADD CONSTRAINT mw_table_column_field_id_fkey
    FOREIGN KEY (field_id) REFERENCES mw_field (id) ON DELETE RESTRICT;
ALTER TABLE mw_field DROP COLUMN IF EXISTS deprecated;
ALTER TABLE mw_resource DROP COLUMN IF EXISTS deprecated;
