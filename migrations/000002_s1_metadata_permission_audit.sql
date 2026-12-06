-- +goose Up
-- +goose StatementBegin

-- Packages: installable metadata units.
CREATE TABLE IF NOT EXISTS mw_package (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    namespace   TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    kind        TEXT NOT NULL CHECK (kind IN ('kernel', 'common', 'industry', 'application', 'customer_extension')),
    description TEXT NOT NULL DEFAULT '',
    version     TEXT NOT NULL DEFAULT '0.0.0',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Resources: logical business objects.
CREATE TABLE IF NOT EXISTS mw_resource (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id   UUID NOT NULL REFERENCES mw_package(id) ON DELETE CASCADE,
    logical_id   TEXT NOT NULL,
    name         TEXT NOT NULL,
    kind         TEXT NOT NULL CHECK (kind IN ('entity', 'document', 'workflow_task')),
    description  TEXT NOT NULL DEFAULT '',
    label        TEXT NOT NULL,
    plural_label TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(package_id, logical_id)
);

-- Fields: logical fields belonging to a resource.
CREATE TABLE IF NOT EXISTS mw_field (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id           UUID NOT NULL REFERENCES mw_resource(id) ON DELETE CASCADE,
    logical_id            TEXT NOT NULL,
    name                  TEXT NOT NULL,
    label                 TEXT NOT NULL,
    field_type            TEXT NOT NULL CHECK (field_type IN ('string', 'text', 'integer', 'decimal', 'boolean', 'date', 'datetime', 'reference', 'formula')),
    required              BOOLEAN NOT NULL DEFAULT false,
    unique_constraint     BOOLEAN NOT NULL DEFAULT false,
    indexed               BOOLEAN NOT NULL DEFAULT false,
    default_value         TEXT NOT NULL DEFAULT '',
    formula               TEXT NOT NULL DEFAULT '',
    reference_resource_id UUID REFERENCES mw_resource(id) ON DELETE SET NULL,
    sort_order            INT NOT NULL DEFAULT 0,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(resource_id, logical_id)
);

-- Relations: associations between resources.
CREATE TABLE IF NOT EXISTS mw_relation (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id         UUID NOT NULL REFERENCES mw_package(id) ON DELETE CASCADE,
    name               TEXT NOT NULL,
    source_resource_id UUID NOT NULL REFERENCES mw_resource(id) ON DELETE CASCADE,
    target_resource_id UUID NOT NULL REFERENCES mw_resource(id) ON DELETE CASCADE,
    kind               TEXT NOT NULL DEFAULT 'reference',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(package_id, name)
);

-- Revision: immutable snapshot of a package at publish time.
CREATE TABLE IF NOT EXISTS mw_metadata_revision (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id  UUID NOT NULL REFERENCES mw_package(id) ON DELETE CASCADE,
    version     TEXT NOT NULL,
    snapshot    JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by  TEXT NOT NULL DEFAULT '',
    UNIQUE(package_id, version)
);

-- Publish: records which revision is currently published for a package.
CREATE TABLE IF NOT EXISTS mw_metadata_publish (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id   UUID NOT NULL REFERENCES mw_package(id) ON DELETE CASCADE,
    revision_id  UUID NOT NULL REFERENCES mw_metadata_revision(id),
    version      TEXT NOT NULL,
    published_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_by TEXT NOT NULL DEFAULT '',
    UNIQUE(package_id)
);

-- Principals: users and service accounts.
CREATE TABLE IF NOT EXISTS mw_principal (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    kind       TEXT NOT NULL CHECK (kind IN ('user', 'service_account')),
    name       TEXT NOT NULL,
    email      TEXT NOT NULL DEFAULT '',
    active     BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Roles: named permission collections.
CREATE TABLE IF NOT EXISTS mw_role (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name        TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    system      BOOLEAN NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Role assignments: link principals to roles.
CREATE TABLE IF NOT EXISTS mw_role_assignment (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    principal_id UUID NOT NULL REFERENCES mw_principal(id) ON DELETE CASCADE,
    role_id      UUID NOT NULL REFERENCES mw_role(id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by   TEXT NOT NULL DEFAULT '',
    UNIQUE(principal_id, role_id)
);

-- Grants: allow/deny actions on resources.
CREATE TABLE IF NOT EXISTS mw_grant (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    role_id    UUID NOT NULL REFERENCES mw_role(id) ON DELETE CASCADE,
    resource_id UUID NOT NULL REFERENCES mw_resource(id) ON DELETE CASCADE,
    action     TEXT NOT NULL,
    effect     TEXT NOT NULL CHECK (effect IN ('allow', 'deny')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by TEXT NOT NULL DEFAULT '',
    UNIQUE(role_id, resource_id, action)
);

-- Data scope policies: named reusable data filters (S1 stub interface).
CREATE TABLE IF NOT EXISTS mw_data_scope_policy (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name        TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    expression  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Audit: append-only management action log.
CREATE TABLE IF NOT EXISTS mw_audit (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    timestamp     TIMESTAMPTZ NOT NULL DEFAULT now(),
    principal_id  TEXT NOT NULL,
    action        TEXT NOT NULL,
    resource_kind TEXT NOT NULL,
    resource_id   TEXT NOT NULL,
    effect        TEXT NOT NULL DEFAULT '',
    before        JSONB NOT NULL DEFAULT '{}',
    after         JSONB NOT NULL DEFAULT '{}',
    request_id    TEXT NOT NULL DEFAULT '',
    ip            TEXT NOT NULL DEFAULT '',
    severity      TEXT NOT NULL DEFAULT 'info',
    outcome       TEXT NOT NULL DEFAULT '',
    message       TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_mw_resource_package ON mw_resource(package_id);
CREATE INDEX IF NOT EXISTS idx_mw_field_resource ON mw_field(resource_id);
CREATE INDEX IF NOT EXISTS idx_mw_metadata_revision_package ON mw_metadata_revision(package_id);
CREATE INDEX IF NOT EXISTS idx_mw_audit_timestamp ON mw_audit(timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_mw_audit_principal ON mw_audit(principal_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS mw_audit;
DROP TABLE IF EXISTS mw_data_scope_policy;
DROP TABLE IF EXISTS mw_grant;
DROP TABLE IF EXISTS mw_role_assignment;
DROP TABLE IF EXISTS mw_role;
DROP TABLE IF EXISTS mw_principal;
DROP TABLE IF EXISTS mw_metadata_publish;
DROP TABLE IF EXISTS mw_metadata_revision;
DROP TABLE IF EXISTS mw_relation;
DROP TABLE IF EXISTS mw_field;
DROP TABLE IF EXISTS mw_resource;
DROP TABLE IF EXISTS mw_package;
-- +goose StatementEnd
