#!/usr/bin/env bash
# DEF-023 测试环境托管：自动化验收测试（可在 macOS / Linux 执行，不需要 docker、systemd 或真实数据库）。
#
# 覆盖：
#   1. check.sh 静态配置与策略单元测试（systemd / Compose / Dockerfile / env / logrotate / PostgreSQL）
#   2. backup.sh / reset.sh 危险库名拒绝、白名单与 --force-demo 二次确认边界
#   3. 用 PATH 前置的 fake pg_dump/psql/curl/metaweave 验证正常路径、备份先行、失败中止与迁移调用；
#      fake 工具只写临时文件，绝不连接真实 PostgreSQL（尤其不触碰 metaweave_demo / metaweave_web_e2e）。
#
# 用法：scripts/test-env/test.sh
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
RESET="$ROOT/scripts/test-env/reset.sh"
BACKUP="$ROOT/scripts/test-env/backup.sh"
BACKUP_SCHEDULED="$ROOT/scripts/test-env/backup-scheduled.sh"
SMOKE="$ROOT/scripts/test-env/smoke.sh"
MANAGE="$ROOT/scripts/test-env/manage.sh"
CHECK="$ROOT/scripts/test-env/check.sh"

PASS=0
FAIL=0
LAST_OUT=""
LAST_RC=0

ok() { PASS=$((PASS + 1)); printf 'ok   %s\n' "$1"; }
not_ok() { FAIL=$((FAIL + 1)); printf 'not ok   %s\n' "$1" >&2; }

show_last() {
  printf '     rc=%s\n' "$LAST_RC" >&2
  printf '%s\n' "$LAST_OUT" | sed 's/^/     | /' >&2
}

assert_rc() {
  local desc="$1" want="$2"
  if [[ "$LAST_RC" == "$want" ]]; then
    ok "$desc"
  else
    not_ok "${desc}（期望退出码 ${want}，实际 ${LAST_RC}）"
    show_last
  fi
}
assert_contains() {
  local desc="$1" text="$2"
  if [[ "$LAST_OUT" == *"$text"* ]]; then
    ok "$desc"
  else
    not_ok "${desc}（输出缺少: ${text}）"
    show_last
  fi
}
assert_not_contains() {
  local desc="$1" text="$2"
  if [[ "$LAST_OUT" == *"$text"* ]]; then
    not_ok "${desc}（输出出现禁止文本: ${text}）"
    show_last
  else
    ok "$desc"
  fi
}

TMP_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/metaweave-def023-test.XXXXXX")" || { echo "无法创建临时目录" >&2; exit 2; }
FAKE_BIN="$TMP_ROOT/fakebin"
FAKE_LOG="$TMP_ROOT/fake-calls.log"
FAKE_HOME="$TMP_ROOT/home"
DENY_DIR="$TMP_ROOT/reset-denied"
mkdir -p "$FAKE_BIN" "$FAKE_HOME"
: > "$FAKE_LOG"

cleanup_test() {
  if [[ -n "${TMP_ROOT:-}" && "$TMP_ROOT" == */metaweave-def023-test.* && -d "$TMP_ROOT" ]]; then
    rm -rf -- "$TMP_ROOT"
  fi
}
trap cleanup_test EXIT

# ---------- fake 工具（仅被 env -i PATH 前置后调用；不连接任何真实服务） ----------
cat > "$FAKE_BIN/pg_dump" <<'FAKE_PG_DUMP'
#!/usr/bin/env bash
# fake pg_dump：记录调用；按 --file 写出假备份；不访问数据库。
set -u
printf 'pg_dump %s\n' "$*" >> "${FAKE_LOG:?}"
OUT=""
WANT="0"
for a in "$@"; do
  if [[ "$WANT" == "1" ]]; then
    OUT="$a"
    WANT="0"
    continue
  fi
  if [[ "$a" == "--file" ]]; then
    WANT="1"
  fi
done
if [[ -z "$OUT" ]]; then
  echo "fake pg_dump: missing --file" >&2
  exit 90
fi
if [[ "${FAKE_PG_DUMP_RC:-0}" != "0" ]]; then
  exit "${FAKE_PG_DUMP_RC}"
fi
if [[ "${FAKE_PG_DUMP_EMPTY:-0}" == "1" ]]; then
  : > "$OUT"
  exit 0
fi
printf 'MOCK_PGDMP for %s\n' "$*" > "$OUT"
FAKE_PG_DUMP

cat > "$FAKE_BIN/psql" <<'FAKE_PSQL'
#!/usr/bin/env bash
# fake psql：记录参数与 stdin SQL；不访问数据库，按 FAKE_PSQL_RC 返回。
set -u
printf 'psql %s\n' "$*" >> "${FAKE_LOG:?}"
cat >> "${FAKE_LOG}.psql_stdin"
exit "${FAKE_PSQL_RC:-0}"
FAKE_PSQL

