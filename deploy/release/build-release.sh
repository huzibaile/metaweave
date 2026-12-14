#!/usr/bin/env bash
# 构建不可变离线制品：Linux 二进制 + 迁移 + 运维脚本，
# 附带 SHA-256 校验和与发布清单（release manifest）。
# 用法：build-release.sh <版本号> [goos] [goarch]
set -euo pipefail

VERSION=${1:?用法：build-release.sh <版本号> [goos] [goarch]}
GOOS=${2:-linux}
GOARCH=${3:-amd64}

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
DIST="$ROOT/dist"
NAME="metaweave-$VERSION-$GOOS-$GOARCH"
STAGE=$(mktemp -d)
trap 'rm -rf "$STAGE"' EXIT
# 受限环境默认缓存目录不可写时，退回仓库内缓存。
export GOCACHE=${GOCACHE:-$ROOT/.cache/go-build}

mkdir -p "$STAGE/$NAME/bin" "$STAGE/$NAME/migrations" "$STAGE/$NAME/scripts" "$DIST"

echo "构建二进制：$GOOS/$GOARCH ……"
(cd "$ROOT" && CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
  go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$VERSION" \
  -o "$STAGE/$NAME/bin/metaweave" ./cmd/metaweave)

(cd "$ROOT" && go run ./cmd/metaweave-sbom -o "$STAGE/$NAME/sbom.cdx.json" -version "$VERSION")

cp "$ROOT"/migrations/*.sql "$STAGE/$NAME/migrations/"
for script in backup.sh restore.sh grant-app-role.sh provision-postgres.sh; do
  cp "$ROOT/deploy/test-env/$script" "$STAGE/$NAME/scripts/"
done
chmod +x "$STAGE/$NAME/bin/metaweave" "$STAGE/$NAME/scripts/"*.sh

COMMIT=$(cd "$ROOT" && git rev-parse --verify HEAD 2>/dev/null || echo unknown)
BUILD_TIME=$(date -u +%Y-%m-%dT%H:%M:%SZ)
GO_VERSION=$(go version | awk '{print $3}')

cat > "$STAGE/$NAME/README-RELEASE.txt" <<EOF
MetaWeave 离线制品 ${VERSION}（${GOOS}/${GOARCH}）

内容：
  bin/metaweave             Linux 可执行文件（已 strip 符号）
  migrations/*.sql          数据库迁移（goose）
  sbom.cdx.json             CycloneDX 1.5 软件物料清单
  scripts/                  备份、恢复与数据库账号脚本

运行：
  METAWEAVE_DATABASE_URL=... bin/metaweave migrate
  METAWEAVE_DATABASE_URL=... METAWEAVE_HTTP_ADDR=127.0.0.1:8080 bin/metaweave serve

校验：
  sha256sum -c metaweave-$VERSION-$GOOS-$GOARCH.tar.gz.sha256

注意：制品不包含任何环境配置或密钥；配置必须由目标环境注入。
EOF

cat > "$STAGE/$NAME/release-manifest.json" <<EOF
{
  "name": "metaweave",
  "version": "$VERSION",
  "goos": "$GOOS",
  "goarch": "$GOARCH",
  "commit": "$COMMIT",
  "go": "$GO_VERSION",
  "built_at": "$BUILD_TIME",
  "binary_sha256": "$(sha256sum "$STAGE/$NAME/bin/metaweave" | cut -d' ' -f1)",
  "sbom_sha256": "$(sha256sum "$STAGE/$NAME/sbom.cdx.json" | cut -d' ' -f1)"
}
EOF

echo "打包：$DIST/$NAME.tar.gz"
tar -C "$STAGE" -czf "$DIST/$NAME.tar.gz" "$NAME"

# 校验和用于跨环境晋升；目标环境只验证摘要，不重新构建。
(cd "$DIST" && sha256sum "$NAME.tar.gz" > "$NAME.tar.gz.sha256")
cp "$STAGE/$NAME/release-manifest.json" "$DIST/$NAME.manifest.json"

echo "校验制品内容 ……"
tar -tzf "$DIST/$NAME.tar.gz" | grep -q "$NAME/bin/metaweave"
tar -tzf "$DIST/$NAME.tar.gz" | grep -q "$NAME/migrations/000001_bootstrap.sql"
tar -tzf "$DIST/$NAME.tar.gz" | grep -q "$NAME/sbom.cdx.json"
(cd "$DIST" && sha256sum -c "$NAME.tar.gz.sha256" >/dev/null)

echo "制品完成："
echo "  $DIST/$NAME.tar.gz"
echo "  $DIST/$NAME.tar.gz.sha256"
echo "  $DIST/$NAME.manifest.json"
cat "$DIST/$NAME.manifest.json"
