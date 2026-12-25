-- +goose Up
-- DEF-046 私有包仓库与签名制品分发（ADR-066）。
-- 不可变制品以 (namespace, name, version) 为主键；archive 存 bytea，服务层默认
-- 上限 10 MiB、硬上限 16 MiB（与下方 CHECK 一致）；manifest 为含签名的完整 JSON。

CREATE TABLE mw_package_artifact (
    namespace            text        NOT NULL,
    name                 text        NOT NULL,
    version              text        NOT NULL,
    kind                 text        NOT NULL CHECK (kind <> ''),
    sha256               text        NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    size                 bigint      NOT NULL CHECK (size > 0),
    manifest_digest      text        NOT NULL CHECK (manifest_digest ~ '^[0-9a-f]{64}$'),
    signature_key_id     text        NOT NULL CHECK (char_length(signature_key_id) BETWEEN 1 AND 128),
    manifest             jsonb       NOT NULL CHECK (jsonb_typeof(manifest) = 'object'),
    archive              bytea       NOT NULL CHECK (octet_length(archive) BETWEEN 1 AND 16777216),
    status               text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'yanked')),
    published_by         text        NOT NULL CHECK (published_by <> ''),
    published_at         timestamptz NOT NULL DEFAULT now(),
    yanked_at            timestamptz,
    yank_reason          text        NOT NULL DEFAULT '',
    PRIMARY KEY (namespace, name, version),
    CONSTRAINT mw_package_artifact_namespace_ck
        CHECK (namespace ~ '^[a-z][a-z0-9_]{0,47}$'),
    CONSTRAINT mw_package_artifact_name_ck
        CHECK (name ~ '^[a-z0-9]([a-z0-9._-]{0,126}[a-z0-9])?$' AND position('..' in name) = 0),
    CONSTRAINT mw_package_artifact_version_ck
        CHECK (char_length(version) BETWEEN 5 AND 128 AND version !~ '[[:space:]/]'),
    CONSTRAINT mw_package_artifact_size_ck
        CHECK (size = octet_length(archive)),
    CONSTRAINT mw_package_artifact_status_ck
        CHECK (
            (status = 'active' AND yanked_at IS NULL AND yank_reason = '')
            OR
            (status = 'yanked' AND yanked_at IS NOT NULL AND octet_length(yank_reason) <= 1024)
        )
);

CREATE INDEX mw_package_artifact_package_idx
    ON mw_package_artifact (namespace, name, published_at DESC);
CREATE INDEX mw_package_artifact_signature_key_idx
    ON mw_package_artifact (signature_key_id);

-- 注册表可管理的签名信任公钥。Bootstrap 公钥通过服务构造选项注入，吊销时若数据库
-- 无记录会物化为 revoked 行，因此 revoked_at 与 status 必须一致。
CREATE TABLE mw_package_registry_key (
    key_id            text        PRIMARY KEY CHECK (char_length(key_id) BETWEEN 1 AND 128),
    public_key_base64 text        NOT NULL CHECK (public_key_base64 ~ '^[A-Za-z0-9+/]{43}=$'),
    status            text        NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
    created_at        timestamptz NOT NULL DEFAULT now(),
    revoked_at        timestamptz,
    CONSTRAINT mw_package_registry_key_status_ck
        CHECK (
            (status = 'active' AND revoked_at IS NULL)
            OR
            (status = 'revoked' AND revoked_at IS NOT NULL)
        )
);

-- 注册表自身的安全审计（发布/幂等重放/yank/unyank/key 管理）。
CREATE TABLE mw_package_registry_audit (
    id          bigserial   PRIMARY KEY,
    namespace   text        NOT NULL DEFAULT '',
    name        text        NOT NULL DEFAULT '',
    version     text        NOT NULL DEFAULT '',
    action      text        NOT NULL CHECK (action <> ''),
    actor       text        NOT NULL CHECK (actor <> ''),
    detail      jsonb       NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(detail) = 'object'),
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX mw_package_registry_audit_artifact_idx
    ON mw_package_registry_audit (namespace, name, version, created_at DESC);
CREATE INDEX mw_package_registry_audit_created_idx
    ON mw_package_registry_audit (created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS mw_package_registry_audit;
DROP TABLE IF EXISTS mw_package_registry_key;
DROP TABLE IF EXISTS mw_package_artifact;