cat > "$FAKE_BIN/metaweave" <<'FAKE_METAWEAVE'
#!/usr/bin/env bash
# fake metaweave：记录 migrate 调用与注入的数据库 URL；不执行迁移。
set -u
printf 'metaweave %s url=%s env=%s\n' "$*" "${METAWEAVE_DATABASE_URL:-<unset>}" "${METAWEAVE_ENV:-<unset>}" >> "${FAKE_LOG:?}"
exit "${FAKE_MIGRATE_RC:-0}"
FAKE_METAWEAVE

cat > "$FAKE_BIN/curl" <<'FAKE_CURL'
#!/usr/bin/env bash
# fake curl：按 --output 写假响应体并输出 FAKE_CURL_CODE；不发起网络请求。
set -u
OUT=""
WANT="0"
for a in "$@"; do
  if [[ "$WANT" == "1" ]]; then
    OUT="$a"
    WANT="0"
    continue
  fi
  if [[ "$a" == "--output" ]]; then
    WANT="1"
  fi
done
if [[ -n "$OUT" ]]; then
  printf '%s' "${FAKE_CURL_BODY:-{\"status\":\"ok\"}}" > "$OUT"
fi
printf '%s' "${FAKE_CURL_CODE:-200}"
exit 0
FAKE_CURL
chmod 755 "$FAKE_BIN/pg_dump" "$FAKE_BIN/psql" "$FAKE_BIN/metaweave" "$FAKE_BIN/curl"

# 在干净环境中运行命令：不继承 PGDATABASE/PGHOST 等隐式连接变量，只保留 fake 工具与最小 PATH。
run_isolated() {
  : > "$FAKE_LOG"
  : > "${FAKE_LOG}.psql_stdin"
  LAST_OUT="$(env -i PATH="$FAKE_BIN:/usr/bin:/bin:/usr/sbin:/sbin" HOME="$FAKE_HOME" FAKE_LOG="$FAKE_LOG" "$@" 2>&1)"
  LAST_RC=$?
}

assert_no_fake() {
  local desc="$1"
  if [[ ! -s "$FAKE_LOG" ]]; then
    ok "$desc"
  else
    not_ok "${desc}（意外调用了外部工具）"
    sed 's/^/     fake: /' "$FAKE_LOG" >&2
  fi
}
assert_log_contains() {
  local desc="$1" text="$2"
  if grep -Fq -- "$text" "$FAKE_LOG" 2>/dev/null; then
    ok "$desc"
  else
    not_ok "${desc}（fake 调用日志缺少: ${text}）"
    sed 's/^/     fake: /' "$FAKE_LOG" >&2
  fi
}
assert_log_contains_regex() {
  local desc="$1" pattern="$2"
  if grep -Eq -- "$pattern" "$FAKE_LOG" 2>/dev/null; then
    ok "$desc"
  else
    not_ok "${desc}（fake 调用日志不匹配: ${pattern}）"
    sed 's/^/     fake: /' "$FAKE_LOG" >&2
  fi
}
assert_log_absent_regex() {
  local desc="$1" pattern="$2"
  if grep -Eq -- "$pattern" "$FAKE_LOG" 2>/dev/null; then
    not_ok "${desc}（fake 调用日志不应匹配: ${pattern}）"
    sed 's/^/     fake: /' "$FAKE_LOG" >&2
  else
    ok "$desc"
  fi
}
assert_file_contains() {
  local desc="$1" file="$2" text="$3"
  if grep -Fq -- "$text" "$file" 2>/dev/null; then
    ok "$desc"
  else
    not_ok "${desc}（文件缺少: ${text}）"
  fi
}
assert_file_not_contains() {
  local desc="$1" file="$2" text="$3"
  if grep -Fq -- "$text" "$file" 2>/dev/null; then
    not_ok "${desc}（文件不应包含: ${text}）"
  else
    ok "$desc"
  fi
}
assert_no_files() {
  local desc="$1" dir="$2" found
  found="$(find "$dir" -type f 2>/dev/null || true)"
  if [[ -z "$found" ]]; then
    ok "$desc"
  else
    not_ok "${desc}（目录仍有文件: ${found}）"
  fi
}
assert_no_partial_files() {
  local desc="$1" dir="$2" found
  found="$(find "$dir" -type f \( -name '*.partial' -o -name '*.partial.*' \) 2>/dev/null || true)"
  if [[ -z "$found" ]]; then
    ok "$desc"
  else
    not_ok "${desc}（残留 partial 文件: ${found}）"
  fi
}
assert_file_mode() {
  local desc="$1" path="$2" want="$3" got
  if [[ ! -e "$path" ]]; then
    not_ok "${desc}（文件不存在: ${path}）"
    return
  fi
  got="$(stat -f '%Lp' "$path" 2>/dev/null || true)"
  if [[ -z "$got" ]]; then
    got="$(stat -c '%a' "$path" 2>/dev/null || true)"
  fi
  if [[ "$got" == "$want" ]]; then
    ok "$desc"
  else
    not_ok "${desc}（期望权限 ${want}，实际 ${got:-unknown}）"
  fi
}

