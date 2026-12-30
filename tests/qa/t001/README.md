# T-001 QA 左移黑盒验收脚本（R5）

覆盖 PRD `docs/prd/T-001-权限鉴权与默认拒绝收口.md` 的 AC-01～AC-08（保持 AC 编号不变），
并以 R2 架构裁决 6 条与 R3 交付报告核实后的真实 CLI/接口/成功码为准。

## 运行方式

脚本在 **N100 宿主机** 上运行（宿主机有 `docker`，qa-runner 容器内无 `psql`/`docker`）：

```bash
# 查看参数
python3 tests/qa/t001/run_acceptance.py --help

# 默认：被测代码 = QA worktree（/workspace，当前为旧基线 6b5c104）
python3 tests/qa/t001/run_acceptance.py

# 测试指定 commit（正式验收用法，qa-runner 内 fetch + archive + 编译）
python3 tests/qa/t001/run_acceptance.py --base-ref 108d083

# 指定代码目录（容器内 /workspace 前缀，或 QA 挂载内的宿主机绝对路径）
python3 tests/qa/t001/run_acceptance.py --worktree /workspace

# 仅验证断言引擎（内置假 HTTP 后端，不碰 DB/容器）
python3 tests/qa/t001/run_acceptance.py --self-test

# 快速调试（跳过 AC-08 与前端 dist 断言）
python3 tests/qa/t001/run_acceptance.py --skip-ac08 --skip-web-assert
```

退出码：**AC-01～AC-08 全部 PASS 才为 0**，任何一条失败为非 0。

## 依赖与隔离规则

- 仅用 Python3 标准库 + 宿主机 `docker` + 容器内 `go`，无第三方 Python 依赖。
- 数据库只在 `metaweave-dev-postgres`（宿主 `127.0.0.1:55432`）操作，库名
  `metaweave_qa_t001_<随机>_test`，`finally` 兜底 `DROP DATABASE ... WITH (FORCE)`。
- 服务监听 `127.0.0.1:18100-18119` 随机空闲端口，退出时 `terminate/kill` 子进程。
- 被测代码在 `metaweave-qa-runner` 内编译（`CGO_ENABLED=0 go build`），产物
  `tests/qa/t001/.bin/metaweave`（运行结束自动清理 `.bin`、`.qa-src`）。
- 脚本只读不修改 `docs/`、`cmd/`、`internal/` 等业务文件；仅新增 `tests/qa/` 下文件。

## AC 与断言映射（含 R2 裁决 6 条归属）

| AC | 覆盖内容 | R2 裁决归属 |
| --- | --- | --- |
| AC-01 | 普通用户调 6 个权限写接口 403、匿名 401、权限读接口已认证 200；管理员成功码 201/204；**前端 dist 精确文案** | 裁决 1（前端文案）；裁决 6①（CLI grant 存在性/禁用/幂等 + `permission.bootstrap_admin` 审计 + `platform_admin` 初始化幂等保留 deny + 显式 deny 生效） |
| AC-02 | 越权拒绝后 principal/role/grant/role_assignment 计数不变；`permission.access_denied` 审计 best-effort 写入；403 body 精确 `code=forbidden`+`message` | 裁决 3（403 不放宽 4xx）/契约 §1.3 |
| AC-03 | 普通用户 8 个包/元数据写接口 403；包管理员（仅 package.manage）按真实成功码 201/200 注册/发布/安装/停用/启用；platform_admin 兼有 package.manage | 裁决 3（包生命周期真实路由与成功码，本卡不新增 package_curator） |
| AC-04 | 零角色零授权主体对已发布业务资源的详情/列表/聚合/创建/更新/删除/批量全部 403（列表非空数据 200） | 裁决 4（批量接口 `POST /data/{ns}/{res}/batch`；测试资源由脚本自建独立命名空间） |
| AC-05 | read(self) 主体读他人记录/写/删 403；read(self)+delete(self) 批量含越范围记录整批拒绝且无任何记录被删除；纯本人范围批量删除成功 | 裁决 4（自建命名空间 + 显式权限种子 + 批量整批拒绝） |
| AC-06 | 默认配置无 dms.read/write 主体读/写文档接口 403；只读角色读 200 写 403；读写角色建节点/文档 201；`DELETE /dms/nodes/{id}` 仅 write 403（区分 dms.admin） | 裁决 2（DMS 动作映射逐接口验证）；裁决 6②（生产 `METAWEAVE_DMS_ENFORCE_PERMISSIONS=false` 拒绝启动 / 非生产可启动） |
| AC-07 | 生产 header 模式启动非 0；生产 JWT 伪造 `X-Actor-ID` 无 token `/me` 401、有效 token 200、伪造头提权业务仍 403 | 裁决 5（JWT 经 `token issue` 签发、`/me` 恒 200 口径） + 契约 §1.2 |
| AC-08 | `go test ./...`、`make check`（无 npm 时跑 Go 子目标并注明 web-check 需补跑）；核对 `_test.go` 无删除/新增 Skip 放宽断言 | PRD AC-08（回归门禁） |

## 需要等 R3 交付报告 / 提测合并后核对的常量

脚本顶部集中管理，均已按 R3 commit `108d083` 核实：

- CLI：`account create --username <name> [--admin]`（口令 stdin 一行）、
  `admin grant --username <name>`、`token issue --subject <uuid> --ttl 1h`（需
  `METAWEAVE_AUTH_MODE=jwt` + `METAWEAVE_AUTH_JWT_SECRET` ≥32 字节 + `METAWEAVE_DATABASE_URL`）。
- 成功码：权限写 6 接口 201/204，包/元数据 `POST /packages|resources|fields` 201、
  `publish/install/deactivate/reactivate/rollback` 200（**未放宽为任意 2xx/4xx**）。
- 包安装接口：`POST /api/v1/packages/install` 接收 JSON manifest（`apiVersion=metaweave/v1alpha1`）
  或 ZIP，真实成功码 200（详见 `internal/adapter/httpapi/v1/install_handler.go`）。
- DMS 动作映射：`GET /dms/tree|documents|documents/{id}|documents/{id}/download|search` → `dms.read`；
  `POST /dms/nodes|documents` → `dms.write`；`DELETE /dms/nodes/{id}` → `dms.admin`；
  `POST /dms/documents/{id}/finalize` → `dms.finalize`。
- 新 migration `000040_platform_admin_role.sql`（`ON CONFLICT DO NOTHING` 幂等）。
- 待提测合并后复验的假设：正式前端 dist 含精确文案 `当前账号无权执行此操作，请联系管理员授权`；
  `make check` 的 `web-check` 需 `npm` 环境（qa-runner 内无 npm，故 AC-08 降级跑 Go 子目标）。
