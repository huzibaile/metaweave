# S4-005：设备维修工单样板包

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-10
> 风险级别：R2（只新增样例清单与测试）
> 关联需求：DOC-001、WF-002、REF-001、AUD-001、PKG-001
> 关联决策：ADR-024、ADR-025、ADR-026
> 样板清单：`samples/repair-ticket/package.json`

## 1. 背景与目标

S4 的第二个行业样板按路线图覆盖：报修、派工、状态机、维修记录、SLA 时间规则、附件、权限、通知任务和审计。本任务用公开能力组装设备维修工单包，验证同一套包机制能承载不同行业语义，并明确平台当前无法承载的部分：

- 设备台账（`equipment`）与工单（`repair_request`）的引用完整性；
- 报修 → 派工 → 维修中 → 完成/驳回/取消的状态机；
- 维修记录（`repair_log`）作为工单明细随主文档读写；
- 优先级与 SLA 目标（分钟）默认值；
- 报修人/调度员/技师三角色及授权、审计。

不实现：SLA 截止时间与超时计算（公式语言无日期函数，登记 DEF-040）、附件上传（INT-001）、通知任务与消息（DEF-022 方向）、AI 分类/摘要（S6）。

## 2. 验收标准

1. `samples/repair-ticket/package.json` 通过清单校验并在空库安装，不修改内核代码。
2. 安装后设备、工单、维修记录三张表，`equipment_ref` 引用关系、`logs` 主子关系、三个种子角色与授权、`repair_ticket_flow` 工作流全部存在。
3. 设备引用必须指向存活记录，悬空引用返回 `ErrReferenceMissing`。
4. 创建工单时 `priority=normal`、`sla_minutes=240` 默认值生效，初始维修记录随主文档创建并回填 `request_id`。
5. 状态机按种子定义流转：报修人不能派工（403），调度员派工、技师开始与完成，终态不可再迁移。
6. 技师可登记维修记录、结论和费用；审计覆盖创建、更新与迁移。
7. 文档记录附件、通知、AI、SLA 倒计时等边界。

## 3. 任务分解

| # | 任务 | 产物 |
|---|---|---|
| 1 | 样板清单（设备、工单、维修记录、关系、种子） | `samples/repair-ticket/package.json` |
| 2 | 使用说明与边界 | `samples/repair-ticket/README.md` |
| 3 | 可执行验证：安装→设备→报修/引用校验→派工→维修→完成→审计 | 集成测试 `TestRepairTicketSamplePackage` |
| 4 | 文档与登记 | 本执行文档、追踪矩阵、DEF-040 |

## 4. 风险与缓解

- **SLA 误读**：`sla_minutes` 只是目标时长，不是倒计时；README 与执行文档反复说明，避免演示宣称"已实现 SLA 规则"。
- **字段级权限**：`document.update` 是整表级授权，技师理论上可改报修字段；字段级权限是 DEF-013，样板不做越权兜底。
- **明细编辑**：维修记录随主文档整体替换（DEF-002 明细分页），长生命周期工单的追加式日志需要后续任务支持。

## 5. 验证命令

```bash
make fmt-check vet unit build
METAWEAVE_TEST_DATABASE_URL='postgres://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags integration ./internal/adapter/postgres/integration -run 'RepairTicketSample|PurchaseRequestSample'
```

## 6. 交付记录

- 清单与说明：`samples/repair-ticket/package.json`、`samples/repair-ticket/README.md`。无新增内核代码。
- 集成测试 `TestRepairTicketSamplePackage`：真实 PostgreSQL 安装清单 → 种子角色指派 → 设备创建 → 悬空引用拒绝 → 工单创建（默认优先级/SLA、维修记录归属）→ 报修人越权派工 403 → 调度员派工 → 技师开始/登记/完成 → 审计行数。
- 文档：追踪矩阵"设备维修工单"行补 S4-005 证据与剩余缺口；DEF-040（日期时间公式函数）登记；DEF-039 明细补全。
- 已知边界：SLA 倒计时 DEF-040、附件 INT-001、通知任务 DEF-022、字段级权限 DEF-013、明细分页 DEF-002。
