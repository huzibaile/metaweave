-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS dms_node (
    id          TEXT PRIMARY KEY,
    parent_id   TEXT REFERENCES dms_node (id) ON DELETE RESTRICT,
    node_type   TEXT NOT NULL CHECK (node_type IN ('space', 'project', 'module', 'phase')),
    name        TEXT NOT NULL,
    sequence    INTEGER NOT NULL DEFAULT 0,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS dms_node_parent_idx ON dms_node (parent_id, sequence, name);
CREATE UNIQUE INDEX IF NOT EXISTS dms_node_parent_name_key
    ON dms_node (COALESCE(parent_id, ''), name);

CREATE TABLE IF NOT EXISTS dms_template (
    id                 TEXT PRIMARY KEY,
    doc_type           TEXT NOT NULL,
    name               TEXT NOT NULL,
    current_version_no INTEGER NOT NULL DEFAULT 0,
    created_by         TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (doc_type, name)
);

CREATE TABLE IF NOT EXISTS dms_template_version (
    id           TEXT PRIMARY KEY,
    template_id  TEXT NOT NULL REFERENCES dms_template (id) ON DELETE CASCADE,
    version_no   INTEGER NOT NULL,
    sha256       TEXT NOT NULL,
    storage_key  TEXT NOT NULL,
    size         BIGINT NOT NULL,
    filename     TEXT NOT NULL,
    content_type TEXT NOT NULL DEFAULT '',
    uploader     TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (template_id, version_no)
);

CREATE TABLE IF NOT EXISTS dms_document (
    id                 TEXT PRIMARY KEY,
    node_id            TEXT NOT NULL REFERENCES dms_node (id) ON DELETE RESTRICT,
    doc_type           TEXT NOT NULL,
    title              TEXT NOT NULL,
    template_id        TEXT REFERENCES dms_template (id) ON DELETE SET NULL,
    current_version_no INTEGER NOT NULL DEFAULT 0,
    state              TEXT NOT NULL DEFAULT 'editing' CHECK (state IN ('editing', 'finalized')),
    locked_by          TEXT NOT NULL DEFAULT '',
    locked_at          TIMESTAMPTZ,
    lock_expires_at    TIMESTAMPTZ,
    created_by         TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    finalized_by       TEXT NOT NULL DEFAULT '',
    finalized_at       TIMESTAMPTZ,
    status_reason      TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS dms_document_node_idx ON dms_document (node_id, created_at);
CREATE UNIQUE INDEX IF NOT EXISTS dms_document_node_title_key ON dms_document (node_id, title);

CREATE TABLE IF NOT EXISTS dms_version (
    id              TEXT PRIMARY KEY,
    document_id     TEXT NOT NULL REFERENCES dms_document (id) ON DELETE CASCADE,
    version_no      INTEGER NOT NULL,
    sha256          TEXT NOT NULL,
    storage_key     TEXT NOT NULL,
    size            BIGINT NOT NULL,
    filename        TEXT NOT NULL,
    content_type    TEXT NOT NULL DEFAULT '',
    label           TEXT NOT NULL DEFAULT '',
    comment         TEXT NOT NULL DEFAULT '',
    base_version_no INTEGER NOT NULL DEFAULT 0,
    uploader        TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (document_id, version_no)
);

CREATE INDEX IF NOT EXISTS dms_version_document_idx ON dms_version (document_id, version_no DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS dms_version;
DROP TABLE IF EXISTS dms_document;
DROP TABLE IF EXISTS dms_template_version;
DROP TABLE IF EXISTS dms_template;
DROP TABLE IF EXISTS dms_node;
-- +goose StatementEnd
