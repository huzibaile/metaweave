#!/usr/bin/env bash
# DEF-026 端到端验收：真实编译当前平台二进制，在临时目录/临时 Git 仓库/临时密钥中验证
# 构建、SBOM、漏洞扫描门禁、Ed25519 签名、篡改拒绝、环境提升、回退、撤回与状态。
#
# 说明：
# - 真实 govulncheck 未安装或模块缓存缺失时，本脚本用 STUB GOVULNCHECK_BIN 测试 passed 路径；
#   该替身不执行任何漏洞分析，仅用于验证门禁/签名/提升机制。真实扫描可用 RELEASE_TEST_REAL_SCAN=1
#   显式启用（要求本机已安装 govulncheck 或已缓存 golang.org/x/vuln@v1.1.4，且不联网）。
# - 所有制品、密钥、记录都写在 mktemp -d 下并在退出时删除；不会在仓库留下私钥或大制品。
# - 依赖：bash、Go、git、python3（JSON 断言）、cp/sed/sha256sh；默认离线（GOPROXY=off）。
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
TMP=$(mktemp -d "${TMPDIR:-/tmp}/metaweave-release-test.XXXXXX")
cleanup() {
  local rc=$?
  rm -rf "$TMP"
  if [[ $rc -ne 0 ]]; then
    echo "FAILED (exit $rc); temporary workspace removed: $TMP" >&2
  fi
  exit "$rc"
}
trap cleanup EXIT

cd "$ROOT"
export GOTOOLCHAIN=local
export GOPROXY=off
export GOSUMDB=off

# 复用已有可写构建缓存；受限环境下退回仓库内被忽略的目录。
if [[ -z "${GOCACHE:-}" ]]; then
  export GOCACHE="$ROOT/.tmp/gocache"
fi
if ! mkdir -p "$GOCACHE" 2>/dev/null || ! ( : >"$GOCACHE/.metaweave-test-probe.$$" ) 2>/dev/null; then
  export GOCACHE="$ROOT/.tmp/gocache"
  mkdir -p "$GOCACHE"
  : >"$GOCACHE/.metaweave-test-probe.$$"
fi
rm -f "$GOCACHE/.metaweave-test-probe.$$"

# 本仓库预置的离线模块缓存（如存在）；不联网下载任何依赖。
if [[ -z "${GOMODCACHE:-}" && -d "$ROOT/.tmp/gomod" ]]; then
  export GOMODCACHE="$ROOT/.tmp/gomod"
fi

HOST_OS=$(go env GOOS)
HOST_ARCH=$(go env GOARCH)
HOST_PLATFORM="$HOST_OS/$HOST_ARCH"
KEYRING="$TMP/keyring"

