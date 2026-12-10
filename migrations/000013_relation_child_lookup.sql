-- +goose Up
-- +goose StatementBegin

-- 明细行独立变更后需要按其物理表反查主表，以重算聚合公式。
CREATE INDEX IF NOT EXISTS idx_resource_table_relation_child
    ON mw_resource_table_relation (child_table_name);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_resource_table_relation_child;
-- +goose StatementEnd
