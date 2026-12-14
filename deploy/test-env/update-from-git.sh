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
#   METAWEAVE_BUILD_MODE
#               构建方式：docker（默认，容器内构建）或 native（宿主机 Go 构建，
#               仅需 scratch 镜像，适合无法拉取 golang 基础镜像的服务器）
set -euo pipefail

APP_DIR="${APP_DIR:-$HOME/metaweave/app}"
REPO_URL="${REPO_URL:-https://github.com/huzibaile/metaweave.git}"
BRANCH="${BRANCH:-main}"
BIND_ADDR="${BIND_ADDR:-127.0.0.1}"
SECRET_DIR="${SECRET_DIR:-$HOME/metaweave/secrets}"

BEFORE_REV="$(git -C "$APP_DIR" rev-parse HEAD 2>/dev/null || true)"

if [[ ! -d "$APP_DIR/.git" ]]; then
  echo "cloning $REPO_URL into $APP_DIR"
  git clone --branch "$BRANCH" --depth 1 "$REPO_URL" "$APP_DIR"
else
  echo "updating $APP_DIR to origin/$BRANCH"
  # 国内到 GitHub 的 HTTPS 偶发中断（GnuTLS recv error），重试几次。
  fetched=0
  for attempt in 1 2 3 4 5; do
    if git -C "$APP_DIR" -c http.version=HTTP/1.1 fetch --depth 1 origin "$BRANCH"; then
      fetched=1
      break
    fi
    echo "fetch attempt $attempt failed, retrying in $((attempt * 5))s"
    sleep $((attempt * 5))
  done
  if [[ "$fetched" != "1" ]]; then
    echo "fetch failed after 5 attempts" >&2
    exit 1
  fi
  git -C "$APP_DIR" checkout --force "$BRANCH"
  git -C "$APP_DIR" reset --hard "origin/$BRANCH"
fi

cd "$APP_DIR"

# 本脚本会随仓库更新；若本次运行期间脚本自身被 reset 覆盖，重新执行新版本，
# 避免 bash 按旧文件偏移继续读到错位的命令。
AFTER_REV="$(git rev-parse HEAD)"
if [[ -n "$BEFORE_REV" && "$BEFORE_REV" != "$AFTER_REV" ]]; then
  echo "deploy script updated ($BEFORE_REV -> $AFTER_REV), re-executing"
  exec bash "$APP_DIR/deploy/test-env/update-from-git.sh" "$@"
fi

IMAGE="${IMAGE:-metaweave:test}"

# 先构建镜像，再用迁移专用账号执行迁移，最后启动新版本服务。
BUILD_MODE="${METAWEAVE_BUILD_MODE:-docker}"
if [[ "$BUILD_MODE" == "native" ]]; then
  # 宿主机已安装 Go 时直接产出 linux/amd64 静态二进制，再用 scratch 镜像打包，
  # 避免依赖 Docker Hub 的 golang 基础镜像。
  GO_BIN="${METAWEAVE_GO_BIN:-go}"
  CTX="$APP_DIR/.native-context"
  rm -rf "$CTX" && mkdir -p "$CTX"
  APP_VERSION="$(git -C "$APP_DIR" describe --tags --always --dirty 2>/dev/null || echo dev)"
  echo "building binary with $GO_BIN (native mode, version $APP_VERSION)"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOPROXY="${METAWEAVE_GOPROXY:-https://goproxy.cn,direct}" \
    "$GO_BIN" build -trimpath -ldflags="-s -w -X main.version=$APP_VERSION" -o "$CTX/metaweave" ./cmd/metaweave
  docker build --tag "$IMAGE" --file deploy/test-env/Dockerfile "$CTX"
else
  # 国内网络默认走镜像源；可用环境变量覆盖。
  GO_IMAGE="${METAWEAVE_GO_IMAGE:-golang:1.27.5-bookworm}"
  GOPROXY="${METAWEAVE_GOPROXY:-https://goproxy.cn,direct}"
  docker build --tag "$IMAGE" --file Dockerfile \
    --build-arg "GO_IMAGE=$GO_IMAGE" \
    --build-arg "GOPROXY=$GOPROXY" .
fi
docker run --rm --network host \
  --env-file "$SECRET_DIR/migrate.env" \
  "$IMAGE" migrate

# 迁移只建平台表；运行时角色还需要读写、REFERENCES 与建业务表的权限，
# 否则包安装会因权限不足失败。
bash deploy/test-env/grant-app-role.sh

BIND_ADDR="$BIND_ADDR" SECRET_DIR="$SECRET_DIR" IMAGE="$IMAGE" SKIP_BUILD=1 \
  bash deploy/test-env/deploy-service.sh

echo "deployed $(git -C "$APP_DIR" log --oneline -1)"