step() { printf '\n==> %s\n' "$*"; }
pass() { printf 'PASS: %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

# expect_fail_contains <case name> <expected stderr substring> <command...>
expect_fail_contains() {
  local name="$1" needle="$2"
  shift 2
  local out="$TMP/case-${name// /-}.out" err="$TMP/case-${name// /-}.err"
  if "$@" >"$out" 2>"$err"; then
    cat "$out" >&2
    fail "$name unexpectedly succeeded"
  fi
  if ! grep -q -- "$needle" "$err"; then
    cat "$err" >&2
    fail "$name: stderr did not contain '$needle'"
  fi
  LAST_ERR="$err"
  pass "$name rejected: $(grep -m1 'metaweave-release: error:' "$err" | cut -c1-220)"
}

file_mode() { stat -f '%Lp' "$1" 2>/dev/null || stat -c '%a' "$1"; }

# assert_artifact <dir> <version> <expected scan status> <signed yes|no>
assert_artifact() {
  python3 - "$1" "$2" "$3" "$4" "$HOST_OS" "$HOST_ARCH" <<'PY'
import hashlib, json, os, re, sys
from datetime import datetime, timezone

artifact, version, expected_scan, signed = sys.argv[1:5]
host_os, host_arch = sys.argv[5:7]
manifest = json.load(open(os.path.join(artifact, "release-manifest.json"), encoding="utf-8"))
assert manifest["schemaVersion"] == 1
assert manifest["name"] == "metaweave"
assert manifest["version"] == version
assert re.fullmatch(r"[0-9a-f]{40}", manifest["commit"]), manifest["commit"]
assert manifest["dirty"] is False, "snapshot is expected to be clean"
assert manifest["sourceDateEpoch"] == 1700000000
assert manifest["buildTime"] == "2023-11-14T22:13:20Z", manifest["buildTime"]
assert manifest["goVersion"].startswith("go")
platforms = manifest["platforms"]
assert len(platforms) == 1, platforms
p = platforms[0]
assert p["platform"] == f"{host_os}/{host_arch}" == f'{p["os"]}/{p["arch"]}'
assert p["file"] == f"metaweave_{version}_{host_os}_{host_arch}"
binary = os.path.join(artifact, p["file"])
raw = open(binary, "rb").read()
assert len(raw) == p["size"] and p["size"] > 0
assert hashlib.sha256(raw).hexdigest() == p["sha256"]

sbom_raw = open(os.path.join(artifact, "sbom.cdx.json"), "rb").read()
sbom_sha = hashlib.sha256(sbom_raw).hexdigest()
assert len(sbom_raw) == manifest["sbom"]["size"]
assert sbom_sha == manifest["sbom"]["sha256"] == p["sbomDigest"]
assert manifest["sbom"]["file"] == "sbom.cdx.json"
assert manifest["sbom"]["format"] == "CycloneDX" and manifest["sbom"]["specVersion"] == "1.5"
sbom = json.loads(sbom_raw)
assert sbom["bomFormat"] == "CycloneDX" and sbom["specVersion"] == "1.5"
assert len(sbom.get("components", [])) > 0, "SBOM must list real module components"
assert sbom["metadata"]["tools"][0]["version"] == version

scan_raw = open(os.path.join(artifact, "scan-report.json"), "rb").read()
scan_sha = hashlib.sha256(scan_raw).hexdigest()
scan = json.loads(scan_raw)
assert scan["schemaVersion"] == 1 and scan["status"] == expected_scan
assert scan["toolVersion"] == ("v1.1.4-test-double" if expected_scan == "passed" else "v1.1.4")
assert scan["findingsCount"] == 0 and scan["findings"] == []
if expected_scan == "passed":
    assert manifest["scan"]["allowUnavailable"] is False and manifest["scan"]["reason"] == ""
    assert scan["allowUnavailable"] is False and scan["reason"] == ""
else:
    assert expected_scan == "skipped"
    assert manifest["scan"]["allowUnavailable"] is True and manifest["scan"]["reason"]
    assert scan["allowUnavailable"] is True and scan["reason"]
    assert "GOVULNCHECK_BIN" in manifest["scan"]["reason"] or "not present in GOMODCACHE" in manifest["scan"]["reason"]
assert manifest["scan"]["tool"] == "govulncheck" == scan["tool"]
assert manifest["scan"]["reportFile"] == "scan-report.json"
assert manifest["scan"]["reportSha256"] == scan_sha

sums_raw = open(os.path.join(artifact, "SHA256SUMS"), "rb").read()
assert hashlib.sha256(sums_raw).hexdigest() == manifest["checksums"]["sha256"]
sums = {}
for line in sums_raw.decode().splitlines():
    m = re.fullmatch(r"([0-9a-f]{64})  ([A-Za-z0-9._+-]+)", line)
    assert m, line
    sums[m.group(2)] = m.group(1)
assert set(sums) == {p["file"], "sbom.cdx.json", "scan-report.json"}
assert sums[p["file"]] == p["sha256"] and sums["sbom.cdx.json"] == sbom_sha and sums["scan-report.json"] == scan_sha

expected_entries = {"release-manifest.json", "sbom.cdx.json", "SHA256SUMS", "scan-report.json", p["file"]}
if signed == "yes":
    expected_entries.add("release-signature.json")
    signature = json.load(open(os.path.join(artifact, "release-signature.json"), encoding="utf-8"))
    assert signature["alg"] == "ed25519" and signature["schemaVersion"] == 1
    assert re.fullmatch(r"[0-9a-f]{64}", signature["digest"])
    assert re.fullmatch(r"[0-9a-f]{16}", signature["keyId"])
    assert signature["signature"]
assert set(os.listdir(artifact)) == expected_entries, sorted(os.listdir(artifact))
for name in expected_entries:
    assert os.path.isfile(os.path.join(artifact, name))
    assert (os.stat(os.path.join(artifact, name)).st_mode & 0o777) == 0o444, name
print(f"artifact assertions ok: version={version} platform={p['platform']} binary_sha256={p['sha256']} scan={expected_scan} signed={signed}")
PY
}

copy_artifact() {
  rm -rf "$2"
  mkdir -p "$(dirname "$2")"
  cp -R "$1" "$2"
  chmod -R u+w "$2"
}

step "准备：编译 CLI、复制干净源码快照到临时 Git 仓库、生成仓库外临时密钥"
(cd "$ROOT" && go build -o "$TMP/bin/metaweave-release" ./cmd/metaweave-release)
BIN="$TMP/bin/metaweave-release"
mkdir -p "$TMP/bin" "$TMP/src"
(cd "$ROOT" && git ls-files -z --cached --others --exclude-standard) |
while IFS= read -r -d '' f; do
  if [[ -f "$ROOT/$f" && ! -L "$ROOT/$f" ]]; then
    mkdir -p "$TMP/src/$(dirname "$f")"
    cp "$ROOT/$f" "$TMP/src/$f"
  fi
done
SRC="$TMP/src"
(
  cd "$SRC"
  git init -q
  git add -A
  git -c user.name='release-test' -c user.email='release-test@example.invalid' -c commit.gpgsign=false commit -q -m 'release test snapshot'
)
COMMIT=$(git -C "$SRC" rev-parse HEAD)
[[ -z "$(git -C "$SRC" status --porcelain)" ]] || fail "temp snapshot is not clean"
export RELEASE_ROOT="$SRC"
STORE="$TMP/store"
printf 'host_platform=%s commit=%s source_date_epoch=1700000000\n' "$HOST_PLATFORM" "$COMMIT"
pass "clean temp Git snapshot at $COMMIT"

"$BIN" keygen --out "$TMP/keys" >"$TMP/keygen.out" 2>"$TMP/keygen.err"
"$BIN" keygen --out "$TMP/keys-other" >"$TMP/keygen-other.out" 2>"$TMP/keygen-other.err"
KEYID=$(sed -n 's/^keyId=//p' "$TMP/keygen.out")
OTHER_KEYID=$(sed -n 's/^keyId=//p' "$TMP/keygen-other.out")
PRIV="$TMP/keys/release-signing-key.pem"
PUB="$TMP/keys/release-signing-key.pub.pem"
OTHER_PUB="$TMP/keys-other/release-signing-key.pub.pem"
[[ "$KEYID" =~ ^[0-9a-f]{16}$ ]] || fail "unexpected keyId $KEYID"
[[ "$KEYID" != "$OTHER_KEYID" ]] || fail "two generated keys must differ"
[[ "$(file_mode "$PRIV")" == "600" ]] || fail "private key mode is $(file_mode "$PRIV"), expected 600"
[[ "$(file_mode "$PUB")" == "644" ]] || fail "public key mode is $(file_mode "$PUB"), expected 644"
mkdir -p "$KEYRING"
cp "$PUB" "$KEYRING/release-signing-key.pub.pem"
chmod 0644 "$KEYRING/release-signing-key.pub.pem"
pass "keygen: ed25519 keyId=$KEYID private=0600 public=0644 (both under temp dir, outside repository)"

expect_fail_contains "keygen-inside-repo" "refusing to write signing keys inside repository" "$BIN" keygen --out "$SRC/leaked-keys"
[[ ! -e "$SRC/leaked-keys" ]] || fail "keygen wrote inside repository"

# 用于验证门禁的 govulncheck 测试替身（不是漏洞扫描器；不做任何网络/分析工作）。
cat >"$TMP/bin/govulncheck-test-double" <<'STUB'
#!/usr/bin/env bash
# Deterministic TEST DOUBLE for govulncheck; performs no real vulnerability analysis.
set -euo pipefail
json=0
for arg in "$@"; do [[ "$arg" == "-json" ]] && json=1; done
if [[ "$json" -ne 1 ]]; then echo "test double expects -json" >&2; exit 2; fi
printf '%s\n' '{"config":{"scanner_name":"govulncheck","scanner_version":"v1.1.4-test-double","scan_mode":"source"}}'
if [[ "${STUB_GOVULNCHECK_MODE:-clean}" == "findings" ]]; then
  printf '%s\n' '{"finding":{"osv":"GO-TEST-0001","fixed_version":"v9.9.9","trace":[{"module":"example.com/test","module_version":"v1.0.0","package":"example.com/test/pkg","function":"TestFunc"}]}}'
fi
STUB
chmod 0755 "$TMP/bin/govulncheck-test-double"
STUB_PATH="$TMP/bin/govulncheck-test-double"
MISSING_PATH="$TMP/bin/govulncheck-not-installed"
printf 'real_govulncheck_in_PATH=%s\n' "$(command -v govulncheck || echo none)"
printf 'cached_x_vuln_module=%s\n' "$(ls -d "${GOMODCACHE:-/nonexistent}/golang.org/x/vuln@v1.1.4" 2>/dev/null || echo none)"
printf 'note: passed-scan builds below use the deterministic govulncheck TEST DOUBLE, not real vulnerability analysis\n'

step "漏洞扫描不可用：默认 fail-closed，且不留下可提升制品"
if GOVULNCHECK_BIN="$MISSING_PATH" ALLOW_SCAN_UNAVAILABLE= SOURCE_DATE_EPOCH=1700000000 \
  "$BIN" build --version 0.8.0 --out "$STORE" --platforms current --root "$SRC" >"$TMP/build-unavailable.out" 2>"$TMP/build-unavailable.err"; then
  cat "$TMP/build-unavailable.out" >&2
  fail "build without scanner availability unexpectedly succeeded"
fi
grep -q 'vulnerability scanner unavailable' "$TMP/build-unavailable.err" || { cat "$TMP/build-unavailable.err" >&2; fail "missing unavailable reason"; }
[[ ! -e "$STORE/artifacts/0.8.0" ]] || fail "artifact 0.8.0 exists after rejected scan"
python3 - "$STORE/rejected/0.8.0-scan-report.json" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
assert r["status"] == "unavailable", r["status"]
assert r["allowUnavailable"] is False and r["findingsCount"] == 0
assert "not executable" in r["reason"] or "not present in GOMODCACHE" in r["reason"]
print("rejected scan report recorded: status=unavailable, allowUnavailable=false, reason=" + r["reason"][:140])
PY
pass "scanner unavailable -> build rejected before compilation; rejected/<version>-scan-report.json written"

step "漏洞扫描发现漏洞：findings 阻止构建（通过测试替身注入一条 finding）"
if GOVULNCHECK_BIN="$STUB_PATH" STUB_GOVULNCHECK_MODE=findings SOURCE_DATE_EPOCH=1700000000 \
  "$BIN" build --version 0.8.1 --out "$STORE" --platforms current --root "$SRC" >"$TMP/build-findings.out" 2>"$TMP/build-findings.err"; then
  cat "$TMP/build-findings.out" >&2
  fail "build with findings unexpectedly succeeded"
fi
grep -q 'vulnerability(s) found' "$TMP/build-findings.err" || grep -q 'GO-TEST-0001' "$TMP/build-findings.err" || grep -qi 'finding' "$TMP/build-findings.err" || { cat "$TMP/build-findings.err" >&2; fail "missing findings detail"; }
[[ ! -e "$STORE/artifacts/0.8.1" ]] || fail "artifact 0.8.1 exists after findings rejection"
python3 - "$STORE/rejected/0.8.1-scan-report.json" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
assert r["status"] == "failed" and r["findingsCount"] == 1, r
assert r["findings"][0]["osv"] == "GO-TEST-0001", r["findings"]
print("rejected scan report recorded: status=failed, findingsCount=1, osv=GO-TEST-0001")
PY
pass "findings -> build rejected before compilation"

step "仅开发环境显式降级：ALLOW_SCAN_UNAVAILABLE=1 构建 0.8.0，manifest.scan.status=skipped 且写入原因"
GOVULNCHECK_BIN="$MISSING_PATH" ALLOW_SCAN_UNAVAILABLE=1 SOURCE_DATE_EPOCH=1700000000 \
  "$BIN" build --version 0.8.0 --out "$STORE" --platforms current --root "$SRC" >"$TMP/build-080.out" 2>"$TMP/build-080.err" ||
  { cat "$TMP/build-080.err" >&2; fail "explicit dev scan degradation failed"; }
grep -q '^scan=skipped$' "$TMP/build-080.out" || { cat "$TMP/build-080.out"; fail "build did not report scan=skipped"; }
A080=$(sed -n 's/^artifact=//p' "$TMP/build-080.out")
[[ -d "$A080" ]] || fail "missing artifact dir from build output"
assert_artifact "$A080" 0.8.0 skipped no
[[ "$(git -C "$SRC" status --porcelain)" == "" ]] || fail "build dirty-check failed: snapshot should stay clean"
[[ "$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["commit"])' "$A080/release-manifest.json")" == "$COMMIT" ]] || fail "manifest commit mismatch"
pass "0.8.0 built from clean snapshot: commit=$COMMIT buildTime=2023-11-14T22:13:20Z (SOURCE_DATE_EPOCH) scan=skipped with reason"

step "签名前：verify/promote 必须因缺少签名失败；无受信公钥也必须失败"
expect_fail_contains "verify-unsigned" "missing release-signature.json" "$BIN" verify --artifact "$A080" --public-key "$PUB"
expect_fail_contains "verify-no-trust-anchor" "no trusted public key provided" "$BIN" verify --artifact "$A080"
expect_fail_contains "promote-unsigned" "missing release-signature.json" "$BIN" promote --out "$STORE" --env test --version 0.8.0 --operator tester --public-key "$PUB"

step "签名 0.8.0，并用显式公钥与受信 keyring 校验"
"$BIN" sign --out "$STORE" --version 0.8.0 --key "$PRIV" >"$TMP/sign-080.out" 2>"$TMP/sign-080.err"
grep -q "^keyId=$KEYID$" "$TMP/sign-080.out" || { cat "$TMP/sign-080.out"; fail "sign keyId mismatch"; }
assert_artifact "$A080" 0.8.0 skipped yes
"$BIN" verify --out "$STORE" --version 0.8.0 --public-key "$PUB" >"$TMP/verify-080.out" 2>"$TMP/verify-080.err" || { cat "$TMP/verify-080.err" >&2; fail "verify 0.8.0 failed"; }
grep -q '^verify=ok$' "$TMP/verify-080.out" || fail "verify output missing verify=ok"
grep -q "^keyId=$KEYID$" "$TMP/verify-080.out" || fail "verify keyId mismatch"
"$BIN" verify --artifact "$A080" --keyring "$KEYRING" >"$TMP/verify-080-keyring.out" 2>"$TMP/verify-080-keyring.err" || { cat "$TMP/verify-080-keyring.err" >&2; fail "keyring verify failed"; }
grep -q '^verify=ok$' "$TMP/verify-080-keyring.out" || fail "keyring verify output missing verify=ok"
cat "$TMP/verify-080.out"
pass "sign 0.8.0 + verify with --public-key and --keyring"

expect_fail_contains "verify-wrong-public-key" "is not trusted" "$BIN" verify --artifact "$A080" --public-key "$OTHER_PUB"
expect_fail_contains "verify-wrong-keyring" "is not trusted" "$BIN" verify --artifact "$A080" --keyring "$TMP/keys-other"

step "篡改检测：任意文件/字节/签名、未知平台、额外文件、缺签名均必须失败"
T="$TMP/tamper"
copy_artifact "$A080" "$T/binary"; printf '\000' >>"$T/binary/$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["platforms"][0]["file"])' "$A080/release-manifest.json")"
expect_fail_contains "tamper-binary-append" "digest or size does not match manifest" "$BIN" verify --artifact "$T/binary" --public-key "$PUB"

copy_artifact "$A080" "$T/manifest"
sed 's/"version": "0.8.0"/"version": "0.8.1"/' "$A080/release-manifest.json" >"$T/manifest/release-manifest.json.new"
mv "$T/manifest/release-manifest.json.new" "$T/manifest/release-manifest.json"
expect_fail_contains "tamper-manifest" "invalid release-manifest.json" "$BIN" verify --artifact "$T/manifest" --public-key "$PUB"

copy_artifact "$A080" "$T/sbom"; printf '\n' >>"$T/sbom/sbom.cdx.json"
expect_fail_contains "tamper-sbom" "sbom.cdx.json digest or size does not match manifest" "$BIN" verify --artifact "$T/sbom" --public-key "$PUB"

copy_artifact "$A080" "$T/checksums"; printf '\n' >>"$T/checksums/SHA256SUMS"
expect_fail_contains "tamper-checksums" "SHA256SUMS digest does not match manifest" "$BIN" verify --artifact "$T/checksums" --public-key "$PUB"

copy_artifact "$A080" "$T/scanreport"; printf ' ' >>"$T/scanreport/scan-report.json"
expect_fail_contains "tamper-scan-report" "scan report digest does not match manifest" "$BIN" verify --artifact "$T/scanreport" --public-key "$PUB"

copy_artifact "$A080" "$T/signature"
python3 - "$T/signature/release-signature.json" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p))
d["signature"] = ("A" if d["signature"][0] != "A" else "B") + d["signature"][1:]
open(p, "w").write(json.dumps(d, indent=2) + "\n")
PY
expect_fail_contains "tamper-signature-bytes" "Ed25519 signature verification failed" "$BIN" verify --artifact "$T/signature" --public-key "$PUB"

