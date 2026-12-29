#!/bin/bash
# MetaWeave 专用 PostgreSQL 测试实例的首次角色/数据库初始化（宿主 systemd 形态）。
# 由 deploy.sh --with-postgres 以 postgres 用户通过 /run/metaweave-pg 本地 socket peer 认证调用，
# 需要 /etc/metaweave/provision.env（root:root 0600，含 APP/MIGRATE 初始密码），
# deploy.sh 会以 preserve-environment 方式把两个密码变量传入，避免出现在命令行参数中。
# 本脚本本身只做幂等 DDL。
#
# 仅面向 127.0.0.1:55432 的 MetaWeave 测试实例；不得对生产库执行。
set -euo pipefail

: "${METAWEAVE_APP_PASSWORD:?METAWEAVE_APP_PASSWORD required}"
: "${METAWEAVE_MIGRATE_PASSWORD:?METAWEAVE_MIGRATE_PASSWORD required}"

for pw in "$METAWEAVE_APP_PASSWORD" "$METAWEAVE_MIGRATE_PASSWORD"; do
  if [[ ! "$pw" =~ ^[A-Za-z0-9_-]{16,}$ ]] || [[ "$pw" == CHANGE_ME* ]]; then
    echo "refusing placeholder/weak role password; generate with: openssl rand -hex 24" >&2
    exit 1
  fi
done

# 调用方可能通过 runuser --preserve-environment 进入，不保证 PATH 含版本化客户端目录。
if [[ -d /usr/lib/postgresql/17/bin ]]; then
  PATH="/usr/lib/postgresql/17/bin:$PATH"
  export PATH
fi

PGPORT="${METAWEAVE_PGPORT:-55432}"
PGSOCKET="${METAWEAVE_PG_SOCKET_DIR:-/run/metaweave-pg}"
psql_admin() {
  psql --no-psqlrc --set ON_ERROR_STOP=1 --host "$PGSOCKET" --port "$PGPORT" --username postgres --dbname postgres "$@"
}

for spec in "metaweave_migrate:$METAWEAVE_MIGRATE_PASSWORD" "metaweave_app:$METAWEAVE_APP_PASSWORD"; do
  role="${spec%%:*}"
  pw="${spec#*:}"
  psql_admin --set role="$role" --set pw="$pw" >/dev/null <<'SQL'
SELECT format('CREATE ROLE %I LOGIN', :'role')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'role')
\gexec
ALTER ROLE :"role" WITH LOGIN PASSWORD :'pw' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION;
SQL
done

for db in metaweave_test metaweave_web_e2e metaweave_demo; do
  psql_admin --set db="$db" >/dev/null <<'SQL'
SELECT format('CREATE DATABASE %I OWNER metaweave_migrate', :'db')
WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = :'db')
\gexec
SQL
  psql --no-psqlrc --set ON_ERROR_STOP=1 --host "$PGSOCKET" --port "$PGPORT" --username postgres --dbname "$db" >/dev/null <<'SQL'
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

echo "initialized roles metaweave_migrate/metaweave_app and databases metaweave_test, metaweave_web_e2e, metaweave_demo on port $PGPORT"
