#!/usr/bin/env bash
# 只读查看 MetaWeave 托管测试环境主体服务状态；等价于 manage.sh status。
# 在 macOS 等无 systemd 环境会明确打印不支持并返回 3，不执行任何变更。
set -uo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec "$SCRIPT_DIR/manage.sh" status "$@"
