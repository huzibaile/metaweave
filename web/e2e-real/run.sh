#!/usr/bin/env bash
# 真实后端 E2E 一键运行器：
#   重建测试库 schema → migrate → 启动真实 Go 服务（JWT + DMS 权限强制）→ seed → Playwright 真实 API 测试 → 停止服务。
#
# 可覆盖的环境变量（一般只需 URL）：
#   METAWEAVE_E2E_ADMIN_URL   管理库连接串（用于建库），默认本机 .tools PostgreSQL 的 postgres 库
#   METAWEAVE_E2E_DB_URL      测试库连接串，默认本机 .tools PostgreSQL 的 metaweave_web_e2e 库
#   METAWEAVE_E2E_BASE_URL    服务地址，默认 http://127.0.0.1:18080
#   METAWEAVE_AUTH_JWT_SECRET JWT 密钥（>=32 字节），默认一个仅供本地测试的固定值
#   PLAYWRIGHT_CHANNEL        浏览器通道，默认 chrome（可设为 chromium/firefox/webkit 配合矩阵配置）
#   METAWEAVE_OPERATIONS_TOKEN 运维只读接口令牌（默认仅供本地 E2E 的固定值，>=16 字节）
#   METAWEAVE_E2E_FAKE_AI_PORT 本机 AI 桩提供方端口，默认 18091（真实网关 HTTP 调用）
#
# 注意：会执行 DROP SCHEMA public CASCADE，只应指向专用测试库，绝不能指向真实业务库。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

ADMIN_URL="${METAWEAVE_E2E_ADMIN_URL:-postgresql://metaweave:metaweave@127.0.0.1:55432/postgres?sslmode=disable}"
DB_URL="${METAWEAVE_E2E_DB_URL:-postgresql://metaweave:metaweave@127.0.0.1:55432/metaweave_web_e2e?sslmode=disable}"
BASE_URL="${METAWEAVE_E2E_BASE_URL:-http://127.0.0.1:18080}"
JWT_SECRET="${METAWEAVE_AUTH_JWT_SECRET:-metaweave-web-e2e-secret-0123456789abcdef}"
JWT_ISSUER="${METAWEAVE_AUTH_JWT_ISSUER:-metaweave}"
export METAWEAVE_OPERATIONS_TOKEN="${METAWEAVE_OPERATIONS_TOKEN:-metaweave-e2e-ops-token-0123456789}"
export METAWEAVE_E2E_OPERATIONS_TOKEN="$METAWEAVE_OPERATIONS_TOKEN"
FAKE_AI_PORT="${METAWEAVE_E2E_FAKE_AI_PORT:-18091}"

# psql：优先 PATH，其次本仓库 .tools 下的 PostgreSQL 发行包。
PSQL="${PSQL:-$(command -v psql || true)}"
if [ -z "$PSQL" ]; then
  for candidate in "$ROOT"/.tools/postgresql-*/bin/psql; do
    [ -x "$candidate" ] && PSQL="$candidate" && break
  done
fi
if [ -z "$PSQL" ]; then
  echo "找不到 psql：请安装 PostgreSQL 客户端或设置 PSQL=/path/to/psql" >&2
  exit 1
fi

echo "==> 1/5 重建测试数据库 schema（${DB_URL}）"
export PGOPTIONS="${PGOPTIONS:--c client_min_messages=warning}"
"$PSQL" "$DB_URL" -v ON_ERROR_STOP=1 -q -c 'DROP SCHEMA public CASCADE; CREATE SCHEMA public;' >/dev/null

