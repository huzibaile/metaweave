#!/usr/bin/env bash
# DEF-023 测试环境静态自检（macOS 可执行；不依赖 docker / systemctl / 运行中的数据库）。
# 覆盖：bash 语法、systemd 资源/加固/日志/备份字段、PostgreSQL 配置、env 示例秘密占位、
#       Compose YAML 语法与关键语义、Dockerfile.hosted 非 root、危险数据库名保护策略单元测试。
# 退出码：0 全部通过；1 存在失败。
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
PASS=0
FAIL=0

pass() { PASS=$((PASS + 1)); printf 'PASS %s\n' "$1"; }
fail() { FAIL=$((FAIL + 1)); printf 'FAIL %s\n' "$1" >&2; }

assert_fixed() {
  local desc="$1" file="$2" pattern="$3"
  if grep -Fq -- "$pattern" "$file" 2>/dev/null; then
    pass "$desc"
  else
    fail "$desc (缺少固定文本: $pattern)"
  fi
}
assert_regex() {
  local desc="$1" file="$2" pattern="$3"
  if grep -Eq -- "$pattern" "$file" 2>/dev/null; then
    pass "$desc"
  else
    fail "$desc (缺少模式: $pattern)"
  fi
}
assert_absent_fixed() {
  local desc="$1" file="$2" pattern="$3"
  if grep -Fq -- "$pattern" "$file" 2>/dev/null; then
    fail "$desc (出现禁止文本: $pattern)"
  else
    pass "$desc"
  fi
}

# ---------- 1. 必需文件存在 ----------
REQUIRED_FILES="
deploy/test-env/systemd/metaweave.service
deploy/test-env/systemd/metaweave-postgres.service
deploy/test-env/systemd/metaweave-postgresql.conf
deploy/test-env/systemd/metaweave-backup.service
deploy/test-env/systemd/metaweave-backup.timer
deploy/test-env/systemd/metaweave.tmpfiles.conf
deploy/test-env/systemd/logrotate-metaweave
deploy/test-env/systemd/journald-metaweave.conf
deploy/test-env/systemd/metaweave.env.example
deploy/test-env/systemd/backup.env.example
deploy/test-env/systemd/provision.env.example
deploy/test-env/docker-compose.yml
deploy/test-env/docker-compose.env.example
deploy/test-env/Dockerfile.hosted
deploy/test-env/docker-postgres-init/10-metaweave-roles.sh
deploy/test-env/postgres-init/10-metaweave-roles.sh
scripts/test-env/lib.sh
scripts/test-env/backup.sh
scripts/test-env/backup-scheduled.sh
scripts/test-env/reset.sh
scripts/test-env/manage.sh
scripts/test-env/status.sh
scripts/test-env/logs.sh
scripts/test-env/smoke.sh
scripts/test-env/deploy.sh
scripts/test-env/check.sh
scripts/test-env/test.sh
"
for rel in $REQUIRED_FILES; do
  if [[ -s "$ROOT/$rel" ]]; then
    pass "文件存在且非空: $rel"
  else
    fail "缺少文件或为空: $rel"
  fi
done