copy_artifact "$A080" "$T/platform"
sed "s|\"platform\": \"$HOST_PLATFORM\"|\"platform\": \"windows/amd64\"|" "$A080/release-manifest.json" >"$T/platform/release-manifest.json.new"
mv "$T/platform/release-manifest.json.new" "$T/platform/release-manifest.json"
expect_fail_contains "unknown-platform" "unsupported platform" "$BIN" verify --artifact "$T/platform" --public-key "$PUB"

copy_artifact "$A080" "$T/extra"; printf 'x' >"$T/extra/unexpected.bin"
expect_fail_contains "unexpected-file" "unexpected entry" "$BIN" verify --artifact "$T/extra" --public-key "$PUB"

copy_artifact "$A080" "$T/missing"; rm -f "$T/missing/release-signature.json"
expect_fail_contains "missing-signature" "missing release-signature.json" "$BIN" verify --artifact "$T/missing" --public-key "$PUB"

step "密钥卫生：私钥权限非 0600、私钥位于仓库内、覆盖已有签名都必须拒绝"
copy_artifact "$A080" "$T/unsigned"; rm -f "$T/unsigned/release-signature.json"
mkdir -p "$TMP/badkeys"; cp "$PRIV" "$TMP/badkeys/k.pem"; chmod 0644 "$TMP/badkeys/k.pem"
expect_fail_contains "sign-bad-key-perms" "must be 0600" "$BIN" sign --artifact "$T/unsigned" --key "$TMP/badkeys/k.pem"
cp "$PRIV" "$SRC/leaked-private.pem"; chmod 0600 "$SRC/leaked-private.pem"
expect_fail_contains "sign-key-inside-repo" "refusing to use a signing key inside repository" "$BIN" sign --artifact "$T/unsigned" --key "$SRC/leaked-private.pem"
rm -f "$SRC/leaked-private.pem"
expect_fail_contains "sign-refuses-overwrite" "refusing to overwrite an existing signature" "$BIN" sign --out "$STORE" --version 0.8.0 --key "$PRIV"

