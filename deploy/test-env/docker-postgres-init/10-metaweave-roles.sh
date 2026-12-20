#!/bin/bash
# postgres:17 容器首次初始化时由官方 entrypoint 以超级用户身份执行（仅空数据卷触发一次）。
# 与 deploy/test-env/provision-postgres.sh 的角色权限模型保持一致：
#   metaweave_migrate —— 连接 + 建表/迁移（对象属主，非超级用户、无 CREATEDB/CREATEROLE）
#   metaweave_app     —— 运行期 DML，并因测试环境包安装需要 schema CREATE（见 ADR-068）
# 数据库：metaweave_web_e2e / metaweave_test / metaweave_demo（互不复用，独立于宿主 55432）。
set -euo pipefail

: "${POSTGRES_USER:?POSTGRES_USER required}"
: "${METAWEAVE_APP_PASSWORD:?METAWEAVE_APP_PASSWORD required}"
: "${METAWEAVE_MIGRATE_PASSWORD:?METAWEAVE_MIGRATE_PASSWORD required}"

for pw in "$METAWEAVE_APP_PASSWORD" "$METAWEAVE_MIGRATE_PASSWORD"; do
  if [[ ! "$pw" =~ ^[A-Za-z0-9_-]{16,}$ ]] || [[ "$pw" == CHANGE_ME* ]]; then
    echo "refusing weak/placeholder password from .env.compose" >&2
    exit 1
  fi
done

psql_admin() {
  psql --no-psqlrc --set ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname postgres "$@"
}

for spec in "metaweave_migrate:$METAWEAVE_MIGRATE_PASSWORD" "metaweave_app:$METAWEAVE_APP_PASSWORD"; do
  role="${spec%%:*}"
  pw="${spec#*:}"
  # 密码只允许 [A-Za-z0-9_-]（上方断言），通过 psql 变量安全传入。
  psql_admin --set role="$role" --set pw="$pw" >/dev/null <<'SQL'
SELECT format('CREATE ROLE %I LOGIN', :'role')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'role')
\gexec
ALTER ROLE :"role" WITH LOGIN PASSWORD :'pw' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION;
SQL
done

for db in metaweave_web_e2e metaweave_test metaweave_demo; do
  psql_admin --set db="$db" >/dev/null <<'SQL'
SELECT format('CREATE DATABASE %I OWNER metaweave_migrate', :'db')
WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = :'db')
\gexec
SQL
  psql --no-psqlrc --set ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$db" >/dev/null <<'SQL'
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO metaweave_app;
GRANT SELECT, INSERT, UPDATE, DELETE, REFERENCES ON ALL TABLES IN SCHEMA public TO metaweave_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO metaweave_app;
ALTER DEFAULT PRIVILEGES FOR ROLE metaweave_migrate IN SCHEMA public
  GRANT SELECT, INSERT, UPDATE, DELETE, REFERENCES ON TABLES TO metaweave_app;
ALTER DEFAULT PRIVILEGES FOR ROLE metaweave_migrate IN SCHEMA public
  GRANT USAGE, SELECT ON SEQUENCES TO metaweave_app;
SQL
done

echo "metaweave test databases initialized: metaweave_web_e2e, metaweave_test, metaweave_demo"
