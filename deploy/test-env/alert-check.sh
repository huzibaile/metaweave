#!/usr/bin/env bash
# 测试环境轻量告警检查：探测就绪状态、错误率、连接池、磁盘与备份新鲜度。
#
# 用法：alert-check.sh
# 环境变量：
#   BASE_URL          服务地址，默认 http://127.0.0.1:8080
#   BACKUP_DIR        备份目录，默认 $HOME/metaweave/backups
#   STATE_DIR         状态与告警日志目录，默认 $HOME/metaweave/state/alerts
#   ALERT_WEBHOOK_URL 可选：告警时向该地址 POST JSON
#   DISK_PATH         磁盘检查路径，默认 /
#   COOLDOWN_MINUTES  同一告警的抑制窗口，默认 30
# 退出码：0 正常；1 有告警；2 检查自身失败。
set -euo pipefail

BASE_URL="${BASE_URL:-http://127.0.0.1:8080}"
BACKUP_DIR="${BACKUP_DIR:-$HOME/metaweave/backups}"
STATE_DIR="${STATE_DIR:-$HOME/metaweave/state/alerts}"
ALERT_WEBHOOK_URL="${ALERT_WEBHOOK_URL:-}"
DISK_PATH="${DISK_PATH:-/}"
COOLDOWN_MINUTES="${COOLDOWN_MINUTES:-30}"

mkdir -p "$STATE_DIR"
LOG_FILE="$STATE_DIR/alert.log"
STATE_FILE="$STATE_DIR/counters.env"

log() { printf '%s %s\n' "$(date -Iseconds)" "$*" >> "$LOG_FILE"; }

notify() {
  local key="$1" message="$2"
  log "告警[$key] $message"
  if [ -n "$ALERT_WEBHOOK_URL" ]; then
    # 通知失败不影响检查结果，只记录。
    curl -fsS -m 5 -X POST -H 'Content-Type: application/json' \
      --data "{\"alert\":\"$key\",\"message\":\"$message\",\"source\":\"metaweave-alert-check\"}" \
      "$ALERT_WEBHOOK_URL" >/dev/null 2>&1 || log "webhook 投递失败[$key]"
  fi
}

# 冷却期内不重复告警；返回 0 表示可以告警。
allow_alert() {
  local key="$1" stamp="$STATE_DIR/cooldown.$key"
  if [ -f "$stamp" ]; then
    local last now
    last=$(cat "$stamp" 2>/dev/null || echo 0)
    now=$(date +%s)
    if [ $((now - last)) -lt $((COOLDOWN_MINUTES * 60)) ]; then
      return 1
    fi
  fi
  date +%s > "$stamp"
  return 0
}

ALERTS=0
alert() {
  local key="$1" msg="$2"
  if allow_alert "$key"; then
    notify "$key" "$msg"
    ALERTS=$((ALERTS + 1))
  else
    log "抑制[$key] $msg"
  fi
}

# 1. 就绪探测：/readyz 非 200 视为不可服务。
ready_code=$(curl -s -o /dev/null -w '%{http_code}' -m 5 "$BASE_URL/readyz" 2>/dev/null || true)
if [ "$ready_code" != "200" ]; then
  alert readyz "就绪检查失败：HTTP $ready_code"
fi

# 2. 抓取指标并检查错误率增量、连接池、延迟。
metrics=$(curl -fsS -m 5 "$BASE_URL/metrics" 2>/dev/null || true)
if [ -z "$metrics" ]; then
  alert metrics "无法抓取 /metrics"
