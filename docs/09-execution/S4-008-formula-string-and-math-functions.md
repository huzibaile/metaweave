# S4-008 公式字符串与数值函数库

> 文档编号：S4-008　版本：v0.1.0　状态：已完成　创建日期：2026-12-13
>
> 关联：[公式与动作语言](../02-architecture/formula-and-action-language.md)、[ADR-039](../02-architecture/adr/ADR-039-formula-datetime.md)、[DEF-021](../00-governance/deferred-work-register.md)

## 1. 目标与范围

补齐服务端纯函数中常用的字符串与数值函数，使公式在文本拼接、长度校验、取整与舍入场景可用。函数均为 Pure、Deterministic，不访问外部状态，仍受节点数、执行步数和时间上限约束。

不在本切片：前端求值器、双端共享 golden JSON、行业函数与国际化大小写规则。

## 2. 函数契约

| 函数 | 参数 | 返回 | 语义 |
| --- | --- | --- | --- |
| `upper(s)` | 1 个字符串 | string | Unicode 大写 |
| `lower(s)` | 1 个字符串 | string | Unicode 小写 |
| `trim(s)` | 1 个字符串 | string | 去除首尾空白 |
| `length(s)` | 1 个字符串 | integer | Unicode 码点数量 |
| `concat(a, b, ...)` | ≥1 个值 | string | 依次拼接；null 视为空串；数字用规范十进制文本 |
| `abs(x)` | 1 个数值 | decimal | 绝对值，保持精度 |
| `floor(x)` | 1 个数值 | integer | 向下取整（负数向负无穷） |
| `ceil(x)` | 1 个数值 | integer | 向上取整 |
| `round(x[, digits])` | 1 个数值 + 可选 0–10 位小数 | decimal | 四舍五入（远离零），保持十进制精度 |

- `null` 对 `upper/lower/trim/length/abs/floor/ceil/round` 原样传播为 `null`；`concat` 跳过 `null`。
- 类型错误、参数个数错误、`round` 小数位越界均返回错误，不静默转换。
- 返回值参与后续比较/算术时沿用既有类型规则；`floor/ceil` 返回整数，`round/abs` 保留 decimal。

## 3. 实现

- `internal/domain/formula/eval.go`：新增 `upper/lower/trim/length/concat/abs/floor/ceil/round` 分支与辅助函数；`round` 使用 `big.Rat` 精确缩放，避免二进制浮点误差。
- 现有 `now/date_add/date_diff/coalesce/if` 与聚合函数不变。

## 4. 验证

```bash
go test ./internal/domain/formula/ -count=1
go test ./... && go vet ./... && make check
```

2026-12-13 实测：

- `TestStringAndNumericFunctions`：12 组正常用例，覆盖 Unicode 长度、null 拼接、负数取整与舍入。
- `TestFormulaFunctionsRejectInvalidInput`：类型/参数个数/小数位越界拒绝。
- `TestStringFunctionsPropagateNull`：null 传播。
- 全量单测与 `make check` 通过。

## 5. 边界与后续

- 前端求值器与双端 golden cases 仍由 DEF-021 跟踪；本切片只冻结服务端语义。
- 未实现 `substr/replace/split`、大小写折叠（locale）、金融舍入模式（银行家舍入）。
- 字符串长度按 Unicode 码点而非字形簇；组合字符按多个码点计数。
