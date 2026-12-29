#!/usr/bin/env bash
# 生成 Ed25519 发布密钥对到仓库之外的目录（权限 0700；私钥 0600，公钥 0644）。
# 用法：scripts/release/keygen.sh <仓库外目录>
# 也支持 RELEASE_KEY_DIR；私钥丢失无法恢复，生产环境请改用 KMS/HSM 托管。
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
DIR=${1:-${RELEASE_KEY_DIR:-}}
if [[ -z "$DIR" ]]; then
  echo "usage: scripts/release/keygen.sh <directory outside the repository> (or set RELEASE_KEY_DIR)" >&2
  exit 2
fi
case "$DIR" in
  /*) ;;
  *) DIR="$PWD/$DIR" ;;
esac

RELEASE_ROOT=${RELEASE_ROOT:-$ROOT}
RELEASE_ROOT="$RELEASE_ROOT" exec "$ROOT/scripts/release/pipeline.sh" keygen --out "$DIR"
