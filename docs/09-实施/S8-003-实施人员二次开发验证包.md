# S8-003 实施人员二次开发验证包

> 文档编号：S8-003　版本：v1.0.0　状态：已完成　完成日期：2026-12-14
> 关联需求：无（实施赋能切片）　关联暂缓项：DEF-034、DEF-046（未关闭）

## 1. 目标与范围

让实施人员在不修改内核源码的前提下，用一份包清单完成资源、权限与
流程扩展，并通过一条脚本验证安装、数据、流程和越权边界。本切片
不新增业务需求，只补齐交付物与可执行验收路径。

不在本切片：可视化设计器（DEF-034）、包仓库分发与签名公共仓库
（DEF-046）、实施交付 SLA。

## 2. 交付内容

### 2.1 样板包

`samples/inspection/package.json`：

- 资源：巡检点、巡检任务、巡检记录（master_detail 明细）。
- 字段：唯一编码、默认值、引用、公式/校验由清单声明。
- 种子：巡检员/主管角色、资源授权、`inspection_task_flow` 状态机。
- 说明：`samples/inspection/README.md`。

### 2.2 指南与脚本

- `docs/05-operations/implementation-secondary-development-guide.md`：
  边界、五步交付法、一键验证、升级回滚、验收清单、常见问题。
- `scripts/devkit/secondary-dev-check.sh`：创建临时主体、安装样板、
  分配角色、建点位与任务、启动/提交流程、验证“巡检员审批 403”、
  主管审批通过。
- `make secondary-dev-check`：透传 `METAWEAVE_URL`、`METAWEAVE_ADMIN`。

### 2.3 角色查询

新增 `GET /api/v1/roles/{name}`，供实施脚本在安装后按名称取得种子
角色 ID。权限服务新增 `GetRoleByName`：空名称 400，未命中 404。

## 3. 关键行为

```text
安装样板包            -> 资源/角色/授权/流程可见
巡检员建点位/任务      -> 明细归属自动回填、默认值生效
巡检员 start/submit   -> 成功
巡检员 approve        -> 403（缺少 inspection.task.review）
主管 approve          -> 成功
```

脚本对非预期 HTTP 状态直接失败并输出响应体；点位编码带运行后缀，
可在同一测试库重复执行。

## 4. 测试证据

| 范围 | 证据 |
|------|------|
| 角色查询 | `internal/app/permission/service_test.go`、`internal/adapter/httpapi/v1/handler_test.go` |
| 样板全链路 | `internal/adapter/postgres/integration/sample_inspection_integration_test.go` |
| 脚本 | 本地 `serve` + `scripts/devkit/secondary-dev-check.sh` 输出 `OK` |
| 回归 | `make check`、全量集成测试通过 |

运行样板集成测试：

```bash
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration ./internal/adapter/postgres/integration -run TestSampleInspectionPackage -count=1
```

## 5. 已知边界

- 脚本使用开发用 `X-Actor-ID` 请求头；启用真实认证时替换为 Bearer。
- 服务端必须先执行 `metaweave migrate`；开发库未迁移时安装会因缺少
  新列失败。
- 角色种子按名称增量写入；重复安装同版本不会重复建角色。
