# S3-004：文档列表、查询、排序与分页

> 类型：工程实施任务　版本：v0.1.0　状态：已完成（列表/查询/排序/分页；聚合与数据范围权限仍暂缓）　创建日期：2026-12-12
> 风险级别：R2（新增只读查询面、动态 SQL 拼接与分页边界）
> 关联需求：DOC-001
> 关联决策：ADR-020、ADR-023
> 关联暂缓项：DEF-019（部分关闭）、DEF-010

## 1. 背景与目标

S2 只交付最小 CRUD，S3-003 明确把“列表/批量查询”列为非目标，DEF-019 因此一直待排期。控制台的回收站、运营列表和批量选择都依赖查询能力，S3-004 补上通用文档列表：受控过滤、白名单排序、有界分页和稳定游标（以记录 ID 作为末级排序键）。

本增量只覆盖 DEF-019 的“列表/查询/排序/分页”部分；经批准的聚合、字段级权限与组织数据范围（DEF-010）仍不在本次范围。

## 2. 用户与使用场景

1. 列表默认只返回未删除记录，按创建时间倒序。
2. 按文档状态（草稿/已提交/已取消）过滤。
3. 通过 `deleted=only` 查看回收站，或 `deleted=include` 同时查看存活与已删除记录。
4. 按已发布字段做等值过滤（例如 `filter.title=办公用品`）。
5. 对白名单字段排序（`sort=created_at`、`sort=-created_at` 等），分页结果稳定可复现。
6. 分页参数越界时得到可预期的截断或 400，而不是 500 或无限结果集。

## 3. 范围

- 领域：`ListQuery/ListOptions/ListFilter/ListResult` 与 `RecordRepository.List`。
- 应用服务：`Service.List` 负责分页默认值/上限、排序白名单、状态校验、删除范围、过滤字段白名单与错误归一。
- 持久化：`RecordRepository.List` 生成 `WHERE` 条件与 `count(*)`，排序列经服务与仓储双重标识符校验，过滤键作为参数传入 JSONB 操作数、过滤值参数化。
- HTTP API：`GET /data/{namespace}/{resource}`，响应 `{"items": [...], "total": n}`；错误经既有 `mapDocumentError` 映射（非法参数 400 `invalid_input`）。
- 单元测试、HTTP 测试与真实 PostgreSQL 集成测试。

## 4. 非目标

- 经批准的聚合（SUM/AVG/COUNT 分组等）。
- 字段级权限、组织数据范围（DEF-010 未完成，列表与现有 CRUD 一样不做资源级授权）。
- 全文检索、模糊匹配、跨资源 join、按关系（主子表）检索。
- 游标分页、深分页优化与专用索引；当前为 `LIMIT/OFFSET`。

## 5. 设计要点

### 5.1 API 参数

| 参数 | 取值 | 默认 | 说明 |
| --- | --- | --- | --- |
| `limit` | 1–100 | 20 | 小于等于 0 用默认值，大于 100 截断为 100 |
| `offset` | ≥0 | 0 | 负数返回 400 |
| `sort` | `id`/`created_at`/`updated_at`/`version`/`docstatus`，可加 `-` 前缀 | `-created_at` | 其余值返回 400 |
| `status` | 0/1/2 | 不过滤 | 超出范围返回 400 |
| `deleted` | `exclude`/`include`/`only` | `exclude` | 其它值返回 400 |
| `filter.<field>` | 任意字符串 | 无 | `<field>` 必须匹配已发布字段的逻辑 ID |

### 5.2 SQL 安全

- 排序键只允许白名单值，服务层映射到物理列，仓储再用 `^[a-z_][a-z0-9_]*$` 校验后拼入 `ORDER BY`。
- 过滤键不拼入 SQL 文本：以参数形式用于 `data->>$n`，过滤值用 `$n` 参数；过滤键只能是物理表中已发布的列。
- 表名统一经 `pgx.Identifier.Sanitize()`。
- 默认排除软删除；`deleted=only/include` 显式切换。

### 5.3 稳定排序与总数

- 排序总是追加 `id ASC` 作为最后一级键（`sort=id` 时不再重复），避免时间戳相同导致翻页重复/遗漏。
- 总数使用与列表相同的 `WHERE` 条件执行 `count(*)`，一次请求返回 `total` 供分页器使用。

### 5.4 已知边界

- `data->>field` 是文本等值比较：对数字字段传入 `50` 可匹配 JSONB 数字 `50` 的文本形式，但不做语义类型归一；复杂查询留给未来的类型化查询面。
- `OFFSET` 深分页在大表上会变慢，且没有额外索引；属于后续性能增量（执行计划验证登记在执行文档的验证清单）。

## 6. 验证与证据

- 单元测试（`internal/app/document/service_test.go`）：
  - `TestListAppliesDefaultsAndClampsLimit`：默认值、上限截断、offset 透传、默认排序。
  - `TestListRejectsBadParameters`：负数 offset、非法排序/删除范围/状态、未知过滤字段。
  - `TestListMapsFiltersAndDeletedScope`：字段逻辑 ID → 物理列映射、默认排除软删除、`deleted=only` 只返回已删除。
- HTTP 测试（`internal/adapter/httpapi/v1/document_handler_test.go`）：
  - `TestListDocumentsEndpoint`：参数解析（limit/offset/status/sort/deleted/filter）与响应结构。
  - `TestListDocumentsRejectsBadInteger`、`TestListDocumentsMapsInvalidQuery`：400 映射。
- 集成测试（`internal/adapter/postgres/integration/integration_test.go`）：
  - `TestDocumentList`：默认排除软删除、`created_at` 升序、稳定分页、字段等值过滤、状态过滤、`deleted=only/include` 与总数。
- 命令：`go vet ./...`、`go test ./...`、`METAWEAVE_TEST_DATABASE_URL=... go test -tags=integration ./internal/adapter/postgres/integration/`、`go test -race ./internal/app/document/ ./internal/adapter/httpapi/v1/`。

## 7. 部署与验收

- 合并提交 `59d3d36`；N100 通过 `update-from-git.sh`（native 构建）部署，服务 `/readyz` 正常。
- 公网（nginx + Basic Auth）与回环地址实测：`GET /api/v1/data/purchase/purchase_request?limit=2&sort=-created_at` 返回 `{items,total}`；`sort=secret` 与 `limit=abc` 返回 400；`/healthz` 200。

## 8. 风险与后续

- R2 风险主要集中在动态 SQL；已通过白名单 + 参数化 + 双重标识符校验收敛，集成测试覆盖行为。
- 后续候选：聚合查询（DEF-019 剩余部分）、字段级权限与组织数据范围（DEF-010）、专用索引与深分页、按关系检索。
