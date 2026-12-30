#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
MetaWeave T-001 权限鉴权与默认拒绝收口 —— 黑盒验收脚本（QA 左移，R5）。

覆盖 AC-01 ~ AC-08（保持 AC 编号不变），可重复执行，仅依赖 Python3 标准库 +
宿主机 docker + 容器内 go 工具链，不引入第三方 Python 依赖。

执行模型（正式验收说明）：
  * 脚本运行在 N100 宿主机；被测代码在 qa-runner 容器内用 go 编译（产物落共享挂载）。
  * 被测二进制 serve/migrate/token/account/admin 都在 qa-runner 容器内执行，
    数据库走容器网络 dev-postgres:5432；宿主机经 127.0.0.1:181xx 的 docker 端口映射访问服务。
  * 数据库创建/种子/审计检查经 docker exec metaweave-dev-postgres psql 执行，
    库名严格 metaweave_qa_t001_<随机>_test，用完 DROP DATABASE ... WITH (FORCE)。

运行：
  python3 tests/qa/t001/run_acceptance.py --help
  python3 tests/qa/t001/run_acceptance.py                      # 默认被测代码 = /workspace（旧基线）
  python3 tests/qa/t001/run_acceptance.py --base-ref 108d083   # 测试指定 commit
  python3 tests/qa/t001/run_acceptance.py --self-test          # 仅验证断言引擎（假 HTTP 后端）
  python3 tests/qa/t001/run_acceptance.py --skip-ac08 --skip-web-assert   # 快速调试
