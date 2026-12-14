# S2-001：业务数据 CRUD 与公式引擎最小实现

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-06
> 风险级别：R3（涉及动态 DDL、业务数据持久化和公式执行，需严格安全控制）
> 关联需求：CRUD-001、FRM-001、FRM-002、API-001、AUD-001
> 关联决策：ADR-020

## 1. 背景与目标

S1 已建立元数据与权限内核。S2 进入平台核心能力：让已发布元数据真正能够承载业务数据，并在服务端安全地执行字段公式。没有这两项能力，平台仍只是一个静态元数据注册中心。

本任务只交付最小可用闭环，不实现完整查询引擎、工作流或复杂动作。

## 2. 用户与使用场景

开发者应能：

1. 发布一个资源后，平台自动创建/更新对应的物理业务表。
2. 通过 API 对资源实例执行受控 Create / Read / Update / Delete。
3. 在字段定义中编写纯表达式公式，创建/更新时服务端自动计算派生字段。
4. 所有写入操作留下审计记录并检查权限（S1 已有动作级授权，S2 复用）。

## 3. 范围

- 已发布资源到物理表的映射（设计态/运行态分离）。
- 发布时应用物理 schema：建表、加列、加约束（最小实现）。
- 业务数据 CRUD 服务与 API：
  - `POST /api/v1/data/{namespace}/{resource}`
  - `GET /api/v1/data/{namespace}/{resource}/{id}`
  - `PUT /api/v1/data/{namespace}/{resource}/{id}`
  - `DELETE /api/v1/data/{namespace}/{resource}/{id}`
- 公式引擎最小实现：
  - 词法/解析，生成 AST。
  - 支持字面量、字段引用、算术、比较、布尔运算、条件表达式、空值合并。
  - 服务端执行，纯表达式，无副作用。
- 字段级公式注册与执行：创建/更新时重算派生字段。
- 输入校验：必填、类型、未知字段默认拒绝。
- 单元测试与真实 PostgreSQL 集成测试。

## 4. 非目标

- 复杂列表查询、过滤、排序、聚合、全文检索。
- 关联加载、子文档、主子表。
- 工作流、业务动作、领域命令。
- 字段级权限过滤（S3 或单独任务）。
- 多租户组织隔离、数据范围策略求值。
- 客户端公式执行与 golden cases 双端一致性（S2 只做服务端）。

## 5. 设计与约束

- 物理表名/列名由平台从逻辑 ID 生成，白名单校验，禁止客户端指定。
- 所有动态 SQL 使用参数化值，标识符来自服务端白名单。
- 公式只能读取当前 doc 上下文，不能写数据、调用外部服务或访问数据库。
- 公式执行有 AST 节点数、执行步数和时间限制。
- 默认拒绝未知字段；只写字段和系统字段按规则处理。
- 金额/数量使用 Decimal，不存二进制浮点。
- 发布物理 schema 与元数据发布解耦但顺序执行：先发布元数据，再应用物理 schema。
- 本次只支持单表资源，不处理关系/外键列的自动创建。

## 6. 输入、处理与输出

### 配置输入（无新增）

复用 S1 配置。

### 命令与 API

- `POST /api/v1/data/{namespace}/{resource}` — 创建记录
- `GET /api/v1/data/{namespace}/{resource}/{id}` — 读取记录
- `PUT /api/v1/data/{namespace}/{resource}/{id}` — 更新记录
- `DELETE /api/v1/data/{namespace}/{resource}/{id}` — 删除记录
- `POST /api/v1/formula/evaluate` — 调试公式执行

### 数据库输出

- 新增 `mw_resource_table`：记录资源与物理表的映射。
- 新增 `mw_table_column`：记录字段与物理列的映射。
- 业务数据表动态创建，命名规则：`d_<namespace>_<resource_logical_id>`。

## 7. DoR 检查

| 检查项 | 结果 |
|---|---|
| 问题、目标和用户场景明确 | 通过 |
| 功能范围和非目标明确 | 通过 |
| 验收条件可执行 | 通过 |
| 需求与架构约束已关联 | 通过：ARC-DB-001、ARC-FRM-001 |
| 依赖 S1 已完成 | 通过 |
| 测试数据和数据库隔离规则明确 | 通过 |
| 高风险项明确（动态 DDL、公式执行） | 通过 |

## 8. 验收标准与测试映射

| ID | 验收标准 | 验证 |
|---|---|---|
| S2-001-AC-01 | 发布资源后自动创建物理业务表 | TC-01 PostgreSQL 集成测试 |
| S2-001-AC-02 | 可创建、读取、更新、删除业务记录 | TC-02 CRUD 集成测试 |
| S2-001-AC-03 | 未知字段默认拒绝 | TC-03 输入校验单元测试 |
| S2-001-AC-04 | 公式字段在创建/更新时自动计算 | TC-04 公式执行测试 |
| S2-001-AC-05 | 公式执行无副作用、有资源限制 | TC-05 公式沙箱测试 |
| S2-001-AC-06 | Decimal 计算精度正确 | TC-06 公式精度单元测试 |
| S2-001-AC-07 | `make check` 与 CI 通过 | `make check` |

## 9. 测试清单

| 测试 ID | 内容 | 结果/证据 |
|---|---|---|
| TC-01 | 发布资源后自动创建物理业务表 | 已通过：`internal/adapter/postgres/integration/integration_test.go` `TestDocumentCRUD` |
| TC-02 | CRUD 服务对真实 PostgreSQL 的端到端测试 | 已通过：同上 |
| TC-03 | 未知字段、必填字段、类型错误校验 | 已通过：`internal/app/document/service_test.go` |
| TC-04 | 公式字段在写入时自动重算 | 已通过：`internal/app/document/service_test.go` `TestCreateRecalculatesFormula` |
| TC-05 | 公式 AST 节点数/步数/时间限制 | 已通过：`internal/domain/formula/eval_test.go` `TestEvaluatorLimits` |
| TC-06 | Decimal 算术与比较 golden cases | 已通过：`internal/platform/decimal/decimal_test.go`、`internal/domain/formula/eval_test.go` |
| TC-07 | `make check` | 已通过：本地与 CI |

## 9.1 执行说明

- 本地无 PostgreSQL 实例，集成测试通过 `-tags=integration` 编译并在无 `METAWEAVE_TEST_DATABASE_URL` 时自动跳过；已在 CI（GitHub Actions + PostgreSQL 服务容器）验证通过。
- 业务表命名规则最终采用 `mw_doc_{namespace}_{resource_logical_id}`，列名使用 `f_{field_logical_id}`，以避免 `d_` 与 PostgreSQL 系统保留词冲突。

## 10. 依赖、风险与回退

- 依赖 S1-001 元数据、权限、审计、迁移机制。
- 风险：动态 DDL 在并发发布时可能冲突；通过发布锁和事务控制缓解。
- 风险：公式执行可能存在 DoS；通过 AST 节点数、步数和时间限制缓解。
- 风险：动态 SQL 注入；通过白名单标识符和参数化值缓解。
- 回退：删除新增业务表和映射表需通过 goose Down 或单独清理脚本。

## 11. 完成后的限制

- 单表资源，不处理关系和外键。
- 不做列表查询、排序、分页、聚合。
- 公式不做函数注册、集合操作、远程查询。
- 权限仍为动作级，不做字段级读写权限。
