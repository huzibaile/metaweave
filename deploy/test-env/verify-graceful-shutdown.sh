#!/usr/bin/env bash
# 优雅停机验证：发送 SIGTERM，检查进程以 0 退出且日志出现
# shutdown signal received / shutdown complete，然后重新启动并等待就绪。
# 在部署服务器上执行；容器名称默认 metaweave。
set -euo pipefail

CONTAINER=${CONTAINER:-metaweave}
PORT=${PORT:-8080}

before=$(docker logs "$CONTAINER" 2>&1 | grep -Ec "shutdown complete|server stopped" || true)
docker stop --time 20 "$CONTAINER" >/dev/null
code=$(docker inspect -f '{{.State.ExitCode}}' "$CONTAINER")
after=$(docker logs "$CONTAINER" 2>&1 | grep -Ec "shutdown complete|server stopped" || true)

echo "退出码：$code；停止日志：$before → $after"
if [ "$code" != "0" ]; then
  echo "优雅停机失败：退出码非 0" >&2
  exit 1
fi
if [ "$after" -le "$before" ]; then
  echo "优雅停机失败：未出现 停止日志" >&2
  exit 1
fi

docker start "$CONTAINER" >/dev/null
for _ in $(seq 1 30); do
  if curl -sf "http://127.0.0.1:$PORT/readyz" >/dev/null; then
    echo "服务已重新就绪：http://127.0.0.1:$PORT/readyz"
    exit 0
  fi
  sleep 1
done

echo "优雅停机验证失败：重启后未就绪" >&2
exit 1
