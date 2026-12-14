#!/usr/bin/env bash
# 实施人员二次开发一键验证：安装巡检样板包，建数据，
# 跑通“巡检员提交 → 主管审批”，并验证越权审批被拒绝。
set -euo pipefail

BASE_URL="${METAWEAVE_URL:-http://127.0.0.1:8080}"
ADMIN="${METAWEAVE_ADMIN:-admin}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
MANIFEST="$ROOT/samples/inspection/package.json"

need() { command -v "$1" >/dev/null || { echo "missing dependency: $1" >&2; exit 1; }; }
need curl
need python3

field() {
  python3 -c 'import json,sys
d=json.load(sys.stdin)
for key in sys.argv[1].split("."):
    d = d[int(key)] if isinstance(d, list) else d[key]
print(d)' "$1"
}

call() {
  local method="$1" path="$2" actor="$3" body="${4:-}"
  if [ -n "$body" ]; then
    curl -sS --fail-with-body -X "$method" "$BASE_URL$path" \
      -H 'Content-Type: application/json' -H "X-Actor-ID: $actor" -d "$body"
  else
    curl -sS --fail-with-body -X "$method" "$BASE_URL$path" -H "X-Actor-ID: $actor"
  fi
}

status() {
  local method="$1" path="$2" actor="$3" body="${4:-}"
  if [ -n "$body" ]; then
    curl -sS -o /tmp/mw-devkit-body.json -w '%{http_code}' -X "$method" "$BASE_URL$path" \
      -H 'Content-Type: application/json' -H "X-Actor-ID: $actor" -d "$body"
  else
    curl -sS -o /tmp/mw-devkit-body.json -w '%{http_code}' -X "$method" "$BASE_URL$path" -H "X-Actor-ID: $actor"
  fi
}

suffix="$(date +%s)-$$"
inspector_name="devkit-inspector-$suffix"
supervisor_name="devkit-supervisor-$suffix"

echo "== create temporary principals =="
INSPECTOR_ID=$(call POST /api/v1/principals "$ADMIN" \
  "{\"kind\":\"user\",\"name\":\"$inspector_name\"}" | field id)
SUPERVISOR_ID=$(call POST /api/v1/principals "$ADMIN" \
  "{\"kind\":\"user\",\"name\":\"$supervisor_name\"}" | field id)

echo "== install sample package =="
call POST /api/v1/packages/install "$ADMIN" "@$MANIFEST" >/dev/null

echo "== assign seeded roles =="
INSPECTOR_ROLE=$(call GET /api/v1/roles/inspection_inspector "$ADMIN" | field id)
SUPERVISOR_ROLE=$(call GET /api/v1/roles/inspection_supervisor "$ADMIN" | field id)
call POST /api/v1/role-assignments "$ADMIN" \
  "{\"principalId\":\"$INSPECTOR_ID\",\"roleId\":\"$INSPECTOR_ROLE\"}" >/dev/null
call POST /api/v1/role-assignments "$ADMIN" \
  "{\"principalId\":\"$SUPERVISOR_ID\",\"roleId\":\"$SUPERVISOR_ROLE\"}" >/dev/null

TASK_RESOURCE=$(call GET /api/v1/schema/inspection/inspection_task "$ADMIN" | field resourceId)
WORKFLOW_ID=$(call GET "/api/v1/workflows?resourceId=$TASK_RESOURCE" "$ADMIN" | field workflows.0.id)

echo "== create site and task =="
SITE_ID=$(call POST /api/v1/data/inspection/inspection_site "$INSPECTOR_ID" \
  '{"data":{"code":"SITE-$suffix","name":"一号泵房","area":"A 区"}}' | field id)
TASK_ID=$(call POST /api/v1/data/inspection/inspection_task "$INSPECTOR_ID" \
  "{\"data\":{\"title\":\"日常巡检\",\"site\":\"$SITE_ID\",\"scheduled_date\":\"2026-12-15\",\"records\":[{\"item\":\"压力\",\"result\":\"ok\"}]}}" | field id)

echo "== start and submit as inspector =="
INSTANCE_ID=$(call POST "/api/v1/workflows/$WORKFLOW_ID/instances" "$INSPECTOR_ID" \
  "{\"documentId\":\"$TASK_ID\"}" | field id)
call POST "/api/v1/workflows/instances/$INSTANCE_ID/transitions" "$INSPECTOR_ID" \
  '{"action":"start","idempotencyKey":"devkit-start"}' >/dev/null
call POST "/api/v1/workflows/instances/$INSTANCE_ID/transitions" "$INSPECTOR_ID" \
  '{"action":"submit","idempotencyKey":"devkit-submit"}' >/dev/null

echo "== approval must be supervisor-only =="
code=$(status POST "/api/v1/workflows/instances/$INSTANCE_ID/transitions" "$INSPECTOR_ID" \
  '{"action":"approve","idempotencyKey":"devkit-deny"}')
if [ "$code" != "403" ]; then
  echo "expected 403 for inspector approval, got $code: $(cat /tmp/mw-devkit-body.json)" >&2
  exit 1
fi
call POST "/api/v1/workflows/instances/$INSTANCE_ID/transitions" "$SUPERVISOR_ID" \
  '{"action":"approve","idempotencyKey":"devkit-approve"}' >/dev/null

echo "OK: package installed, task flow completed, unauthorized approval rejected"