step "通过测试替身（clean）构建并通过扫描门禁的 0.9.0 与 1.0.0"
for V in 0.9.0 1.0.0; do
  GOVULNCHECK_BIN="$STUB_PATH" SOURCE_DATE_EPOCH=1700000000 \
    "$BIN" build --version "$V" --out "$STORE" --platforms current --root "$SRC" >"$TMP/build-$V.out" 2>"$TMP/build-$V.err" ||
    { cat "$TMP/build-$V.err" >&2; fail "build $V failed"; }
  grep -q '^scan=passed$' "$TMP/build-$V.out" || { cat "$TMP/build-$V.out"; fail "build $V did not report scan=passed"; }
  A=$(sed -n 's/^artifact=//p' "$TMP/build-$V.out")
  assert_artifact "$A" "$V" passed no
  "$BIN" sign --out "$STORE" --version "$V" --key "$PRIV" >"$TMP/sign-$V.out" 2>"$TMP/sign-$V.err" || { cat "$TMP/sign-$V.err" >&2; fail "sign $V failed"; }
  assert_artifact "$A" "$V" passed yes
  "$BIN" verify --out "$STORE" --version "$V" --public-key "$PUB" >"$TMP/verify-$V.out" 2>"$TMP/verify-$V.err" || { cat "$TMP/verify-$V.err" >&2; fail "verify $V failed"; }
  grep -q '^verify=ok$' "$TMP/verify-$V.out" || fail "verify $V output missing verify=ok"
  pass "0.9.0/1.0.0 build+sign+verify: version=$V scan=passed (TEST DOUBLE) $(grep '^digest=' "$TMP/verify-$V.out")"
