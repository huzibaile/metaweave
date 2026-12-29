#!/usr/bin/env bash
# MetaWeave 测试环境 systemd 单元运维入口（status / logs / restart）。
#
# 设计原则：
#   - 只面向 systemd 单元 metaweave.service；不直接操作数据库、不自动 sudo。
#   - 非 systemd 宿主（如 macOS 开发机）明确提示不支持并以 3 退出，不执行任何变更。
#   - status/logs 只读；restart 需 root 或已授权的 polkit 会话。
# 用法：
#   manage.sh status | logs [行数] | restart
# 环境变量：METAWEAVE_UNIT（默认 metaweave.service）
set -uo pipefail

UNIT="${METAWEAVE_UNIT:-metaweave.service}"
ACTION="${1:-}"
shift || true

usage() {
  cat <<'USAGE'
用法: manage.sh <status|logs [行数]|restart>
  status          只读查看 metaweave.service 运行状态（systemctl status）
  logs [N]        只读查看最近 N 行日志（默认 100，journalctl -u）
  restart         重启 metaweave.service（需要 root 权限）
环境变量: METAWEAVE_UNIT=metaweave.service
说明: 在无 systemd 的系统（如 macOS）上只打印“不支持”并以 3 退出，不做任何修改。
USAGE
}

case "$ACTION" in
  -h|--help|"")
    usage
    if [[ -z "$ACTION" ]]; then
      exit 2
    fi
    exit 0
    ;;
  status|logs|restart) ;;
  *)
    echo "不支持的操作: $ACTION" >&2
    usage >&2
    exit 2
    ;;
esac

# 不依赖 systemctl 是否存在来判断，避免在容器/开发机误触发；检查 PID 1 的 systemd 运行目录。
if [[ ! -d /run/systemd/system ]] || ! command -v systemctl >/dev/null 2>&1; then
  cat <<EOF
不支持：当前主机未运行 systemd（未检测到 /run/systemd/system 或 systemctl）。
  请求的操作: ${ACTION}（单元 ${UNIT}）
  本脚本只读告知，不会调用 systemctl，也不会尝试启动/停止/重启任何服务。
  请在 systemd 托管的 Linux 部署机（Ubuntu 22.04+/Debian 12+）上执行：
    systemctl status $UNIT --no-pager
    journalctl -u $UNIT -n 100 --no-pager
    sudo systemctl restart $UNIT
EOF
  exit 3
fi

case "$ACTION" in
  status)
    exec systemctl status "$UNIT" --no-pager
    ;;
  logs)
    LINES="${1:-100}"
    if [[ ! "$LINES" =~ ^[1-9][0-9]{0,4}$ ]]; then
      echo "错误: 日志行数必须是 1..99999 的整数: $LINES" >&2
      exit 2
    fi
    if ! command -v journalctl >/dev/null 2>&1; then
      echo "错误: 找不到 journalctl" >&2
      exit 2
    fi
    exec journalctl -u "$UNIT" -n "$LINES" --no-pager
    ;;
  restart)
    if [[ "$EUID" -ne 0 ]]; then
      echo "错误: restart 需要 root 权限（例如 sudo $0 restart）；未执行任何操作。" >&2
      exit 2
    fi
    exec systemctl restart "$UNIT"
    ;;
esac