else
  # shellcheck disable=SC1090
  [ -f "$STATE_FILE" ] && . "$STATE_FILE"
  prev_total="${PREV_REQ_TOTAL:-0}"
  prev_5xx="${PREV_REQ_5XX:-0}"

  total=$(printf '%s\n' "$metrics" | awk '/^metaweave_http_requests_total\{/ {sum += $NF} END {printf "%.0f", sum}')
  five=$(printf '%s\n' "$metrics" | awk '/^metaweave_http_requests_total\{/ && /status="5[0-9][0-9]"/ {sum += $NF} END {printf "%.0f", sum}')
  total="${total:-0}"; five="${five:-0}"

  delta_total=$((total - prev_total))
  delta_5xx=$((five - prev_5xx))
  if [ "$delta_total" -ge 20 ] && [ $((delta_5xx * 100)) -ge $((delta_total * 5)) ]; then
    alert error_rate "错误率偏高：${delta_5xx}/${delta_total} 为 5xx（阈值 5%）"
  fi
  printf 'PREV_REQ_TOTAL=%s\nPREV_REQ_5XX=%s\n' "$total" "$five" > "$STATE_FILE"

  acquired=$(printf '%s\n' "$metrics" | awk '/^metaweave_db_pool_conns\{state="acquired"\}/ {print $NF}')
  maximum=$(printf '%s\n' "$metrics" | awk '/^metaweave_db_pool_max_conns / {print $NF}')
  if [ -n "${acquired:-}" ] && [ -n "${maximum:-}" ] && [ "$maximum" -gt 0 ] && [ "$acquired" -ge "$maximum" ]; then
    alert pool_exhausted "连接池耗尽：acquired=$acquired max=$maximum"
  fi

  # 延迟：用两次采样之间的平均响应时间近似；窗口化 p95 由 Prometheus 规则负责。
  prev_sum="${PREV_DUR_SUM:-0}"
  prev_cnt="${PREV_DUR_CNT:-0}"
  dur_sum=$(printf '%s\n' "$metrics" | awk '/^metaweave_http_request_duration_seconds_sum\{/ {s+=$NF} END {printf "%.6f", s+0}')
  dur_cnt=$(printf '%s\n' "$metrics" | awk '/^metaweave_http_request_duration_seconds_count\{/ {s+=$NF} END {printf "%.0f", s+0}')
  dur_sum="${dur_sum:-0}"; dur_cnt="${dur_cnt:-0}"
  delta_cnt=$((dur_cnt - prev_cnt))
  if [ "$delta_cnt" -ge 20 ]; then
    avg=$(awk -v s="$dur_sum" -v ps="$prev_sum" -v c="$dur_cnt" -v pc="$prev_cnt" 'BEGIN {d=s-ps; n=c-pc; if (n>0 && d>0) printf "%.3f", d/n; else print "0"}')
    if awk -v v="$avg" 'BEGIN {exit !(v > 0.5)}'; then
      alert latency_avg "平均响应时间约 ${avg}s（阈值 0.5s，采样 ${delta_cnt} 次）"
    fi
  fi
  printf 'PREV_DUR_SUM=%s\nPREV_DUR_CNT=%s\n' "$dur_sum" "$dur_cnt" >> "$STATE_FILE"
fi

# 3. 磁盘使用率。
disk_pct=$(df -P "$DISK_PATH" 2>/dev/null | awk 'NR==2 {gsub(/%/,"",$5); print $5}')
if [ -n "${disk_pct:-}" ] && [ "$disk_pct" -ge 85 ]; then
  alert disk_full "磁盘使用率 ${disk_pct}%（阈值 85%）：$DISK_PATH"
fi

# 4. 备份新鲜度：最近 26 小时内应有新备份。
if [ -d "$BACKUP_DIR" ]; then
  newest=$(find "$BACKUP_DIR" -maxdepth 1 -type f \( -name '*.dump' -o -name '*.sql*' \) -mmin -1560 2>/dev/null | head -1)
  if [ -z "$newest" ]; then
    alert backup_stale "最近 26 小时未发现新备份：$BACKUP_DIR"
  fi
fi

if [ "$ALERTS" -gt 0 ]; then
  exit 1
fi
log "正常：readyz=$ready_code"
exit 0
