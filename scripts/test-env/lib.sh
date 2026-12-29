#!/usr/bin/env bash
# MetaWeave 测试环境运维公共函数（仅供 source，不直接执行）。
# 同时兼容 macOS 自带 bash 3.2 与 Linux bash 4/5；不依赖 jq/python/外部库。
# 安全边界：本文件不连接数据库、不执行破坏性命令；只做名称/URL 策略判定与辅助。

MW_PROTECTED_DATABASES="metaweave_demo metaweave_web_e2e"
MW_DENIED_PRODUCTION_DATABASES="postgres template0 template1 metaweave metaweave_prod metaweave_production"

mw_err() { printf '错误: %s\n' "$*" >&2; }
mw_warn() { printf '警告: %s\n' "$*" >&2; }

# 精确保护名单：演示数据与浏览器 E2E 基线库，默认禁止任何 reset。
mw_is_protected_db() {
  case "${1:-}" in
    metaweave_demo|metaweave_web_e2e) return 0 ;;
    *) return 1 ;;
  esac
}

mw_is_denied_production_db() {
  local denied db="${1:-}"
  for denied in $MW_DENIED_PRODUCTION_DATABASES; do
    if [[ "$db" == "$denied" ]]; then
      return 0
    fi
  done
  return 1
}

# 解析 postgres:// 或 postgresql:// URL 到 MW_URL_* 全局变量。
# 只接受显式 URL；不读取 PGDATABASE/PGHOST/PGSERVICE 等隐式默认。
# 数据库名只允许未编码的 [a-z_][a-z0-9_.-]*，拒绝 % 编码/斜杠/额外路径，避免同名绕过。
mw_parse_db_url() {
  local url="${1:-}" re port
  MW_URL_SCHEME=""
  MW_URL_USER=""
  MW_URL_PASSWORD=""
  MW_URL_HOST=""
  MW_URL_PORT=""
  MW_URL_DB=""
  MW_URL_QUERY=""
  MW_URL_OK=0

  re='^postgres(ql)?://([^/@?]+@)?(\[[0-9A-Fa-f:]+\]|[^/:@?]+)(:[0-9]+)?/([A-Za-z0-9_][A-Za-z0-9_.-]*)(\?[^#]*)?$'
  if [[ ! "$url" =~ $re ]]; then
    return 1
  fi

  MW_URL_SCHEME="postgres${BASH_REMATCH[1]:-}"
  local userinfo="${BASH_REMATCH[2]:-}"
  MW_URL_HOST="${BASH_REMATCH[3]:-}"
  port="${BASH_REMATCH[4]:-}"
  MW_URL_DB="${BASH_REMATCH[5]:-}"
  MW_URL_QUERY="${BASH_REMATCH[6]:-}"

  if [[ -n "$port" ]]; then
    port="${port#:}"
    if [[ ! "$port" =~ ^[1-9][0-9]{0,4}$ ]] || [ "$port" -gt 65535 ]; then
      return 1
    fi
    MW_URL_PORT="$port"
  else
    MW_URL_PORT="5432"
  fi

  userinfo="${userinfo%@}"
  if [[ "$userinfo" == *:* ]]; then
    MW_URL_USER="${userinfo%%:*}"
    MW_URL_PASSWORD="${userinfo#*:}"
  else
    MW_URL_USER="$userinfo"
  fi

  if [[ -z "$MW_URL_HOST" || -z "$MW_URL_DB" ]]; then
    return 1
  fi
  # URL 中的数据库名必须是合法未编码标识符（不允许前导/尾随点号）。
  if [[ ! "$MW_URL_DB" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]]; then
    return 1
  fi
  MW_URL_OK=1
  return 0
}

# 本机回环地址判断（URL 形态，IPv6 字面量带方括号）。
mw_is_local_url_host() {
  case "${1:-}" in
    127.0.0.1|localhost|"[::1]"|::1) return 0 ;;
    *) return 1 ;;
  esac
}

