#!/usr/bin/env bash
# 重置测试数据库的 public schema（先逻辑备份，成功后单事务重建 schema，再可选迁移）。
#
# 用法：reset.sh [--force-demo] [--migrate] DB_NAME
# 环境变量：
#   METAWEAVE_TEST_DATABASE_URL  必填且必须显式指向 DB_NAME（应使用迁移/属主角色，
#                                如 metaweave_migrate；连接账号需有 DROP/CREATE schema 权限）
#   METAWEAVE_RESET_CONFIRM_DEMO 仅 --force-demo 时必填，值必须精确等于 DB_NAME
#   METAWEAVE_RESET_BACKUP_DIR   重置前备份目录，默认 ${HOME:-/tmp}/.metaweave-reset-backups
#   METAWEAVE_PG_BIN             可选；含 pg_dump/psql 的目录
#   METAWEAVE_BIN                配合 --migrate：metaweave 可执行文件（默认 metaweave）
#   METAWEAVE_TEST_ENV_ALLOW_NONLOCAL=1  显式允许非回环测试库主机（默认拒绝）
#
# 安全策略（默认拒绝）：
#   - 白名单：仅允许 *_test / *_e2e / *_dev；生产名(metaweave/metaweave_prod/postgres/template*)
#     即使用 --force-demo 也永远拒绝。
#   - 受保护数据：metaweave_demo 与 metaweave_web_e2e 默认禁止重置；只有同时提供
#     --force-demo 且 METAWEAVE_RESET_CONFIRM_DEMO 精确等于目标库名才放行。
#   - URL 中数据库名必须与参数一致；非回环主机默认拒绝。
#   - 先 pg_dump 到备份目录（失败则中止，不执行任何 DDL）；备份目录/文件权限 0700/0600。
#
# 退出码：0 成功；2 参数/环境/工具问题；3 目标策略拒绝；4 演示库确认缺失或不匹配；
#         1 备份/重置/迁移运行失败。
set -euo pipefail
umask 077

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib.sh
. "$SCRIPT_DIR/lib.sh"

usage() {
  cat <<'USAGE'
用法: reset.sh [--force-demo] [--migrate] DB_NAME
  重置 DB_NAME 的 public schema：先 pg_dump 备份，再 DROP SCHEMA public CASCADE / CREATE SCHEMA。
  默认仅允许 *_test / *_e2e / *_dev。
  --force-demo    额外允许受保护的 metaweave_demo / metaweave_web_e2e，
                  必须同时设置 METAWEAVE_RESET_CONFIRM_DEMO=<DB_NAME>。不适用于生产库名。
  --migrate       重建 schema 后调用 `metaweave migrate`（使用同一 METAWEAVE_TEST_DATABASE_URL，
                  METAWEAVE_BIN 可指定可执行文件路径）。
  连接串：METAWEAVE_TEST_DATABASE_URL；备份目录：METAWEAVE_RESET_BACKUP_DIR。
USAGE
}

FORCE_DEMO=0
RUN_MIGRATE=0
DB_NAME=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    -h|--help)
      usage
      exit 0
      ;;
    --force-demo)
      FORCE_DEMO=1
      shift
      ;;
    --migrate)
      RUN_MIGRATE=1
      shift
      ;;
    --)
      shift
      while [[ $# -gt 0 ]]; do
        if [[ -n "$DB_NAME" ]]; then
          usage >&2
          exit 2
        fi
        DB_NAME="$1"
        shift
      done
      ;;
    -*)
      mw_err "未知选项: $1"
      usage >&2
      exit 2
      ;;
    *)
      if [[ -n "$DB_NAME" ]]; then
        mw_err "只能指定一个数据库名"
        usage >&2
        exit 2
      fi
      DB_NAME="$1"
      shift
      ;;
  esac
done

if [[ -z "$DB_NAME" ]]; then
  mw_err "缺少 DB_NAME"
  usage >&2
  exit 2
fi

URL="${METAWEAVE_TEST_DATABASE_URL:-}"
if [[ -z "$URL" ]]; then
  mw_err "缺少 METAWEAVE_TEST_DATABASE_URL（必须显式提供目标测试库连接串，不读取隐式默认）"
  exit 2
fi
if ! mw_parse_db_url "$URL"; then
  mw_err "METAWEAVE_TEST_DATABASE_URL 不是受支持的 postgres(ql):// URL"
  exit 2
fi
if [[ "$MW_URL_DB" != "$DB_NAME" ]]; then
  mw_err "DB_NAME '$DB_NAME' 与 URL 中的数据库 '$MW_URL_DB' 不一致，拒绝重置"
  exit 3
fi

