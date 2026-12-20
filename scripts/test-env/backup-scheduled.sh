#!/usr/bin/env bash
# 由 metaweave-backup.service 调用的每日逻辑备份封装：
# 生成带 UTC 时间戳的 custom-format 备份到 METAWEAVE_BACKUP_DIR，并按数量保留最近 KEEP 份。
#
# 环境变量（见 deploy/test-env/systemd/backup.env.example）：
#   METAWEAVE_BACKUP_DB           被备份库（默认 metaweave_demo，受保护只读备份）
#   METAWEAVE_BACKUP_DIR          备份目录（/var/backups/metaweave）
#   METAWEAVE_BACKUP_KEEP         保留最近 N 份（默认 7）
#   METAWEAVE_TEST_DATABASE_URL   显式连接串，数据库名须与 METAWEAVE_BACKUP_DB 一致
#   METAWEAVE_PG_BIN              可选 PostgreSQL 客户端目录
set -euo pipefail
umask 077

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib.sh
. "$SCRIPT_DIR/lib.sh"

if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
  echo "用法: backup-scheduled.sh   （环境变量由 /etc/metaweave/backup.env 提供）"
  exit 0
fi

BACKUP_DB="${METAWEAVE_BACKUP_DB:-metaweave_demo}"
BACKUP_DIR="${METAWEAVE_BACKUP_DIR:-/var/backups/metaweave}"
KEEP="${METAWEAVE_BACKUP_KEEP:-7}"
if [[ ! "$KEEP" =~ ^[1-9][0-9]*$ ]]; then
  mw_err "METAWEAVE_BACKUP_KEEP 必须是正整数: $KEEP"
  exit 2
fi
if [[ -z "${METAWEAVE_TEST_DATABASE_URL:-}" ]]; then
  mw_err "缺少 METAWEAVE_TEST_DATABASE_URL"
  exit 2
fi
if [[ -z "${METAWEAVE_BACKUP_DIR:-}" ]]; then
  # 使用默认目录时允许；仅防御空串显式设置。
  BACKUP_DIR="/var/backups/metaweave"
fi
if ! mkdir -p "$BACKUP_DIR"; then
  mw_err "无法创建备份目录: $BACKUP_DIR"
  exit 2
fi
chmod 750 "$BACKUP_DIR" 2>/dev/null || true

STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
OUT_FILE="${BACKUP_DIR}/${BACKUP_DB}_${STAMP}.dump"
if [[ -e "$OUT_FILE" ]]; then
  OUT_FILE="${BACKUP_DIR}/${BACKUP_DB}_${STAMP}_$$.dump"
fi

if ! "$SCRIPT_DIR/backup.sh" "$BACKUP_DB" "$OUT_FILE"; then
  mw_err "定时备份失败"
  exit 1
fi

# 只清理本目录中同库前缀的 *.dump；不触碰其他文件。新备份 mtime 最新，按修改时间保留最近 KEEP 份。
COUNT=0
while IFS= read -r OLD_FILE; do
  [[ -n "$OLD_FILE" ]] || continue
  COUNT=$((COUNT + 1))
  if [[ "$COUNT" -gt "$KEEP" ]]; then
    rm -f -- "$OLD_FILE"
    printf '已清理过期备份: %s\n' "$OLD_FILE"
  fi
done < <(ls -1t -- "$BACKUP_DIR/${BACKUP_DB}_"*.dump 2>/dev/null || true)

printf '定时备份完成: %s（保留最近 %s 份）\n' "$OUT_FILE" "$KEEP"