PG_OK='postgresql://metaweave_migrate:fake_pw@127.0.0.1:55432'

# ============================================================
# 1. 静态自检（含配置断言、保护策略单元测试）
# ============================================================
if CHECK_OUTPUT="$(bash "$CHECK" 2>&1)"; then
  ok "check.sh 静态自检全部通过（$(printf '%s\n' "$CHECK_OUTPUT" | grep -F 'check.sh 汇总:' | tail -n 1)）"
else
  not_ok "check.sh 静态自检失败"
  printf '%s\n' "$CHECK_OUTPUT" | grep -E '^FAIL|汇总' | sed 's/^/     check: /' >&2
fi

# ============================================================
# 2. backup.sh：危险目标拒绝 / 只读演示库允许 / 覆盖与失败保护
# ============================================================
BK_DENY_DIR="$TMP_ROOT/backup-denied"

run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave" "$BACKUP" metaweave "$BK_DENY_DIR/prod.dump"
assert_rc "backup 拒绝生产库 metaweave" 3
assert_contains "backup 生产库拒绝提示" "拒绝备份生产库名 'metaweave'"
assert_no_fake "backup 生产库拒绝发生在调用 pg_dump 之前"
assert_no_files "backup 生产库未生成文件" "$BK_DENY_DIR"

run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_prod" "$BACKUP" metaweave_prod "$BK_DENY_DIR/prod2.dump"
assert_rc "backup 拒绝生产库 metaweave_prod" 3
assert_contains "backup metaweave_prod 拒绝提示" "拒绝备份生产库名 'metaweave_prod'"
assert_no_fake "backup metaweave_prod 未调用 pg_dump"

run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/postgres" "$BACKUP" postgres "$BK_DENY_DIR/postgres.dump"
assert_rc "backup 拒绝系统库 postgres" 3
assert_contains "backup postgres 拒绝提示" "拒绝备份生产库名 'postgres'"
assert_no_fake "backup postgres 未调用 pg_dump"

run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/otherdb" "$BACKUP" otherdb "$BK_DENY_DIR/other.dump"
assert_rc "backup 拒绝非白名单库 otherdb" 3
assert_contains "backup 非白名单拒绝提示" "拒绝备份 'otherdb'"
assert_no_fake "backup otherdb 未调用 pg_dump"
assert_no_files "backup otherdb 未生成文件" "$BK_DENY_DIR"

run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/_test" "$BACKUP" "_test" "$BK_DENY_DIR/underscore.dump"
assert_rc "backup 拒绝非法库名 _test" 3
assert_contains "backup 非法库名拒绝提示" "非法数据库名 '_test'"
assert_no_fake "backup _test 未调用 pg_dump"

run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/scratch_test" "$BACKUP" metaweave_demo "$BK_DENY_DIR/mismatch.dump"
assert_rc "backup 拒绝参数库名与 URL 不一致" 3
assert_contains "backup 库名不一致提示" "不一致，拒绝备份"
assert_no_fake "backup 库名不一致未调用 pg_dump"
assert_no_files "backup 库名不一致未生成文件" "$BK_DENY_DIR"

run_isolated "$BACKUP" metaweave_demo "$BK_DENY_DIR/nourl.dump"
assert_rc "backup 缺少显式 METAWEAVE_TEST_DATABASE_URL 退出 2" 2
assert_contains "backup 缺少 URL 提示" "缺少 METAWEAVE_TEST_DATABASE_URL"
assert_no_fake "backup 缺少 URL 未调用 pg_dump"
assert_no_files "backup 缺少 URL 未生成文件" "$BK_DENY_DIR"

run_isolated METAWEAVE_TEST_DATABASE_URL="postgresql://u:p@db.example.com:5432/scratch_test" "$BACKUP" scratch_test "$BK_DENY_DIR/remote.dump"
assert_rc "backup 默认拒绝非回环数据库主机" 3
assert_contains "backup 非本机主机拒绝提示" "拒绝操作非本机数据库主机"
assert_no_fake "backup 非本机主机未调用 pg_dump"
assert_no_files "backup 非本机主机未生成文件" "$BK_DENY_DIR"

# 允许：受保护演示库只读备份（fake pg_dump，绝不连接真实库）
BK_OK_DIR="$TMP_ROOT/backup-allowed"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_demo" "$BACKUP" metaweave_demo "$BK_OK_DIR/nested/demo.dump"
assert_rc "backup 允许对受保护库 metaweave_demo 做只读备份（fake pg_dump）" 0
assert_contains "backup 受保护库只读警告" "仅执行只读 pg_dump"
assert_contains "backup 成功输出目标文件" "备份完成: $BK_OK_DIR/nested/demo.dump"
assert_log_contains "backup 调用 pg_dump custom format 且不带 owner/privileges" "pg_dump --format=custom --no-owner --no-privileges --file $BK_OK_DIR/nested/demo.dump.partial."
assert_log_contains "backup 连接串指向 metaweave_demo" "--dbname $PG_OK/metaweave_demo"
assert_log_absent_regex "backup 只调用 pg_dump，不调用 psql/metaweave" '^(psql|metaweave) '
if [[ -f "$BK_OK_DIR/nested/demo.dump" && -s "$BK_OK_DIR/nested/demo.dump" ]]; then
  ok "backup 生成非空备份文件"
