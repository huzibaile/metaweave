# S7-001 字段级读写权限与脱敏

- 状态：已完成
- 日期：2026-12-13
- 关联：ADR-040、DEF-030、IAM-001、NFR-SEC-01

## 目标

在不引入新授权模型的前提下，让字段可以声明独立的读/写权限动作，并保证文档
CRUD、列表/聚合查询、受控动作与 Outbox 载荷一致执行，越权读写有审计证据。

## 交付内容

### 元数据与物化映射

- 迁移 `migrations/000019_s7_field_permissions.sql`：`mw_field`、
  `mw_table_column` 增加 `read_permission`、`write_permission`。
- 元数据 API `POST /metadata/resources/{id}/fields` 接受
  `readPermission`/`writePermission`；`validateField` 校验动作名格式。
- 发布快照 `fieldToMap` 持久化策略，安装/升级经 `SchemaApplier.fieldFromMap`
  写入 `mw_table_column`，`GetTable` 回读为 `ColumnMapping` 策略。
- UI Schema 字段输出 `readPermission`/`writePermission`（为空省略），供前端
  隐藏或只读渲染。

### 服务层判定

- `internal/app/document/field_policy.go`：
  - `SetFieldAuthorizer` 注入权限服务；`FieldAuthorizer.Decide` 与 RBAC 决策
    同签名。
  - `checkFieldWrites` 递归校验主表与主子表子行；公式列跳过；拒绝时写
    `field.write.denied` 审计并返回 `ErrFieldForbidden`。
  - `sanitizeRecord`/`sanitizeList` 按读策略置 `null`，并按公式引用闭包隐藏
    依赖公式；`unreadableFields` 同时展开父级聚合公式对子表隐藏字段的依赖，
    `checkFieldReads` 复用同一闭包拒绝过滤/排序/聚合字段并写
    `field.read.denied` 审计，避免用聚合或过滤推断被隐藏字段。
  - 关联深度超过 3 层时按失败关闭处理：写入拒绝、读取整行脱敏。
  - 审计 `before/after` 使用脱敏副本，避免审计旁路泄露。
- `document.WithPrincipal` 把已认证主体放入上下文；HTTP Handler 与动作
  dispatch 均注入，`Get/List/Aggregate` 由此获得主体。
- `ErrFieldForbidden` 映射为 HTTP `403 field_forbidden`。

### 一致性

- 受控动作经文档服务读写，故写策略与脱敏同样生效；动作结果（含 Outbox
  `result.data`）来自已脱敏记录。
- 查询过滤使用无权读字段时拒绝整个查询，不返回部分结果。

## 测试证据

| 用例 | 位置 | 覆盖 |
|---|---|---|
| `TestFieldPolicyRejectsWriteWithoutPermission` | `internal/app/document/field_policy_test.go` | 写拒绝 + deny 审计 |
| `TestFieldPolicyMasksReadAndDependentFormula` | 同上 | 读脱敏、公式依赖、Get 脱敏、审计载荷脱敏 |
| `TestFieldPolicyAllowsConfiguredRead` | 同上 | 授权后正常读写 |
| `TestFieldPolicyDeniesAuthorizerError` | 同上 | 判定器故障时失败关闭 |
| `TestFieldPolicyFiltersReadDenied` | 同上 | 查询字段越权拒绝 |
| `TestAggregateRejectsFieldDerivedFromHiddenField` | 同上 | 聚合公式依赖隐藏字段时拒绝 |
| `TestListFilterRejectsDerivedHiddenField` | 同上 | 过滤键依赖隐藏字段时拒绝 |
| `TestDocumentFieldForbiddenMapping` | `internal/adapter/httpapi/v1/document_handler_test.go` | 403 `field_forbidden` 契约 |
| `TestRegisterFieldValidatesFormula` | `internal/app/metadata/service_test.go` | 字段策略动作名校验 |
| `TestFieldPoliciesPersistAndMask` | `internal/adapter/postgres/integration/field_policy_integration_test.go` | 迁移、发布、物化列策略、真库 CRUD 脱敏/拒绝 |

执行命令（本机）：

```bash
GOCACHE=/tmp/mw-gocache GOMODCACHE=/tmp/mwmods go test ./... -count=1
METAWEAVE_TEST_DATABASE_URL='postgres://metaweave@localhost:55432/metaweave_test?sslmode=disable' \
  GOCACHE=/tmp/mw-gocache GOMODCACHE=/tmp/mwmods \
  go test -tags integration ./internal/adapter/postgres/integration/ -run TestFieldPoliciesPersistAndMask -count=1
```

## 非目标

- 组织级/数据范围策略（DEF-010、DEF-029、DEF-031）。
- 元数据管理 API 本身的字段级授权。
- 前端脱敏渲染；本切片只保证服务端输出与契约。
