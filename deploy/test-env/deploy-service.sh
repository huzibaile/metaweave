#!/usr/bin/env bash
# 在测试服务器上构建并部署 MetaWeave 服务容器。
#
# 在仓库根目录执行（使用根目录的 Dockerfile 从源码构建）：
#   bash deploy/test-env/deploy-service.sh
# 也可在含 ./metaweave 预编译二进制与运行镜像 Dockerfile 的目录执行。
#
# 环境变量：
#   BIND_ADDR   监听地址，默认 127.0.0.1；公网访问时设为 0.0.0.0
#   PORT        监听端口，默认 8080
#   IMAGE       镜像名，默认 metaweave:test
#   SECRET_DIR  密钥目录，默认 $HOME/metaweave/secrets
set -euo pipefail

CONTAINER="${CONTAINER:-metaweave}"
IMAGE="${IMAGE:-metaweave:test}"
STATE_VOLUME="${STATE_VOLUME:-metaweave-state}"
SECRET_DIR="${SECRET_DIR:-$HOME/metaweave/secrets}"
PORT="${PORT:-8080}"
BIND_ADDR="${BIND_ADDR:-127.0.0.1}"

if [[ ! -s "$SECRET_DIR/app.env" ]]; then
  echo "missing $SECRET_DIR/app.env; run provision-postgres.sh first" >&2
  exit 1
fi

# update-from-git.sh 已按原生/容器模式构建好镜像，重复构建会再次拉取
# Docker Hub 基础镜像；调用方设置 SKIP_BUILD=1 可跳过。
if [[ "${SKIP_BUILD:-0}" != "1" ]]; then
  docker build --tag "$IMAGE" --file Dockerfile . >/dev/null
  echo "built image $IMAGE"
fi

if [[ -n "$(docker ps --all --quiet --filter "name=^${CONTAINER}$")" ]]; then
  docker rm --force "$CONTAINER" >/dev/null
  echo "removed previous container $CONTAINER"
fi

docker volume create "$STATE_VOLUME" >/dev/null 2>&1 || true

# 宿主网络让数据库保持仅回环可达；服务监听地址由 BIND_ADDR 控制。
docker run --detach \
  --name "$CONTAINER" \
  --restart unless-stopped \
  --network host \
  --env-file "$SECRET_DIR/app.env" \
  --env METAWEAVE_HTTP_ADDR="${BIND_ADDR}:${PORT}" \
  --env METAWEAVE_DMS_BLOB_DIR="/var/lib/metaweave/blobs" \
  --env TMPDIR="/var/lib/metaweave/tmp" \
  --volume "${STATE_VOLUME}:/var/lib/metaweave" \
  "$IMAGE" >/dev/null

echo "waiting for /readyz on ${BIND_ADDR}:${PORT}"
for _ in $(seq 1 30); do
  if curl --silent --fail "http://127.0.0.1:${PORT}/readyz" >/dev/null; then
    echo "service ready"
    exit 0
  fi
  sleep 1
done

echo "service did not become ready" >&2
docker logs --tail 20 "$CONTAINER" >&2 || true
exit 1
