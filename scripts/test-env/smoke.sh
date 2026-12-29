#!/usr/bin/env bash
# 对运行中的 MetaWeave 基础 URL 做只读健康验证：/healthz 与 /readyz。
#
# 用法：smoke.sh [BASE_URL]
#   BASE_URL 默认 http://127.0.0.1:8080，也可用环境变量 METAWEAVE_BASE_URL。
# 仅使用 curl 发起 GET；不触发迁移、不写数据库、不重启服务。
# 退出码：0 两个端点均 2xx；1 健康检查失败；2 参数或缺少 curl。
set -euo pipefail

usage() {
  cat <<'USAGE'
用法: smoke.sh [BASE_URL]
  BASE_URL 默认取 METAWEAVE_BASE_URL 或 http://127.0.0.1:8080。
  依次请求 <BASE_URL>/healthz 与 <BASE_URL>/readyz，任一非 2xx 则失败。
USAGE
}

if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
  usage
  exit 0
fi
if [[ $# -gt 1 ]]; then
  usage >&2
  exit 2
fi

BASE_URL="${1:-${METAWEAVE_BASE_URL:-http://127.0.0.1:8080}}"
BASE_URL="${BASE_URL%/}"
if [[ ! "$BASE_URL" =~ ^https?://[^[:space:]]+$ ]]; then
  echo "错误: BASE_URL 必须以 http:// 或 https:// 开头: $BASE_URL" >&2
  exit 2
fi
if ! command -v curl >/dev/null 2>&1; then
  echo "错误: 找不到 curl" >&2
  exit 2
fi

TIMEOUT="${METAWEAVE_SMOKE_TIMEOUT:-5}"
if [[ ! "$TIMEOUT" =~ ^[1-9][0-9]{0,2}$ ]]; then
  echo "错误: METAWEAVE_SMOKE_TIMEOUT 必须是 1..999 的整数秒" >&2
  exit 2
fi

FAILED=0
for ENDPOINT in healthz readyz; do
  BODY_FILE="$(mktemp "${TMPDIR:-/tmp}/metaweave-smoke.XXXXXX")"
  HTTP_CODE="$(curl --silent --show-error --max-time "$TIMEOUT" --output "$BODY_FILE" --write-out '%{http_code}' "${BASE_URL}/${ENDPOINT}" 2>/dev/null || true)"
  BODY="$(head -c 300 "$BODY_FILE" 2>/dev/null | tr '\n' ' ' || true)"
  rm -f -- "$BODY_FILE"
  if [[ "$HTTP_CODE" =~ ^2[0-9][0-9]$ ]]; then
    printf 'OK   /%s -> HTTP %s %s\n' "$ENDPOINT" "$HTTP_CODE" "$BODY"
  else
    printf 'FAIL /%s -> HTTP %s %s\n' "$ENDPOINT" "${HTTP_CODE:-000}" "$BODY" >&2
    FAILED=1
  fi
done

if [[ "$FAILED" -ne 0 ]]; then
  echo "健康检查失败: ${BASE_URL}（服务可能未启动、未就绪或依赖不可用）" >&2
  exit 1
fi
printf '健康检查通过: %s\n' "$BASE_URL"