# ---------- 2. bash -n 所有脚本 ----------
for f in "$ROOT"/scripts/test-env/*.sh "$ROOT"/deploy/test-env/postgres-init/*.sh "$ROOT"/deploy/test-env/docker-postgres-init/*.sh; do
  rel="${f#$ROOT/}"
  if bash -n "$f" 2>/dev/null; then
    pass "bash -n $rel"
  else
    fail "bash -n $rel"
  fi
done

# 关键可执行脚本具有执行位。
for rel in scripts/test-env/check.sh scripts/test-env/test.sh scripts/test-env/backup.sh \
  scripts/test-env/backup-scheduled.sh scripts/test-env/reset.sh scripts/test-env/manage.sh \
  scripts/test-env/status.sh scripts/test-env/logs.sh scripts/test-env/smoke.sh scripts/test-env/deploy.sh; do
  if [[ -x "$ROOT/$rel" ]]; then
    pass "可执行位: $rel"
  else
    fail "缺少可执行位: $rel"
  fi
done

# ---------- 3. systemd 单元断言 ----------
UNIT="$ROOT/deploy/test-env/systemd/metaweave.service"
assert_fixed "unit: 非 root 专用用户 metaweave" "$UNIT" "User=metaweave"
assert_fixed "unit: 专用组 metaweave" "$UNIT" "Group=metaweave"
assert_absent_fixed "unit: 不以 root 运行" "$UNIT" "User=root"
assert_fixed "unit: WorkingDirectory=/var/lib/metaweave" "$UNIT" "WorkingDirectory=/var/lib/metaweave"
assert_fixed "unit: EnvironmentFile=/etc/metaweave/metaweave.env" "$UNIT" "EnvironmentFile=/etc/metaweave/metaweave.env"
assert_fixed "unit: ExecStart=/opt/metaweave/bin/metaweave serve" "$UNIT" "ExecStart=/opt/metaweave/bin/metaweave serve"
assert_fixed "unit: MemoryMax=1G" "$UNIT" "MemoryMax=1G"
assert_fixed "unit: MemoryHigh=768M" "$UNIT" "MemoryHigh=768M"
assert_fixed "unit: MemorySwapMax=0" "$UNIT" "MemorySwapMax=0"
assert_fixed "unit: MemoryAccounting=true" "$UNIT" "MemoryAccounting=true"
assert_fixed "unit: CPUQuota=150%" "$UNIT" "CPUQuota=150%"
assert_fixed "unit: CPUAccounting=true" "$UNIT" "CPUAccounting=true"
assert_fixed "unit: TasksMax=256" "$UNIT" "TasksMax=256"
assert_fixed "unit: LimitNOFILE=4096" "$UNIT" "LimitNOFILE=4096"
assert_fixed "unit: Restart=on-failure" "$UNIT" "Restart=on-failure"
assert_fixed "unit: RestartSec=5s" "$UNIT" "RestartSec=5s"
assert_fixed "unit: StartLimitIntervalSec=60s" "$UNIT" "StartLimitIntervalSec=60s"
assert_fixed "unit: StartLimitBurst=5" "$UNIT" "StartLimitBurst=5"
assert_fixed "unit: TimeoutStopSec=30s" "$UNIT" "TimeoutStopSec=30s"
assert_fixed "unit: KillSignal=SIGTERM" "$UNIT" "KillSignal=SIGTERM"
assert_fixed "unit: KillMode=mixed" "$UNIT" "KillMode=mixed"
assert_fixed "unit: 日志写 journald" "$UNIT" "StandardOutput=journal"
assert_fixed "unit: 错误写 journald" "$UNIT" "StandardError=journal"
assert_fixed "unit: 单元级日志限速窗口" "$UNIT" "LogRateLimitIntervalSec=30s"
assert_fixed "unit: 单元级日志限速突发" "$UNIT" "LogRateLimitBurst=1000"
assert_fixed "unit: NoNewPrivileges=true" "$UNIT" "NoNewPrivileges=true"
assert_fixed "unit: 清空 capabilities" "$UNIT" "CapabilityBoundingSet="
assert_fixed "unit: ProtectSystem=strict" "$UNIT" "ProtectSystem=strict"
assert_fixed "unit: ProtectHome=true" "$UNIT" "ProtectHome=true"
assert_fixed "unit: PrivateTmp=true" "$UNIT" "PrivateTmp=true"
assert_fixed "unit: 受限地址族" "$UNIT" "RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX"
assert_fixed "unit: 仅允许写状态与日志目录" "$UNIT" "ReadWritePaths=/var/lib/metaweave /var/log/metaweave"
assert_absent_fixed "unit: 不包含 :latest 之类上游镜像" "$UNIT" "docker"
assert_regex "unit: 安装段 WantedBy=multi-user.target" "$UNIT" '^WantedBy=multi-user\.target$'

PG_UNIT="$ROOT/deploy/test-env/systemd/metaweave-postgres.service"
assert_fixed "pg-unit: 以 postgres 运行" "$PG_UNIT" "User=postgres"
assert_fixed "pg-unit: 补充组 metaweave 以穿过 0750 的 /etc/metaweave 读取 postgresql.conf" "$PG_UNIT" "SupplementaryGroups=metaweave"
assert_fixed "pg-unit: 版本化 postgres 可执行文件" "$PG_UNIT" "ExecStart=/usr/lib/postgresql/17/bin/postgres -D /var/lib/metaweave-pg/data -c config_file=/etc/metaweave/postgresql.conf"
assert_fixed "pg-unit: KillSignal=SIGINT" "$PG_UNIT" "KillSignal=SIGINT"
assert_fixed "pg-unit: TimeoutStopSec=60s" "$PG_UNIT" "TimeoutStopSec=60s"
assert_fixed "pg-unit: Restart=on-failure" "$PG_UNIT" "Restart=on-failure"
assert_fixed "pg-unit: RestartSec=5s" "$PG_UNIT" "RestartSec=5s"
assert_fixed "pg-unit: MemoryMax=1536M" "$PG_UNIT" "MemoryMax=1536M"
assert_fixed "pg-unit: MemoryHigh=1G" "$PG_UNIT" "MemoryHigh=1G"
assert_fixed "pg-unit: CPUQuota=150%" "$PG_UNIT" "CPUQuota=150%"
assert_fixed "pg-unit: TasksMax=256" "$PG_UNIT" "TasksMax=256"
assert_fixed "pg-unit: NoNewPrivileges=true" "$PG_UNIT" "NoNewPrivileges=true"
assert_fixed "pg-unit: ProtectSystem=strict" "$PG_UNIT" "ProtectSystem=strict"
assert_fixed "pg-unit: 仅写专用数据/日志/run 目录" "$PG_UNIT" "ReadWritePaths=/var/lib/metaweave-pg /var/log/metaweave-pg /run/metaweave-pg"

PG_CONF="$ROOT/deploy/test-env/systemd/metaweave-postgresql.conf"
assert_fixed "pg-conf: 仅监听 127.0.0.1" "$PG_CONF" "listen_addresses = '127.0.0.1'"
assert_fixed "pg-conf: 专用端口 55432" "$PG_CONF" "port = 55432"
assert_absent_fixed "pg-conf: 不监听所有地址" "$PG_CONF" "listen_addresses = '*'"
assert_absent_fixed "pg-conf: 不复用 5432 端口" "$PG_CONF" "port = 5432"
assert_fixed "pg-conf: max_connections=80" "$PG_CONF" "max_connections = 80"
assert_fixed "pg-conf: 超管保留连接=3" "$PG_CONF" "superuser_reserved_connections = 3"
assert_fixed "pg-conf: shared_buffers=256MB" "$PG_CONF" "shared_buffers = '256MB'"
assert_fixed "pg-conf: work_mem=8MB" "$PG_CONF" "work_mem = '8MB'"
assert_fixed "pg-conf: maintenance_work_mem=128MB" "$PG_CONF" "maintenance_work_mem = '128MB'"
assert_fixed "pg-conf: 空闲事务超时 60s" "$PG_CONF" "idle_in_transaction_session_timeout = '60s'"
assert_fixed "pg-conf: 锁等待 15s" "$PG_CONF" "lock_timeout = '15s'"
assert_fixed "pg-conf: 慢语句日志 500ms" "$PG_CONF" "log_min_duration_statement = 500"
assert_fixed "pg-conf: scram-sha-256" "$PG_CONF" "password_encryption = 'scram-sha-256'"

BACKUP_UNIT="$ROOT/deploy/test-env/systemd/metaweave-backup.service"
assert_fixed "backup-unit: Type=oneshot" "$BACKUP_UNIT" "Type=oneshot"
assert_fixed "backup-unit: 以 metaweave 非 root 运行" "$BACKUP_UNIT" "User=metaweave"
assert_fixed "backup-unit: EnvironmentFile=/etc/metaweave/backup.env" "$BACKUP_UNIT" "EnvironmentFile=/etc/metaweave/backup.env"
assert_fixed "backup-unit: ExecStart 备份封装脚本" "$BACKUP_UNIT" "ExecStart=/opt/metaweave/scripts/test-env/backup-scheduled.sh"
assert_fixed "backup-unit: 备份作业 MemoryMax=512M" "$BACKUP_UNIT" "MemoryMax=512M"
assert_fixed "backup-unit: 备份作业 CPUQuota=50%" "$BACKUP_UNIT" "CPUQuota=50%"
assert_fixed "backup-unit: 备份作业 TasksMax=64" "$BACKUP_UNIT" "TasksMax=64"
assert_fixed "backup-unit: 仅允许写 /var/backups/metaweave" "$BACKUP_UNIT" "ReadWritePaths=/var/backups/metaweave"
assert_fixed "backup-unit: NoNewPrivileges=true" "$BACKUP_UNIT" "NoNewPrivileges=true"

TIMER="$ROOT/deploy/test-env/systemd/metaweave-backup.timer"
assert_fixed "backup-timer: 每日 03:17" "$TIMER" "OnCalendar=*-*-* 03:17:00"
assert_fixed "backup-timer: Persistent=true" "$TIMER" "Persistent=true"
assert_fixed "backup-timer: 触发 metaweave-backup.service" "$TIMER" "Unit=metaweave-backup.service"
assert_fixed "backup-timer: 随机延迟削峰" "$TIMER" "RandomizedDelaySec=120"
assert_fixed "backup-timer: 安装到 timers.target" "$TIMER" "WantedBy=timers.target"

TMPFILES="$ROOT/deploy/test-env/systemd/metaweave.tmpfiles.conf"
assert_fixed "tmpfiles: 配置目录 0750 root:metaweave" "$TMPFILES" "d /etc/metaweave 0750 root metaweave -"
assert_fixed "tmpfiles: metaweave.env 0600 root:root" "$TMPFILES" "z /etc/metaweave/metaweave.env 0600 root root -"
assert_fixed "tmpfiles: backup.env 0600 root:root" "$TMPFILES" "z /etc/metaweave/backup.env 0600 root root -"
assert_fixed "tmpfiles: provision.env 0600 root:root" "$TMPFILES" "z /etc/metaweave/provision.env 0600 root root -"
assert_fixed "tmpfiles: /opt/metaweave" "$TMPFILES" "d /opt/metaweave 0755 root root -"
assert_fixed "tmpfiles: /var/lib/metaweave" "$TMPFILES" "d /var/lib/metaweave 0750 metaweave metaweave -"
assert_fixed "tmpfiles: /var/log/metaweave" "$TMPFILES" "d /var/log/metaweave 0750 metaweave metaweave -"
assert_fixed "tmpfiles: /var/backups/metaweave" "$TMPFILES" "d /var/backups/metaweave 0750 metaweave metaweave -"
assert_fixed "tmpfiles: 专用 PostgreSQL 数据目录 0700 postgres" "$TMPFILES" "d /var/lib/metaweave-pg/data 0700 postgres postgres -"

LOGROTATE="$ROOT/deploy/test-env/systemd/logrotate-metaweave"
assert_fixed "logrotate: 覆盖 /var/log/metaweave/*.log" "$LOGROTATE" "/var/log/metaweave/*.log {"
assert_regex "logrotate: daily" "$LOGROTATE" '^[[:space:]]+daily[[:space:]]*$'
assert_regex "logrotate: rotate 7" "$LOGROTATE" '^[[:space:]]+rotate 7[[:space:]]*$'
assert_regex "logrotate: maxage 14" "$LOGROTATE" '^[[:space:]]+maxage 14[[:space:]]*$'
assert_regex "logrotate: maxsize 50M" "$LOGROTATE" '^[[:space:]]+maxsize 50M[[:space:]]*$'
assert_regex "logrotate: compress" "$LOGROTATE" '^[[:space:]]+compress[[:space:]]*$'
assert_regex "logrotate: copytruncate" "$LOGROTATE" '^[[:space:]]+copytruncate[[:space:]]*$'
assert_regex "logrotate: su metaweave metaweave" "$LOGROTATE" '^[[:space:]]+su metaweave metaweave[[:space:]]*$'

JOURNALD="$ROOT/deploy/test-env/systemd/journald-metaweave.conf"
assert_fixed "journald: 持久化 Storage=persistent" "$JOURNALD" "Storage=persistent"
assert_fixed "journald: SystemMaxUse=500M" "$JOURNALD" "SystemMaxUse=500M"
assert_fixed "journald: SystemKeepFree=2G" "$JOURNALD" "SystemKeepFree=2G"
assert_fixed "journald: MaxRetentionSec=14day" "$JOURNALD" "MaxRetentionSec=14day"
assert_fixed "journald: RateLimitIntervalSec=30s" "$JOURNALD" "RateLimitIntervalSec=30s"
assert_fixed "journald: RateLimitBurst=2000" "$JOURNALD" "RateLimitBurst=2000"
assert_fixed "journald: Compress=yes" "$JOURNALD" "Compress=yes"

# ---------- 4. env 示例：有占位符、无真实秘密、仅指向演示/测试库 ----------
ENV_FILES="
deploy/test-env/systemd/metaweave.env.example
deploy/test-env/systemd/backup.env.example
deploy/test-env/systemd/provision.env.example
deploy/test-env/docker-compose.env.example
"
for rel in $ENV_FILES; do
  f="$ROOT/$rel"
  sensitive_count=0
  while IFS= read -r line || [[ -n "$line" ]]; do
    case "$line" in
      ''|'#'*) continue ;;
    esac
    key="${line%%=*}"
    val="${line#*=}"
    case "$key" in
      *PASSWORD*|*TOKEN*|*SECRET*|*API_KEY*|*DATABASE_URL*)
        sensitive_count=$((sensitive_count + 1))
        case "$val" in
          *CHANGE_ME*)
            pass "env 占位符: $rel ${key}=<CHANGE_ME...>"
            ;;
          *)
            fail "env 示例疑似硬编码秘密: $rel $key"
            ;;
        esac
        ;;
    esac
  done < "$f"
  if [[ "$sensitive_count" -gt 0 ]]; then
    pass "env 示例包含敏感项占位: $rel ($sensitive_count 项)"
  else
    fail "env 示例缺少敏感项占位: $rel"
  fi
  # 示例 URL 不允许指向生产库名。
  while IFS= read -r u; do
    [[ -n "$u" ]] || continue
    if [[ "$u" =~ /(metaweave_demo|metaweave_test|metaweave_web_e2e|scratch[a-z0-9_]*_test|[a-z0-9_]+_e2e)\? ]]; then
      pass "env 示例 URL 指向测试/演示库: $rel"
    else
      fail "env 示例 URL 未明确指向测试/演示库: $rel ($u)"
    fi
  done < <(grep -Eo 'postgres(ql)?://[^[:space:]]+' "$f" 2>/dev/null || true)
done

assert_fixed "env: 主服务默认库为 metaweave_demo" "$ROOT/deploy/test-env/systemd/metaweave.env.example" "/metaweave_demo?sslmode=disable"
assert_fixed "env: 主服务监听 127.0.0.1:8080" "$ROOT/deploy/test-env/systemd/metaweave.env.example" "METAWEAVE_HTTP_ADDR=127.0.0.1:8080"
assert_fixed "env: 主服务 blob 目录 /var/lib/metaweave/blobs" "$ROOT/deploy/test-env/systemd/metaweave.env.example" "METAWEAVE_DMS_BLOB_DIR=/var/lib/metaweave/blobs"
assert_fixed "env: 备份默认目标 metaweave_demo" "$ROOT/deploy/test-env/systemd/backup.env.example" "METAWEAVE_BACKUP_DB=metaweave_demo"
assert_fixed "env: 备份目录 /var/backups/metaweave" "$ROOT/deploy/test-env/systemd/backup.env.example" "METAWEAVE_BACKUP_DIR=/var/backups/metaweave"
assert_fixed "env: 备份保留 7 份" "$ROOT/deploy/test-env/systemd/backup.env.example" "METAWEAVE_BACKUP_KEEP=7"
assert_fixed "env: compose 只绑定 127.0.0.1" "$ROOT/deploy/test-env/docker-compose.env.example" "METAWEAVE_HTTP_BIND=127.0.0.1"
assert_fixed "env: compose 应用环境 test" "$ROOT/deploy/test-env/docker-compose.env.example" "METAWEAVE_ENV=test"

if grep -REq '(ghp_[A-Za-z0-9]{20,}|sk-[A-Za-z0-9]{20,}|AKIA[0-9A-Z]{16}|BEGIN [A-Z ]*PRIVATE KEY)' \
  "$ROOT/deploy/test-env" "$ROOT/scripts/test-env" 2>/dev/null; then
  fail "deploy/test-env 或 scripts/test-env 中出现真实密钥形态字符串"
else
  pass "deploy/test-env 与 scripts/test-env 未出现真实密钥形态字符串"
fi

# ---------- 5. Dockerfile.hosted 断言 ----------
DOCKERFILE="$ROOT/deploy/test-env/Dockerfile.hosted"
assert_fixed "Dockerfile.hosted: 多阶段构建" "$DOCKERFILE" "FROM golang:\${GO_VERSION}-bookworm AS build"
assert_fixed "Dockerfile.hosted: 静态编译 CGO_ENABLED=0" "$DOCKERFILE" "ENV CGO_ENABLED=0 GOOS=linux"
assert_fixed "Dockerfile.hosted: 构建 ./cmd/metaweave" "$DOCKERFILE" "go build -trimpath -ldflags=\"-s -w\" -o /out/metaweave ./cmd/metaweave"
assert_fixed "Dockerfile.hosted: runtime 镜像" "$DOCKERFILE" "FROM debian:bookworm-slim AS runtime"
assert_fixed "Dockerfile.hosted: 安装 curl 用于 healthcheck" "$DOCKERFILE" "ca-certificates curl tzdata"
assert_fixed "Dockerfile.hosted: 创建 uid/gid 10001" "$DOCKERFILE" "groupadd --gid 10001 metaweave"
assert_fixed "Dockerfile.hosted: 创建 uid 10001 非 root 用户" "$DOCKERFILE" "useradd --uid 10001 --gid 10001"
assert_fixed "Dockerfile.hosted: USER 10001:10001" "$DOCKERFILE" "USER 10001:10001"
assert_absent_fixed "Dockerfile.hosted: 不以 root 运行" "$DOCKERFILE" "USER root"
assert_fixed "Dockerfile.hosted: ENTRYPOINT" "$DOCKERFILE" 'ENTRYPOINT ["/usr/local/bin/metaweave"]'
assert_fixed "Dockerfile.hosted: 默认子命令 serve" "$DOCKERFILE" 'CMD ["serve"]'
assert_fixed "Dockerfile.hosted: SIGTERM 停机信号" "$DOCKERFILE" "STOPSIGNAL SIGTERM"

# ---------- 6. Compose YAML 语法 + 语义断言 ----------
COMPOSE="$ROOT/deploy/test-env/docker-compose.yml"
COMPOSE_JSON="$(mktemp "${TMPDIR:-/tmp}/metaweave-compose.XXXXXX")"
COMPOSE_PY="$(mktemp "${TMPDIR:-/tmp}/metaweave-compose-py.XXXXXX")"
COMPOSE_OUTFILE="$(mktemp "${TMPDIR:-/tmp}/metaweave-compose-out.XXXXXX")"
cleanup() { rm -f -- "$COMPOSE_JSON" "$COMPOSE_PY" "$COMPOSE_OUTFILE"; }
trap cleanup EXIT
COMPOSE_PARSED=0
if command -v python3 >/dev/null 2>&1 && python3 -c 'import yaml' >/dev/null 2>&1; then
  if python3 -c 'import sys,json,yaml; d=yaml.safe_load(open(sys.argv[1])); json.dump(d, open(sys.argv[2],"w"))' "$COMPOSE" "$COMPOSE_JSON" 2>/dev/null; then
    pass "compose YAML 语法（python3 PyYAML）"
    COMPOSE_PARSED=1
  else
    fail "compose YAML 语法解析失败（python3 PyYAML）"
  fi
elif command -v ruby >/dev/null 2>&1; then
  if ruby -ryaml -rjson -e 'doc = YAML.safe_load(File.read(ARGV[0]), aliases: true); File.write(ARGV[1], JSON.generate(doc))' "$COMPOSE" "$COMPOSE_JSON" 2>/dev/null; then
    pass "compose YAML 语法（ruby Psych）"
    COMPOSE_PARSED=1
  else
    fail "compose YAML 语法解析失败（ruby Psych）"
  fi
else
  fail "compose YAML 无法解析：缺少可用的 python3(yaml) 与 ruby"
fi

if [[ "$COMPOSE_PARSED" == "1" ]]; then
  # 注意：macOS bash 3.2 对“命令替换 + heredoc”存在解析缺陷，这里先把校验程序写入临时文件再执行。
  cat > "$COMPOSE_PY" <<'PY'
import json, sys

with open(sys.argv[1], "r", encoding="utf-8") as fh:
    doc = json.load(fh)
services = doc.get("services", {})
app = services.get("app", {})
pg = services.get("postgres", {})
failures = 0

def check(name, cond):
    global failures
    if cond:
        print("PASS compose: " + name)
    else:
        failures += 1
        print("FAIL compose: " + name)

check("顶层 name=metaweave-test-env", doc.get("name") == "metaweave-test-env")
check("仅定义 app 与 postgres 两个服务", set(services.keys()) == {"app", "postgres"})
for svc_name, svc in (("app", app), ("postgres", pg)):
    check(f"{svc_name}: restart=unless-stopped", svc.get("restart") == "unless-stopped")
    check(f"{svc_name}: read_only=true", svc.get("read_only") is True)
    check(f"{svc_name}: cap_drop 包含 ALL", "ALL" in (svc.get("cap_drop") or []))
    check(f"{svc_name}: no-new-privileges", "no-new-privileges:true" in (svc.get("security_opt") or []))
    check(f"{svc_name}: pids_limit=256", svc.get("pids_limit") == 256)
    check(f"{svc_name}: cpus=1.5", svc.get("cpus") == 1.5)
    log = svc.get("logging") or {}
    opts = log.get("options") or {}
    check(f"{svc_name}: 日志驱动 json-file", log.get("driver") == "json-file")
    check(f"{svc_name}: 日志 max-size=10m", opts.get("max-size") == "10m")
    check(f"{svc_name}: 日志 max-file=3", str(opts.get("max-file")) == "3")
    check(f"{svc_name}: 日志 compress=true", str(opts.get("compress")).lower() == "true")
    check(f"{svc_name}: 未启用 privileged", "privileged" not in svc)
    check(f"{svc_name}: 未使用 host 网络/PID/IPC", "network_mode" not in svc and "pid" not in svc and "ipc" not in svc)
    check(f"{svc_name}: 未挂载 docker.sock", not any("docker.sock" in str(v) for v in (svc.get("volumes") or [])))
    hc = svc.get("healthcheck") or {}
    check(f"{svc_name}: 有 healthcheck", bool(hc.get("test")))
    check(f"{svc_name}: healthcheck 有重试与启动宽限", hc.get("retries") == 5 and "start_period" in hc and "interval" in hc and "timeout" in hc)
    ulim = ((svc.get("ulimits") or {}).get("nofile") or {})
    check(f"{svc_name}: nofile soft/hard=4096", ulim.get("soft") == 4096 and ulim.get("hard") == 4096)

# app
check("app: 非 root user 10001:10001", app.get("user") == "10001:10001")
check("app: mem_limit=1g", app.get("mem_limit") == "1g")
check("app: memswap_limit=1g（禁额外 swap）", app.get("memswap_limit") == "1g")
check("app: mem_reservation=768m", app.get("mem_reservation") == "768m")
app_tmpfs = app.get("tmpfs") or []
check("app: /tmp 为 noexec/nosuid/nodev tmpfs", any(str(t).startswith("/tmp:") and "noexec" in str(t) and "nosuid" in str(t) for t in app_tmpfs))
check("app: /var/lib/metaweave/tmp 为 tmpfs", any(str(t).startswith("/var/lib/metaweave/tmp:") for t in app_tmpfs))
check("app: blobs 使用 named volume", "metaweave-blobs:/var/lib/metaweave/blobs" in (app.get("volumes") or []))
check("app: 仅连接 backend 与 edge", set(app.get("networks") or []) == {"backend", "edge"})
check("app: env_file=.env.compose", app.get("env_file") == ".env.compose" or app.get("env_file") == [".env.compose"])
check("app: 只发布到回环地址 18080", any(str(p).startswith("${METAWEAVE_HTTP_BIND:-127.0.0.1}") and str(p).endswith(":8080") for p in (app.get("ports") or [])))
app_env = app.get("environment") or {}
app_db_url = str(app_env.get("METAWEAVE_DATABASE_URL", ""))
check("app: 数据库 URL 指向独立 E2E 库 metaweave_web_e2e", "/metaweave_web_e2e?" in app_db_url)
check("app: 数据库 URL 指向 compose 内 postgres 服务", "@postgres:5432/" in app_db_url)
check("app: 数据库密码由变量插值而非硬编码", "${METAWEAVE_APP_PASSWORD" in app_db_url)
check("app: 容器内监听 0.0.0.0:8080", app_env.get("METAWEAVE_HTTP_ADDR") == "0.0.0.0:8080")
check("app: blob 目录", app_env.get("METAWEAVE_DMS_BLOB_DIR") == "/var/lib/metaweave/blobs")
check("app: TMPDIR", app_env.get("TMPDIR") == "/var/lib/metaweave/tmp")
check("app: depends_on postgres service_healthy", ((app.get("depends_on") or {}).get("postgres") or {}).get("condition") == "service_healthy")
check("app: stop_grace_period=30s", app.get("stop_grace_period") == "30s")
check("app: init=true 回收子进程", app.get("init") is True)
app_hc = " ".join(str(x) for x in ((app.get("healthcheck") or {}).get("test") or []))
check("app: healthcheck 使用 curl 访问 /readyz", "curl" in app_hc and "/readyz" in app_hc)

# postgres
check("postgres: 独立 postgres:17 镜像", pg.get("image") == "postgres:17")
check("postgres: 非 root user 999:999", pg.get("user") == "999:999")
check("postgres: mem_limit=1536m", pg.get("mem_limit") == "1536m")
check("postgres: memswap_limit=1536m", pg.get("memswap_limit") == "1536m")
check("postgres: mem_reservation=1g", pg.get("mem_reservation") == "1g")
check("postgres: 不发布任何宿主端口", "ports" not in pg and "expose" not in pg)
check("postgres: 仅连接 internal backend", pg.get("networks") == ["backend"])
pg_vols = pg.get("volumes") or []
check("postgres: 独立 named volume 存储数据", any(str(v).startswith("postgres-data:/var/lib/postgresql/data") for v in pg_vols))
check("postgres: 初始化脚本只读挂载", any("docker-postgres-init:/docker-entrypoint-initdb.d:ro" in str(v) for v in pg_vols))
pg_tmpfs = pg.get("tmpfs") or []
check("postgres: /var/run/postgresql 使用 tmpfs", any(str(t).startswith("/var/run/postgresql:") for t in pg_tmpfs))
pg_env = pg.get("environment") or {}
check("postgres: 超级用户为专用 metaweave_admin", pg_env.get("POSTGRES_USER") == "metaweave_admin")
check("postgres: 超级用户密码只引用变量占位", "${METAWEAVE_DB_ADMIN_PASSWORD" in str(pg_env.get("POSTGRES_PASSWORD", "")))
check("postgres: 初始化密码通过变量注入", "${METAWEAVE_APP_PASSWORD" in str(pg_env.get("METAWEAVE_APP_PASSWORD", "")) and "${METAWEAVE_MIGRATE_PASSWORD" in str(pg_env.get("METAWEAVE_MIGRATE_PASSWORD", "")))
pg_cmd = " ".join(str(x) for x in (pg.get("command") or []))
for item in ("max_connections=80", "superuser_reserved_connections=3", "shared_buffers=256MB", "idle_in_transaction_session_timeout=60s", "password_encryption=scram-sha-256"):
    check(f"postgres: command 含资源/隔离参数 {item}", item in pg_cmd)
pg_hc = " ".join(str(x) for x in ((pg.get("healthcheck") or {}).get("test") or []))
check("postgres: healthcheck 使用 pg_isready", "pg_isready" in pg_hc)

# 网络与卷
nets = doc.get("networks") or {}
check("networks: backend 为 internal", bool((nets.get("backend") or {}).get("internal")))
check("networks: edge 为 bridge", (nets.get("edge") or {}).get("driver") == "bridge")
vols = doc.get("volumes") or {}
check("volumes: postgres-data 单独命名且不复用旧卷", str((vols.get("postgres-data") or {}).get("name", "")).startswith("metaweave-test-env-"))
check("volumes: blobs 单独命名", str((vols.get("metaweave-blobs") or {}).get("name", "")).startswith("metaweave-test-env-"))
check("volumes: 不引用旧 metaweave-pgdata 卷", "metaweave-pgdata" not in json.dumps(doc, ensure_ascii=False))

sys.exit(1 if failures else 0)
PY
fi

if [[ "$COMPOSE_PARSED" == "1" ]]; then
  python3 "$COMPOSE_PY" "$COMPOSE_JSON" > "$COMPOSE_OUTFILE" 2>&1
  COMPOSE_RC=$?
  while IFS= read -r line; do
    [[ -n "$line" ]] || continue
    case "$line" in
      PASS*) PASS=$((PASS + 1)); printf '%s\n' "$line" ;;
      FAIL*) FAIL=$((FAIL + 1)); printf '%s\n' "$line" >&2 ;;
    esac
  done < "$COMPOSE_OUTFILE"
  if [[ "$COMPOSE_RC" -ne 0 ]] && ! grep -Fq -- "FAIL compose:" "$COMPOSE_OUTFILE"; then
    fail "compose 语义校验脚本异常退出（rc=${COMPOSE_RC}）"
  fi
fi

# ---------- 7. 危险数据库名保护策略单元测试（纯函数，不连数据库） ----------
# shellcheck source=lib.sh
. "$ROOT/scripts/test-env/lib.sh"

policy_case() {
  local db="$1" force="$2" want="$3" want_rc="$4" out rc
  out="$(mw_reset_permission "$db" "$force")"
  rc=$?
  if [[ "$out" == "$want" && "$rc" == "$want_rc" ]]; then
    pass "reset 策略: db='$db' force='$force' -> $want(rc=$rc)"
  else
    fail "reset 策略: db='$db' force='$force' 期望 $want(rc=$want_rc) 实际 $out(rc=$rc)"
  fi
}
backup_case() {
  local db="$1" want="$2" want_rc="$3" out rc
  out="$(mw_backup_target_decision "$db")"
  rc=$?
  if [[ "$out" == "$want" && "$rc" == "$want_rc" ]]; then
    pass "backup 策略: db='$db' -> $want(rc=$rc)"
  else
    fail "backup 策略: db='$db' 期望 $want(rc=$want_rc) 实际 $out(rc=$rc)"
  fi
}

policy_case "metaweave_test" 0 "ALLOW_SUFFIX" 0
policy_case "scratch_e2e" 0 "ALLOW_SUFFIX" 0
policy_case "sandbox_dev" 0 "ALLOW_SUFFIX" 0
policy_case "metaweave_demo" 0 "DENY_PROTECTED" 1
policy_case "metaweave_demo" 1 "ALLOW_FORCE_DEMO" 0
policy_case "metaweave_web_e2e" 0 "DENY_PROTECTED" 1
policy_case "metaweave_web_e2e" 1 "ALLOW_FORCE_DEMO" 0
policy_case "metaweave" 0 "DENY_PRODUCTION" 1
policy_case "metaweave" 1 "DENY_PRODUCTION" 1
policy_case "metaweave_prod" 1 "DENY_PRODUCTION" 1
policy_case "metaweave_production" 1 "DENY_PRODUCTION" 1
policy_case "postgres" 1 "DENY_PRODUCTION" 1
policy_case "template0" 0 "DENY_PRODUCTION" 1
policy_case "template1" 0 "DENY_PRODUCTION" 1
policy_case "_test" 0 "DENY_INVALID_NAME" 1
policy_case "evil;drop" 0 "DENY_INVALID_NAME" 1
policy_case "Metaweave_test" 0 "DENY_INVALID_NAME" 1
policy_case "metaweave-test" 0 "DENY_INVALID_NAME" 1
policy_case "metaweave_testing" 0 "DENY_NOT_TEST_DB" 1
policy_case "metaweave_demo2" 0 "DENY_NOT_TEST_DB" 1
policy_case "metaweave_demo2" 1 "DENY_NOT_TEST_DB" 1
policy_case "otherdb" 1 "DENY_NOT_TEST_DB" 1
policy_case "" 0 "DENY_INVALID_NAME" 1

backup_case "metaweave_test" "ALLOW_SUFFIX" 0
backup_case "metaweave_demo" "ALLOW_PROTECTED_READONLY" 0
backup_case "metaweave_web_e2e" "ALLOW_PROTECTED_READONLY" 0
backup_case "metaweave" "DENY_PRODUCTION" 1
backup_case "postgres" "DENY_PRODUCTION" 1
backup_case "otherdb" "DENY_NOT_TEST_DB" 1
backup_case "_test" "DENY_INVALID_NAME" 1

if ( export METAWEAVE_RESET_CONFIRM_DEMO=metaweave_demo; mw_demo_confirmation_ok metaweave_demo ); then
  pass "--force-demo 二次确认：变量精确匹配目标库"
else
  fail "--force-demo 二次确认：变量精确匹配目标库"
fi
if ( unset METAWEAVE_RESET_CONFIRM_DEMO; mw_demo_confirmation_ok metaweave_demo ); then
  fail "--force-demo 二次确认：缺失变量应拒绝"
else
  pass "--force-demo 二次确认：缺失变量拒绝"
fi
if ( export METAWEAVE_RESET_CONFIRM_DEMO=metaweave_demo; mw_demo_confirmation_ok metaweave_web_e2e ); then
  fail "--force-demo 二次确认：不匹配的库名应拒绝"
else
  pass "--force-demo 二次确认：不匹配的库名拒绝"
fi

if mw_parse_db_url 'postgresql://metaweave_migrate:pw@127.0.0.1:55432/scratch_e2e_test?sslmode=disable'; then
  if [[ "$MW_URL_SCHEME" == "postgresql" && "$MW_URL_USER" == "metaweave_migrate" && "$MW_URL_HOST" == "127.0.0.1" && "$MW_URL_PORT" == "55432" && "$MW_URL_DB" == "scratch_e2e_test" ]]; then
    pass "URL 解析：用户名/主机/端口/数据库名"
  else
    fail "URL 解析结果不符: scheme=$MW_URL_SCHEME user=$MW_URL_USER host=$MW_URL_HOST port=$MW_URL_PORT db=$MW_URL_DB"
  fi
else
  fail "URL 解析：合法 postgresql:// URL 被拒绝"
fi
if mw_parse_db_url 'postgres://u@localhost/sample_dev'; then
  if [[ "$MW_URL_SCHEME" == "postgres" && "$MW_URL_PORT" == "5432" && "$MW_URL_DB" == "sample_dev" ]]; then
    pass "URL 解析：默认端口 5432 与 postgres scheme"
  else
    fail "URL 解析默认值不符: scheme=$MW_URL_SCHEME port=$MW_URL_PORT db=$MW_URL_DB"
  fi
else
  fail "URL 解析：postgres:// 无端口 URL 被拒绝"
fi
if mw_parse_db_url 'postgresql://u:p@[::1]:55432/ipv6_test?sslmode=disable'; then
  if [[ "$MW_URL_HOST" == "[::1]" ]] && mw_is_local_url_host "$MW_URL_HOST"; then
    pass "URL 解析：IPv6 回环地址"
  else
    fail "URL 解析 IPv6 结果不符: host=$MW_URL_HOST"
  fi
else
  fail "URL 解析：IPv6 回环 URL 被拒绝"
fi
for bad_url in \
  'mysql://u:p@127.0.0.1:3306/demo_test' \
  'postgresql://u:p@127.0.0.1:55432/' \
  'postgresql://u:p@127.0.0.1:55432/demo%5Ftest' \
  'postgresql://u:p@127.0.0.1:55432/demo_test/extra' \
  'postgresql://u:p@127.0.0.1:99999/demo_test' \
  'not-a-url'; do
  if mw_parse_db_url "$bad_url"; then
    fail "URL 解析应拒绝: $bad_url"
  else
    pass "URL 解析拒绝非法形式: $bad_url"
  fi
done

# ---------- T-001 安全模板断言：反代清空身份头与 JWT/DMS 默认强制示例 ----------
NGINX_CONF="$ROOT/deploy/test-env/nginx/metaweave.conf"
assert_regex "nginx: 转发 location 显式清空 X-Actor-ID" "$NGINX_CONF" 'proxy_set_header[[:space:]]+X-Actor-ID[[:space:]]+"";'
assert_fixed "env 示例: DMS 默认强制权限开启" "$ROOT/.env.example" "METAWEAVE_DMS_ENFORCE_PERMISSIONS=true"
assert_fixed "env 示例: 生产 JWT 模式示例" "$ROOT/.env.example" "# METAWEAVE_AUTH_MODE=jwt"
assert_fixed "compose env 示例: DMS 默认强制权限开启" "$ROOT/deploy/test-env/docker-compose.env.example" "METAWEAVE_DMS_ENFORCE_PERMISSIONS=true"
assert_fixed "systemd env 示例: DMS 默认强制权限开启" "$ROOT/deploy/test-env/systemd/metaweave.env.example" "METAWEAVE_DMS_ENFORCE_PERMISSIONS=true"

printf '\ncheck.sh 汇总: PASS=%d FAIL=%d\n' "$PASS" "$FAIL"
if [[ "$FAIL" -ne 0 ]]; then
  exit 1
fi
exit 0
