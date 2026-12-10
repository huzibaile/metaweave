#!/usr/bin/env bash
# 安装每日备份 cron（无需 sudo，安装到当前用户 crontab）。
# 备份日志追加到 ~/metaweave/backups/backup.log。
set -euo pipefail

ROOT=${METAWEAVE_ROOT:-$HOME/metaweave}
SCRIPT="$ROOT/app/deploy/test-env/backup.sh"
LOG="$ROOT/backups/backup.log"
LINE="17 3 * * * bash $SCRIPT >> $LOG 2>&1"

if [ ! -x "$SCRIPT" ]; then
  echo "安装失败：备份脚本不存在或不可执行：$SCRIPT" >&2
  exit 1
fi
mkdir -p "$ROOT/backups"

existing=$(crontab -l 2>/dev/null || true)
if printf '%s\n' "$existing" | grep -qF "deploy/test-env/backup.sh"; then
  echo "已存在备份 cron，跳过安装："
else
  { printf '%s\n' "$existing"; printf '%s\n' "$LINE"; } \
    | sed '/^$/d' | crontab -
  echo "已安装备份 cron："
fi
crontab -l | grep "deploy/test-env/backup.sh"
