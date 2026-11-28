-- S0 establishes an explicit migration history without creating business tables.
-- +goose Up
-- +goose StatementBegin
SELECT 1;
-- +goose StatementEnd

-- The bootstrap marker has no schema object to remove.
-- +goose Down
-- +goose StatementBegin
SELECT 1;
-- +goose StatementEnd
