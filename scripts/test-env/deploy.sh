#!/usr/bin/env bash
# MetaWeave 测试环境一键部署（宿主 systemd 默认形态）。
#
# 用法：
#   sudo bash deploy/test-env/../../scripts/test-env/deploy.sh [--with-postgres]
#   bash scripts/test-env/deploy.sh --dry-run [--with-postgres]   # 只打印计划，不改系统
#
# 选项：
#   --with-postgres  同时安装并启动仓库自带的专用 PostgreSQL 测试实例（127.0.0.1:55432，
#                    用户 postgres，socket /run/metaweave-pg）；需先准备
#                    /etc/metaweave/provision.env（由 provision.env.example 复制并填随机密码）。
#                    不带此选项时，默认复用测试机既有 PostgreSQL 服务；
#                    由 /etc/metaweave/metaweave.env 指定仅回环访问的独立测试库。
#   --dry-run        只打印将执行的步骤/命令并退出 0；macOS 上可安全预览。
#   -h, --help       帮助。
# 环境变量：
#   METAWEAVE_BINARY 预编译的 Linux metaweave 可执行文件；未设置时在临时目录 `go build`。
#   METAWEAVE_GO_BIN go 可执行文件（默认 go）。
#
# 安全说明：真实部署仅在 Linux + systemd + root 下执行；macOS 等非 systemd 主机
# 仅允许 --dry-run，否则明确提示不支持并退出 3，不执行任何命令。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
SYSTEMD_SRC="$REPO_ROOT/deploy/test-env/systemd"

WITH_POSTGRES=0
DRY_RUN=0
for arg in "$@"; do
  case "$arg" in
    --with-postgres) WITH_POSTGRES=1 ;;
    --dry-run) DRY_RUN=1 ;;
    -h|--help)
      sed -n '2,25p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      echo "错误: 未知选项 ${arg}（支持 --with-postgres / --dry-run / --help）" >&2
      exit 2
      ;;
  esac
done

log() { printf '[deploy] %s\n' "$*"; }

run() {
  if [[ "$DRY_RUN" == "1" ]]; then
    printf '[dry-run]'
    printf ' %q' "$@"
    printf '\n'
  else
    "$@"
  fi
}

PG_BIN_DIR="/usr/lib/postgresql/17/bin"
PG_DATA="/var/lib/metaweave-pg/data"
PG_SOCKET_DIR="/run/metaweave-pg"

for required in \
  "$SYSTEMD_SRC/metaweave.service" \
  "$SYSTEMD_SRC/metaweave-postgres.service" \
  "$SYSTEMD_SRC/metaweave-postgresql.conf" \
  "$SYSTEMD_SRC/metaweave-backup.service" \
  "$SYSTEMD_SRC/metaweave-backup.timer" \
  "$SYSTEMD_SRC/metaweave.tmpfiles.conf" \
  "$SYSTEMD_SRC/journald-metaweave.conf" \
  "$SYSTEMD_SRC/logrotate-metaweave" \
  "$SYSTEMD_SRC/metaweave.env.example" \
  "$SYSTEMD_SRC/backup.env.example" \
  "$SYSTEMD_SRC/provision.env.example" \
  "$REPO_ROOT/deploy/test-env/postgres-init/10-metaweave-roles.sh" \
  "$SCRIPT_DIR/backup.sh" "$SCRIPT_DIR/backup-scheduled.sh" "$SCRIPT_DIR/lib.sh" "$SCRIPT_DIR/smoke.sh"; do
  if [[ ! -f "$required" ]]; then
    echo "错误: 缺少部署源文件: $required" >&2
    exit 1
  fi
done

if [[ "$DRY_RUN" != "1" ]]; then
  if [[ "$(uname -s)" != "Linux" || ! -d /run/systemd/system ]]; then
    cat >&2 <<'EOF'
不支持：真实部署仅能在 Linux + systemd 主机执行（未检测到 Linux 且 /run/systemd/system）。
  本机不会执行任何修改；可先在开发机运行：
    bash scripts/test-env/deploy.sh --dry-run [--with-postgres]
  再在目标 Linux 部署机以 root 执行本脚本。