退出码：全部 AC 通过 = 0；任何一条失败 = 非 0。严禁吞异常当 PASS。
"""

import argparse
import http.client
import http.server
import json
import os
import re
import secrets
import shlex
import shutil
import socket
import subprocess
import sys
import threading
import time
import uuid
from pathlib import Path

# ============================================================================
# 顶部可配置常量（R3 交付报告核实后的真实值集中于此）
# ============================================================================

QA_CONTAINER = "metaweave-qa-runner"
DEV_POSTGRES_CONTAINER = "metaweave-dev-postgres"
DEV_POSTGRES_USER = "metaweave"
DEV_POSTGRES_PASSWORD = "metaweave"
DEV_POSTGRES_NET_HOST = "dev-postgres"   # 容器网络内主机名（容器内命令使用）
DEV_POSTGRES_NET_PORT = 5432

DB_NAME_PREFIX = "metaweave_qa_t001_"
DB_NAME_SUFFIX = "_test"
PORT_RANGE = range(18100, 18120)        # 只允许 18100-18119

PLATFORM_RESOURCE = "platform"
ACTION_PERMISSION_MANAGE = "permission.manage"
ACTION_PACKAGE_MANAGE = "package.manage"
PLATFORM_ADMIN_ROLE = "platform_admin"

FORBIDDEN_MESSAGE = "当前账号无权执行此操作，请联系管理员授权"
FORBIDDEN_CODE = "forbidden"

MANIFEST_API_VERSION = "metaweave/v1alpha1"
MANIFEST_KIND = "PackageManifest"

TEST_PASSWORD = "Qa-T001-Passw0rd!"
JWT_TTL = "1h"
TEST_BASE_REF = "e0e9d28"

CONTAINER_WORKSPACE = "/workspace"
BIN_CONTAINER = "/workspace/tests/qa/t001/.bin/metaweave"
BIN_LOG_CONTAINER = "/workspace/tests/qa/t001/.bin/serve.log"
BIN_PID_CONTAINER = "/workspace/tests/qa/t001/.bin/serve.pid"

HTTP_OK = 200
HTTP_CREATED = 201
HTTP_NO_CONTENT = 204
HTTP_BAD_REQUEST = 400
HTTP_UNAUTHORIZED = 401
HTTP_FORBIDDEN = 403
HTTP_NOT_FOUND = 404


# ============================================================================
# 基础工具
# ============================================================================

def log(msg):
    print(msg, flush=True)


def shq(s):
    return shlex.quote(str(s))


def run_capture(cmd, timeout=300, input_text=None):
    p = subprocess.run(cmd, input=input_text if input_text is not None else None,
                       capture_output=True, text=True, timeout=timeout)
    return p.returncode, (p.stdout or ""), (p.stderr or "")


def docker_psql(db, sql, timeout=120):
    rc, out, err = run_capture(
        ["docker", "exec", DEV_POSTGRES_CONTAINER, "psql",
         "-U", DEV_POSTGRES_USER, "-d", db, "-tAc", sql], timeout=timeout)
    if rc != 0:
        raise RuntimeError(f"psql({db}) rc={rc}: {err.strip()}")
    return out.strip()


def docker_exec_container(container, cmd, timeout=1200):
    rc, out, err = run_capture(
        ["docker", "exec", container, "bash", "-c", cmd], timeout=timeout)
    return rc, out, err


def docker_qarunner(cmd, timeout=1200):
    return docker_exec_container(QA_CONTAINER, cmd, timeout=timeout)


def find_free_port():
    """在 qa-runner 容器内 bind 探测 18100-18119 的空闲端口（宿主 docker-proxy 会接受连接，无法在宿主侧探测）。"""
    code = (
        "import socket, random\n"
        "ports=list(range(18100,18120))\n"
        "random.shuffle(ports)\n"
        "for p in ports:\n"
        "    s=socket.socket()\n"
        "    try:\n"
        "        s.bind(('0.0.0.0', p)); s.close(); print(p); break\n"
        "    except OSError:\n"
        "        s.close()\n"
        "else:\n"
        "    print('')"
    )
    rc, out, err = run_capture(["docker", "exec", QA_CONTAINER, "python3", "-c", code], timeout=60)
    port = out.strip()
    if port.isdigit():
        return int(port)
    raise RuntimeError(f"18100-18119 无空闲端口（{err.strip()}）")


def random_id(n=6):
    return secrets.token_hex(n)


# ============================================================================
# 断言引擎
# ============================================================================

class ACResult:
    def __init__(self, code):
        self.code = code
        self.items = []

    def check(self, cond, desc):
        ok = bool(cond)
        self.items.append((ok, desc))
        log(f"    [{'PASS' if ok else 'FAIL'}] {desc}")
        return ok

    @property
    def ok(self):
        return all(ok for ok, _ in self.items)

    def failures(self):
        return [d for ok, d in self.items if not ok]


class Resp:
    def __init__(self, status, body, text):
        self.status = status
        self.body = body
        self.text = text

    def code(self):
        return self.body.get("code") if isinstance(self.body, dict) else None

    def message(self):
        return self.body.get("message") if isinstance(self.body, dict) else None


def http_call(host, port, method, path, token=None, json_body=None, raw_body=None,
              content_type=None, headers=None, timeout=25):
    conn = http.client.HTTPConnection(host, port, timeout=timeout)
    hdrs = {"Accept": "application/json"}
    if token:
        hdrs["Authorization"] = "Bearer " + token
    if headers:
        hdrs.update(headers)
    payload = None
    if raw_body is not None:
        payload = raw_body.encode("utf-8")
    elif json_body is not None:
        payload = json.dumps(json_body).encode("utf-8")
    if payload is not None and not content_type:
        content_type = "application/json"
    if content_type:
        hdrs["Content-Type"] = content_type
    try:
        conn.request(method, path, body=payload, headers=hdrs)
        resp = conn.getresponse()
        data = resp.read()
        text = data.decode("utf-8", "replace")
        body = None
        if text:
            try:
                body = json.loads(text)
            except Exception:
                body = None
        return Resp(resp.status, body, text)
    finally:
        conn.close()


def resp_is_forbidden(r):
    return (r.status == HTTP_FORBIDDEN and r.code() == FORBIDDEN_CODE
            and isinstance(r.message(), str) and r.message().strip() != "")


def expect_forbidden(ac, r, desc):
    ok = resp_is_forbidden(r)
    extra = f" (http={r.status}, code={r.code()!r}, body={r.text[:160]!r})"
    ac.check(ok, f"{desc}: 403+forbidden+非空 message" + ("" if ok else extra))


def expect_status(ac, r, want_status, want_code=None, desc=""):
    ok = (r.status == want_status) and (want_code is None or r.code() == want_code)
    extra = f" (http={r.status}, code={r.code()!r}, body={r.text[:160]!r})"
    ac.check(ok, f"{desc}: HTTP {want_status}" + (f" code={want_code}" if want_code else "")
             + ("" if ok else extra))
    return ok


def expect_success(ac, r, want_status, desc=""):
    return expect_status(ac, r, want_status, None, desc)


# ============================================================================
# 被测环境
# ============================================================================

class TestEnv:
    def __init__(self, args):
        self.args = args
        self.repo_root = Path(__file__).resolve().parents[3]
        self.run_id = random_id()
        self.db_name = f"{DB_NAME_PREFIX}{random_id()}{DB_NAME_SUFFIX}"
        self.net_db_url = (f"postgres://{DEV_POSTGRES_USER}:{DEV_POSTGRES_PASSWORD}"
                           f"@{DEV_POSTGRES_NET_HOST}:{DEV_POSTGRES_NET_PORT}/{self.db_name}")
        self.bin_host = self.repo_root / "tests" / "qa" / "t001" / ".bin" / "metaweave"
        self.src_host = None
        self.src_container = None
        self.jwt_secret = secrets.token_hex(32)
        self.http_port = find_free_port()
        self.server_pid_file = self.repo_root / "tests" / "qa" / "t001" / ".bin" / "serve.pid"
        self._last_res_id = None
        # 容器内命令 env（数据库走容器网络 dev-postgres:5432）
        self.container_env = {
            "METAWEAVE_DATABASE_URL": self.net_db_url,
            "METAWEAVE_ENV": "production",
            "METAWEAVE_AUTH_MODE": "jwt",
            "METAWEAVE_AUTH_JWT_SECRET": self.jwt_secret,
            "METAWEAVE_LOG_LEVEL": "warn",
            "METAWEAVE_DMS_BLOB_DIR": f"/tmp/mwqa-{self.run_id}/blobs",
        }
        self.admin_principal = None
        self.admin_token = None
        self.admin_username = None

    # ---- 容器内命令执行 ----

    def run_container(self, argv, env=None, stdin=None, background=False, timeout=300):
        env = env if env is not None else self.container_env
        cmd = ["docker", "exec", "-w", CONTAINER_WORKSPACE]
        if background:
            cmd.append("-d")
        elif stdin is not None:
            cmd.append("-i")
        for k, v in env.items():
            cmd += ["-e", f"{k}={v}"]
        cmd += [QA_CONTAINER, *argv]
        if background:
            p = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
            return p.returncode, (p.stdout or ""), (p.stderr or "")
        return run_capture(cmd, input_text=stdin, timeout=timeout)

    def cli(self, *args, stdin=None, timeout=180):
        return self.run_container([BIN_CONTAINER, *[str(a) for a in args]],
                                  stdin=stdin, timeout=timeout)

    def spawn_serve(self, env_overrides=None, port=None):
        """在容器内后台启动 serve，返回容器内 PID。"""
        port = port or self.http_port
        env = dict(self.container_env)
        env["METAWEAVE_HTTP_ADDR"] = f"0.0.0.0:{port}"
        if env_overrides:
            env.update(env_overrides)
        cmd = (f"nohup {shq(BIN_CONTAINER)} serve >> {shq(BIN_LOG_CONTAINER)} 2>&1 "
               f"< /dev/null & echo $!")
        rc, out, err = self.run_container(["bash", "-c", cmd], env=env, background=False)
        pid = out.strip().splitlines()[-1] if out.strip() else ""
        if not pid.isdigit():
            raise RuntimeError(f"启动 serve 失败 rc={rc}: {err}")
        return pid

    def kill_container_pid(self, pid):
        self.run_container(["bash", "-c", f"kill {shq(pid)} 2>/dev/null || true"])

    # ---- 源码定位与编译 ----

    def resolve_source(self):
        if self.args.base_ref:
            self.src_container = f"{CONTAINER_WORKSPACE}/tests/qa/t001/.qa-src"
            self.src_host = self.repo_root / "tests" / "qa" / "t001" / ".qa-src"
        elif self.args.worktree:
            w = self.args.worktree
            if w.startswith("/workspace"):
                self.src_container = w.rstrip("/")
                rel = w[len("/workspace"):].lstrip("/")
                self.src_host = self.repo_root / rel if rel else self.repo_root
            else:
                self.src_host = Path(w).resolve()
                try:
                    self.src_container = f"{CONTAINER_WORKSPACE}/" + str(
                        self.src_host.relative_to(self.repo_root))
                except ValueError:
                    raise SystemExit(
                        f"--worktree {w!r} 需在 QA 挂载目录 {self.repo_root} 内；"
                        f"测试任意提交请用 --base-ref <commit>")
        else:
            self.src_container = CONTAINER_WORKSPACE
            self.src_host = self.repo_root

    def build_binary(self):
        log(f"[BUILD] 源码 {self.src_container}")
        self.bin_host.parent.mkdir(parents=True, exist_ok=True)
        if self.args.base_ref:
            ref = self.args.base_ref
            # QA worktree 是链接 worktree（.git 指向主仓），git 命令必须在宿主机执行
            rcF, oF, eF = run_capture(["git", "-C", str(self.repo_root), "fetch", "origin"], timeout=600)
            if rcF != 0:
                raise SystemExit(f"git fetch origin failed: {eF}")
            archive_ref = ref
            if not re.fullmatch(r"[0-9a-fA-F]{7,40}", ref):
                archive_ref = ref if ref.startswith("origin/") else f"origin/{ref}"
            # 清理与导出：删除用容器 root（此前 make build 产物为 root 属主），导出用宿主机 git
            docker_qarunner(f"rm -rf {shq(self.src_container)}")
            self.src_host.mkdir(parents=True, exist_ok=True)
            arch = subprocess.run(["git", "-C", str(self.repo_root), "archive", archive_ref],
                                  capture_output=True, timeout=300)
            if arch.returncode != 0:
                raise SystemExit(f"git archive {archive_ref} failed: {arch.stderr.decode(errors='replace')}")
            xt = subprocess.run(["tar", "-x", "-C", str(self.src_host)],
                                input=arch.stdout, timeout=300)
            if xt.returncode != 0:
                raise SystemExit("tar extract failed")
        rc, out, err = docker_qarunner(
            f"cd {shq(self.src_container)} && "
            f"CGO_ENABLED=0 go build -trimpath -o {shq(BIN_CONTAINER)} ./cmd/metaweave")
        if rc != 0:
            log(f"[BUILD FAIL]\n{out}\n{err}")
            raise SystemExit(f"build failed rc={rc}")
        if not self.bin_host.exists():
            raise SystemExit(f"编译产物不存在: {self.bin_host}")

    # ---- DB ----

    def psql_safe(self, sql):
        try:
            return docker_psql(self.db_name, sql)
        except Exception as e:
            log(f"    [psql error] {e}")
            return ""

    def psql_exec(self, sql):
        docker_psql(self.db_name, sql)

    def init_db(self):
        log(f"[DB] create {self.db_name}")
        safe = re.sub(r"[^0-9a-zA-Z_]", "", self.db_name)
        docker_psql("postgres", f'CREATE DATABASE "{safe}"')
        log("[DB] migrate")
        rc, out, err = self.cli("migrate", timeout=300)
        if rc != 0:
            log(f"[MIGRATE FAIL]\n{out}\n{err}")
            raise SystemExit("migrate failed")

    def start_server(self, port=None):
        port = port or self.http_port
        log(f"[SERVE] 容器内 0.0.0.0:{port}（宿主 127.0.0.1:{port}）")
        pid = self.spawn_serve(port=port)
        self.server_pid_file.write_text(pid)
        self._wait_ready(port)
        return pid

    def _port_ready(self, port, tries=80):
        for _ in range(tries):
            try:
                r = http_call("127.0.0.1", port, "GET", "/readyz", timeout=3)
                if r.status in (200, 204):
                    return True
            except Exception:
                pass
            time.sleep(0.4)
        return False

    def _wait_ready(self, port, tries=80):
        if not self._port_ready(port, tries):
            raise SystemExit("服务未就绪")

    def stop_server(self):
        pid = None
        try:
            txt = self.server_pid_file.read_text().strip() if self.server_pid_file.exists() else ""
            pid = txt if txt.isdigit() else None
        except Exception:
            pid = None
        if pid:
            self.kill_container_pid(pid)
            log(f"[SERVE] stopped pid={pid}")
        # 兜底：按二进制路径清理本脚本遗留的 serve 进程（不走 bash -c 以免自匹配）
        run_capture(["docker", "exec", QA_CONTAINER, "pkill", "-f",
                     f"{CONTAINER_WORKSPACE}/tests/qa/t001/.bin/metaweave serve"], timeout=30)

    def cleanup_db(self):
        try:
            safe = re.sub(r"[^0-9a-zA-Z_]", "", self.db_name)
            docker_psql("postgres", f'DROP DATABASE IF EXISTS "{safe}" WITH (FORCE)')
            log(f"[DB] dropped {self.db_name}")
        except Exception as e:
            log(f"[DB] drop failed（请人工检查）: {e}")

    # ---- 自举 ----

    def account_create(self, username, admin=False):
        args = ["account", "create", "--username", username]
        if admin:
            args.append("--admin")
        rc, out, err = self.cli(*args, stdin=TEST_PASSWORD + "\n")
        m = re.search(r"principal id:\s*([0-9a-fA-F-]{36})", out)
        return rc, out, err, (m.group(1) if m else None)

    def admin_grant(self, username):
        return self.cli("admin", "grant", "--username", username)

    def issue_token(self, principal_id):
        rc, out, err = self.cli("token", "issue", "--subject", principal_id, "--ttl", JWT_TTL)
        if rc != 0:
            return None, rc, out, err
        token = out.strip().splitlines()[-1] if out.strip() else ""
        return token, 0, out, err

    def bootstrap_admin(self):
        self.admin_username = f"qat{self.run_id}_admin"
        rc, out, err, pid = self.account_create(self.admin_username, admin=True)
        if rc != 0 or not pid:
            raise SystemExit(f"admin bootstrap failed rc={rc}: {out}\n{err}")
        self.admin_principal = pid
        tok, rc, out, err = self.issue_token(pid)
        if rc != 0 or not tok:
            raise SystemExit(f"admin token failed rc={rc}: {out}\n{err}")
        self.admin_token = tok
        log(f"[ADMIN] {self.admin_username} principal={pid}")

    # ---- HTTP ----

    def req(self, method, path, token=None, **kw):
        return http_call("127.0.0.1", self.http_port, method, path, token=token, **kw)

    def api(self, method, path, token=None, **kw):
        return self.req(method, f"/api/v1{path}", token=token, **kw)


# ============================================================================
# AC 辅助
# ============================================================================

def new_principal(t, name_suffix):
    name = f"qat{t.run_id}_{name_suffix}"
    rc, out, err, pid = t.account_create(name)
    if rc != 0 or not pid:
        raise RuntimeError(f"create {name} failed rc={rc}: {out} {err}")
    tok, rc2, o2, e2 = t.issue_token(pid)
    if rc2 != 0 or not tok:
        raise RuntimeError(f"issue token {pid} failed rc={rc2}: {o2} {e2}")
    return pid, tok


def perm_write_paths(ordinary_pid):
    return [
        ("POST", "/api/v1/principals", {"kind": "user", "name": "越权自建主体"}),
        ("POST", "/api/v1/roles", {"name": "越权角色"}),
        ("POST", "/api/v1/role-assignments", {"principalId": ordinary_pid, "roleId": "nonexistent"}),
        ("POST", "/api/v1/grants", {"roleId": "r", "resourceId": "platform", "action": "permission.manage", "effect": "allow"}),
        ("POST", "/api/v1/org-units", {"name": "越权组织"}),
        ("POST", f"/api/v1/principals/{ordinary_pid}/org-units", {"orgUnitId": "org-x", "primary": True}),
    ]


def create_role(t, ac, name):
    r = t.api("POST", "/roles", token=t.admin_token, json_body={"name": name, "description": "qa"})
    rid = (r.body or {}).get("id") if isinstance(r.body, dict) else None
    if r.status != HTTP_CREATED or not rid:
        ac.check(False, f"创建角色 {name} 失败 http={r.status} {r.text[:160]}")
    return rid


def grant(t, ac, role_id, resource_id, action, effect="allow", scope="all"):
    r = t.api("POST", "/grants", token=t.admin_token,
              json_body={"roleId": role_id, "resourceId": resource_id,
                         "action": action, "effect": effect, "dataScope": scope})
    if r.status != HTTP_CREATED:
        ac.check(False, f"授权 {role_id}/{action}({scope}) 失败 http={r.status} {r.text[:160]}")


def assign(t, ac, principal_id, role_id):
    r = t.api("POST", "/role-assignments", token=t.admin_token,
              json_body={"principalId": principal_id, "roleId": role_id})
    if r.status != HTTP_NO_CONTENT:
        ac.check(False, f"分配角色 {role_id} 失败 http={r.status} {r.text[:160]}")


def role_id(t, name):
    return t.psql_safe(f"SELECT id FROM mw_role WHERE name='{name}'") or None


def setup_business_resource(t, ac, ns, res):
    rp = t.api("POST", "/packages", token=t.admin_token,
               json_body={"namespace": ns, "name": "Biz", "kind": "application"})
    if rp.status != HTTP_CREATED:
        ac.check(False, f"业务包注册失败 http={rp.status} {rp.text[:160]}")
        return None, None
    pkg_id = (rp.body or {}).get("ID")
    rres = t.api("POST", "/resources", token=t.admin_token,
                 json_body={"packageId": pkg_id, "logicalId": res, "name": res,
                            "kind": "entity", "label": "Item"})
    if rres.status != HTTP_CREATED:
        ac.check(False, f"业务资源注册失败 http={rres.status} {rres.text[:160]}")
        return pkg_id, None
    res_id = (rres.body or {}).get("ID")
    rfield = t.api("POST", "/fields", token=t.admin_token,
                   json_body={"resourceId": res_id, "logicalId": "title", "name": "title",
                              "type": "string", "label": "Title"})
    if rfield.status != HTTP_CREATED:
        ac.check(False, f"业务字段注册失败 http={rfield.status} {rfield.text[:160]}")
        return pkg_id, res_id
    rpub = t.api("POST", f"/packages/{pkg_id}/publish", token=t.admin_token, json_body={"version": "1.0.0"})
    if rpub.status != HTTP_OK:
        ac.check(False, f"业务包发布失败 http={rpub.status} {rpub.text[:160]}")
    t._last_res_id = res_id
    return pkg_id, res_id


def table_name(t, res_id):
    return (t.psql_safe(
        f"SELECT table_name FROM mw_resource_table WHERE resource_id='{res_id}' "
        f"ORDER BY created_at DESC, id DESC LIMIT 1") or None)


def seed_record(t, res_id, principal_id, title):
    tn = table_name(t, res_id)
    if not tn:
        return None
    doc_id = str(uuid.uuid4())
    safe_title = title.replace("\\", "\\\\").replace("'", "''")
    t.psql_exec(
        f"INSERT INTO \"{tn}\" (id, resource_id, data, version, docstatus, created_at, updated_at, created_by, updated_by) "
        f"VALUES ('{doc_id}', '{res_id}', '{{\"title\": \"{safe_title}\"}}'::jsonb, 1, 0, now(), now(), '{principal_id}', '{principal_id}')"
    )
    return doc_id


def count_deleted(t, res_id):
    tn = table_name(t, res_id)
    if not tn:
        return "0"
    return t.psql_safe(f"SELECT COUNT(*) FROM \"{tn}\" WHERE deleted_at IS NOT NULL") or "0"


def finish_ac(ac):
    if ac.ok:
        log(f"    ==> {ac.code}: PASS")
    else:
        log(f"    ==> {ac.code}: FAIL | {len(ac.failures())} 项失败")
        for f in ac.failures()[:10]:
            log(f"        - {f}")


def minimal_manifest(ns):
    return {
        "apiVersion": MANIFEST_API_VERSION, "kind": MANIFEST_KIND,
        "namespace": ns, "name": "QA Minimal App", "packageKind": "application",
        "version": "1.0.0",
        "resources": [{"logicalId": "item", "name": "item", "kind": "entity",
                       "label": "Item", "pluralLabel": "Items",
                       "fields": [{"logicalId": "title", "name": "title", "label": "Title", "type": "string"}]}],
    }


# ============================================================================
# AC-01 ~ AC-08
# ============================================================================

def ac01(t):
    ac = ACResult("AC-01")
    log(f"=== {ac.code} ===")

    ord_pid, ord_token = new_principal(t, "ordinary")
    for method, path, body in perm_write_paths(ord_pid):
        expect_forbidden(ac, t.req(method, path, token=ord_token, json_body=body),
                         f"普通用户 {method} {path}")
        expect_status(ac, t.req(method, path, token=None, json_body=body),
                      HTTP_UNAUTHORIZED, "unauthorized", f"匿名 {method} {path}")

    expect_success(ac, t.api("GET", "/roles/platform_admin", token=ord_token),
                   HTTP_OK, "普通用户 GET /roles/platform_admin")
    expect_status(ac, t.api("GET", "/roles/platform_admin", token=None),
                  HTTP_UNAUTHORIZED, "unauthorized", "匿名 GET /roles/platform_admin")

    # R2 补充项①：CLI admin grant 账号存在性/禁用/幂等 + 审计 + 初始化幂等
    rc, out, err = t.admin_grant(f"missing_{t.run_id}")
    ac.check(rc != 0 and "不存在" in (out + err), f"admin grant 不存在账号退出码非 0（rc={rc}）")

    dname = f"qat{t.run_id}_disabled"
    rc0, _, _, _ = t.account_create(dname)
    if rc0 == 0:
        t.cli("account", "disable", "--username", dname)
        rc2, o2, e2 = t.admin_grant(dname)
        ac.check(rc2 != 0 and "禁用" in (o2 + e2), f"admin grant 禁用账号退出码非 0（rc={rc2}）")

    rc3, o3, _ = t.admin_grant(t.admin_username)
    ac.check(rc3 == 0 and "principal id:" in o3, f"admin grant 重复授予幂等退出码 0（rc={rc3}）")
    cnt = t.psql_safe(
        f"SELECT COUNT(*) FROM mw_role_assignment ra JOIN mw_principal p ON p.id=ra.principal_id "
        f"JOIN mw_role r ON r.id=ra.role_id WHERE p.id='{t.admin_principal}' AND r.name='{PLATFORM_ADMIN_ROLE}'")
    ac.check(cnt == "1", f"platform_admin 角色分配不重复（count={cnt}）")

    audit = t.psql_safe("SELECT COUNT(*) FROM mw_audit WHERE action='permission.bootstrap_admin'")
    ac.check(int(audit or 0) >= 1, f"permission.bootstrap_admin 审计落库（count={audit}）")

    allow_before = t.psql_safe(
        f"SELECT COUNT(*) FROM mw_grant g JOIN mw_role r ON r.id=g.role_id "
        f"WHERE r.name='{PLATFORM_ADMIN_ROLE}' AND g.effect='allow'")
    deny_action = "permission.deny_probe"
    rid = t.psql_safe(f"SELECT id FROM mw_role WHERE name='{PLATFORM_ADMIN_ROLE}'")
    if rid:
        t.psql_exec(
            f"INSERT INTO mw_grant (id, role_id, resource_id, action, effect, data_scope, created_at, created_by) "
            f"VALUES ('{uuid.uuid4()}', '{rid}', '{PLATFORM_RESOURCE}', '{deny_action}', 'deny', 'all', now(), 'system') "
            f"ON CONFLICT (role_id, resource_id, action) DO NOTHING")
    rc4, _, _ = t.cli("migrate", timeout=300)
    ac.check(rc4 == 0, f"重跑 migrate 幂等退出码 0（rc={rc4}）")
    allow_after = t.psql_safe(
        f"SELECT COUNT(*) FROM mw_grant g JOIN mw_role r ON r.id=g.role_id "
        f"WHERE r.name='{PLATFORM_ADMIN_ROLE}' AND g.effect='allow'")
    ac.check(allow_before and allow_after == allow_before,
             f"迁移重跑后 allow 不重复（before={allow_before} after={allow_after}）")
    deny_after = t.psql_safe(
        f"SELECT COUNT(*) FROM mw_grant g JOIN mw_role r ON r.id=g.role_id "
        f"WHERE r.name='{PLATFORM_ADMIN_ROLE}' AND g.action='{deny_action}' AND g.effect='deny'")
    ac.check(deny_after == "1", f"手动追加 deny 迁移后保留（count={deny_after}）")

    r = t.api("GET",
              f"/decisions?principalId={t.admin_principal}&resourceId={PLATFORM_RESOURCE}&action={deny_action}",
              token=t.admin_token)
    allowed = (r.body or {}).get("allowed") if r.status == HTTP_OK else None
    ac.check(r.status == HTTP_OK and allowed is False, f"显式 deny 生效（allowed={allowed}）")

    rp = t.api("POST", "/principals", token=t.admin_token,
               json_body={"kind": "user", "name": f"adminmade-{t.run_id}"})
    expect_success(ac, rp, HTTP_CREATED, "管理员 POST /principals")
    created_pid = (rp.body or {}).get("id")

    rr = t.api("POST", "/roles", token=t.admin_token, json_body={"name": f"biz_reader_{t.run_id}"})
    expect_success(ac, rr, HTTP_CREATED, "管理员 POST /roles")
    role_created = (rr.body or {}).get("id")

    if created_pid and role_created:
        expect_success(ac, t.api("POST", "/role-assignments", token=t.admin_token,
                                 json_body={"principalId": created_pid, "roleId": role_created}),
                       HTTP_NO_CONTENT, "管理员 POST /role-assignments")
        expect_success(ac, t.api("POST", "/grants", token=t.admin_token,
                                 json_body={"roleId": role_created, "resourceId": PLATFORM_RESOURCE,
                                            "action": "permission.manage", "effect": "allow", "dataScope": "all"}),
                       HTTP_CREATED, "管理员 POST /grants")
        ro = t.api("POST", "/org-units", token=t.admin_token,
                   json_body={"name": f"总部-{t.run_id}", "parentId": ""})
        expect_success(ac, ro, HTTP_CREATED, "管理员 POST /org-units")
        org_created = (ro.body or {}).get("id")
        if org_created:
            expect_success(ac, t.api("POST", f"/principals/{created_pid}/org-units",
                                     token=t.admin_token,
                                     json_body={"orgUnitId": org_created, "primary": True}),
                           HTTP_CREATED, "管理员 POST /principals/{id}/org-units")

    if not t.args.skip_web_assert:
        web_assert(ac, t)

    finish_ac(ac)
    return ac


def web_assert(ac, t):
    dist = t.src_host / "internal" / "adapter" / "httpapi" / "webui" / "dist"
    if not dist.exists():
        ac.check(False, f"前端 dist 目录不存在：{dist}")
        return
    found = False
    for f in dist.rglob("*.js"):
        try:
            if FORBIDDEN_MESSAGE in f.read_text(errors="replace"):
                found = True
                break
        except Exception:
            pass
    ac.check(found, f"前端 dist 含精确文案 {FORBIDDEN_MESSAGE!r}")


def ac02(t):
    ac = ACResult("AC-02")
    log(f"=== {ac.code} ===")
    ord_pid, ord_token = new_principal(t, "ord2")

    counts_sql = [
        "SELECT COUNT(*) FROM mw_principal",
        "SELECT COUNT(*) FROM mw_role",
        "SELECT COUNT(*) FROM mw_grant",
        "SELECT COUNT(*) FROM mw_role_assignment",
    ]
    before = [t.psql_safe(q) for q in counts_sql]
    deny_before = int(t.psql_safe("SELECT COUNT(*) FROM mw_audit WHERE action='permission.access_denied'") or 0)

    for method, path, body in perm_write_paths(ord_pid):
        t.req(method, path, token=ord_token, json_body=body)

    after = [t.psql_safe(q) for q in counts_sql]
    ac.check(after == before, f"越权拒绝后表记录数不变（{before} -> {after}）")

    deny_after = int(t.psql_safe("SELECT COUNT(*) FROM mw_audit WHERE action='permission.access_denied'") or 0)
    ac.check(deny_after > deny_before,
             f"越权拒绝写 permission.access_denied 审计（{deny_before} -> {deny_after}）")

    r = t.api("POST", "/roles", token=ord_token, json_body={"name": "x"})
    ac.check(r.status == HTTP_FORBIDDEN and r.code() == FORBIDDEN_CODE and r.message() == FORBIDDEN_MESSAGE,
             f"403 body 精确 code/message（body={r.text[:160]!r}）")
    finish_ac(ac)
    return ac


def ac03(t):
    ac = ACResult("AC-03")
    log(f"=== {ac.code} ===")
    ord_pid, ord_token = new_principal(t, "ord3")

    write_calls = [
        ("POST", "/api/v1/packages", {"namespace": "evil", "name": "Evil", "kind": "application"}),
        ("POST", "/api/v1/resources", {"packageId": "p", "logicalId": "r", "name": "r", "kind": "entity"}),
        ("POST", "/api/v1/fields", {"resourceId": "r", "logicalId": "f", "name": "f", "type": "string"}),
        ("POST", "/api/v1/packages/pkg-any/publish", {"version": "1.0.0"}),
        ("POST", "/api/v1/packages/install", {"apiVersion": MANIFEST_API_VERSION, "kind": MANIFEST_KIND, "namespace": "evil"}),
        ("POST", "/api/v1/packages/crm/deactivate", {}),
        ("POST", "/api/v1/packages/crm/reactivate", {}),
        ("POST", "/api/v1/packages/crm/rollback", {"revisionId": "rev-x"}),
    ]
    for method, path, body in write_calls:
        expect_forbidden(ac, t.req(method, path, token=ord_token, json_body=body),
                         f"普通用户 {method} {path}")

    mgr_pid, mgr_token = new_principal(t, "pkgmgr")
    rid = create_role(t, ac, f"pkg_mgr_role_{t.run_id}")
    if rid:
        grant(t, ac, rid, PLATFORM_RESOURCE, ACTION_PACKAGE_MANAGE, "allow", "all")
        assign(t, ac, mgr_pid, rid)

    expect_forbidden(ac, t.api("POST", "/roles", token=mgr_token,
                               json_body={"name": f"noperm_{t.run_id}"}),
                     "包管理员 POST /roles（无 permission.manage）")

    ns = f"qameta{t.run_id}"
    rp = t.api("POST", "/packages", token=mgr_token,
               json_body={"namespace": ns, "name": "Mgr App", "kind": "application"})
    expect_success(ac, rp, HTTP_CREATED, "包管理员 POST /packages")
    pkg_id = (rp.body or {}).get("ID")
    if pkg_id:
        rres = t.api("POST", "/resources", token=mgr_token,
                     json_body={"packageId": pkg_id, "logicalId": "item", "name": "item",
                                "kind": "entity", "label": "Item"})
        expect_success(ac, rres, HTTP_CREATED, "包管理员 POST /resources")
        res_id = (rres.body or {}).get("ID")
        if res_id:
            expect_success(ac, t.api("POST", "/fields", token=mgr_token,
                                     json_body={"resourceId": res_id, "logicalId": "title",
                                                "name": "title", "type": "string", "label": "Title"}),
                           HTTP_CREATED, "包管理员 POST /fields")
        expect_success(ac, t.api("POST", f"/packages/{pkg_id}/publish", token=mgr_token,
                                 json_body={"version": "1.0.0"}),
                       HTTP_OK, "包管理员 POST /packages/{id}/publish")

    inst_ns = f"qainst{t.run_id}"
    manifest = {
        "apiVersion": MANIFEST_API_VERSION, "kind": MANIFEST_KIND,
        "namespace": inst_ns, "name": "QA Minimal App", "packageKind": "application",
        "version": "1.0.0",
        "resources": [{"logicalId": "item", "name": "item", "kind": "entity",
                       "label": "Item", "pluralLabel": "Items",
                       "fields": [{"logicalId": "title", "name": "title", "label": "Title", "type": "string"}]}],
    }
    expect_success(ac, t.api("POST", "/packages/install", token=mgr_token,
                             raw_body=json.dumps(manifest), content_type="application/json"),
                   HTTP_OK, "包管理员 POST /packages/install（JSON manifest）")
    expect_success(ac, t.api("POST", f"/packages/{inst_ns}/deactivate", token=mgr_token, json_body={}),
                   HTTP_OK, f"包管理员 POST /packages/{inst_ns}/deactivate")
    expect_success(ac, t.api("POST", f"/packages/{inst_ns}/reactivate", token=mgr_token, json_body={}),
                   HTTP_OK, f"包管理员 POST /packages/{inst_ns}/reactivate")
    expect_success(ac, t.api("POST", f"/packages/{inst_ns}/deactivate", token=t.admin_token, json_body={}),
                   HTTP_OK, f"platform_admin POST /packages/{inst_ns}/deactivate")
    finish_ac(ac)
    return ac


def ac04(t):
    ac = ACResult("AC-04")
    log(f"=== {ac.code} ===")
    ns = f"qat04{t.run_id}"
    res = "item"
    pkg_id, res_id = setup_business_resource(t, ac, ns, res)

    zero_pid, zero_token = new_principal(t, "zero")
    seeder_pid, _ = new_principal(t, "seed")
    doc_id = seed_record(t, res_id, seeder_pid, "seed") if res_id else None

    base = f"/data/{ns}/{res}"
    dummy = doc_id or "00000000-0000-0000-0000-000000000000"
    checks = [
        ("GET", f"{base}/{dummy}", None),
        ("GET", base, None),
        ("GET", f"{base}/aggregate?agg=count", None),
        ("POST", base, {"data": {"title": "zero"}}),
        ("PUT", f"{base}/{dummy}", {"data": {"title": "hack"}, "version": 1}),
        ("DELETE", f"{base}/{dummy}", None),
        ("POST", f"{base}/batch", {"action": "delete", "items": [{"id": dummy, "version": 1}]}),
    ]
    for method, path, body in checks:
        expect_forbidden(ac, t.api(method, path, token=zero_token, json_body=body),
                         f"零角色零授权主体 {method} {path}")
    finish_ac(ac)
    return ac


def ac05(t):
    ac = ACResult("AC-05")
    log(f"=== {ac.code} ===")
    ns = f"qat05{t.run_id}"
    res = "item"
    pkg_id, res_id = setup_business_resource(t, ac, ns, res)
    if not res_id:
        finish_ac(ac)
        return ac

    reader_pid, reader_token = new_principal(t, "reader")
    deleter_pid, deleter_token = new_principal(t, "deleter")
    alice_pid, _ = new_principal(t, "alice")
    bob_pid, _ = new_principal(t, "bob")

    alice_doc = seed_record(t, res_id, alice_pid, "alice的单据")
    bob_doc = seed_record(t, res_id, bob_pid, "bob的单据")
    reader_doc = seed_record(t, res_id, reader_pid, "reader自己的")
    deleter_doc = seed_record(t, res_id, deleter_pid, "deleter待删")
    ac.check(all([alice_doc, bob_doc, reader_doc, deleter_doc]), "成功造出 4 条不同 owner 记录")

    rrid = create_role(t, ac, f"reader_self_{t.run_id}")
    if rrid:
        grant(t, ac, rrid, res_id, "document.read", "allow", "self")
        assign(t, ac, reader_pid, rrid)

    for d in [alice_doc, bob_doc]:
        expect_forbidden(ac, t.api("GET", f"/data/{ns}/{res}/{d}", token=reader_token),
                         f"read(self) 主体读他人记录 {d}")

    rl = t.api("GET", f"/data/{ns}/{res}", token=reader_token)
    total = (rl.body or {}).get("total")
    ac.check(rl.status == HTTP_OK and total == 1, f"read(self) 列表仅本人（total={total}）")
    expect_success(ac, t.api("GET", f"/data/{ns}/{res}/{reader_doc}", token=reader_token),
                   HTTP_OK, "read(self) 主体读本人记录")

    expect_forbidden(ac, t.api("PUT", f"/data/{ns}/{res}/{alice_doc}", token=reader_token,
                               json_body={"data": {"title": "self-update"}, "version": 1}),
                     "read(self) 主体写他人记录")
    expect_forbidden(ac, t.api("DELETE", f"/data/{ns}/{res}/{alice_doc}", token=reader_token),
                     "read(self) 主体删他人记录")

    drid = create_role(t, ac, f"deleter_self_{t.run_id}")
    if drid:
        grant(t, ac, drid, res_id, "document.read", "allow", "self")
        grant(t, ac, drid, res_id, "document.delete", "allow", "self")
        assign(t, ac, deleter_pid, drid)

    batch = {"action": "delete", "items": [
        {"id": deleter_doc, "version": 1}, {"id": alice_doc, "version": 1}]}
    expect_forbidden(ac, t.api("POST", f"/data/{ns}/{res}/batch", token=deleter_token, json_body=batch),
                     "批量含越范围记录整批拒绝")
    deleted = count_deleted(t, res_id)
    ac.check(deleted == "0", f"批量拒绝后无任何记录被删除（deleted={deleted}）")

    expect_success(ac, t.api("POST", f"/data/{ns}/{res}/batch", token=deleter_token,
                             json_body={"action": "delete", "items": [{"id": deleter_doc, "version": 1}]}),
                   HTTP_OK, "纯本人范围批量删除成功")
    finish_ac(ac)
    return ac


def ac06(t):
    ac = ACResult("AC-06")
    log(f"=== {ac.code} ===")

    no_pid, no_token = new_principal(t, "dmsnone")
    for method, path in [
        ("GET", "/api/v1/dms/tree"),
        ("GET", "/api/v1/dms/documents?nodeId=any"),
        ("GET", "/api/v1/dms/documents/any-doc/download"),
        ("GET", "/api/v1/dms/search?q=test"),
    ]:
        expect_forbidden(ac, t.req(method, path, token=no_token), f"无 dms 权限 {method} {path}")
    expect_forbidden(ac, t.api("POST", "/dms/nodes", token=no_token,
                               json_body={"type": "module", "name": "越权目录"}), "无权限 POST /dms/nodes")
    expect_forbidden(ac, t.api("POST", "/dms/documents", token=no_token,
                               json_body={"nodeId": "n", "docType": "spec", "title": "越权文档"}),
                     "无权限 POST /dms/documents")

    ro_pid, ro_token = new_principal(t, "dmsro")
    rorid = create_role(t, ac, f"dms_ro_{t.run_id}")
    if rorid:
        grant(t, ac, rorid, "dms", "dms.read", "allow", "all")
        assign(t, ac, ro_pid, rorid)
    expect_success(ac, t.api("GET", "/dms/tree", token=ro_token), HTTP_OK, "dms.read GET /dms/tree")
    expect_success(ac, t.api("GET", "/dms/documents?nodeId=x", token=ro_token), HTTP_OK, "dms.read GET /dms/documents")
    expect_forbidden(ac, t.api("POST", "/dms/nodes", token=ro_token,
                               json_body={"type": "module", "name": "只读建目录"}), "仅 dms.read POST /dms/nodes")

    rw_pid, rw_token = new_principal(t, "dmsrw")
    rwrid = create_role(t, ac, f"dms_rw_{t.run_id}")
    if rwrid:
        grant(t, ac, rwrid, "dms", "dms.read", "allow", "all")
        grant(t, ac, rwrid, "dms", "dms.write", "allow", "all")
        assign(t, ac, rw_pid, rwrid)
    rn = t.api("POST", "/dms/nodes", token=rw_token, json_body={"type": "module", "name": "授权模块"})
    expect_success(ac, rn, HTTP_CREATED, "read+write POST /dms/nodes")
    node_id = (rn.body or {}).get("id")
    expect_success(ac, t.api("POST", "/dms/documents", token=rw_token,
                             json_body={"nodeId": node_id or "", "docType": "spec", "title": "授权文档"}),
                   HTTP_CREATED, "read+write POST /dms/documents")
    if node_id:
        expect_forbidden(ac, t.api("DELETE", f"/dms/nodes/{node_id}", token=rw_token),
                         "仅 dms.write（无 dms.admin）DELETE /dms/nodes/{id}")

    ac06_config_guards(t, ac)

    finish_ac(ac)
    return ac


def ac06_config_guards(t, ac):
    # 生产 + DMS=false -> 非 0
    env = dict(t.container_env)
    env["METAWEAVE_DMS_ENFORCE_PERMISSIONS"] = "false"
    rc, out, err = t.run_container([BIN_CONTAINER, "serve"], env=env, timeout=60)
    ac.check(rc != 0, f"生产 DMS=false 拒绝启动（rc={rc}）")

    # 非生产 + DMS=false + header 可启动
    env = {
        "METAWEAVE_DATABASE_URL": t.net_db_url,
        "METAWEAVE_ENV": "development",
        "METAWEAVE_AUTH_MODE": "header",
        "METAWEAVE_DMS_ENFORCE_PERMISSIONS": "false",
        "METAWEAVE_LOG_LEVEL": "warn",
        "METAWEAVE_DMS_BLOB_DIR": f"/tmp/mwqa-{t.run_id}/blobs-dev",
    }
    dev_port = find_free_port()
    env["METAWEAVE_HTTP_ADDR"] = f"0.0.0.0:{dev_port}"
    cmd = (f"nohup {shq(BIN_CONTAINER)} serve >> {shq(BIN_LOG_CONTAINER)} 2>&1 "
           f"< /dev/null & echo $!")
    rc2, out2, err2 = t.run_container(["bash", "-c", cmd], env=env, timeout=60)
    dev_pid = out2.strip().splitlines()[-1] if out2.strip() else ""
    ac.check(t._port_ready(dev_port, 30), "非生产 DMS=false 可正常启动")
    if dev_pid.isdigit():
        t.kill_container_pid(dev_pid)


def ac07(t):
    ac = ACResult("AC-07")
    log(f"=== {ac.code} ===")

    env = dict(t.container_env)
    env["METAWEAVE_AUTH_MODE"] = "header"
    env.pop("METAWEAVE_AUTH_JWT_SECRET", None)
    rc, out, err = t.run_container([BIN_CONTAINER, "serve"], env=env, timeout=60)
    ac.check(rc != 0, f"生产 header 模式启动返回非 0（rc={rc}）")

    zero_pid, zero_token = new_principal(t, "me")
    expect_status(ac, t.api("GET", "/me", token=None, headers={"X-Actor-ID": t.admin_principal or ""}),
                  HTTP_UNAUTHORIZED, "unauthorized", "伪造 X-Actor-ID 无 token GET /me")
    expect_success(ac, t.api("GET", "/me", token=zero_token, headers={"X-Actor-ID": t.admin_principal or ""}),
                   HTTP_OK, "有效 token GET /me")
    expect_forbidden(ac, t.api("POST", "/roles", token=zero_token,
                               headers={"X-Actor-ID": t.admin_principal or ""},
                               json_body={"name": "x"}), "伪造 X-Actor-ID 提权调业务接口仍 403")
    finish_ac(ac)
    return ac


def ac08(t):
    ac = ACResult("AC-08")
    log(f"=== {ac.code} ===")

    check_test_relaxation(t, ac)

    rc, out, err = docker_qarunner(f"cd {shq(t.src_container)} && go test ./...")
    ac.check(rc == 0, f"go test ./... 退出码 0（rc={rc}）")
    if rc != 0:
        for ln in (out + err).strip().splitlines()[-12:]:
            log(f"        {ln}")

    if t.args.full_make_dir:
        # 正式验收：在独立完整克隆（真实 .git + 已装 web/node_modules）内跑全量 make check，不允许跳过任何子目标
        container = t.args.full_make_container
        path = t.args.full_make_dir
        rc2, out2, err2 = docker_exec_container(
            container,
            f"export PATH=/usr/local/node/bin:/usr/local/go/bin:/usr/bin:/bin; cd {shq(path)} && make check",
            timeout=1800)
        ac.check(rc2 == 0, f"完整 make check（{container}:{path}，全目标不跳过）退出码 0（rc={rc2}）")
        if rc2 != 0:
            for ln in (out2 + err2).strip().splitlines()[-20:]:
                log(f"        {ln}")
    else:
        # 左移/无完整克隆环境：按 git/前端依赖可用性降级，仅用于调试；正式验收必须传 --full-make-dir
        web_rc, web_out, _ = docker_qarunner(
            f"cd {shq(t.src_container)} && test -d web/node_modules && echo yes || echo no")
        web_ok = (web_rc == 0 and "yes" in web_out)
        git_rc, git_out, _ = docker_qarunner(
            f"cd {shq(t.src_container)} && git rev-parse --is-inside-work-tree 2>/dev/null")
        git_ok = (git_rc == 0 and "true" in git_out)

        skipped = []
        if git_ok and web_ok:
            make_cmd = f"cd {shq(t.src_container)} && make check"
            label = "make check（全量）"
        else:
            targets = ["fmt-check", "vet", "test", "race", "build"]
            if git_ok:
                targets += ["comment-check", "link-check"]
            else:
                skipped += ["comment-check", "link-check"]
            if web_ok:
                targets.append("web-check")
            else:
                skipped.append("web-check")
            make_cmd = f"cd {shq(t.src_container)} && make " + " ".join(targets)
            label = "make check 子目标（" + "、".join(targets) + "）"
        rc2, out2, err2 = docker_qarunner(make_cmd)
        ac.check(rc2 == 0, f"{label} 退出码 0（rc={rc2}）")
        if rc2 != 0:
            for ln in (out2 + err2).strip().splitlines()[-15:]:
                log(f"        {ln}")
        if skipped:
            log(f"    [INFO] 因环境限制跳过 git/前端依赖子目标：{'、'.join(skipped)}；"
                f"正式验收需在完整 checkout + 已安装 web 依赖的环境跑 make check")
    finish_ac(ac)
    return ac


def check_test_relaxation(t, ac):
    if t.args.base_ref:
        ref = t.args.base_ref
        right = ref if (re.fullmatch(r"[0-9a-fA-F]{7,40}", ref) or ref.startswith("origin/")) else f"origin/{ref}"
    else:
        right = "HEAD"
    _, out1, _ = run_capture(
        ["git", "-C", str(t.repo_root), "--no-pager", "diff", "--name-status",
         TEST_BASE_REF, right, "--", "*_test.go"], timeout=120)
    _, out2, _ = run_capture(
        ["git", "-C", str(t.repo_root), "--no-pager", "diff",
         TEST_BASE_REF, right, "--", "*_test.go"], timeout=120)
    stat = out1
    diff = out2
    deleted = [ln for ln in stat.splitlines() if ln.strip().split()[0] == "D" if ln.strip()]
    ac.check(len(deleted) == 0, f"_test.go 无被删除文件（deleted={len(deleted)}）")
    skip_lines = [ln for ln in diff.splitlines()
                  if ln.startswith("+") and ("Skip(" in ln or "Skipf(" in ln)]
    if skip_lines:
        log("    [INFO] 新增 .Skip 行（请人工复核是否为环境守卫而非放宽业务断言）：")
        for ln in skip_lines[:10]:
            log(f"        {ln}")
    ac.check(True, f"_test.go 新增 .Skip 已列出供复核（skip={len(skip_lines)}）")
    if stat.strip():
        log("    [INFO] 被测代码 _test.go 变更（供复核）：")
        for ln in stat.splitlines()[:20]:
            log(f"        {ln}")
    else:
        log("    [INFO] 无 _test.go 变更")


# ============================================================================
# self-test
# ============================================================================

class _SelfHandler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self._route()
    do_POST = do_GET
    do_PUT = do_GET
    do_DELETE = do_GET

    def _route(self):
        if self.path.startswith("/forbidden"):
            body = json.dumps({"code": "forbidden", "message": FORBIDDEN_MESSAGE}).encode()
            self.send_response(403)
        elif self.path.startswith("/unauthorized"):
            body = json.dumps({"code": "unauthorized", "message": "missing"}).encode()
            self.send_response(401)
        elif self.path.startswith("/ok"):
            body = b'{"ok":true}'
            self.send_response(200)
        else:
            body = b'{"code":"internal_error"}'
            self.send_response(500)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *a):
        pass


def run_self_test():
    log("=== SELF-TEST（假 HTTP 后端） ===")
    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), _SelfHandler)
    port = srv.server_address[1]
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    try:
        ac_pos = ACResult("SELF-POS")
        r = http_call("127.0.0.1", port, "GET", "/forbidden")
        expect_forbidden(ac_pos, r, "假后端 403 应判定 PASS")
        expect_status(ac_pos, r, 403, "forbidden", "假后端 403 code 应判定 PASS")
        expect_status(ac_pos, http_call("127.0.0.1", port, "GET", "/unauthorized"),
                      401, "unauthorized", "假后端 401 code 应判定 PASS")

        ac_neg = ACResult("SELF-NEG")
        expect_forbidden(ac_neg, http_call("127.0.0.1", port, "GET", "/ok"),
                         "假后端 200 应被判定 FAIL（故意）")
        expect_status(ac_neg, http_call("127.0.0.1", port, "GET", "/ok"),
                      401, "unauthorized", "假后端 200≠401 应被判定 FAIL（故意）")

        good = ac_pos.ok and (not ac_neg.ok)
        log(f"    SELF-TEST 正例 PASS={ac_pos.ok}；反例识别为 FAIL={not ac_neg.ok}")
        print(f"SELF-TEST: {'PASS' if good else 'FAIL'} | 断言引擎能正确区分 403/200/401")
        return 0 if good else 1
    finally:
        srv.shutdown()
        srv.server_close()


# ============================================================================
# 主流程
# ============================================================================

AC_CODES = ["AC-01", "AC-02", "AC-03", "AC-04", "AC-05", "AC-06", "AC-07", "AC-08"]


def build_arg_parser():
    p = argparse.ArgumentParser(description="MetaWeave T-001 AC-01~08 黑盒验收（QA 左移）")
    p.add_argument("--base-ref", help="被测代码 commit/ref（qa-runner 内 fetch+archive 编译）")
    p.add_argument("--worktree", help="被测代码目录（容器内 /workspace 前缀，或 QA 挂载内宿主机绝对路径）")
    p.add_argument("--skip-ac08", action="store_true", help="跳过 AC-08（快速调试）")
    p.add_argument("--skip-web-assert", action="store_true", help="跳过 AC-01 前端 dist 文案断言")
    p.add_argument("--self-test", action="store_true", help="仅运行断言引擎自测（假 HTTP 后端）")
    p.add_argument("--full-make-dir", help="AC-08 在完整克隆内跑全量 make check（容器内路径，不跳过任何子目标）")
    p.add_argument("--skip-security", action="store_true", help="跳过关3安全静态/越权加测")
    p.add_argument("--skip-regression", action="store_true", help="跳过关3核心业务回归")
    p.add_argument("--full-make-container", default="metaweave-qa-fullrun",
                   help="跑完整 make check 的容器名")
    return p


def security_static(t):
    ac = ACResult("SECURITY-STATIC")
    log(f"=== {ac.code} ===")
    repo = str(t.repo_root)
    _, ls, _ = run_capture(["git", "-C", repo, "ls-files"], timeout=60)
    env_files = [ln for ln in ls.splitlines() if re.match(r"(^|/)\.env$", ln)]
    ac.check(len(env_files) == 0, f"仓库无提交的 .env 文件（count={len(env_files)}）")
    _, key, _ = run_capture(["git", "-C", repo, "grep", "-nE",
                             "BEGIN (RSA |OPENSSH |EC |DSA )?PRIVATE KEY"], timeout=120)
    ac.check(key.strip() == "", f"跟踪文件无硬编码私钥（{key.strip()[:80]!r}）")
    env_path = t.repo_root / ".env.example"
    if env_path.exists():
        txt = env_path.read_text(errors="replace")
        bad = [ln for ln in txt.splitlines()
               if ln.strip().startswith("METAWEAVE_AUTH_JWT_SECRET=") and "replace-" not in ln]
        ac.check(len(bad) == 0, f".env.example 的 JWT secret 均为占位示例（非占位={len(bad)}）")
    else:
        ac.check(False, ".env.example 不存在")
    nginx = t.repo_root / "deploy" / "test-env" / "nginx" / "metaweave.conf"
    if nginx.exists():
        c = nginx.read_text(errors="replace")
        has_clear = any("X-Actor-ID" in ln and '""' in ln for ln in c.splitlines())
        ac.check(has_clear, "deploy/test-env/nginx/metaweave.conf 清空外部 X-Actor-ID")
    else:
        ac.check(False, "deploy/test-env/nginx/metaweave.conf 不存在")
    finish_ac(ac)
    return ac


def security_extra(t):
    ac = ACResult("SECURITY-EXTRA")
    log(f"=== {ac.code} ===")
    zero_pid, zero_token = new_principal(t, "sec_zero")

    # 1) X-Actor-ID 篡改：无 token -> 401；低权限 token -> 仍按 token 主体 403；/me 不被篡改
    expect_status(ac, t.api("POST", "/roles", token=None,
                            headers={"X-Actor-ID": t.admin_principal or ""},
                            json_body={"name": "spoof"}),
                  HTTP_UNAUTHORIZED, "unauthorized", "无 token 伪造 X-Actor-ID=admin 调权限写接口")
    expect_forbidden(ac, t.api("POST", "/roles", token=zero_token,
                               headers={"X-Actor-ID": t.admin_principal or ""},
                               json_body={"name": "spoof2"}),
                     "低权限 token 伪造 X-Actor-ID=admin 调权限写接口")
    rme = t.api("GET", "/me", token=zero_token, headers={"X-Actor-ID": t.admin_principal or ""})
    me_pid = (rme.body or {}).get("principalId")
    ac.check(rme.status == HTTP_OK and me_pid == zero_pid, f"/me 主体不被 X-Actor-ID 篡改（principalId={me_pid}）")

    # 2) 记录/资源 ID 篡改：自建资源 + read(self)
    ns = f"qatsec{t.run_id}"
    res = "item"
    _, res_id = setup_business_resource(t, ac, ns, res)
    if res_id:
        alice_pid, alice_token = new_principal(t, "sec_alice")
        bob_pid, _ = new_principal(t, "sec_bob")
        bob_doc = seed_record(t, res_id, bob_pid, "bob")
        alice_doc = seed_record(t, res_id, alice_pid, "alice")
        rrid = create_role(t, ac, f"sec_reader_{t.run_id}")
        if rrid:
            grant(t, ac, rrid, res_id, "document.read", "allow", "self")
            assign(t, ac, alice_pid, rrid)
        expect_forbidden(ac, t.api("GET", f"/data/{ns}/{res}/{bob_doc}", token=alice_token),
                         "read(self) 读他人记录 ID 403")
        expect_status(ac, t.api("GET", f"/data/{ns}/{res}/{uuid.uuid4()}", token=alice_token),
                      HTTP_NOT_FOUND, None, "read(self) 读不存在 UUID 404（非 200 泄露）")
        expect_forbidden(ac, t.api("PUT", f"/data/{ns}/{res}/{bob_doc}", token=alice_token,
                                   json_body={"data": {"title": "hack"}, "version": 1}),
                         "read(self) 改他人记录 ID 403")

    # 3) 跨权限串权
    perm_pid, perm_token = new_principal(t, "sec_permonly")
    prid = create_role(t, ac, f"sec_perm_{t.run_id}")
    if prid:
        grant(t, ac, prid, PLATFORM_RESOURCE, ACTION_PERMISSION_MANAGE, "allow", "all")
        assign(t, ac, perm_pid, prid)
    expect_forbidden(ac, t.api("POST", "/packages", token=perm_token,
                               json_body={"namespace": "evil", "name": "E", "kind": "application"}),
                     "仅 permission.manage 调包注册 403")
    expect_forbidden(ac, t.api("POST", "/packages/install", token=perm_token,
                               raw_body=json.dumps(minimal_manifest(f"evilsec{t.run_id}")),
                               content_type="application/json"),
                     "仅 permission.manage 调包安装 403")

    pkg_pid, pkg_token = new_principal(t, "sec_pkgonly")
    pgrid = create_role(t, ac, f"sec_pkg_{t.run_id}")
    if pgrid:
        grant(t, ac, pgrid, PLATFORM_RESOURCE, ACTION_PACKAGE_MANAGE, "allow", "all")
        assign(t, ac, pkg_pid, pgrid)
    expect_forbidden(ac, t.api("POST", "/roles", token=pkg_token, json_body={"name": "x"}),
                     "仅 package.manage 调角色写接口 403")

    dro_pid, dro_token = new_principal(t, "sec_dmsro")
    drid = create_role(t, ac, f"sec_dmsro_{t.run_id}")
    if drid:
        grant(t, ac, drid, "dms", "dms.read", "allow", "all")
        assign(t, ac, dro_pid, drid)
    expect_forbidden(ac, t.api("DELETE", f"/dms/nodes/{uuid.uuid4()}", token=dro_token),
                     "仅 dms.read 删 DMS 目录 403（需 dms.admin）")
    finish_ac(ac)
    return ac


def business_regression(t):
    ac = ACResult("BUSINESS-REGRESSION")
    log(f"=== {ac.code} ===")
    ns = f"qatbiz{t.run_id}"
    res = "item"
    pkg_id, res_id = setup_business_resource(t, ac, ns, res)
    if not res_id:
        finish_ac(ac)
        return ac

    biz_pid, biz_token = new_principal(t, "bizuser")
    brid = create_role(t, ac, f"biz_role_{t.run_id}")
    if brid:
        for act in ["document.read", "document.create", "document.update", "document.delete"]:
            grant(t, ac, brid, res_id, act, "allow", "all")
        assign(t, ac, biz_pid, brid)

    rcr = t.api("POST", f"/data/{ns}/{res}", token=biz_token, json_body={"data": {"title": "biz1"}})
    expect_success(ac, rcr, HTTP_CREATED, "授权用户创建业务记录")
    doc_id = (rcr.body or {}).get("id")
    expect_success(ac, t.api("GET", f"/data/{ns}/{res}", token=biz_token), HTTP_OK, "授权用户列表")
    expect_success(ac, t.api("GET", f"/data/{ns}/{res}/{doc_id}", token=biz_token), HTTP_OK, "授权用户详情")
    expect_success(ac, t.api("PUT", f"/data/{ns}/{res}/{doc_id}", token=biz_token,
                             json_body={"data": {"title": "biz2"}, "version": 1}),
                   HTTP_OK, "授权用户更新")
    expect_success(ac, t.api("GET", f"/data/{ns}/{res}/aggregate?agg=count", token=biz_token),
                   HTTP_OK, "授权用户聚合")
    r2 = t.api("POST", f"/data/{ns}/{res}", token=biz_token, json_body={"data": {"title": "biz2"}})
    doc2 = (r2.body or {}).get("id")
    expect_success(ac, t.api("POST", f"/data/{ns}/{res}/batch", token=biz_token,
                             json_body={"action": "delete", "items": [{"id": doc2, "version": 1}]}),
                   HTTP_OK, "授权用户批量删除")

    # 包安装→停用→启用（管理员 package.manage）
    inst_ns = f"qatbizpkg{t.run_id}"
    expect_success(ac, t.api("POST", "/packages/install", token=t.admin_token,
                             raw_body=json.dumps(minimal_manifest(inst_ns)),
                             content_type="application/json"),
                   HTTP_OK, "管理员包安装")
    expect_success(ac, t.api("POST", f"/packages/{inst_ns}/deactivate", token=t.admin_token, json_body={}),
                   HTTP_OK, "管理员停用包")
    expect_success(ac, t.api("POST", f"/packages/{inst_ns}/reactivate", token=t.admin_token, json_body={}),
                   HTTP_OK, "管理员启用包")

    # DMS 正向（read+write+admin）
    dms_pid, dms_token = new_principal(t, "dmsfull")
    drid = create_role(t, ac, f"dms_full_{t.run_id}")
    if drid:
        for act in ["dms.read", "dms.write", "dms.admin"]:
            grant(t, ac, drid, "dms", act, "allow", "all")
        assign(t, ac, dms_pid, drid)
    rn = t.api("POST", "/dms/nodes", token=dms_token, json_body={"type": "module", "name": "回归模块"})
    expect_success(ac, rn, HTTP_CREATED, "DMS 建目录")
    node_id = (rn.body or {}).get("id")
    expect_success(ac, t.api("POST", "/dms/documents", token=dms_token,
                             json_body={"nodeId": node_id or "", "docType": "spec", "title": "回归文档"}),
                   HTTP_CREATED, "DMS 建文档")
    expect_success(ac, t.api("GET", f"/dms/documents?nodeId={node_id}", token=dms_token),
                   HTTP_OK, "DMS 列表")
    expect_success(ac, t.api("GET", "/dms/search?q=biz", token=dms_token), HTTP_OK, "DMS 搜索")
    # 非空节点删除应被拒（含文档），验证业务约束
    if node_id:
        rdn = t.api("DELETE", f"/dms/nodes/{node_id}", token=dms_token)
        expect_status(ac, rdn, 409, "node_not_empty", "DMS 非空节点删除被拒 409（业务约束）")
    # 空节点删除成功（dms.admin 正向）
    rn2 = t.api("POST", "/dms/nodes", token=dms_token, json_body={"type": "module", "name": "待删空模块"})
    expect_success(ac, rn2, HTTP_CREATED, "DMS 建空节点")
    node_id2 = (rn2.body or {}).get("id")
    if node_id2:
        expect_success(ac, t.api("DELETE", f"/dms/nodes/{node_id2}", token=dms_token),
                       HTTP_OK, "DMS 删除空节点（dms.admin）")
    finish_ac(ac)
    return ac


def main(argv=None):
    args = build_arg_parser().parse_args(argv)
    if args.self_test:
        return run_self_test()

    t = TestEnv(args)
    results = {}
    try:
        t.resolve_source()
        t.build_binary()
        t.init_db()
        t.start_server()
        t.bootstrap_admin()

        runners = {
            "AC-01": ac01, "AC-02": ac02, "AC-03": ac03, "AC-04": ac04,
            "AC-05": ac05, "AC-06": ac06, "AC-07": ac07, "AC-08": ac08,
        }
        for code in AC_CODES:
            if code == "AC-08" and args.skip_ac08:
                continue
            log(f"\n########## {code} ##########")
            try:
                results[code] = runners[code](t)
            except Exception:
                import traceback
                res = ACResult(code)
                res.check(False, "AC 执行异常（见上）")
                log(traceback.format_exc())
                finish_ac(res)
                results[code] = res

        # 关3：安全静态/越权加测 + 核心业务回归
        if not args.skip_security:
            for code, fn in [("SECURITY-STATIC", security_static),
                             ("SECURITY-EXTRA", security_extra)]:
                log(f"\n########## {code} ##########")
                try:
                    results[code] = fn(t)
                except Exception:
                    import traceback
                    res = ACResult(code)
                    res.check(False, "执行异常（见上）")
                    log(traceback.format_exc())
                    finish_ac(res)
                    results[code] = res
        if not args.skip_regression:
            log(f"\n########## BUSINESS-REGRESSION ##########")
            try:
                results["BUSINESS-REGRESSION"] = business_regression(t)
            except Exception:
                import traceback
                res = ACResult("BUSINESS-REGRESSION")
                res.check(False, "执行异常（见上）")
                log(traceback.format_exc())
                finish_ac(res)
                results["BUSINESS-REGRESSION"] = res
    finally:
        log("")
        log("=== 清理 ===")
        t.stop_server()
        t.cleanup_db()
        clean_build_artifacts(t)

    log("")
    log("==================== 汇总 ====================")
    all_ok = True
    for code in AC_CODES:
        if code not in results:
            log(f"{code}: SKIP")
            continue
        res = results[code]
        if res.ok:
            log(f"{code}: PASS")
        else:
            all_ok = False
            reason = res.failures()[0] if res.failures() else "unknown"
            log(f"{code}: FAIL | {reason}")
    for code in ["SECURITY-STATIC", "SECURITY-EXTRA", "BUSINESS-REGRESSION"]:
        if code not in results:
            log(f"{code}: SKIP")
            continue
        res = results[code]
        if res.ok:
            log(f"{code}: PASS")
        else:
            all_ok = False
            reason = res.failures()[0] if res.failures() else "unknown"
            log(f"{code}: FAIL | {reason}")
    log("=============================================")
    return 0 if all_ok else 1


def clean_build_artifacts(t):
    for cpath in ["/workspace/tests/qa/t001/.bin", "/workspace/tests/qa/t001/.qa-src"]:
        docker_qarunner(f"rm -rf {shq(cpath)}")
        log(f"[CLEAN] removed {cpath}")


if __name__ == "__main__":
    raise SystemExit(main())
