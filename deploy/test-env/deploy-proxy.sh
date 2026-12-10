#!/usr/bin/env bash
# 为 MetaWeave 测试环境启动 Nginx 反向代理：HTTPS + Basic Auth。
#
# 后端仍只监听 127.0.0.1:8080，公网只暴露代理的 80/443。
# 首次运行会生成：
#   $SECRET_DIR/proxy.password   Basic Auth 密码（0600）
#   $SECRET_DIR/htpasswd         用户文件（0600）
#   $SECRET_DIR/tls/{cert,key}.pem  自签名证书（未提供 DOMAIN 时）
#
# 环境变量：
#   DOMAIN        公网域名；提供且存在证书时使用该域名，否则自签名
#   PROXY_USER    Basic Auth 用户名，默认 metaweave
#   SECRET_DIR    密钥目录，默认 $HOME/metaweave/secrets
#   HTTP_PORT     默认 80
#   HTTPS_PORT    默认 443
set -euo pipefail

CONTAINER="${CONTAINER:-metaweave-proxy}"
IMAGE="${METAWEAVE_NGINX_IMAGE:-${IMAGE:-nginx:stable-alpine}}"
SECRET_DIR="${SECRET_DIR:-$HOME/metaweave/secrets}"
PROXY_USER="${PROXY_USER:-metaweave}"
DOMAIN="${DOMAIN:-}"
HTTP_PORT="${HTTP_PORT:-80}"
HTTPS_PORT="${HTTPS_PORT:-443}"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CONF_FILE="$SCRIPT_DIR/nginx/metaweave.conf"

AUTH_DIR="$SECRET_DIR/auth"
TLS_DIR="$SECRET_DIR/tls"
mkdir -p "$AUTH_DIR" "$TLS_DIR"
# nginx 以非 root 用户运行 worker，需要能进入目录并读取 htpasswd；
# 私钥仍只允许 root（master 进程）读取。
chmod 711 "$SECRET_DIR"
chmod 755 "$AUTH_DIR" "$TLS_DIR"

if [[ ! -s "$SECRET_DIR/proxy.password" ]]; then
  openssl rand -base64 24 | tr -d '/+=' > "$SECRET_DIR/proxy.password"
  chmod 600 "$SECRET_DIR/proxy.password"
  echo "generated $SECRET_DIR/proxy.password"
fi
PROXY_PASSWORD="$(cat "$SECRET_DIR/proxy.password")"

# 用宿主机 openssl 生成 apr1 哈希，避免依赖 httpd 镜像。
printf '%s:%s\n' "$PROXY_USER" "$(openssl passwd -apr1 "$PROXY_PASSWORD")" > "$AUTH_DIR/htpasswd"
chmod 644 "$AUTH_DIR/htpasswd"

if [[ ! -s "$TLS_DIR/cert.pem" || ! -s "$TLS_DIR/key.pem" ]]; then
  SUBJECT_CN="${DOMAIN:-metaweave.local}"
  SAN="DNS:${SUBJECT_CN}"
  if [[ "$SUBJECT_CN" =~ ^[0-9]+(\.[0-9]+){3}$ ]]; then
    SAN="IP:${SUBJECT_CN}"
  fi
  openssl req -x509 -nodes -newkey rsa:2048 -days 365 \
    -keyout "$TLS_DIR/key.pem" -out "$TLS_DIR/cert.pem" \
    -subj "/CN=${SUBJECT_CN}" -addext "subjectAltName=${SAN}" >/dev/null 2>&1
  chmod 600 "$TLS_DIR/key.pem"
  chmod 644 "$TLS_DIR/cert.pem"
  echo "generated self-signed certificate for ${SUBJECT_CN}"
fi

if [[ -n "$(docker ps --all --quiet --filter "name=^${CONTAINER}$")" ]]; then
  docker rm --force "$CONTAINER" >/dev/null
  echo "removed previous container $CONTAINER"
fi

docker run --detach \
  --name "$CONTAINER" \
  --restart unless-stopped \
  --network host \
  --volume "$CONF_FILE:/etc/nginx/conf.d/default.conf:ro" \
  --volume "$AUTH_DIR:/etc/nginx/auth:ro" \
  --volume "$TLS_DIR:/etc/nginx/tls:ro" \
  "$IMAGE" >/dev/null

echo "waiting for HTTPS proxy on 127.0.0.1:${HTTPS_PORT}"
for _ in $(seq 1 30); do
  if curl --silent --fail --insecure --user "${PROXY_USER}:${PROXY_PASSWORD}" \
    "https://127.0.0.1:${HTTPS_PORT}/readyz" >/dev/null; then
    echo "proxy ready"
    echo "用户名: ${PROXY_USER}；密码文件: $SECRET_DIR/proxy.password"
    exit 0
  fi
  sleep 1
done

echo "proxy did not become ready" >&2
docker logs --tail 20 "$CONTAINER" >&2 || true
exit 1
