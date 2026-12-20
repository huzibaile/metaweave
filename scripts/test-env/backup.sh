#!/usr/bin/env bash
# 逻辑备份一个测试/演示数据库（只读操作，不修改数据库）。
#
# 用法：backup.sh DB_NAME OUT_FILE
# 环境变量：
#   METAWEAVE_TEST_DATABASE_URL  必填；显式 postgres(ql):// URL，其数据库名必须等于 DB_NAME
#   METAWEAVE_PG_BIN             可选；含 pg_dump 的目录（如 /usr/lib/postgresql/17/bin）
#   METAWEAVE_BACKUP_OVERWRITE   设为 1 才允许覆盖已存在的 OUT_FILE
#   METAWEAVE_TEST_ENV_ALLOW_NONLOCAL=1  显式允许非回环测试库主机（默认拒绝）
# 退出码：0 成功；2 参数/环境/工具问题；3 目标策略拒绝；1 备份运行失败。
set -euo pipefail
umask 077

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib.sh
. "$SCRIPT_DIR/lib.sh"

usage() {
  cat <<'USAGE'
用法: backup.sh DB_NAME OUT_FILE
  通过 METAWEAVE_TEST_DATABASE_URL 连接并 pg_dump --format=custom 到 OUT_FILE。
  仅允许测试后缀库(*_test/*_e2e/*_dev)或受保护只读演示/E2E库(metaweave_demo/metaweave_web_e2e)；
  生产库名(metaweave/metaweave_prod/postgres/template*)一律拒绝。
USAGE
}

if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
  usage
  exit 0
fi
if [[ $# -ne 2 ]]; then
  usage >&2
  exit 2
fi

DB_NAME="$1"
OUT_FILE="$2"
URL="${METAWEAVE_TEST_DATABASE_URL:-}"

if [[ -z "$URL" ]]; then
  mw_err "缺少 METAWEAVE_TEST_DATABASE_URL（必须显式提供，不读取隐式 PG* 默认）"
  exit 2
fi
if ! mw_parse_db_url "$URL"; then
  mw_err "METAWEAVE_TEST_DATABASE_URL 不是受支持的 postgres(ql):// URL"
  exit 2
fi
if [[ "$MW_URL_DB" != "$DB_NAME" ]]; then
  mw_err "DB_NAME '$DB_NAME' 与 URL 中的数据库 '$MW_URL_DB' 不一致，拒绝备份"
  exit 3
fi

decision=""
if ! decision="$(mw_backup_target_decision "$DB_NAME")"; then
  case "$decision" in
    DENY_PRODUCTION) mw_err "拒绝备份生产库名 '$DB_NAME'；本工具仅用于测试/演示环境" ;;
    DENY_INVALID_NAME) mw_err "非法数据库名 '$DB_NAME'（仅允许小写字母开头的 [a-z0-9_] 标识符）" ;;
    *) mw_err "拒绝备份 '$DB_NAME'：不是测试后缀库或受保护演示库" ;;
  esac
  exit 3
fi
if [[ "$decision" == "ALLOW_PROTECTED_READONLY" ]]; then
  mw_warn "'$DB_NAME' 是受保护演示/E2E数据库：仅执行只读 pg_dump，不修改其数据"
fi
if ! mw_require_local_url_host; then
  exit 3
fi

if ! mw_apply_pg_bin; then
  exit 2
fi
if ! command -v pg_dump >/dev/null 2>&1; then
  mw_err "找不到 pg_dump（可设置 METAWEAVE_PG_BIN 指向 PostgreSQL 客户端目录）"
  exit 2
fi

if [[ -d "$OUT_FILE" ]]; then
  mw_err "输出路径是目录: $OUT_FILE"
  exit 2
fi
if [[ -e "$OUT_FILE" && "${METAWEAVE_BACKUP_OVERWRITE:-0}" != "1" ]]; then
  mw_err "输出文件已存在: ${OUT_FILE}（如需覆盖请设置 METAWEAVE_BACKUP_OVERWRITE=1）"
  exit 2
fi
OUT_DIR="$(dirname "$OUT_FILE")"
if ! mkdir -p "$OUT_DIR"; then
  mw_err "无法创建输出目录: $OUT_DIR"
  exit 2
fi

TMP_FILE="${OUT_FILE}.partial.$$"
cleanup() {
  rm -f -- "$TMP_FILE"
}
trap cleanup EXIT

if ! pg_dump --format=custom --no-owner --no-privileges --file "$TMP_FILE" --dbname "$URL"; then
  mw_err "pg_dump 失败，未生成备份文件: $OUT_FILE"
  exit 1
fi
if [[ ! -s "$TMP_FILE" ]]; then
  mw_err "pg_dump 返回成功但输出为空，拒绝生成备份: $OUT_FILE"
  exit 1
fi
mv -f -- "$TMP_FILE" "$OUT_FILE"
chmod 600 "$OUT_FILE"
printf '备份完成: %s\n' "$OUT_FILE"