done
A090=$(sed -n 's/^artifact=//p' "$TMP/build-0.9.0.out")
A100=$(sed -n 's/^artifact=//p' "$TMP/build-1.0.0.out")

step "不可变仓库：同一版本号不能再次构建覆盖（即使有有效扫描替身）"
if GOVULNCHECK_BIN="$STUB_PATH" SOURCE_DATE_EPOCH=1700000000 \
  "$BIN" build --version 0.9.0 --out "$STORE" --platforms current --root "$SRC" >"$TMP/build-rebuild.out" 2>"$TMP/build-rebuild.err"; then
  cat "$TMP/build-rebuild.out" >&2
  fail "rebuild of existing version unexpectedly succeeded"
fi
grep -qi 'already exists\|immutable\|refusing' "$TMP/build-rebuild.err" || { cat "$TMP/build-rebuild.err" >&2; fail "rebuild rejection reason unclear"; }
"$BIN" verify --out "$STORE" --version 0.9.0 --public-key "$PUB" >/dev/null
pass "existing 0.9.0 artifact preserved; overwrite rejected: $(grep -m1 'metaweave-release: error:' "$TMP/build-rebuild.err" | cut -c1-200)"

step "提升门禁：禁止跳过前置环境，测试环境允许 skipped，staging/prod 要求 passed"
expect_fail_contains "promote-skip-test-to-staging" "predecessor environment test" \
  "$BIN" promote --out "$STORE" --env staging --version 0.9.0 --operator alice --public-key "$PUB"
