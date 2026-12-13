-- +goose Up
-- +goose StatementBegin
-- 组织单元：固定关系表 + 深度上限，供数据范围求值使用。
CREATE TABLE IF NOT EXISTS mw_org_unit (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    parent_id  UUID REFERENCES mw_org_unit(id) ON DELETE RESTRICT,
    name       TEXT NOT NULL,
    depth      SMALLINT NOT NULL DEFAULT 0 CHECK (depth >= 0 AND depth <= 20),
    active     BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (parent_id, name)
);
CREATE UNIQUE INDEX IF NOT EXISTS mw_org_unit_root_name_unique
    ON mw_org_unit (name) WHERE parent_id IS NULL;

-- 主体与组织单元的多对多关系；每个主体至多一个主组织。
CREATE TABLE IF NOT EXISTS mw_principal_org (
    principal_id UUID NOT NULL REFERENCES mw_principal(id) ON DELETE CASCADE,
    org_unit_id  UUID NOT NULL REFERENCES mw_org_unit(id) ON DELETE RESTRICT,
    is_primary   BOOLEAN NOT NULL DEFAULT FALSE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (principal_id, org_unit_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS mw_principal_org_primary_unique
    ON mw_principal_org (principal_id) WHERE is_primary;
CREATE INDEX IF NOT EXISTS mw_principal_org_org_idx ON mw_principal_org (org_unit_id);

-- 授权附带数据范围：all/self/org/org_subtree。既有授权保持 all 以兼容。
ALTER TABLE mw_grant ADD COLUMN IF NOT EXISTS data_scope TEXT NOT NULL DEFAULT 'all';
ALTER TABLE mw_grant DROP CONSTRAINT IF EXISTS mw_grant_data_scope_check;
ALTER TABLE mw_grant ADD CONSTRAINT mw_grant_data_scope_check
    CHECK (data_scope IN ('all', 'self', 'org', 'org_subtree'));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE mw_grant DROP CONSTRAINT IF EXISTS mw_grant_data_scope_check;
ALTER TABLE mw_grant DROP COLUMN IF EXISTS data_scope;
DROP TABLE IF EXISTS mw_principal_org;
DROP TABLE IF EXISTS mw_org_unit;
-- +goose StatementEnd
