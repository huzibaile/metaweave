#!/usr/bin/env bash
# 授予运行时角色在 metaweave 库上所需的权限。
#
# 迁移账号负责建表（DDL）；应用账号只运行 DML 与业务表 DDL（包安装会创建
# 文档物理表），因此需要表/序列的读写权限、schema 的 CREATE 权限，以及
# 对 mw_resource 的 REFERENCES 权限（物理表以此建外键）。
#
# 用法：在测试环境部署机上执行；可用环境变量覆盖默认值。
set -euo pipefail

PG_CONTAINER="${PG_CONTAINER:-metaweave-postgres}"
DB_NAME="${DB_NAME:-metaweave}"
APP_ROLE="${APP_ROLE:-metaweave_app}"
MIGRATE_ROLE="${MIGRATE_ROLE:-metaweave_migrate}"

if ! docker inspect "$PG_CONTAINER" >/dev/null 2>&1; then
  echo "postgres 容器 $PG_CONTAINER 不存在，无法授予应用角色权限" >&2
  exit 1
fi

docker exec -i "$PG_CONTAINER" psql -v ON_ERROR_STOP=1 -U postgres -d "$DB_NAME" <<SQL
GRANT USAGE, CREATE ON SCHEMA public TO "$APP_ROLE";
GRANT SELECT, INSERT, UPDATE, DELETE, REFERENCES ON ALL TABLES IN SCHEMA public TO "$APP_ROLE";
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO "$APP_ROLE";
ALTER DEFAULT PRIVILEGES FOR ROLE "$MIGRATE_ROLE" IN SCHEMA public
  GRANT SELECT, INSERT, UPDATE, DELETE, REFERENCES ON TABLES TO "$APP_ROLE";
ALTER DEFAULT PRIVILEGES FOR ROLE "$MIGRATE_ROLE" IN SCHEMA public
  GRANT USAGE, SELECT ON SEQUENCES TO "$APP_ROLE";
SQL

echo "已授予 $APP_ROLE 在 $DB_NAME 上的运行时权限"
