#!/usr/bin/env bash
# 安装轻量告警检查的 cron 任务（每 2 分钟一次）。
#
# 用法：bash deploy/test-env/install-alert-cron.sh
# 可选环境变量：
#   ALERT_WEBHOOK_URL 写入 ~/metaweave/secrets/alert.env，供检查脚本投递告警
# 幂等：重复执行只会替换同标记的 crontab 行。
set -euo pipefail

APP_DIR="${APP_DIR:-$HOME/metaweave/app}"
SECRET_DIR="${SECRET_DIR:-$HOME/metaweave/secrets}"
STATE_DIR="${STATE_DIR:-$HOME/metaweave/state/alerts}"
BACKUP_DIR="${BACKUP_DIR:-$HOME/metaweave/backups}"
BASE_URL="${BASE_URL:-http://127.0.0.1:8080}"

if [ ! -f "$APP_DIR/deploy/test-env/alert-check.sh" ]; then
  echo "找不到 $APP_DIR/deploy/test-env/alert-check.sh，请先部署代码" >&2
  exit 1
fi

mkdir -p "$SECRET_DIR" "$STATE_DIR" "$HOME/.local/bin"
if [ -n "${ALERT_WEBHOOK_URL:-}" ]; then
  printf 'ALERT_WEBHOOK_URL=%s\n' "$ALERT_WEBHOOK_URL" > "$SECRET_DIR/alert.env"
  chmod 600 "$SECRET_DIR/alert.env"
fi

cat > "$HOME/.local/bin/metaweave-alert-check" <<EOF
#!/usr/bin/env bash
set -euo pipefail
set -a
[ -f "$SECRET_DIR/alert.env" ] && . "$SECRET_DIR/alert.env"
set +a
export BASE_URL="$BASE_URL"
export BACKUP_DIR="$BACKUP_DIR"
export STATE_DIR="$STATE_DIR"
exec bash "$APP_DIR/deploy/test-env/alert-check.sh"
EOF
chmod 755 "$HOME/.local/bin/metaweave-alert-check"

tmp=$(mktemp)
crontab -l 2>/dev/null | grep -v '# metaweave-alert-check' > "$tmp" || true
echo '*/2 * * * * $HOME/.local/bin/metaweave-alert-check >> $HOME/metaweave/state/alerts/cron.log 2>&1 # metaweave-alert-check' >> "$tmp"
crontab "$tmp"
rm -f "$tmp"
echo "alert-check cron installed: */2 * * * *"
