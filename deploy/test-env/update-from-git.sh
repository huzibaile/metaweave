#!/usr/bin/env bash
# 从 GitHub 拉取最新代码并在测试服务器上完成构建、迁移与部署。
#
# 首次运行会克隆仓库；之后每次运行 fetch + reset --hard 到 origin 分支，
# 保证服务器工作区与 GitHub 一致（服务器上不要直接改代码）。
#
# 环境变量：
#   APP_DIR     服务器仓库目录，默认 $HOME/metaweave/app
#   REPO_URL    仓库地址，默认 https://github.com/huzibaile/metaweave.git
#   BRANCH      分支，默认 main
#   BIND_ADDR   服务监听地址，默认 127.0.0.1；公网访问传 0.0.0.0
#   SECRET_DIR  密钥目录，默认 $HOME/metaweave/secrets
set -euo pipefail

APP_DIR="${APP_DIR:-$HOME/metaweave/app}"
REPO_URL="${REPO_URL:-https://github.com/huzibaile/metaweave.git}"
BRANCH="${BRANCH:-main}"
BIND_ADDR="${BIND_ADDR:-127.0.0.1}"
SECRET_DIR="${SECRET_DIR:-$HOME/metaweave/secrets}"

if [[ ! -d "$APP_DIR/.git" ]]; then
  echo "cloning $REPO_URL into $APP_DIR"
  git clone --branch "$BRANCH" --depth 1 "$REPO_URL" "$APP_DIR"
else
  echo "updating $APP_DIR to origin/$BRANCH"
  git -C "$APP_DIR" fetch --depth 1 origin "$BRANCH"
  git -C "$APP_DIR" checkout --force "$BRANCH"
  git -C "$APP_DIR" reset --hard "origin/$BRANCH"
fi

cd "$APP_DIR"

IMAGE="${IMAGE:-metaweave:test}"

# 先构建镜像，再用迁移专用账号执行迁移，最后启动新版本服务。
docker build --tag "$IMAGE" --file Dockerfile .
docker run --rm --network host \
  --env-file "$SECRET_DIR/migrate.env" \
  "$IMAGE" migrate

BIND_ADDR="$BIND_ADDR" SECRET_DIR="$SECRET_DIR" IMAGE="$IMAGE" \
  bash deploy/test-env/deploy-service.sh

echo "deployed $(git -C "$APP_DIR" log --oneline -1)"
