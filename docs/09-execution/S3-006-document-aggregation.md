# S3-006：文档受控聚合查询

> 类型：能力补强　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（内部测试/预集成）
> 关联需求：DOC-001（部分）、DEF-019（部分）
> 关联：[ADR-034](../02-architecture/adr/ADR-034-controlled-document-aggregation.md)、[S3-004](S3-004-document-list-query.md)

## 1. 目标

为通用文档端点补齐受控聚合，使常用统计在数据库侧完成，并为后续报表与数据范围权限提供稳定入口。

## 2. 实现

- 域模型 `AggregateQuery`、`AggregateOptions`、`AggregateRow`、`AggregateResult`；`RecordRepository` 增加 `Aggregate`。
- 服务层 `Service.Aggregate`：
  - 校验聚合函数白名单；
  - 从发布快照映射字段与分组字段，`sum/avg/min/max` 限定数值字段；
  - 复用列表的 `status`、`deleted`、`filter.<field>` 语义。
- PostgreSQL 仓储：条件构造与列表一致，过滤键/值参数化；`count(*)` 或 `(data->>$n)::numeric` 聚合；分组按第一列排序并限制 1000 组。
- HTTP：`GET /api/v1/data/{namespace}/{resource}/aggregate`。
- 单元、HTTP 与真库集成测试同步覆盖。

## 3. API

```bash
curl 'http://127.0.0.1:8080/api/v1/data/core/invoice/aggregate?agg=sum&field=amount&groupBy=category&filter.status=paid'
```

```json
{"agg":"sum","field":"amount","rows":[{"group":"a","value":30},{"group":"b","value":50}]}
```

错误：未知聚合函数/字段/分组字段、非数值字段、非法 `status`/`deleted` 返回 400；资源未发布或不存在沿用文档端点的 404。

## 4. 验证

```bash
go test ./internal/app/document/ ./internal/adapter/httpapi/v1/
METAWEAVE_TEST_DATABASE_URL='postgresql://metaweave@127.0.0.1:55432/metaweave_test?sslmode=disable' \
  go test -tags=integration -count=1 ./internal/adapter/postgres/integration/ -run TestDocumentAggregate
go test ./... && go vet ./... && make check
```

2026-12-13 实测：

- `TestAggregateValidatesAndMapsFields`：函数/字段/分组/状态/删除范围校验；`count` 不要求字段；数值字段映射。
- `TestAggregateDocumentsEndpoint`：参数解析 200 与非法整数 400。
- `TestDocumentAggregate`（真库）：软删除排除后 `sum=80`、`count=4`、分组 `a:30 b:50`、过滤 `a=30`、`avg=20`；非法请求全部拒绝。
- 全量单测、集成测试、`go vet`、`make check` 通过。

## 5. 边界

- 不支持任意表达式、HAVING、多字段分组、窗口函数与跨资源连接。
- 未施加字段级权限与组织数据范围（DEF-030、DEF-010），因此 DOC-001/DEF-019 仍为部分实现。
- 分组结果上限 1000，超出需收窄过滤条件。

## 6. 关闭证据

- 提交：`feat(document): controlled aggregation endpoint`。
- 测试：`TestAggregateValidatesAndMapsFields`、`TestAggregateDocumentsEndpoint`、`TestDocumentAggregate`。
- 验收：全量单测、集成测试、`go vet`、`make check` 通过。
