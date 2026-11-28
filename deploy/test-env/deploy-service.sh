#!/usr/bin/env bash
# Deploy the MetaWeave service container on the test server.
#
# Expects, in the working directory: ./metaweave (linux binary) and ./Dockerfile.
# Secrets are read from $SECRET_DIR/app.env (0600), created by provision-postgres.sh.
set -euo pipefail

CONTAINER="${CONTAINER:-metaweave}"
IMAGE="${IMAGE:-metaweave:test}"
STATE_VOLUME="${STATE_VOLUME:-metaweave-state}"
SECRET_DIR="${SECRET_DIR:-$HOME/metaweave/secrets}"
PORT="${PORT:-8080}"

if [[ ! -x ./metaweave ]]; then
  echo "missing ./metaweave binary in $(pwd)" >&2
  exit 1
fi
if [[ ! -s "$SECRET_DIR/app.env" ]]; then
  echo "missing $SECRET_DIR/app.env; run provision-postgres.sh first" >&2
  exit 1
fi

docker build --tag "$IMAGE" --file Dockerfile . >/dev/null
echo "built image $IMAGE"

if [[ -n "$(docker ps --all --quiet --filter "name=^${CONTAINER}$")" ]]; then
  docker rm --force "$CONTAINER" >/dev/null
  echo "removed previous container $CONTAINER"
fi

docker volume create "$STATE_VOLUME" >/dev/null 2>&1 || true

# Host networking keeps the loopback-only database reachable without exposing ports.
docker run --detach \
  --name "$CONTAINER" \
  --restart unless-stopped \
  --network host \
  --env-file "$SECRET_DIR/app.env" \
  --env METAWEAVE_HTTP_ADDR="127.0.0.1:${PORT}" \
  --volume "${STATE_VOLUME}:/var/lib/metaweave" \
  "$IMAGE" >/dev/null

echo "waiting for /readyz on 127.0.0.1:${PORT}"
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