# 非回环主机默认拒绝；显式设置 METAWEAVE_TEST_ENV_ALLOW_NONLOCAL=1 才放行。
mw_require_local_url_host() {
  if mw_is_local_url_host "$MW_URL_HOST"; then
    return 0
  fi
  if [[ "${METAWEAVE_TEST_ENV_ALLOW_NONLOCAL:-0}" == "1" ]]; then
    mw_warn "已显式允许非本机数据库主机: $MW_URL_HOST"
    return 0
  fi
  mw_err "拒绝操作非本机数据库主机 '$MW_URL_HOST'（仅允许 127.0.0.1/localhost/[::1]；确需远程测试库请显式设置 METAWEAVE_TEST_ENV_ALLOW_NONLOCAL=1）"
  return 1
}

# 备份目标判定：只读操作，允许受保护演示/E2E 库与白名单后缀测试库；生产名一律拒绝。
# 输出：ALLOW_PROTECTED_READONLY | ALLOW_SUFFIX | DENY_INVALID_NAME | DENY_PRODUCTION | DENY_NOT_TEST_DB
mw_backup_target_decision() {
  local db="${1:-}" re suffix_re
  re='^[a-z][a-z0-9_]{0,62}$'
  if [[ ! "$db" =~ $re ]]; then
    echo "DENY_INVALID_NAME"
    return 1
  fi
  if mw_is_denied_production_db "$db"; then
    echo "DENY_PRODUCTION"
    return 1
  fi
  if mw_is_protected_db "$db"; then
    echo "ALLOW_PROTECTED_READONLY"
    return 0
  fi
  suffix_re='^[a-z][a-z0-9_]*_(test|e2e|dev)$'
  if [[ "$db" =~ $suffix_re ]]; then
    echo "ALLOW_SUFFIX"
    return 0
  fi
  echo "DENY_NOT_TEST_DB"
  return 1
}

# 重置权限判定（不连接数据库）：默认仅 *_test / *_e2e / *_dev；受保护的演示/E2E 库
# 仅当 --force-demo 时输出 ALLOW_FORCE_DEMO（调用方还必须校验环境变量确认）。
# 输出：ALLOW_SUFFIX | ALLOW_FORCE_DEMO | DENY_INVALID_NAME | DENY_PRODUCTION |
#       DENY_PROTECTED | DENY_NOT_TEST_DB
mw_reset_permission() {
  local db="${1:-}" force="${2:-0}" re suffix_re
  re='^[a-z][a-z0-9_]{0,62}$'
  if [[ ! "$db" =~ $re ]]; then
    echo "DENY_INVALID_NAME"
    return 1
  fi
  if mw_is_denied_production_db "$db"; then
    echo "DENY_PRODUCTION"
    return 1
  fi
  if mw_is_protected_db "$db"; then
    if [[ "$force" == "1" || "$force" == "--force-demo" ]]; then
      echo "ALLOW_FORCE_DEMO"
      return 0
    fi
    echo "DENY_PROTECTED"
    return 1
  fi
  suffix_re='^[a-z][a-z0-9_]*_(test|e2e|dev)$'
  if [[ "$db" =~ $suffix_re ]]; then
    echo "ALLOW_SUFFIX"
    return 0
  fi
  echo "DENY_NOT_TEST_DB"
  return 1
}

# --force-demo 的二次确认：环境变量必须精确等于目标库名，避免误授权另一受保护库。
mw_demo_confirmation_ok() {
  local db="${1:-}"
  [[ -n "$db" && "${METAWEAVE_RESET_CONFIRM_DEMO:-}" == "$db" ]]
}

# 若设置 METAWEAVE_PG_BIN，则将其置于 PATH 最前（用于指定 PostgreSQL 客户端版本目录）。
mw_apply_pg_bin() {
  if [[ -n "${METAWEAVE_PG_BIN:-}" ]]; then
    if [[ ! -d "$METAWEAVE_PG_BIN" ]]; then
      mw_err "METAWEAVE_PG_BIN 目录不存在: $METAWEAVE_PG_BIN"
      return 1
    fi
    PATH="$METAWEAVE_PG_BIN:$PATH"
    export PATH
  fi
  return 0
}

# 人类可读的字节数（仅用于日志/说明）。
mw_human_bytes() {
  local n="${1:-0}"
  if [ "$n" -ge 1048576 ] 2>/dev/null; then
    echo "$((n / 1048576)) MiB"
  elif [ "$n" -ge 1024 ] 2>/dev/null; then
    echo "$((n / 1024)) KiB"
  else
    echo "$n B"
  fi
}
