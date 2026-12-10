# 设备维修工单样板包（repair-ticket）

S4 的第二个行业样板，验证同一套包机制能承载设备维修语义：设备台账引用、报修、派工、状态机、维修记录、SLA 目标、角色授权与审计，全部来自清单 JSON。

清单文件：[`package.json`](package.json)。

## 覆盖范围

| 能力 | 本包的做法 |
|---|---|
| 报修 | `repair_request`：故障标题、故障设备、描述、优先级 |
| 设备 | `equipment`：资产编号（唯一）、名称、型号、位置、在用 |
| 派工 | 工作流 `assign` 迁移 + `assignee_name` 字段由调度员写入 |
| 状态机 | `reported → assigned → repairing → completed`，另有 `rejected`、`cancelled` 终态；迁移权限绑定角色 |
| 维修记录 | `repair_log` 作为 `repair_request` 的 master_detail 明细，随主文档读写 |
| SLA 目标 | `priority` 默认 `normal`、`sla_minutes` 默认 `240`（**目标时长，不是倒计时**） |
| 权限 | 种子角色 `repair_reporter` / `repair_dispatcher` / `repair_technician` 及 allow 授权 |
| 审计 | 文档创建/更新与工作流迁移均写审计 |

## 安装

```bash
curl -sS -X POST "$METAWEAVE_URL/api/v1/packages/install" \
  -H 'Content-Type: application/json' \
  -H 'X-Principal-ID: admin' \
  --data @samples/repair-ticket/package.json
```

安装是单事务的；重复安装同版本为 no-op，升级按 ADR-024 只允许扩展式变更。

## 演示流程

1. 取资源与工作流：

   ```bash
   curl -sS "$METAWEAVE_URL/api/v1/schema/repair/repair_request"
   curl -sS "$METAWEAVE_URL/api/v1/workflows?resourceId=<repair_request resource id>"
   ```

2. 建设备、报修（初始维修记录随主文档提交）：

   ```bash
   curl -sS -X POST "$METAWEAVE_URL/api/v1/data/repair/equipment" \
     -H 'Content-Type: application/json' -H 'X-Principal-ID: <dispatcher>' \
     -d '{"data":{"asset_no":"EQ-100","name":"Packaging line","location":"Bay 2"}}'

   curl -sS -X POST "$METAWEAVE_URL/api/v1/data/repair/repair_request" \
     -H 'Content-Type: application/json' -H 'X-Principal-ID: <reporter>' \
     -d '{
       "data": {
         "title": "Line stops unexpectedly",
         "equipment": "<equipment id>",
         "fault_desc": "conveyor stops every 10 minutes",
         "logs": [{"log_type": "check", "detail": "reported by operator"}]
       }
     }'
   ```

   返回数据应含 `priority=normal`、`sla_minutes=240` 与回填了 `request_id` 的 `logs`。

3. 报修 → 派工 → 维修 → 完成：

   ```bash
   curl -sS -X POST "$METAWEAVE_URL/api/v1/workflows/<workflow id>/instances" \
     -H 'Content-Type: application/json' -H 'X-Principal-ID: <reporter>' -d '{"documentId":"<request id>"}'
   curl -sS -X POST "$METAWEAVE_URL/api/v1/workflows/instances/<instance id>/transitions" \
     -H 'Content-Type: application/json' -H 'X-Principal-ID: <dispatcher>' -d '{"action":"assign","idempotencyKey":"assign-1"}'
   curl -sS -X POST "$METAWEAVE_URL/api/v1/workflows/instances/<instance id>/transitions" \
     -H 'Content-Type: application/json' -H 'X-Principal-ID: <technician>' -d '{"action":"start","idempotencyKey":"start-1"}'
   curl -sS -X POST "$METAWEAVE_URL/api/v1/workflows/instances/<instance id>/transitions" \
     -H 'Content-Type: application/json' -H 'X-Principal-ID: <technician>' -d '{"action":"complete","idempotencyKey":"complete-1"}'
   ```

   报修人派工会返回 403；终态不可再迁移。

## 边界（不属于本样板包）

- **SLA 倒计时/超时提醒**：公式语言没有日期时间函数，`sla_minutes` 只是目标时长（DEF-040）。
- **附件**：文件上传与安全存储尚未实现（INT-001），本包没有附件字段。
- **通知任务**：任务/待办与消息未实现（DEF-022 方向），派工后不会自动通知技师。
- **AI 分类/摘要**：属 S6，且不能成为人工流程前置条件。
- **字段级权限**：`document.update` 是整表授权，技师可写工单字段（DEF-013）。
- **维修记录追加**：更新主文档会整体替换明细（DEF-002），长生命周期工单的追加式日志待后续支持。

## 测试证据

`internal/adapter/postgres/integration/sample_repair_integration_test.go` 直接读取本清单，在真实 PostgreSQL 上安装并跑通：设备引用校验 → 报修（默认值/维修记录归属）→ 越权派工 403 → 派工 → 开始 → 登记维修与费用 → 完成 → 审计。
