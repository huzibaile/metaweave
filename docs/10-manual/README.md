# MetaWeave 使用手册

> 类型：面向操作者　版本：v0.1.0　更新日期：2026-12-12
> 适用代码：`main`（S5 完成后的当前基线）

本目录面向"实际使用平台的人"，与设计/规范/实施文档分工如下：

| 想做什么 | 看这里 |
|---|---|
| 5 分钟内把平台跑起来、跑通一个完整业务 | [快速上手](quick-start.md) |
| 在浏览器里逐步操作（安装包、录单据、走审批） | [控制台操作手册](console.md) |
| 了解接口契约、错误码、幂等与分页约定 | [API 与领域事件规范](../03-engineering/api-and-event-standards.md) |
| 设计原理、边界与取舍 | [总体架构](../02-architecture/overall-architecture.md)、[ADR 索引](../02-architecture/architecture-decisions.md) |
| 部署、升级、备份、监控告警 | [部署、发布与运维规范](../05-operations/deployment-release-and-operations.md)、[可观测性备份恢复](../05-operations/observability-backup-and-dr.md) |
| 每个阶段做了什么、怎么验收的 | [工程实施记录](../09-execution/) |

## 阅读路径

- **业务用户 / 演示者**：快速上手 → 控制台操作手册
- **实施人员**：快速上手 → 样板包 README（[采购](../samples/purchase-request/README.md)、[维修](../samples/repair-ticket/README.md)）→ 应用包规范
- **后端接入方**：快速上手 → API 与领域事件规范
- **运维人员**：部署、发布与运维规范 → S5 运维类实施文档

## 当前手册覆盖范围

- 控制台：验收控制台（包列表、采购申请主从录入、公式、提交审批、工作流流转与历史、列表与回收站、按 ID 加载文档）
- 业务能力：采购申请样板端到端；维修工单样板目前需按 README 用 API 操作（控制台未内置该样板的专用页面）
- 管理能力（权限、事件、Webhook、离线发布、清理、导入导出）当前没有通用管理界面，需通过 API 操作

## 尚未覆盖（后续补册）

- 业务配置手册：应用包清单/元数据/公式/工作流/权限种子的完整编写指南
- API 接入教程：认证、幂等、分页过滤、Webhook 签名校验的从零示例
- 管理员 Runbook：把 S5-002~010 串成可照做的日常操作清单
