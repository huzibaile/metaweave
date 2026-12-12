# S8-001 已交付高风险独立评审与整改

> 文档编号：S8-001　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
>
> 关联：[DEF-027](../00-governance/deferred-work-register.md)、[DEF-044](../00-governance/deferred-work-register.md)、[安全与合规基线](../06-security/security-and-compliance-baseline.md)

## 1. 范围与方法

- 评审对象：HEAD `73e4c75`（S6-003 审计失败语义、S6-004 HTTP 认证、S6-005 死信、S6-006 保留期、S7-001 字段权限、S7-002 元数据快照 DTO）。
- 评审者：未参与上述切片实现的独立评审子代理，按代码、文档、测试与契约逐项核对。
- 方法：只读审查 + 定向测试复核；不修改工作区；输出按 P0/P1/P2/P3 分级，要求给出文件/行号与可复现路径。
- 结论：**有条件通过**，无 P0；3 项 P1、6 项 P2、若干 P3，全部在 `689518e` 整改。

## 2. 发现与处置

| 级别 | 发现 | 处置 |
| --- | --- | --- |
| P1 | 派生列/聚合公式可绕过字段读策略（脱敏为 null 后仍可聚合推断） | `unreadableFields` 统一读策略闭包，过滤/聚合/脱敏共用；新增聚合与过滤拒绝测试 |
| P1 | 包停用/启用审计 fail-open（`_ = writeAudit`） | 审计移入事务并返回错误，失败回滚；新增 `TestDeactivateAuditFailureFailsClosed` |
| P1 | `/retention/run`、`/outbox*` 运维接口无授权、重放无审计 | 新增运维令牌守卫（常量时间比较）与 `retention.run.*`/`outbox.replay` 审计；未配置令牌默认 403 |
| P2 | Outbox 租约固定 30s，慢批可能被重复领取 | 租约按 `batch × webhook 超时 + 1m` 推导 |
| P2 | `MarkPublished` 不校验租约持有者，过期 worker 可清掉新租约 | 写回限定 `worker_id`，死信清扫跳过有效租约 |
| P2 | 执行记录清理未限制终态，可能删掉运行中幂等记录 | 仅删 `succeeded/failed`；`CompleteExecution` 校验影响行数 |
| P2 | 聚合结果超 1000 组静默截断 | 返回 `truncated` 标志 |
| P2 | 关联深度 >3 时静默跳过字段策略 | 写入失败关闭、读取整行脱敏 |
| P2 | 动作执行「单事务」注释与实现不符（授权/去重在外） | 修正契约注释与文档，明确并发由唯一索引兜底 |
| P3 | 文档/注释仍称审计 best-effort | 更新 S6-003、document/workflow 注释 |

## 3. 验证

```bash
go test ./... && go vet ./... && make check
go test -tags=integration -run TestNothing ./internal/adapter/postgres/integration  # 编译
```

- `TestOperationsEndpointsRequireToken`：未配置/错误令牌均 403 且不执行清理。
- `TestAggregateRejectsFieldDerivedFromHiddenField`、`TestListFilterRejectsDerivedHiddenField`：派生字段旁路关闭。
- `TestDeactivateAuditFailureFailsClosed`：停用/启用审计故障均失败关闭。
- `TestOutboxLease*`、`TestOutboxDeadLetter*` 回归通过。
- 2026-12-13 `make check` EXIT=0；提交 `689518e`。

## 4. 残余风险

- 评审由独立 AI 评审者完成，不等同于外部安全机构或渗透测试；生产上线前仍需人工安全复核。
- 未覆盖 S0–S6-002 的全部历史切片，也未验证真实 IdP、生产数据库规模和故障注入。
- 数据范围权限（DEF-010）、多租户（DEF-029）、包签名/SBOM（DEF-035）仍是已登记风险。

## 5. 结论

DEF-027 的完成判据已满足：有范围、有版本、有发现、有整改、有测试与残余风险记录。后续高风险变更继续沿用本流程。
