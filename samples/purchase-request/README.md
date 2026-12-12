# 采购申请样板包（purchase-request）

这是 S4 的第一个行业样板，用来说明**不改内核源码**也能通过清单安装一个可用的应用包：主表 + 明细、金额/税额公式、角色授权、审批工作流和审计全部来自平台公开能力。

清单文件：[`package.json`](package.json)。

## 覆盖的路线图能力

| 要求 | 本包的做法 |
|---|---|
| 申请主表、明细 | `purchase_request` + `purchase_request_line`，`master_detail` 关系 `lines`，owner 字段 `parent_id` |
| 金额/税额公式 | 明细 `line_amount = qty * unit_price`、`line_tax = line_amount * tax_rate`；主表 `total_amount`/`total_tax` 用 `sum(lines, ...)`，`grand_total = total_amount + total_tax` |
| 必填与跨字段校验 | 字段 `required`、reference 写入存在性校验、公式依赖；复杂跨字段规则目前只能用公式近似（见下文边界） |
| 提交审批 | 种子工作流 `purchase_request_approval`：`draft → submitted → approved/rejected/cancelled`，迁移权限绑定角色 |
| 并发修改 | 文档版本乐观锁（`version`），冲突返回 409 |
| 受控变更、审计 | 文档与工作流操作写审计；安装本身写安装日志 |
| 角色与授权 | 种子角色 `purchase_request_requester` / `purchase_request_manager` 及 allow 授权随安装落库 |

## 安装

```bash
curl -sS -X POST "$METAWEAVE_URL/api/v1/packages/install" \
  -H 'Content-Type: application/json' \
  -H 'X-Principal-ID: admin' \
  --data @samples/purchase-request/package.json
```

安装是单事务的：元数据 contract、物理表、关系、角色/授权、工作流定义要么全部生效，要么全部回滚。`namespace=purchase`、`version=1.0.0`，重复安装同版本为幂等 no-op；升级用更高版本重新提交，按 ADR-024 只允许扩展式变更。

## 演示流程

1. 取资源 ID 与工作流定义：

   ```bash
   curl -sS "$METAWEAVE_URL/api/v1/schema/purchase/purchase_request"
   curl -sS "$METAWEAVE_URL/api/v1/workflows?resourceId=<purchase_request resource id>"
   ```

2. 把种子角色指派给测试主体（`POST /api/v1/principals`、`POST /api/v1/role-assignments`）。

3. 创建申请（明细随主表整体提交，金额自动计算）：

   ```bash
   curl -sS -X POST "$METAWEAVE_URL/api/v1/data/purchase/purchase_request" \
     -H 'Content-Type: application/json' \
     -H 'X-Principal-ID: <requester principal id>' \
     -d '{
       "data": {
         "title": "办公椅采购",
         "department": "行政",
         "requester": "alice",
         "lines": [
           {"item_name": "椅子", "qty": 2, "unit_price": "10"},
           {"item_name": "桌子", "qty": 3, "unit_price": "5"}
         ]
       }
     }'
   ```

   返回数据应包含 `total_amount=35`、`total_tax=4.55`、`grand_total=39.55` 和 `lines` 明细数组（税率为默认值 `0.13`）。

4. 提交文档生命周期并启动审批：

   ```bash
   curl -sS -X POST "$METAWEAVE_URL/api/v1/data/purchase/purchase_request/<id>/submit" -H 'X-Principal-ID: <requester>'
   curl -sS -X POST "$METAWEAVE_URL/api/v1/workflows/<workflow id>/instances" \
     -H 'Content-Type: application/json' -H 'X-Principal-ID: <requester>' \
     -d '{"documentId":"<purchase request id>"}'
   curl -sS -X POST "$METAWEAVE_URL/api/v1/workflows/instances/<instance id>/transitions" \
     -H 'Content-Type: application/json' -H 'X-Principal-ID: <manager>' \
     -d '{"action":"approve","idempotencyKey":"approve-1"}'
   ```

   申请人只能 `submit`/`cancel`，审批人只能 `approve`/`reject`；越权返回 403，终态不可再迁移。

## 边界（不属于本样板包）

- **组织数据范围**：平台尚未实现（DEF-010），本包只记录 `department` 字段，不做行级过滤。
- **列表、查询、排序、分页**：平台已提供 `GET /data/{ns}/{res}`（S3-004，DEF-019 列表部分）；本包演示按 ID 读写，列表能力的边界（聚合、数据范围权限）仍见 DEF-019。
- **复杂跨字段校验**：平台没有独立规则语言；本包用必填、reference 校验和公式依赖覆盖，复杂规则需等公式/动作语言扩展（DEF-021）。
- **明细整体替换**：更新主表时携带 `lines` 会整体替换明细（缺省行软删除），超大明细的分页编辑尚未支持（DEF-002）。
- **种子升级语义**：升级按身份刷新角色、授权与工作流定义；角色名是全局命名空间，重命名等于新建（ADR-026）。

## 测试证据

`internal/adapter/postgres/integration/sample_purchase_integration_test.go` 直接读取本清单，在真实 PostgreSQL 上跑通：安装 → 种子角色 → 主子创建（税额/汇总断言）→ 乐观锁冲突 → 提交流转 → 越权拒绝 → 审计落库。