EOF
    exit 3
  fi
  if [[ "$EUID" -ne 0 ]]; then
    echo "错误: 真实部署需要 root 权限（请使用 sudo）；未执行任何修改。" >&2
    exit 2
  fi
fi

if [[ "$DRY_RUN" == "1" ]]; then
  log "干跑模式（--dry-run）：只打印计划，不写入文件、不创建用户、不调用 systemctl/go build。"
  log "仓库根: $REPO_ROOT"
  log "目标: Linux systemd；with-postgres=$WITH_POSTGRES"
fi

# 1. 专用非 root 用户。
if [[ "$DRY_RUN" == "1" ]] || ! getent group metaweave >/dev/null 2>&1; then
  run groupadd --system metaweave
fi
if [[ "$DRY_RUN" == "1" ]] || ! id -u metaweave >/dev/null 2>&1; then
  run useradd --system --gid metaweave --home-dir /var/lib/metaweave \
    --no-create-home --shell /usr/sbin/nologin metaweave
fi

# 2. 目录与权限（根因：服务只需写自有状态目录；/opt 与 /etc 保持 root 所有）。
run install -d -m 0755 -o root -g root \
  /opt/metaweave /opt/metaweave/bin /opt/metaweave/scripts /opt/metaweave/scripts/test-env \
  /opt/metaweave/deploy/test-env /opt/metaweave/deploy/test-env/postgres-init
run install -d -m 0750 -o root -g metaweave /etc/metaweave
run install -d -m 0750 -o root -g root /etc/systemd/journald.conf.d
run install -d -m 0750 -o metaweave -g metaweave \
  /var/lib/metaweave /var/lib/metaweave/blobs /var/log/metaweave \
  /var/backups/metaweave /var/backups/metaweave/reset
run install -d -m 0700 -o metaweave -g metaweave /var/lib/metaweave/tmp

# 3. 构建/安装二进制。
if [[ -n "${METAWEAVE_BINARY:-}" ]]; then
  if [[ "$DRY_RUN" != "1" && ! -x "$METAWEAVE_BINARY" ]]; then
    echo "错误: METAWEAVE_BINARY 不可执行: $METAWEAVE_BINARY" >&2
    exit 2
  fi
  run install -m 0755 -o root -g root "$METAWEAVE_BINARY" /opt/metaweave/bin/metaweave
else
  GO_BIN="${METAWEAVE_GO_BIN:-go}"
  GOARCH_VALUE="${GOARCH:-amd64}"
  if [[ "$DRY_RUN" == "1" ]]; then
    printf '[dry-run] (cd %q && CGO_ENABLED=0 GOOS=linux GOARCH=%q %q build -trimpath -ldflags="-s -w" -o <tmp>/metaweave ./cmd/metaweave)\n' \
      "$REPO_ROOT" "$GOARCH_VALUE" "$GO_BIN"
    printf '[dry-run] install -m 0755 -o root -g root <tmp>/metaweave /opt/metaweave/bin/metaweave\n'
  else
    if ! command -v "$GO_BIN" >/dev/null 2>&1; then
      echo "错误: 找不到 ${GO_BIN}；可设置 METAWEAVE_GO_BIN 或直接提供 METAWEAVE_BINARY" >&2
      exit 2
    fi
    BUILD_DIR="$(mktemp -d)"
    cleanup_build() { rm -rf -- "$BUILD_DIR"; }
    trap cleanup_build EXIT
    log "构建 linux/$GOARCH_VALUE 二进制"
    ( cd "$REPO_ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH_VALUE" "$GO_BIN" build \
        -trimpath -ldflags="-s -w" -o "$BUILD_DIR/metaweave" ./cmd/metaweave )
    install -m 0755 -o root -g root "$BUILD_DIR/metaweave" /opt/metaweave/bin/metaweave
    rm -rf -- "$BUILD_DIR"
    trap - EXIT
  fi
fi