expect_fail_contains "promote-skip-to-prod-empty" "predecessor environment staging" \
  "$BIN" promote --out "$STORE" --env prod --version 0.9.0 --operator alice --public-key "$PUB"
"$BIN" promote --out "$STORE" --env test --version 0.8.0 --operator alice --public-key "$PUB" --reason "dev only skipped scan" >"$TMP/p-080-test.out"
grep -q 'environment=test version=0.8.0' "$TMP/p-080-test.out" || fail "0.8.0 promote to test failed"
expect_fail_contains "promote-skipped-to-staging" "scan.status must be passed" \
  "$BIN" promote --out "$STORE" --env staging --version 0.8.0 --operator alice --public-key "$PUB"
"$BIN" promote --out "$STORE" --env test --version 0.9.0 --operator alice --public-key "$PUB" --reason "test candidate" >"$TMP/p-090-test.out"
grep -q 'promote=changed environment=test version=0.9.0 previous=0.8.0' "$TMP/p-090-test.out" || { cat "$TMP/p-090-test.out"; fail "0.9.0 promote to test unexpected"; }
expect_fail_contains "promote-test-direct-to-prod" "predecessor environment staging" \
  "$BIN" promote --out "$STORE" --env prod --version 0.9.0 --operator alice --public-key "$PUB"
pass "direct test->prod rejected even for passed artifact"

step "提升 test -> staging -> prod 0.9.0；验证幂等与历史不重复"
"$BIN" promote --out "$STORE" --env staging --version 0.9.0 --operator bob --public-key "$PUB" --reason "staging validation" >"$TMP/p-090-staging.out"
grep -q 'promote=changed environment=staging version=0.9.0 previous= ' "$TMP/p-090-staging.out" || grep -q 'promote=changed environment=staging version=0.9.0' "$TMP/p-090-staging.out" || { cat "$TMP/p-090-staging.out"; fail "0.9.0 promote staging unexpected"; }
"$BIN" promote --out "$STORE" --env prod --version 0.9.0 --operator carol --public-key "$PUB" --reason "first production release" >"$TMP/p-090-prod.out"
grep -q 'promote=changed environment=prod version=0.9.0' "$TMP/p-090-prod.out" || { cat "$TMP/p-090-prod.out"; fail "0.9.0 promote prod unexpected"; }
prod_count() { "$BIN" status --out "$STORE" --json | python3 -c 'import json,sys; print(len([e for e in json.load(sys.stdin)["environments"] if e["environment"]=="prod"][0]["history"]))'; }
BEFORE=$(prod_count)
"$BIN" promote --out "$STORE" --env prod --version 0.9.0 --operator carol --public-key "$PUB" --reason "idempotency probe" >"$TMP/p-090-prod-idem.out"
grep -q '^promote=unchanged-idempotent environment=prod version=0.9.0' "$TMP/p-090-prod-idem.out" || { cat "$TMP/p-090-prod-idem.out"; fail "idempotent promote output unexpected"; }
AFTER=$(prod_count)
[[ "$BEFORE" == "$AFTER" && "$AFTER" == 1 ]] || fail "idempotent promote changed history ($BEFORE -> $AFTER)"
pass "0.9.0 promoted through test/staging/prod; repeat prod promotion was a no-op (history length $AFTER)"

