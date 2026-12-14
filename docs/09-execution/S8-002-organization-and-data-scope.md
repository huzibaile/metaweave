# S8-002 组织模型与行级数据范围实施记录

> 文档编号：S8-002　版本：v1.0.0　状态：已完成　完成日期：2026-12-13
> 关联需求：IAM-001　关联暂缓项：DEF-010、DEF-019、DEF-031　关联 ADR：[ADR-047](../02-architecture/adr/ADR-047-organization-and-row-data-scope.md)

## 1. 目标与范围

在既有 RBAC 动作授权之上补齐组织模型与行级数据范围，使同一动作权限下的记录访问可以按“本人/本组织/组织子树/全部”收敛，并在 CRUD、列表、聚合、批量与动作入口一致生效。

不在本切片：多租户隔离、跨租户共享、ABAC 属性条件、组织转移审批、工作流实例列表的行级过滤。

## 2. 交付内容

### 2.1 数据模型

- `migrations/000023_org_and_data_scope.sql`
  - `mw_org_unit`：自引用树、深度 0–20、根名称唯一索引、同父名称唯一。
  - `mw_principal_org`：主体-组织关系，`is_primary` 部分唯一索引保证单主组织。
  - `mw_grant.data_scope`：`all/self/org/org_subtree`，默认 `all`，CHECK 约束。
  - 既有 `t_*` 表补 `org_unit_id UUID` 与索引；新表由 `SchemaApplier` 建列。

### 2.2 权限服务

- `CreateOrgUnit/ListOrgUnits/AssignPrincipalOrg/ListPrincipalOrgs/PrimaryOrgID`。
- `CreateGrant` 校验 `data_scope`；`Decide` 合并 allow 范围、展开组织子树，返回 `Decision.DataScope/ScopeOrgIDs`。
- `HasGrantsForResource` 用于区分未配置授权的兼容模式与已配置后的默认拒绝。

### 2.3 文档服务

- 记录创建写入主组织；`Record.OrgUnitID` 对外可见。
- `AccessResolver` 接口把权限判定注入文档服务，避免 app 层循环依赖。
- 单条读写与生命周期校验动作权限与记录可见性；列表/聚合下推 SQL 谓词；批量先整批预检。
- 未配置授权时保持兼容放行；配置后默认拒绝。

### 2.4 HTTP

- `POST/GET /org-units`、`POST/GET /principals/{id}/org-units`。
- `POST /grants` 接受 `dataScope`。
- 越权 403、组织不存在 404、参数非法 400。

## 3. 关键行为

```text
allow(read, all)            -> 全部行
allow(read, self)           -> created_by = 当前主体
allow(read, org)            -> org_unit_id = 主组织
allow(read, org_subtree)    -> org_unit_id ∈ 主组织子树
allow(self) + allow(org)    -> 取更宽的 org
allow + deny                -> deny 优先
无任何授权                   -> 兼容放行（升级窗口）
有授权但动作未命中           -> 403
命中动作但记录不在范围       -> 403
```

## 4. 测试证据

| 范围 | 证据 |
|------|------|
| 权限决策 | `internal/app/permission/service_test.go`：子树、self、非法范围、HasGrants |
| 文档范围 | `internal/app/document/access_test.go`：可见性矩阵、创建归属、self 拒绝、列表下推、动作拒绝、批量整批拒绝、解析器失败 |
| 工作流入口 | `internal/app/workflow/service_test.go`：启动/流转遇到越权文档时中止 |
| 批量判定复用 | `internal/app/document/access_test.go`：3 条批量只产生 2 次决策（预检+读取），不随条目数增长 |
| HTTP 契约 | `internal/adapter/httpapi/v1/handler_test.go`：组织创建、grant dataScope |
| 真实数据库 | `internal/adapter/postgres/integration/org_scope_integration_test.go`：组织树、主组织、子树、范围持久化；2026-12-13 在本地 PostgreSQL 16 执行 `go test -tags=integration ./internal/adapter/postgres/integration` 全绿 |
| 静态检查 | `make check` 通过 |

## 5. 兼容与运维

- 升级后先执行迁移；旧二进制忽略新列，可回滚。
- 对已有资源，首次配置授权即切换为默认拒绝。建议顺序：创建组织树 → 给管理员角色授予 `all` → 再配置业务角色。
- 组织归属在创建时固化；批量调整历史数据需后续提供迁移脚本（当前不在范围）。

## 6. 已知边界

- 工作流启动/流转已校验关联业务行范围；实例只读接口（按 ID 取实例/历史）仍只校验动作权限。实例不含业务字段，若后续提供实例列表/检索需补范围。
- `org`/`org_subtree` 依赖主组织；未分配主组织的主体在这些范围下视为无可见行。
- 多租户、ABAC 与跨组织转移仍由 DEF-029 跟踪。
