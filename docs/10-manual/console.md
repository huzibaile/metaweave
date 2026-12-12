# 控制台操作手册

> 适用：验收控制台 `/console`（`internal/adapter/httpapi/console.html`，约 350 行零依赖页面）。
> 本文按页面实际行为编写；控制台只覆盖采购申请样板，其他能力请用 API。

## 1. 打开与身份

1. 浏览器访问 `http://<host>:8080/console`（或部署方给出的外网地址 + `/console`）。
2. 顶部右侧显示就绪状态：页面会请求 `/readyz`，显示"服务就绪"或"未就绪…"。
3. 首次打开会自动准备演示身份，约 1 秒：
   - 调用 `POST /api/v1/principals` 创建"演示用户"，把返回的 UUID 存入浏览器 `localStorage`（键 `mw_actor`）；
   - 创建角色"演示审批人-<前 8 位>"（键 `mw_role`），并调用 `POST /role-assignments` 把角色分配给演示用户；
   - 加载结构时自动为工作流的迁移动作补授权（`POST /grants`）。
4. 之后所有写请求都会带 `X-Actor-ID: <演示用户 UUID>`。

**重置演示身份**：打开浏览器开发者工具 → Application → Local Storage → 删除 `mw_actor` 与 `mw_role` 后刷新；或换无痕窗口。

> 控制台把身份放在浏览器本地，仅用于演示。真实环境由前置反向代理完成认证并注入 `X-Actor-ID`。

## 2. 板块一：包与工作流

| 操作 | 接口 | 说明 |
|---|---|---|
| 命名空间输入框 | — | 默认 `purchase`；维修样板改为 `repair` |
| "加载包列表" | `GET /api/v1/packages/{namespace}/installations` | 显示安装记录：包 ID、操作（install/upgrade/rollback 等）、目标版本、结果、消息 |
| "加载 purchase_request 结构" | `GET /api/v1/schema/purchase/purchase_request` | 展示字段表：显示名、字段名、类型、是否必填 |
| （自动）工作流信息 | `GET /api/v1/workflows?resourceId=<资源 ID>` | 显示工作流名、初始状态、终态、可用迁移动作 |

- 没有安装记录时，先按[快速上手](quick-start.md)安装样板包。
- "加载结构"会同时把工作流定义缓存到页面状态，后续"启动审批流"依赖它；**先加载结构再用板块二**。
- 结构加载失败通常是包未安装（404）或资源名不对。

## 3. 板块二：采购申请（主表 + 明细 + 公式）

### 3.1 录入与创建

1. 主表字段：申请标题（默认"办公用品采购"）、申请部门（默认 IT）、申请人（默认 demo）。
2. 明细表格默认已有一行：A4 纸张、数量 10、单价 25.5、税率 0.13。
3. "+ 明细行"追加一行；行尾"删除"移除该行。
4. 点"创建申请" → `POST /api/v1/data/purchase/purchase_request`，请求体形如：

```json
{"data":{"title":"办公用品采购","department":"IT","requester":"demo",
 "lines":[{"item_name":"A4 纸张","qty":10,"unit_price":25.5,"tax_rate":0.13}]}}
```

5. 成功后页面显示：
   - 不含税合计 / 税额合计 / 价税合计——由公式 `line_amount=qty*unit_price`、`line_tax=line_amount*tax_rate`、主表 `sum(lines, ...)` 计算；
   - 文档元信息（`id` 前 8 位、`version`、`docStatus`）；
   - 完整文档 JSON；
   - 板块三的"文档 ID"自动填入。

### 3.2 提交审批

点"提交审批" → `POST /api/v1/data/purchase/purchase_request/{id}/submit`，携带 `{"version": <当前版本>}`。

- 成功：`docStatus` 变为 `submitted`，`version` 递增；
- 409：页面提示"版本冲突，先重新加载"——用板块三"加载"或重新创建拿最新版本；
- 400：字段校验/公式/引用问题，页面日志区会显示服务端消息。

### 3.3 启动审批流

点"启动审批流" → `POST /api/v1/workflows/{workflowId}/instances`，请求 `{"documentId": "<文档 ID>"}`。

