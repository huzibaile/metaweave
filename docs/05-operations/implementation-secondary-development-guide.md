# 实施人员二次开发验证指南

本文面向实施人员：不修改 MetaWeave 内核源码，只通过应用包扩展业务
对象、权限和流程，并完成一次可验收的二次开发。配套样板为
[`samples/inspection`](../../samples/inspection/README.md)。

## 1. 二次开发边界

可以只靠包清单完成：

- 新增/扩展资源、字段、引用关系、master_detail 明细。
- 声明角色、授权、工作流状态机。
- 用公式字段、默认值、校验和动作绑定表达业务规则。

需要平台能力或另行决策：

- 自定义前端页面、可视化设计器（DEF-034）。
- 通用脚本动作、长任务与消息通知（DEF-022）。
- 附件、外部系统回调、包仓库分发（INT-001、DEF-046）。

## 2. 环境准备

```bash
export METAWEAVE_URL=http://127.0.0.1:8080
export METAWEAVE_ADMIN=admin
```

服务端需已执行迁移，并允许 `admin` 主体调用包安装接口。

## 3. 五步交付法

### 步骤 1：定义包

以 [`samples/inspection/package.json`](../../samples/inspection/package.json)
为模板，至少声明：

- `namespace`、`name`、`version`、`packageKind`。
- `resources`：逻辑 ID、字段类型、必填/唯一/默认值、引用目标。
- `seeds.roles` 与 `seeds.grants`：角色别名与资源动作。
- `seeds.workflows`：初始状态、状态集合、迁移及所需权限。

### 步骤 2：安装并检查契约

```bash
curl -sS -X POST "$METAWEAVE_URL/api/v1/packages/install" \
  -H 'Content-Type: application/json' \
  -H "X-Actor-ID: $METAWEAVE_ADMIN" \
  --data @samples/inspection/package.json

curl -sS "$METAWEAVE_URL/api/v1/schema/inspection/inspection_task"
curl -sS "$METAWEAVE_URL/api/v1/workflows?resourceId=<inspection_task resource id>"
```

验收点：资源可读、字段与默认值正确、工作流定义出现且权限名与
授权一致。

### 步骤 3：建数据并验证引用/明细

```bash
curl -sS -X POST "$METAWEAVE_URL/api/v1/data/inspection/inspection_site" \
  -H 'Content-Type: application/json' -H 'X-Actor-ID: <inspector>' \
  -d '{"data":{"code":"SITE-01","name":"一号泵房","area":"A 区"}}'

curl -sS -X POST "$METAWEAVE_URL/api/v1/data/inspection/inspection_task" \
  -H 'Content-Type: application/json' -H 'X-Actor-ID: <inspector>' \
  -d '{"data":{"title":"日常巡检","site":"<site id>","scheduled_date":"2026-12-15","records":[{"item":"压力","result":"ok"}]}}'
```

验收点：`exception_count` 默认 0；明细行 `task_id` 自动回填；
悬空引用被拒绝。

### 步骤 4：跑流程与权限边界

```bash
curl -sS -X POST "$METAWEAVE_URL/api/v1/workflows/<workflow id>/instances" \
  -H 'Content-Type: application/json' -H 'X-Actor-ID: <inspector>' \
  -d '{"documentId":"<task id>"}'

curl -sS -X POST "$METAWEAVE_URL/api/v1/workflows/instances/<instance id>/transitions" \
  -H 'Content-Type: application/json' -H 'X-Actor-ID: <inspector>' \
  -d '{"action":"start","idempotencyKey":"start-1"}'
```

再用主管审批 `approve`，并用巡检员尝试审批，预期 403。

### 步骤 5：留证据

- 安装返回的包/资源版本。
- schema 响应中的字段与默认值。
- 正常流与拒绝流的 HTTP 状态码。
- 审计中 `document.create`、`workflow.transition` 记录。
- 一键脚本输出（下一节）。

## 4. 一键验证

```bash
make secondary-dev-check \
  METAWEAVE_URL="$METAWEAVE_URL" \
  METAWEAVE_ADMIN="$METAWEAVE_ADMIN"
```

脚本会创建两个临时用户、分配样板角色、安装样板包、创建巡检点与
任务、启动并提交流程，再验证“巡检员不能审批”的 403 边界。依赖
`curl` 与 `python3`。

## 5. 升级与回滚

- 升级只允许扩展式变更；删除资源/字段需先在上一版本标记弃用
  （ADR-042）。
- 带数据的删除默认拒绝；`purgeRemovedData` 只在确认清空时使用。
- 角色与授权是增量 seed；重装不会销毁运维后续分配的授权。
- 回滚通过重新安装上一版本清单完成，已被新版本使用的数据需先
  评估兼容性。

## 6. 验收清单

| 检查项 | 期望 |
|---|---|
| 安装幂等 | 同版本重复安装不产生重复资源 |
| 契约 | 字段类型、必填、唯一、默认值正确 |
| 引用 | 有效引用可写，悬空引用 4xx |
| 明细 | master_detail 自动回填归属字段 |
| 权限 | 有权限通过、无权限 403 |
| 流程 | 合法迁移成功，终态/越权迁移被拒 |
| 审计 | 文档与流程操作可追溯 |
| 升级 | 扩展式升级成功，旧数据可读 |

## 7. 常见问题

- **403**：先确认主体已分配种子角色，且授权动作名与流程迁移
  的 `permission` 完全一致。
- **409/版本冲突**：流程迁移会推进文档版本，更新前重新读取。
- **安装失败**：检查命名空间/逻辑 ID 是否重复、种子是否引用
  本包资源、JSON 是否合法。