else
  not_ok "backup 未生成非空备份文件"
fi
assert_file_contains "backup 输出为假 dump 内容" "$BK_OK_DIR/nested/demo.dump" "MOCK_PGDMP"
assert_file_mode "backup 文件权限为 600" "$BK_OK_DIR/nested/demo.dump" 600
assert_no_partial_files "backup 成功后不残留 .partial 临时文件" "$BK_OK_DIR/nested"

# 已存在目标默认拒绝覆盖；显式 METAWEAVE_BACKUP_OVERWRITE=1 才允许。
BK_OVERWRITE_DIR="$TMP_ROOT/backup-overwrite"
mkdir -p "$BK_OVERWRITE_DIR"
printf 'old-content\n' > "$BK_OVERWRITE_DIR/scratch_test.dump"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/scratch_test" "$BACKUP" scratch_test "$BK_OVERWRITE_DIR/scratch_test.dump"
assert_rc "backup 默认拒绝覆盖已有文件" 2
assert_contains "backup 覆盖拒绝提示" "输出文件已存在"
assert_no_fake "backup 覆盖拒绝未调用 pg_dump"
assert_file_contains "backup 覆盖拒绝时旧文件保持原样" "$BK_OVERWRITE_DIR/scratch_test.dump" "old-content"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/scratch_test" METAWEAVE_BACKUP_OVERWRITE=1 "$BACKUP" scratch_test "$BK_OVERWRITE_DIR/scratch_test.dump"
assert_rc "backup 显式 METAWEAVE_BACKUP_OVERWRITE=1 允许覆盖" 0
assert_contains "backup 覆盖成功" "备份完成: $BK_OVERWRITE_DIR/scratch_test.dump"
assert_file_contains "backup 覆盖后为新内容" "$BK_OVERWRITE_DIR/scratch_test.dump" "MOCK_PGDMP"
assert_no_partial_files "backup 覆盖后无临时文件残留" "$BK_OVERWRITE_DIR"

# pg_dump 失败 / 输出为空：不得生成目标文件，也不得残留 partial。
BK_FAIL_DIR="$TMP_ROOT/backup-pgdump-fail"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/scratch_test" METAWEAVE_BACKUP_OVERWRITE=1 FAKE_PG_DUMP_RC=1 "$BACKUP" scratch_test "$BK_FAIL_DIR/scratch_test.dump"
assert_rc "backup 在 pg_dump 失败时退出 1" 1
assert_contains "backup pg_dump 失败提示" "pg_dump 失败，未生成备份文件"
assert_log_contains_regex "backup 失败的 pg_dump 被调用" '^pg_dump '
assert_no_files "backup pg_dump 失败不残留文件" "$BK_FAIL_DIR"
if [[ -e "$BK_FAIL_DIR/scratch_test.dump" ]]; then not_ok "backup pg_dump 失败不生成目标"; else ok "backup pg_dump 失败不生成目标"; fi

BK_EMPTY_DIR="$TMP_ROOT/backup-pgdump-empty"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/scratch_test" METAWEAVE_BACKUP_OVERWRITE=1 FAKE_PG_DUMP_EMPTY=1 "$BACKUP" scratch_test "$BK_EMPTY_DIR/scratch_test.dump"
assert_rc "backup 在 pg_dump 输出为空时退出 1" 1
assert_contains "backup 空输出提示" "pg_dump 返回成功但输出为空"
assert_no_files "backup 空输出不残留文件" "$BK_EMPTY_DIR"

# ============================================================
# 3. reset.sh：默认拒绝 / --force-demo 二次确认边界（全部在调用工具前拒绝）
# ============================================================
reset_denied_case() {
  local desc="$1" want_rc="$2" want_text="$3"
  shift 3
  run_isolated METAWEAVE_RESET_BACKUP_DIR="$DENY_DIR" "$@"
  assert_rc "$desc → 退出码 $want_rc" "$want_rc"
  assert_contains "$desc → 拒绝提示" "$want_text"
  assert_no_fake "$desc → 未调用 pg_dump/psql/metaweave"
  assert_no_files "$desc → 未产生备份文件" "$DENY_DIR"
}

reset_denied_case "reset 默认拒绝生产库 metaweave" 3 "拒绝重置生产库名 'metaweave'" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave" "$RESET" metaweave
reset_denied_case "reset --force-demo 也不能解锁生产库 metaweave" 3 "拒绝重置生产库名 'metaweave'" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave" "$RESET" --force-demo metaweave
reset_denied_case "reset --force-demo 也不能解锁系统库 postgres" 3 "拒绝重置生产库名 'postgres'" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/postgres" "$RESET" --force-demo postgres
reset_denied_case "reset --force-demo + 精确确认也不能解锁生产库" 3 "拒绝重置生产库名 'metaweave'" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave" METAWEAVE_RESET_CONFIRM_DEMO=metaweave "$RESET" --force-demo metaweave

