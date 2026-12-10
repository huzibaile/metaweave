#!/usr/bin/env bash
# 依赖故障演练：PostgreSQL 停机与连接中断时，服务应保持存活、
# 就绪检查返回 503，并在数据库恢复后重新就绪；不出现 panic。
set -euo pipefail

PG=${PG_CONTAINER:-metaweave-postgres}
APP=${APP_CONTAINER:-metaweave}
BASE=${BASE_URL:-http://127.0.0.1:8080}

probe() {
  local path=$1
  curl -s -o /dev/null -w "%{http_code}" "$BASE$path" || true
}

echo "1) 停止 PostgreSQL ……"
docker stop "$PG" >/dev/null
sleep 2
ready=$(probe /readyz)
health=$(probe /healthz)
echo "   /readyz=$ready /healthz=$health"
if [ "$ready" != "503" ]; then
  echo "演练失败：数据库不可用时 /readyz 应返回 503" >&2
  docker start "$PG" >/dev/null
  exit 1
fi
if [ "$health" != "200" ]; then
  echo "演练失败：进程健康检查应保持 200（存活探针与就绪探针分离）" >&2
  docker start "$PG" >/dev/null
  exit 1
fi

echo "2) 恢复 PostgreSQL 并等待就绪 ……"
docker start "$PG" >/dev/null
ready=""
for _ in $(seq 1 60); do
  ready=$(probe /readyz)
  if [ "$ready" = "200" ]; then break; fi
  sleep 1
done
echo "   /readyz=$ready"
if [ "$ready" != "200" ]; then
  echo "演练失败：数据库恢复后服务未重新就绪" >&2
  exit 1
fi

echo "3) 终止应用数据库连接，验证连接池自动恢复 ……"
docker exec "$PG" psql -U postgres -d postgres -tAc \
  "select count(pg_terminate_backend(pid)) from pg_stat_activity where datname='metaweave' and pid <> pg_backend_pid()" >/dev/null
sleep 2
ready=$(probe /readyz)
echo "   /readyz=$ready"
if [ "$ready" != "200" ]; then
  echo "演练失败：连接被终止后未能自动恢复" >&2
  exit 1
fi

if docker logs "$APP" 2>&1 | grep -qi "panic"; then
  echo "演练失败：日志出现 panic" >&2
  exit 1
fi

echo "依赖故障演练通过：停机期间 503、进程存活、恢复后就绪、连接自动重建、无 panic"
