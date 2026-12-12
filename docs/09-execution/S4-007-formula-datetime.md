# S4-007：公式日期时间值与函数

> 类型：公式能力　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
> 风险级别：R1（内部测试/预集成）
> 关联需求：FRM-001、DEF-040
> 关联：[ADR-039](../02-architecture/adr/ADR-039-formula-datetime.md)

## 1. 目标

为公式语言补齐日期时间值与 `now()`、`date_add`、`date_diff`，使 SLA 截止时间、超时标记等表达式可服务端求值（DEF-040）。

## 2. 实现

- 领域：`internal/domain/formula/ast.go` 新增 `DateTimeValue`（与 `time.Time` 同型）。
- 求值：`Evaluator.Now` 可注入时钟；每次求值固定 `now()`；新增 `dateAdd`/`dateDiff` 与日期解析、比较、相等分支。
- 文档：`TestCreateEvaluatesDateTimeFormula` 验证公式字段结果落库类型；JSON 序列化为 RFC3339。
- 规范：ADR-039 与 `formula-and-action-language.md` 的“日期时间”一节。

## 3. 语义冻结

| 项 | 规则 |
| --- | --- |
| 存储/输出 | UTC，RFC3339Nano |
| 输入 | RFC3339/RFC3339Nano、`YYYY-MM-DD`（UTC 零点） |
| `date_add` 单位 | year/month/week/day/hour/minute/second |
| 月末/闰日 | 夹取到目标月最后一天 |
| `date_diff` 单位 | week/day/hour/minute/second，完整单位向零截断 |
| 跨 DST | 按绝对时长，日可能 23/25 小时 |
| 错误 | null/非法日期/非整数/未知单位均报错 |

## 4. 验证

```bash
go test ./internal/domain/formula/ ./internal/app/document/ -run 'DateTime|Formula'
go test ./... && go vet ./... && make check
```

2026-12-13 实测：日期函数、非法输入、文档内公式求值测试通过；全量单测与门禁通过。

## 5. 关闭证据

- 提交：`feat(formula): add datetime values and functions`。
- 边界：前端 golden cases 仍由 DEF-021 跟踪；金额精度仍由 DEF-039 跟踪。