reset_denied_case "reset 默认拒绝受保护库 metaweave_demo" 3 "拒绝重置受保护数据库 'metaweave_demo'" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_demo" "$RESET" metaweave_demo
reset_denied_case "reset 默认拒绝受保护库 metaweave_web_e2e" 3 "拒绝重置受保护数据库 'metaweave_web_e2e'" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_web_e2e" "$RESET" metaweave_web_e2e
reset_denied_case "reset 仅设置确认环境变量但未传 --force-demo 仍拒绝 metaweave_demo" 3 "拒绝重置受保护数据库 'metaweave_demo'" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_demo" METAWEAVE_RESET_CONFIRM_DEMO=metaweave_demo "$RESET" metaweave_demo
reset_denied_case "reset --force-demo 缺确认变量时 metaweave_demo 退出 4" 4 "需要二次确认" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_demo" "$RESET" --force-demo metaweave_demo
reset_denied_case "reset --force-demo 缺确认变量时 metaweave_web_e2e 退出 4" 4 "需要二次确认" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_web_e2e" "$RESET" --force-demo metaweave_web_e2e
reset_denied_case "reset --force-demo 确认变量指向另一库时拒绝 metaweave_demo" 4 "需要二次确认" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_demo" METAWEAVE_RESET_CONFIRM_DEMO=metaweave_web_e2e "$RESET" --force-demo metaweave_demo
reset_denied_case "reset --force-demo 确认变量指向另一库时拒绝 metaweave_web_e2e" 4 "需要二次确认" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_web_e2e" METAWEAVE_RESET_CONFIRM_DEMO=metaweave_demo "$RESET" --force-demo metaweave_web_e2e
reset_denied_case "reset --force-demo 确认变量为空字符串时拒绝" 4 "需要二次确认" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_demo" METAWEAVE_RESET_CONFIRM_DEMO= "$RESET" --force-demo metaweave_demo

reset_denied_case "reset 拒绝非白名单库 otherdb" 3 "拒绝重置 'otherdb'" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/otherdb" "$RESET" otherdb
reset_denied_case "reset 拒绝非法库名 _test" 3 "非法数据库名 '_test'" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/_test" "$RESET" "_test"
reset_denied_case "reset 拒绝参数库名与 URL 不一致" 3 "不一致，拒绝重置" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_demo" "$RESET" scratch_test
reset_denied_case "reset 缺少显式 URL 退出 2" 2 "缺少 METAWEAVE_TEST_DATABASE_URL" \
  "$RESET" scratch_test
reset_denied_case "reset 默认拒绝非回环数据库主机" 3 "拒绝操作非本机数据库主机" \
  METAWEAVE_TEST_DATABASE_URL="postgresql://u:p@db.example.com:5432/scratch_test" "$RESET" scratch_test
reset_denied_case "reset 未知选项退出 2" 2 "未知选项: --force-prod" \
  METAWEAVE_TEST_DATABASE_URL="$PG_OK/scratch_test" "$RESET" --force-prod scratch_test

# ============================================================
# 4. reset.sh 正常路径（fake 工具）：先备份、单事务重建 schema、可选迁移
# ============================================================
SCRATCH_URL="$PG_OK/scratch_test"
SCRATCH_DIR="$TMP_ROOT/reset-scratch"
run_isolated METAWEAVE_TEST_DATABASE_URL="$SCRATCH_URL" METAWEAVE_RESET_BACKUP_DIR="$SCRATCH_DIR" "$RESET" scratch_test
assert_rc "reset scratch_test 全流程成功（fake pg_dump/psql）" 0
assert_contains "reset 打印重置成功" "已重置 schema: database=scratch_test"
assert_contains "reset 未指定 --migrate 时提示下一步" "下一步: 使用迁移账号"
assert_log_contains_regex "reset 调用 pg_dump" '^pg_dump --format=custom --no-owner --no-privileges --file .*--dbname '"$SCRATCH_URL"'$'
assert_log_contains "reset 调用 psql 单事务且 ON_ERROR_STOP=1" "psql --no-psqlrc --set ON_ERROR_STOP=1 --single-transaction --dbname $SCRATCH_URL"
assert_log_absent_regex "reset 不带 --migrate 时不调用 metaweave" '^metaweave '
FIRST_CALL="$(head -n 1 "$FAKE_LOG")"
if [[ "$FIRST_CALL" == pg_dump\ * ]]; then
  ok "reset 调用顺序：先 pg_dump 后 psql"
else
  not_ok "reset 调用顺序错误，首条调用: $FIRST_CALL"