- 前提：板块一已成功"加载结构"（拿到 `workflowId`）；
- 启动后显示实例 ID 与当前状态（`submitted`），此时"批准/驳回"按钮才可用；
- 重复启动对同一文档是幂等的，会返回已有实例。

### 3.4 批准 / 驳回

- "批准" → `POST /api/v1/workflows/instances/{instanceId}/transitions`，`{"action":"approve"}`
- "驳回" → 同上，`{"action":"reject"}`

返回实例的最新 `currentState` 与 `version`；进入终态（`approved`/`rejected`）后两个按钮都会禁用。

- 403：演示主体没有该迁移动作的授权。正常在"加载结构"时已自动补授权；若仍 403，检查工作流定义里迁移绑定的权限名。
- 400：非法迁移（如当前状态不允许该动作）。

### 3.5 查看流转历史

点"查看流转历史" → `GET /api/v1/workflows/instances/{instanceId}/history`，日志区按行打印：

```
draft → submitted（submit, <actor>）
submitted → approved（approve, <actor>）
```

> 注意：板块二的"提交审批"是文档生命周期里的 `docStatus` 状态；工作流实例状态独立。控制台里两者都要操作：先提交文档，再启动审批流。

## 4. 板块三：已有申请

- 输入文档 ID（创建后自动填入），点"加载" → `GET /api/v1/data/purchase/purchase_request/{id}`；
- 结果以原始 JSON 展示，用于核对公式计算结果与版本；
- 刷新页面后板块二会清空，但这里仍可用文档 ID 重新加载。

## 5. 板块四：列表与回收站

- 命名空间/资源默认是 `purchase/purchase_request`，可改成任意已发布资源；
- 条数默认 20、上限 100；排序默认 `-created_at`（可改为 `created_at`、`updated_at`、`version`、`docstatus`、`id`，前缀 `-` 表示降序）；
- 状态可选草稿/已提交/已取消；删除范围可选仅存活/含已删除/仅回收站；
- 过滤字段填字段逻辑 ID（例如 `title`），值必须完全相等（文本比较）；
- 点击表格任意一行，会把该文档 ID 填入板块三并加载详情（回收站里的已删除记录无法再加载，属预期）；
- 对应接口：`GET /api/v1/data/{namespace}/{resource}?limit=&offset=&sort=&status=&deleted=&filter.<field>=`，响应 `{items, total}`。

## 6. 操作顺序与状态机

```
安装 purchase 包
  → 加载结构（缓存 workflowId、补授权）
  → 创建申请（公式计算合计）
  → 提交审批（docStatus=submitted）
  → 启动审批流（实例状态=submitted）
  → 批准/驳回（终态）
  → 查看流转历史
```

页面按钮的启用规则：未创建文档时"批准/驳回/历史"禁用；实例未启动或非 `submitted` 时"批准/驳回"禁用；"历史"在实例启动后启用。

## 7. 常见错误速查

| 页面提示 | HTTP | 含义 / 处理 |
|---|---|---|
| 结构加载失败：记录不存在 | 404 | 包未安装或命名空间/资源名错误 |
| 创建失败：字段校验 | 400 | 请求字段与元数据不符；对照字段表 |
| 创建失败：引用不存在 | 400 | 关联字段指向的记录不存在或已删除 |
| 提交失败（版本冲突，先重新加载） | 409 | 文档已被其他操作更新，重新加载再提交 |
| 执行 approve 失败：无权限 | 403 | 补 `POST /api/v1/grants`（roleId、resourceId、action、effect=allow） |
| 启动审批流失败：workflow 不存在 | 404 | 未加载结构或该资源没有绑定工作流 |
| 演示主体初始化失败 | — | `/principals`、`/roles` 不可达；检查网络或认证网关是否放行 |

## 8. 边界说明

- 控制台是**验收样例页**，不是通用管理后台：没有聚合报表、全文搜索、审计与事件视图、字段级权限、没有维修样板页面、没有权限管理界面。
- 维修工单样板请按 [samples/repair-ticket/README.md](../samples/repair-ticket/README.md) 用 API 操作（安装后调用 `/data/repair/repair_request` 与对应工作流）。
- 生产使用请通过前置代理做认证与授权，并把 `X-Actor-ID` 映射为真实主体。
