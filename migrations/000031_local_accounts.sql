-- +goose Up
-- 本地账号（DEF-053）：账号与主体一对一，用户名不区分大小写唯一。
-- 口令只存 PBKDF2-HMAC-SHA256 散列（格式 pbkdf2-sha256$iterations$salt$hash）。
CREATE TABLE mw_local_account (
    principal_id        UUID PRIMARY KEY REFERENCES mw_principal(id) ON DELETE CASCADE,
    username            TEXT NOT NULL,
    password_hash       TEXT NOT NULL,
    failed_attempts     INTEGER NOT NULL DEFAULT 0,
    locked_until        TIMESTAMPTZ,
    disabled_at         TIMESTAMPTZ,
    password_changed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_login_at       TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX mw_local_account_username_lower_key ON mw_local_account (lower(username));

-- 登录会话（jti）：登出/改密/禁用时吊销，令牌因此可被服务端撤销。
CREATE TABLE mw_auth_session (
    id           TEXT PRIMARY KEY,
    principal_id UUID NOT NULL REFERENCES mw_local_account(principal_id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    revoked_at   TIMESTAMPTZ,
    user_agent   TEXT NOT NULL DEFAULT ''
);

CREATE INDEX mw_auth_session_principal_idx ON mw_auth_session (principal_id);

-- +goose Down
DROP TABLE mw_auth_session;
DROP TABLE mw_local_account;