fi
assert_file_contains "reset psql SQL 删除 public schema 并 CASCADE" "${FAKE_LOG}.psql_stdin" "DROP SCHEMA IF EXISTS public CASCADE;"
assert_file_contains "reset psql SQL 重建 public schema" "${FAKE_LOG}.psql_stdin" "CREATE SCHEMA public;"
assert_file_contains "reset psql SQL 撤销 PUBLIC 权限" "${FAKE_LOG}.psql_stdin" "REVOKE ALL ON SCHEMA public FROM PUBLIC;"
assert_file_contains "reset psql SQL 恢复 metaweave_app schema 权限" "${FAKE_LOG}.psql_stdin" "GRANT USAGE, CREATE ON SCHEMA public TO metaweave_app;"
assert_file_not_contains "reset SQL 不包含 DROP DATABASE" "${FAKE_LOG}.psql_stdin" "DROP DATABASE"
assert_log_absent_regex "reset scratch_test 日志不含受保护库名" 'metaweave_demo|metaweave_web_e2e'
SCRATCH_DUMP="$(find "$SCRATCH_DIR" -maxdepth 1 -type f -name 'scratch_test_*_reset_*.dump' 2>/dev/null | sed -n '1p')"
if [[ -n "$SCRATCH_DUMP" && -s "$SCRATCH_DUMP" ]]; then
  ok "reset 先生成非空重置前备份: $(basename "$SCRATCH_DUMP")"
else
  not_ok "reset 未生成非空重置前备份（目录: ${SCRATCH_DIR}）"
fi
assert_file_contains "reset 重置前备份为假 dump 内容" "$SCRATCH_DUMP" "MOCK_PGDMP"
assert_file_mode "reset 重置前备份权限 600" "$SCRATCH_DUMP" 600
assert_file_mode "reset 重置前备份目录权限 700" "$SCRATCH_DIR" 700
assert_no_partial_files "reset 成功后不残留 .partial 文件" "$SCRATCH_DIR"

# 允许后缀 *_dev / *_e2e：用 fake 工具验证脚本级白名单。
E2E_DIR="$TMP_ROOT/reset-sandbox-e2e"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/sandbox_e2e" METAWEAVE_RESET_BACKUP_DIR="$E2E_DIR" "$RESET" sandbox_e2e
assert_rc "reset 允许 *_e2e 后缀测试库 sandbox_e2e（fake）" 0
assert_contains "reset sandbox_e2e 成功提示" "已重置 schema: database=sandbox_e2e"
assert_log_contains "reset sandbox_e2e 连接到 sandbox_e2e" "--dbname $PG_OK/sandbox_e2e"
if [[ -n "$(find "$E2E_DIR" -maxdepth 1 -type f -name 'sandbox_e2e_*_reset_*.dump' 2>/dev/null | sed -n '1p')" ]]; then
  ok "reset sandbox_e2e 生成备份"
else
  not_ok "reset sandbox_e2e 未生成备份"
fi
DEV_DIR="$TMP_ROOT/reset-sandbox-dev"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/sandbox_dev" METAWEAVE_RESET_BACKUP_DIR="$DEV_DIR" "$RESET" sandbox_dev
assert_rc "reset 允许 *_dev 后缀测试库 sandbox_dev（fake）" 0
assert_log_contains "reset sandbox_dev 连接到 sandbox_dev" "--dbname $PG_OK/sandbox_dev"

# --migrate 成功：调用 fake metaweave migrate，并注入同一 URL 与 test 环境。
MIG_DIR="$TMP_ROOT/reset-migrate-ok"
run_isolated METAWEAVE_TEST_DATABASE_URL="$SCRATCH_URL" METAWEAVE_RESET_BACKUP_DIR="$MIG_DIR" "$RESET" --migrate scratch_test
assert_rc "reset --migrate 成功（fake metaweave）" 0
assert_contains "reset --migrate 迁移完成提示" "迁移完成: database=scratch_test"
assert_log_contains "reset --migrate 以同一 URL 与 METAWEAVE_ENV=test 调用 metaweave migrate" "metaweave migrate url=$SCRATCH_URL env=test"

# --migrate 失败：备份保留，退出码 1。
MIG_FAIL_DIR="$TMP_ROOT/reset-migrate-fail"
run_isolated METAWEAVE_TEST_DATABASE_URL="$SCRATCH_URL" METAWEAVE_RESET_BACKUP_DIR="$MIG_FAIL_DIR" FAKE_MIGRATE_RC=1 "$RESET" --migrate scratch_test
assert_rc "reset --migrate 在迁移失败时退出 1" 1
assert_contains "reset 迁移失败提示" "migrate 失败"
assert_contains "reset 迁移失败说明备份保留" "备份保留在:"
assert_log_contains_regex "reset 迁移失败前已调用 metaweave migrate" '^metaweave migrate '
if [[ -n "$(find "$MIG_FAIL_DIR" -maxdepth 1 -type f -name 'scratch_test_*_reset_*.dump' -size +0c 2>/dev/null | sed -n '1p')" ]]; then
  ok "reset 迁移失败后保留非空备份"
else
  not_ok "reset 迁移失败后备份缺失或为空"
fi