step "提升 1.0.0 到全部环境，然后回退 prod 到 0.9.0 并记录操作者/原因"
"$BIN" promote --out "$STORE" --env test --version 1.0.0 --operator alice --public-key "$PUB" --reason "1.0.0 candidate" >"$TMP/p-100-test.out"
"$BIN" promote --out "$STORE" --env staging --version 1.0.0 --operator bob --public-key "$PUB" --reason "staging validation" >"$TMP/p-100-staging.out"
"$BIN" promote --out "$STORE" --env prod --version 1.0.0 --operator carol --public-key "$PUB" --reason "1.0.0 production release" >"$TMP/p-100-prod.out"
for f in test staging prod; do grep -q '^promote=changed' "$TMP/p-100-$f.out" || { cat "$TMP/p-100-$f.out"; fail "1.0.0 promote $f failed"; }; done
expect_fail_contains "rollback-missing-reason" "requires a non-empty reason" \
  "$BIN" rollback --out "$STORE" --env prod --to 0.9.0 --operator release-manager --public-key "$PUB"
expect_fail_contains "rollback-unknown-version" "not found in store" \
  "$BIN" rollback --out "$STORE" --env prod --to 9.9.9 --operator release-manager --reason "bad target" --public-key "$PUB"
"$BIN" rollback --out "$STORE" --env prod --to 0.9.0 --operator release-manager --reason "regression detected" --public-key "$PUB" >"$TMP/rollback-prod.out"
grep -q '^rollback=changed environment=prod version=0.9.0 previous=1.0.0' "$TMP/rollback-prod.out" || { cat "$TMP/rollback-prod.out"; fail "rollback output unexpected"; }
AFTER_RB=$(prod_count)
[[ "$AFTER_RB" == "$((AFTER + 2))" ]] || fail "expected prod history $((AFTER + 2)), got $AFTER_RB"
pass "rollback prod 1.0.0 -> 0.9.0 recorded (reason='regression detected', operator='release-manager'); history length $AFTER_RB"

step "回滚后可再次提升 1.0.0；yank 拒绝当前在用版本，yank 后不能提升/回滚到该版本"
"$BIN" promote --out "$STORE" --env prod --version 1.0.0 --operator carol --public-key "$PUB" --reason "roll forward after fix" >"$TMP/p-100-prod-again.out"
grep -q '^promote=changed environment=prod version=1.0.0 previous=0.9.0' "$TMP/p-100-prod-again.out" || { cat "$TMP/p-100-prod-again.out"; fail "roll-forward promote unexpected"; }
expect_fail_contains "yank-in-use-version" "currently promoted in environment" \
  "$BIN" yank --out "$STORE" --version 1.0.0 --operator security --reason "should refuse"
"$BIN" yank --out "$STORE" --version 0.9.0 --operator security --reason "superseded by 1.0.0" >"$TMP/yank-090.out"
grep -q '^yank=ok version=0.9.0' "$TMP/yank-090.out" || { cat "$TMP/yank-090.out"; fail "yank 0.9.0 unexpected"; }
expect_fail_contains "rollback-to-yanked" "is yanked" \
  "$BIN" rollback --out "$STORE" --env prod --to 0.9.0 --operator release-manager --reason "try yanked" --public-key "$PUB"
expect_fail_contains "promote-yanked-to-test" "is yanked" \
  "$BIN" promote --out "$STORE" --env test --version 0.9.0 --operator alice --public-key "$PUB"
pass "yank lifecycle: in-use version protected; yanked 0.9.0 refused for rollback and promotion"

