#!/usr/bin/env bash
# MetaWeave 可验证发布流水线入口。
# 用法：scripts/release/pipeline.sh <build|scan|keygen|sign|verify|promote|rollback|yank|status> [flags]
# 真实逻辑在 cmd/metaweave-release；本脚本只负责定位仓库、选择离线缓存并启动 CLI。
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)

# RELEASE_ROOT 是待发布源码仓库的根；默认是当前仓库，可指向一个干净的临时快照。
RELEASE_ROOT=${RELEASE_ROOT:-$ROOT}
case "$RELEASE_ROOT" in
  /*) ;;
  *) RELEASE_ROOT="$PWD/$RELEASE_ROOT" ;;
esac
export RELEASE_ROOT

# 默认发布仓库位于已被 .gitignore 忽略的 .tmp/releases；也可用 --out/RELEASE_STORE 覆盖。
if [[ -z "${RELEASE_STORE:-}" ]]; then
  RELEASE_STORE="$ROOT/.tmp/releases"
fi
export RELEASE_STORE

# 禁止自动下载 Go 工具链。
export GOTOOLCHAIN=${GOTOOLCHAIN:-local}

# Go 构建缓存：若调用方给定的缓存不可写（受限沙箱/只读 HOME），退回仓库内忽略目录。
ensure_gocache() {
  local candidate=${GOCACHE:-}
  if [[ -n "$candidate" ]]; then
    if mkdir -p "$candidate" 2>/dev/null; then
      local probe="$candidate/.metaweave-release-write-probe.$$"
      if ( : >"$probe" ) 2>/dev/null; then
        rm -f "$probe"
        return 0
      fi
    fi
  fi
  GOCACHE="$ROOT/.tmp/go-build"
  mkdir -p "$GOCACHE"
  export GOCACHE
}
ensure_gocache

# 本地开发缓存存在时优先使用，避免在受限环境写入只读的默认 GOPATH。
if [[ -z "${GOMODCACHE:-}" && -d "$ROOT/.tmp/gomod" ]]; then
  export GOMODCACHE="$ROOT/.tmp/gomod"
fi

BIN=${RELEASE_BIN:-$ROOT/.tmp/bin/metaweave-release}
if [[ -z "${RELEASE_BIN:-}" || ! -x "$BIN" ]]; then
  mkdir -p "$(dirname "$BIN")"
  (cd "$ROOT" && go build -o "$BIN" ./cmd/metaweave-release)
fi

exec "$BIN" "$@"