# 备份失败 / 备份为空：必须中止，绝不执行 psql DDL。
BK_ABORT_DIR="$TMP_ROOT/reset-backup-abort"
run_isolated METAWEAVE_TEST_DATABASE_URL="$SCRATCH_URL" METAWEAVE_RESET_BACKUP_DIR="$BK_ABORT_DIR" FAKE_PG_DUMP_RC=1 "$RESET" scratch_test
assert_rc "reset 在重置前备份失败时退出 1" 1
assert_contains "reset 备份失败中止提示" "重置前备份失败，已中止；未执行任何 schema 修改"
assert_log_contains_regex "reset 备份失败已尝试 pg_dump" '^pg_dump '
assert_log_absent_regex "reset 备份失败绝不调用 psql" '^psql '
assert_no_files "reset 备份失败不残留 partial 文件" "$BK_ABORT_DIR"

BK_EMPTY_ABORT_DIR="$TMP_ROOT/reset-backup-empty-abort"
run_isolated METAWEAVE_TEST_DATABASE_URL="$SCRATCH_URL" METAWEAVE_RESET_BACKUP_DIR="$BK_EMPTY_ABORT_DIR" FAKE_PG_DUMP_EMPTY=1 "$RESET" scratch_test
assert_rc "reset 在重置前备份输出为空时退出 1" 1
assert_contains "reset 备份为空中止提示" "重置前备份输出为空，已中止；未执行任何 schema 修改"
assert_log_absent_regex "reset 备份为空绝不调用 psql" '^psql '
assert_no_files "reset 备份为空不残留 partial 文件" "$BK_EMPTY_ABORT_DIR"

# psql 失败：备份保留，退出码 1。
PSQL_FAIL_DIR="$TMP_ROOT/reset-psql-fail"
run_isolated METAWEAVE_TEST_DATABASE_URL="$SCRATCH_URL" METAWEAVE_RESET_BACKUP_DIR="$PSQL_FAIL_DIR" FAKE_PSQL_RC=1 "$RESET" scratch_test
assert_rc "reset 在 psql 失败时退出 1" 1
assert_contains "reset psql 失败提示事务回滚" "schema 重置失败（事务已回滚）"
assert_contains "reset psql 失败提示备份保留" "备份保留在:"
if [[ -n "$(find "$PSQL_FAIL_DIR" -maxdepth 1 -type f -name 'scratch_test_*_reset_*.dump' -size +0c 2>/dev/null | sed -n '1p')" ]]; then
  ok "reset psql 失败后保留非空备份"
else
  not_ok "reset psql 失败后备份缺失或为空"
fi

# 显式 --force-demo + 精确确认：允许路径用 fake 工具验证（不连接真实受保护库）。
DEMO_DIR="$TMP_ROOT/reset-demo-confirmed"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_demo" METAWEAVE_RESET_CONFIRM_DEMO=metaweave_demo METAWEAVE_RESET_BACKUP_DIR="$DEMO_DIR" "$RESET" --force-demo metaweave_demo
assert_rc "reset --force-demo + 精确确认允许 metaweave_demo（fake pg_dump/psql）" 0
assert_contains "reset 演示库确认警告" "已确认重置受保护演示/E2E数据库: metaweave_demo"
assert_contains "reset 演示库成功提示" "已重置 schema: database=metaweave_demo"
assert_log_contains "reset 演示库路径使用 --dbname 指向 metaweave_demo" "--dbname $PG_OK/metaweave_demo"
assert_log_contains_regex "reset 演示库先调用 pg_dump 备份" '^pg_dump '
assert_log_contains_regex "reset 演示库随后调用 psql 单事务" '^psql .*--single-transaction '
if [[ -n "$(find "$DEMO_DIR" -maxdepth 1 -type f -name 'metaweave_demo_*_reset_*.dump' -size +0c 2>/dev/null | sed -n '1p')" ]]; then
  ok "reset 演示库先生成非空备份"
else
  not_ok "reset 演示库未生成备份"
fi
assert_log_absent_regex "reset 演示库路径日志不含另一个受保护库 metaweave_web_e2e" 'metaweave_web_e2e'

E2E_CONFIRM_DIR="$TMP_ROOT/reset-web-e2e-confirmed"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave_web_e2e" METAWEAVE_RESET_CONFIRM_DEMO=metaweave_web_e2e METAWEAVE_RESET_BACKUP_DIR="$E2E_CONFIRM_DIR" "$RESET" --force-demo metaweave_web_e2e
assert_rc "reset --force-demo + 精确确认允许 metaweave_web_e2e（fake pg_dump/psql）" 0
assert_contains "reset E2E 库确认警告" "已确认重置受保护演示/E2E数据库: metaweave_web_e2e"
assert_contains "reset E2E 库成功提示" "已重置 schema: database=metaweave_web_e2e"
assert_log_contains "reset E2E 库路径使用 --dbname 指向 metaweave_web_e2e" "--dbname $PG_OK/metaweave_web_e2e"
if [[ -n "$(find "$E2E_CONFIRM_DIR" -maxdepth 1 -type f -name 'metaweave_web_e2e_*_reset_*.dump' -size +0c 2>/dev/null | sed -n '1p')" ]]; then
  ok "reset E2E 库先生成非空备份"