step "状态与审计记录核验（operator、时间、上一版本、摘要、动作、yank）"
"$BIN" status --out "$STORE" --json >"$TMP/status.json"
python3 - "$TMP/status.json" "$KEYID" "$BEFORE" <<'PY'
import json, re, sys
status, key_id, before = json.load(open(sys.argv[1])), sys.argv[2], int(sys.argv[3])
assert status["schemaVersion"] == 1
envs = {e["environment"]: e for e in status["environments"]}
assert list(envs) == ["test", "staging", "prod"]
assert envs["test"]["currentVersion"] == "1.0.0"
assert [r["version"] for r in envs["test"]["history"]] == ["0.8.0", "0.9.0", "1.0.0"]
t = envs["test"]["history"]
assert [r["previousVersion"] for r in t] == ["", "0.8.0", "0.9.0"]
assert [r["action"] for r in t] == ["promote", "promote", "promote"]
assert t[0]["scanStatus"] == "skipped" and t[0]["operator"] == "alice"
assert envs["staging"]["currentVersion"] == "1.0.0"
assert [(r["version"], r["previousVersion"], r["operator"]) for r in envs["staging"]["history"]] == [("0.9.0", "", "bob"), ("1.0.0", "0.9.0", "bob")]
assert envs["prod"]["currentVersion"] == "1.0.0"
prod = envs["prod"]["history"]
assert [r["action"] for r in prod] == ["promote", "promote", "rollback", "promote"], prod
assert [r["version"] for r in prod] == ["0.9.0", "1.0.0", "0.9.0", "1.0.0"]
assert [r["previousVersion"] for r in prod] == ["", "0.9.0", "1.0.0", "0.9.0"]
assert [r["operator"] for r in prod] == ["carol", "carol", "release-manager", "carol"]
rb = prod[2]
assert rb["reason"] == "regression detected" and rb["scanStatus"] == "passed"
assert prod[1]["reason"] == "1.0.0 production release"
assert prod[3]["reason"] == "roll forward after fix"
assert len(prod) == before + 3, (len(prod), before)  # 0.9.0 promote, rollback, 1.0.0 roll-forward each add one record
for env in envs.values():
    assert [r["sequence"] for r in env["history"]] == list(range(1, len(env["history"]) + 1))
    for r in env["history"]:
        assert re.fullmatch(r"[0-9a-f]{64}", r["artifactDigest"])
        assert r["signatureKeyId"] == key_id and r["scanStatus"] in ("passed", "skipped")
        assert r["operator"] and re.fullmatch(r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z", r["at"]), r["at"]
    assert env["currentDigest"] == env["history"][-1]["artifactDigest"]
    assert env["currentVersion"] == env["history"][-1]["version"]
assert [y["version"] for y in status["yanked"]] == ["0.9.0"], status["yanked"]
y = status["yanked"][0]
assert y["operator"] == "security" and y["reason"] == "superseded by 1.0.0" and re.fullmatch(r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z", y["at"])
print("status assertions ok: test history=3, staging history=2, prod history=4 (promote,promote,rollback,promote); current versions=1.0.0; yanked=0.9.0")
PY
pass "all environment histories, operator/time/previous/digest fields and yank list verified"

step "管道包装脚本冒烟：scripts/release/pipeline.sh verify 通过（RELEASE_BIN 指向本次测试 CLI）"
RELEASE_BIN="$BIN" RELEASE_ROOT="$SRC" "$ROOT/scripts/release/pipeline.sh" verify --artifact "$A090" --public-key "$PUB" >"$TMP/pipeline-verify.out" 2>"$TMP/pipeline-verify.err" ||
  { cat "$TMP/pipeline-verify.err" >&2; fail "pipeline.sh verify failed"; }
grep -q '^verify=ok$' "$TMP/pipeline-verify.out" || fail "pipeline.sh verify output unexpected"
pass "scripts/release/pipeline.sh dispatches to cmd/metaweave-release and verifies 0.9.0"

if [[ "${RELEASE_TEST_REPRO:-0}" == "1" ]]; then
  step "可选可复现性验证：同一 SOURCE_DATE_EPOCH/同一源码在另一仓库重建 0.9.0，二进制摘要应一致"
  STORE_REPRO="$TMP/store-repro"
  GOVULNCHECK_BIN="$STUB_PATH" SOURCE_DATE_EPOCH=1700000000 \
    "$BIN" build --version 0.9.0 --out "$STORE_REPRO" --platforms current --root "$SRC" >"$TMP/build-repro.out" 2>"$TMP/build-repro.err" ||
    { cat "$TMP/build-repro.err" >&2; fail "repro build failed"; }
  AREPRO=$(sed -n 's/^artifact=//p' "$TMP/build-repro.out")
  "$BIN" sign --out "$STORE_REPRO" --version 0.9.0 --key "$PRIV" >/dev/null
  FIRST=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["platforms"][0]["sha256"])' "$A090/release-manifest.json")
  SECOND=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["platforms"][0]["sha256"])' "$AREPRO/release-manifest.json")
  [[ "$FIRST" == "$SECOND" ]] || fail "binary not reproducible: $FIRST vs $SECOND"
  pass "reproducible binary: two clean builds of 0.9.0 with SOURCE_DATE_EPOCH=1700000000 both sha256=$FIRST"
fi

if [[ "${RELEASE_TEST_REAL_SCAN:-0}" == "1" ]]; then
  step "可选真实 govulncheck 扫描（要求已安装或已缓存，不联网；未设置则默认不执行）"
  ( unset GOVULNCHECK_BIN STUB_GOVULNCHECK_MODE
    "$BIN" scan --root "$SRC" --target "./..." --report "$TMP/real-scan.json" >"$TMP/real-scan.out" 2>"$TMP/real-scan.err" ) ||
    { cat "$TMP/real-scan.err" >&2; fail "real govulncheck scan failed/unavailable"; }
  cat "$TMP/real-scan.out"
  pass "real govulncheck scan completed (see report status above)"
fi

printf '\nALL RELEASE PIPELINE E2E CHECKS PASSED\n'
printf 'artifact checks: manifests/SBOM/sha256sums/scan-report verified; tamper/keys/gates/promotion/rollback/yank verified\n'
printf 'note: passed-scan artifacts were produced with a deterministic TEST DOUBLE for govulncheck; no real vulnerability scan was claimed\n'
