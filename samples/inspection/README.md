# 巡检管理样板包（inspection）

面向实施人员的二次开发验证包：只通过包清单新增资源、角色、授权和
审批工作流，不修改内核代码。适合用来验证“实施人员能否独立完成
一个业务模块的配置、安装、授权和流程联调”。

清单文件：[`package.json`](package.json)。

## 业务模型

| 对象 | 说明 |
|---|---|
| `inspection_site` | 巡检点：编码（唯一）、名称、区域、启用 |
| `inspection_task` | 巡检任务：标题、巡检点引用、计划日期、巡检人、结论、异常数 |
| `inspection_record` | 巡检记录：作为任务的 master_detail 明细，随主文档读写 |
| 角色 | `inspection_inspector`（巡检员）、`inspection_supervisor`（主管） |
| 流程 | `planned → in_progress → submitted → closed/rejected` |

权限语义：

- 巡检员可创建/更新任务、执行与提交巡检。
- 主管可审批或驳回，但不能替巡检员执行。
- 记录通过任务主文档一并提交，记录行自动回填 `task_id`。

## 安装

```bash
curl -sS -X POST "$METAWEAVE_URL/api/v1/packages/install" \
  -H 'Content-Type: application/json' \
  -H 'X-Actor-ID: admin' \
  --data @samples/inspection/package.json
```

安装是单事务的；同版本重复安装为 no-op。升级只允许扩展式变更
（新增字段/资源/状态），删除需先弃用。

## 联调步骤

1. 取资源、角色与工作流定义。
2. 创建巡检点，再创建任务并带一条巡检记录。
3. 以巡检员身份启动、提交；以主管身份审批。
4. 用错误角色执行迁移应返回 403，验证授权边界。

完整可执行脚本见
[`scripts/devkit/secondary-dev-check.sh`](../../scripts/devkit/secondary-dev-check.sh)，
操作说明见
[`docs/05-operations/implementation-secondary-development-guide.md`](../../docs/05-operations/implementation-secondary-development-guide.md)。

## 二次开发练习

- 给 `inspection_task` 增加“整改期限”字段，升版本重装并验证旧数据默认值。
- 新增 `rectification` 资源与主管整改权限。
- 在流程中增加 `reopen` 迁移，并验证终态不能直接重开。

## 边界

- 定时生成巡检计划、消息通知、附件上传不在本包范围（分别见
  DEF-022、INT-001）。
- 包只声明元数据与种子，不包含自定义前端页面；页面由运行时按
  元数据渲染。