# 4. 安装运维脚本（服务账号只读 /opt；备份以 metaweave 运行）。
for f in "$SCRIPT_DIR"/*.sh; do
  run install -m 0755 -o root -g root "$f" "/opt/metaweave/scripts/test-env/$(basename "$f")"
done
run install -m 0644 -o root -g root "$REPO_ROOT/deploy/test-env/postgres-init/10-metaweave-roles.sh" \
  /opt/metaweave/deploy/test-env/postgres-init/10-metaweave-roles.sh

# 5. 安装配置模板（只在目标不存在时安装，绝不覆盖已配置的生产/测试机密）。
install_template() {
  local src="$1" dst="$2" mode="$3" owner="$4" group="$5"
  if [[ -e "$dst" ]]; then
    log "保留既有配置: $dst"
    return 0
  fi
  run install -m "$mode" -o "$owner" -g "$group" "$src" "$dst"
}
install_template "$SYSTEMD_SRC/metaweave.env.example" /etc/metaweave/metaweave.env 0600 root root
install_template "$SYSTEMD_SRC/backup.env.example" /etc/metaweave/backup.env 0600 root root
install_template "$SYSTEMD_SRC/provision.env.example" /etc/metaweave/provision.env 0600 root root

run install -m 0644 -o root -g root "$SYSTEMD_SRC/metaweave.service" /etc/systemd/system/metaweave.service
run install -m 0644 -o root -g root "$SYSTEMD_SRC/metaweave-backup.service" /etc/systemd/system/metaweave-backup.service
run install -m 0644 -o root -g root "$SYSTEMD_SRC/metaweave-backup.timer" /etc/systemd/system/metaweave-backup.timer
run install -m 0644 -o root -g root "$SYSTEMD_SRC/journald-metaweave.conf" /etc/systemd/journald.conf.d/metaweave.conf
run install -m 0644 -o root -g root "$SYSTEMD_SRC/logrotate-metaweave" /etc/logrotate.d/metaweave
run install -m 0644 -o root -g root "$SYSTEMD_SRC/metaweave.tmpfiles.conf" /etc/tmpfiles.d/metaweave.conf
run systemd-tmpfiles --create /etc/tmpfiles.d/metaweave.conf

# 6. 密钥仍为占位符时中止启动（配置模板已安装，补齐后再重跑本脚本）。
if [[ "$DRY_RUN" == "1" ]]; then
  log "[dry-run] 将检查 /etc/metaweave/metaweave.env 是否仍含 CHANGE_ME_* 占位符；若含则中止启动并提示编辑。"
  if [[ "$WITH_POSTGRES" == "1" ]]; then
    log "[dry-run] 将检查 /etc/metaweave/provision.env 占位符并初始化专用 PostgreSQL。"
  fi
else
  if grep -q 'CHANGE_ME_' /etc/metaweave/metaweave.env; then
    cat >&2 <<'EOF'
错误: /etc/metaweave/metaweave.env 仍含 CHANGE_ME_* 占位符；已安装配置模板但未启动服务。
  请生成随机密码（例如 openssl rand -hex 24），替换占位符并确认测试库名后重新运行本脚本。
EOF
    exit 1
  fi
fi

# 7. 可选：专用 PostgreSQL 测试实例（与宿主机既有集群隔离，不改 5432）。
if [[ "$WITH_POSTGRES" == "1" ]]; then
  if [[ "$DRY_RUN" == "1" ]]; then
    log "[dry-run] 将安装 /etc/metaweave/postgresql.conf（0640 root:postgres，port=55432，仅 127.0.0.1）。"
    log "[dry-run] 将安装 metaweave-postgres.service；若数据目录为空则 initdb（postgres 用户、data-checksums、scram-sha-256）。"
    printf '[dry-run] runuser -u postgres -- %s/initdb -D %s --encoding=UTF8 --locale=C.UTF-8 --auth-local=peer --auth-host=scram-sha-256 --data-checksums\n' "$PG_BIN_DIR" "$PG_DATA"
    printf '[dry-run] systemctl enable --now metaweave-postgres.service\n'
    printf '[dry-run] 等待 %s/pg_isready -h %s -p 55432；随后以 postgres 用户通过 socket 执行 postgres-init/10-metaweave-roles.sh（需 provision.env 非占位符）。\n' "$PG_BIN_DIR" "$PG_SOCKET_DIR"
  else
    if grep -q 'CHANGE_ME_' /etc/metaweave/provision.env; then
      echo "错误: --with-postgres 需要先在 /etc/metaweave/provision.env 填写随机密码（当前仍为占位符）；未启动 PostgreSQL。" >&2
      exit 1
    fi
    if [[ ! -x "$PG_BIN_DIR/initdb" ]]; then
      echo "错误: 找不到 $PG_BIN_DIR/initdb；请安装 postgresql-17 或调整 deploy/test-env/systemd 与 deploy.sh 的 PG_BIN_DIR。" >&2
      exit 2
    fi
    install -m 0640 -o root -g postgres "$SYSTEMD_SRC/metaweave-postgresql.conf" /etc/metaweave/postgresql.conf
    install -m 0644 -o root -g root "$SYSTEMD_SRC/metaweave-postgres.service" /etc/systemd/system/metaweave-postgres.service
    install -d -m 0700 -o postgres -g postgres /var/lib/metaweave-pg "$PG_DATA"
    install -d -m 0750 -o postgres -g postgres /var/log/metaweave-pg "$PG_SOCKET_DIR"
    chown postgres:postgres "$PG_SOCKET_DIR"
    chmod 0750 "$PG_SOCKET_DIR"
    if [[ ! -s "$PG_DATA/PG_VERSION" ]]; then
      log "初始化专用 PostgreSQL 数据目录 $PG_DATA"
      runuser -u postgres -- "$PG_BIN_DIR/initdb" -D "$PG_DATA" --encoding=UTF8 --locale=C.UTF-8 \
        --auth-local=peer --auth-host=scram-sha-256 --data-checksums >/dev/null
    else
      log "复用已有专用 PostgreSQL 数据目录（未修改其数据）: $PG_DATA"
    fi
    systemctl daemon-reload
    systemctl enable --now metaweave-postgres.service
    READY=0
    for _ in $(seq 1 30); do
      if "$PG_BIN_DIR/pg_isready" -q -h "$PG_SOCKET_DIR" -p 55432; then
        READY=1
        break
      fi
      sleep 1
    done
    if [[ "$READY" != "1" ]]; then
      echo "错误: metaweave-postgres.service 未就绪；请查看 journalctl -u metaweave-postgres.service" >&2
      exit 1
    fi
    log "初始化角色与测试/演示数据库（幂等）"
    (
      set -a
      # shellcheck disable=SC1091
      . /etc/metaweave/provision.env
      set +a
      runuser -u postgres --preserve-environment -- bash /opt/metaweave/deploy/test-env/postgres-init/10-metaweave-roles.sh
    )
  fi
fi

# 8. 启动并验证主服务与备份定时器。
run systemctl daemon-reload
run systemctl restart systemd-journald
run systemctl enable metaweave.service
run systemctl enable --now metaweave-backup.timer
run systemctl restart metaweave.service

if [[ "$DRY_RUN" == "1" ]]; then
  log "[dry-run] 将等待 /readyz 通过并执行 smoke.sh http://127.0.0.1:8080"
  log "[dry-run] 将输出 systemctl status / logs / backup 命令提示"
  log "干跑完成：未对系统做任何修改。"
  exit 0
fi

log "等待 /readyz"
SMOKE_OK=0
for _ in $(seq 1 30); do
  if bash "$SCRIPT_DIR/smoke.sh" "http://127.0.0.1:8080" >/dev/null 2>&1; then
    SMOKE_OK=1
    break
  fi
  sleep 1
done
if [[ "$SMOKE_OK" != "1" ]]; then
  echo "错误: 服务未在 30s 内通过健康检查；诊断：journalctl -u metaweave.service -n 80 --no-pager" >&2
  exit 1
fi

cat <<'EOF'
部署完成。后续常用命令：
  systemctl status metaweave.service --no-pager
  journalctl -u metaweave.service -n 100 --no-pager
  bash /opt/metaweave/scripts/test-env/smoke.sh http://127.0.0.1:8080
  systemctl list-timers metaweave-backup.timer
首次部署如尚未建表，请使用迁移账号连接串执行 `/opt/metaweave/bin/metaweave migrate` 后再验证业务。
EOF