decision=""
if ! decision="$(mw_reset_permission "$DB_NAME" "$FORCE_DEMO")"; then
  case "$decision" in
    DENY_PRODUCTION) mw_err "拒绝重置生产库名 '$DB_NAME'（--force-demo 也不能解锁生产库）" ;;
    DENY_PROTECTED)
      mw_err "拒绝重置受保护数据库 '$DB_NAME'：这是演示/E2E 基线数据；如确需请显式使用 --force-demo 并设置 METAWEAVE_RESET_CONFIRM_DEMO=$DB_NAME"
      ;;
    DENY_INVALID_NAME) mw_err "非法数据库名 '$DB_NAME'（仅允许小写字母开头的 [a-z0-9_] 标识符）" ;;
    *) mw_err "拒绝重置 '$DB_NAME'：仅允许 *_test/*_e2e/*_dev 测试库或经确认的受保护演示库" ;;
  esac
  exit 3
fi

if [[ "$decision" == "ALLOW_FORCE_DEMO" ]]; then
  if ! mw_demo_confirmation_ok "$DB_NAME"; then
    mw_err "--force-demo 需要二次确认：请设置 METAWEAVE_RESET_CONFIRM_DEMO=${DB_NAME}（当前缺失或不匹配）"
    exit 4
  fi
  mw_warn "已确认重置受保护演示/E2E数据库: $DB_NAME"
fi

if ! mw_require_local_url_host; then
  exit 3
fi

if ! mw_apply_pg_bin; then
  exit 2
fi
if ! command -v pg_dump >/dev/null 2>&1 || ! command -v psql >/dev/null 2>&1; then
  mw_err "找不到 pg_dump/psql（可设置 METAWEAVE_PG_BIN 指向 PostgreSQL 客户端目录）"
  exit 2
fi
MIGRATE_BIN="${METAWEAVE_BIN:-metaweave}"
if [[ "$RUN_MIGRATE" == "1" ]]; then
  if ! command -v "$MIGRATE_BIN" >/dev/null 2>&1; then
    mw_err "指定了 --migrate，但找不到可执行文件: ${MIGRATE_BIN}（可用 METAWEAVE_BIN 指定）"
    exit 2
  fi
fi

BACKUP_DIR="${METAWEAVE_RESET_BACKUP_DIR:-${HOME:-/tmp}/.metaweave-reset-backups}"
if ! mkdir -p "$BACKUP_DIR"; then
  mw_err "无法创建重置备份目录: $BACKUP_DIR"
  exit 2
fi
chmod 700 "$BACKUP_DIR" 2>/dev/null || true
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
BACKUP_FILE="${BACKUP_DIR}/${DB_NAME}_${STAMP}_reset_$$.dump"

# 第一步（强制）：先完成逻辑备份，失败则完全不触碰数据库 schema。
if ! pg_dump --format=custom --no-owner --no-privileges --file "${BACKUP_FILE}.partial" --dbname "$URL"; then
  rm -f -- "${BACKUP_FILE}.partial"
  mw_err "重置前备份失败，已中止；未执行任何 schema 修改"
  exit 1
fi
if [[ ! -s "${BACKUP_FILE}.partial" ]]; then
  rm -f -- "${BACKUP_FILE}.partial"
  mw_err "重置前备份输出为空，已中止；未执行任何 schema 修改"
  exit 1
fi
mv -f -- "${BACKUP_FILE}.partial" "$BACKUP_FILE"
chmod 600 "$BACKUP_FILE"
printf '重置前备份已保存: %s\n' "$BACKUP_FILE"

# 第二步：单事务重建 public schema 并恢复测试环境运行时授权。
# 说明：迁移账号(属主)执行 DROP/CREATE；任何语句失败整个事务回滚，备份仍保留可恢复。
if ! psql --no-psqlrc --set ON_ERROR_STOP=1 --single-transaction --dbname "$URL" >/dev/null <<'SQL'
DROP SCHEMA IF EXISTS public CASCADE;
CREATE SCHEMA public;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO metaweave_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
  GRANT SELECT, INSERT, UPDATE, DELETE, REFERENCES ON TABLES TO metaweave_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
  GRANT USAGE, SELECT ON SEQUENCES TO metaweave_app;
SQL
then
  mw_err "schema 重置失败（事务已回滚）；重置前备份保留在: $BACKUP_FILE"
  exit 1
fi
printf '已重置 schema: database=%s（备份: %s）\n' "$DB_NAME" "$BACKUP_FILE"

# 第三步（可选）：执行迁移，使 schema 达到可运行状态。
if [[ "$RUN_MIGRATE" == "1" ]]; then
  if ! METAWEAVE_DATABASE_URL="$URL" METAWEAVE_ENV="${METAWEAVE_ENV:-test}" "$MIGRATE_BIN" migrate; then
    mw_err "schema 已重置但 migrate 失败；备份保留在: $BACKUP_FILE"
    exit 1
  fi
  printf '迁移完成: database=%s\n' "$DB_NAME"
else
  printf '下一步: 使用迁移账号对 %s 执行 `metaweave migrate`（或加 --migrate 重跑本脚本）。\n' "$DB_NAME"
fi
