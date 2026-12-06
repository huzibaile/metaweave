-- +goose Up
-- +goose StatementBegin

ALTER TABLE mw_audit ALTER COLUMN before DROP NOT NULL;
ALTER TABLE mw_audit ALTER COLUMN after DROP NOT NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE mw_audit ALTER COLUMN before SET NOT NULL;
ALTER TABLE mw_audit ALTER COLUMN after SET NOT NULL;

-- +goose StatementEnd