else
  not_ok "reset E2E 库未生成备份"
fi

# ============================================================
# 5. backup-scheduled.sh：定时备份封装与保留份数（fake pg_dump）
# ============================================================
SCHED_DIR="$TMP_ROOT/scheduled-backups"
mkdir -p "$SCHED_DIR"
printf 'old-1\n' > "$SCHED_DIR/scratch_test_20200101T000000Z_old1.dump"
printf 'old-2\n' > "$SCHED_DIR/scratch_test_20200101T000000Z_old2.dump"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/scratch_test" METAWEAVE_BACKUP_DB=scratch_test METAWEAVE_BACKUP_DIR="$SCHED_DIR" METAWEAVE_BACKUP_KEEP=2 "$BACKUP_SCHEDULED"
assert_rc "backup-scheduled 成功（fake pg_dump，保留 2 份）" 0
assert_contains "backup-scheduled 完成提示" "备份完成:"
SCHED_COUNT="$(find "$SCHED_DIR" -maxdepth 1 -type f -name 'scratch_test_*.dump' 2>/dev/null | wc -l | tr -d ' ')"
if [[ "$SCHED_COUNT" == "2" ]]; then
  ok "backup-scheduled 清理旧备份后仅保留 2 份"
else
  not_ok "backup-scheduled 保留份数不符（期望 2，实际 ${SCHED_COUNT}）"
fi
assert_no_partial_files "backup-scheduled 不残留 .partial" "$SCHED_DIR"
run_isolated METAWEAVE_TEST_DATABASE_URL="$PG_OK/metaweave" METAWEAVE_BACKUP_DB=metaweave METAWEAVE_BACKUP_DIR="$TMP_ROOT/scheduled-denied" "$BACKUP_SCHEDULED"
assert_rc "backup-scheduled 遇到生产库名时透传失败退出 1" 1
assert_contains "backup-scheduled 生产库拒绝提示" "拒绝备份生产库名 'metaweave'"

# ============================================================
# 6. manage.sh / smoke.sh：非 systemd 提示与健康检查逻辑（fake 工具）
# ============================================================
if [[ ! -d /run/systemd/system ]]; then
  run_isolated "$MANAGE" status
  assert_rc "manage.sh status 在不支持 systemd 的主机返回 3" 3
  assert_contains "manage.sh status 给出友好不支持说明" "不支持"
  assert_contains "manage.sh 提示需要 Linux systemd 部署机" "systemd"
  run_isolated "$MANAGE" logs 50
  assert_rc "manage.sh logs 在不支持 systemd 的主机返回 3" 3
  assert_contains "manage.sh logs 给出友好不支持说明" "不支持"
  run_isolated "$MANAGE" restart
  assert_rc "manage.sh restart 在不支持 systemd 的主机返回 3" 3
  assert_contains "manage.sh restart 给出友好不支持说明" "不支持"
else
  ok "skip: 当前主机存在 /run/systemd/system，测试不调用真实 systemctl（避免触碰宿主服务）"
fi

run_isolated FAKE_CURL_CODE=200 FAKE_CURL_BODY='{"status":"ok"}' "$SMOKE" http://127.0.0.1:8080
assert_rc "smoke.sh 在两个端点均 2xx 时成功（fake curl）" 0
assert_contains "smoke.sh /healthz 通过" "OK   /healthz -> HTTP 200"
assert_contains "smoke.sh /readyz 通过" "OK   /readyz -> HTTP 200"
assert_contains "smoke.sh 输出总体通过" "健康检查通过: http://127.0.0.1:8080"

run_isolated FAKE_CURL_CODE=503 FAKE_CURL_BODY='{"status":"unavailable"}' "$SMOKE" http://127.0.0.1:8080/
assert_rc "smoke.sh 任一端点非 2xx 时失败退出 1（fake curl）" 1
assert_contains "smoke.sh 非 2xx 输出 FAIL" "FAIL /healthz -> HTTP 503"
assert_contains "smoke.sh 非 2xx 总体失败提示" "健康检查失败: http://127.0.0.1:8080"

run_isolated "$SMOKE" ftp://127.0.0.1:8080
assert_rc "smoke.sh 拒绝非 http(s) URL" 2
assert_contains "smoke.sh URL 校验提示" "BASE_URL 必须以 http:// 或 https:// 开头"

run_isolated METAWEAVE_SMOKE_TIMEOUT=abc "$SMOKE" http://127.0.0.1:8080
assert_rc "smoke.sh 拒绝非法超时时间" 2
assert_contains "smoke.sh 超时校验提示" "METAWEAVE_SMOKE_TIMEOUT 必须是 1..999 的整数秒"

# ============================================================
printf '\ntest.sh 汇总: PASS=%d FAIL=%d\n' "$PASS" "$FAIL"
if [[ "$FAIL" -ne 0 ]]; then
  exit 1
fi
exit 0