echo "==> 2/5 构建并迁移"
mkdir -p .tmp
BIN="$ROOT/.tmp/metaweave-e2e"
go build -trimpath -o "$BIN" ./cmd/metaweave
export METAWEAVE_DATABASE_URL="$DB_URL"
export METAWEAVE_AUTH_MODE=jwt
export METAWEAVE_AUTH_JWT_SECRET="$JWT_SECRET"
export METAWEAVE_AUTH_JWT_ISSUER="$JWT_ISSUER"
export METAWEAVE_HTTP_ADDR="${BASE_URL#http://}"
export METAWEAVE_HTTP_ADDR="${METAWEAVE_HTTP_ADDR#https://}"
export METAWEAVE_DMS_ENFORCE_PERMISSIONS=true
export METAWEAVE_DMS_BLOB_DIR="$ROOT/.tmp/web-e2e-blobs"
export METAWEAVE_E2E_BASE_URL="$BASE_URL"
export METAWEAVE_E2E_STATE_FILE="$ROOT/.tmp/web-e2e-seed-state.json"
export METAWEAVE_E2E_BIN="$BIN"
export METAWEAVE_E2E_ACCOUNT_USERNAME="${METAWEAVE_E2E_ACCOUNT_USERNAME:-e2e_operator}"
export METAWEAVE_E2E_ACCOUNT_PASSWORD="${METAWEAVE_E2E_ACCOUNT_PASSWORD:-E2E-account-pass-2026}"
export METAWEAVE_E2E_LOCK_PASSWORD="${METAWEAVE_E2E_LOCK_PASSWORD:-E2E-lock-pass-2026}"
"$BIN" migrate >/dev/null 2>&1 || { "$BIN" migrate; exit 1; }
rm -rf "$METAWEAVE_DMS_BLOB_DIR"

if curl -fsS "$BASE_URL/readyz" >/dev/null 2>&1; then
  echo "端口上已有服务在监听：${BASE_URL}；请换 METAWEAVE_E2E_BASE_URL 或先停掉占用进程。" >&2
  exit 1
fi

echo "==> 3/5 启动本机 AI 桩与真实服务（${BASE_URL}）并 seed"
if curl -fsS "http://127.0.0.1:${FAKE_AI_PORT}/healthz" >/dev/null 2>&1; then
  echo "AI 桩端口已被占用：${FAKE_AI_PORT}；请设置 METAWEAVE_E2E_FAKE_AI_PORT 或先停掉占用进程。" >&2
  exit 1
fi
FAKE_AI_LOG="$ROOT/.tmp/web-e2e-fake-ai.log"
METAWEAVE_E2E_FAKE_AI_PORT="$FAKE_AI_PORT" node web/e2e-real/fake-ai-provider.mjs >"$FAKE_AI_LOG" 2>&1 &
FAKE_PID=$!
export METAWEAVE_AI_PROVIDERS="$(printf '[{"name":"e2e-fake","baseUrl":"http://127.0.0.1:%s/v1","apiKey":"e2e-fake-key","models":{"summarization":"e2e-fake-model"},"allowedDataClasses":["public","internal","sensitive"],"timeout":"5s","maxRetries":0}]' "$FAKE_AI_PORT")"
SERVER_LOG="$ROOT/.tmp/web-e2e-server.log"
"$BIN" serve >"$SERVER_LOG" 2>&1 &
SERVER_PID=$!
cleanup() {
  kill "$SERVER_PID" >/dev/null 2>&1 || true
  kill "$FAKE_PID" >/dev/null 2>&1 || true
  wait "$SERVER_PID" >/dev/null 2>&1 || true
  wait "$FAKE_PID" >/dev/null 2>&1 || true
}
trap cleanup EXIT

ready=0
for _ in $(seq 1 60); do
  if curl -fsS "$BASE_URL/readyz" >/dev/null 2>&1; then ready=1; break; fi
  if ! kill -0 "$SERVER_PID" >/dev/null 2>&1; then break; fi
  sleep 0.5
done
if [ "$ready" != "1" ]; then
  echo "服务未就绪，日志（${SERVER_LOG}）末尾：" >&2
  tail -30 "$SERVER_LOG" >&2 || true
  exit 1
fi

node web/e2e-real/seed.mjs >/dev/null

echo "==> 4/5 运行 Playwright 真实后端 E2E"
cd web
npx playwright test -c playwright.real.config.ts "$@"

echo "==> 5/5 完成（真实服务日志：${SERVER_LOG}）"
