# ADR-039：公式日期时间值与函数

> 状态：已采纳　日期：2026-12-13　关联：DEF-040、FRM-001、ADR-020、 DEF-039

## 背景

公式语言只有整数/十进制/字符串/布尔值，维修样板的 SLA 只能保存分钟数，无法计算截止时间或跨日差。需要冻结日期时间值、函数、时区与精度语义，同时避免影响既有文档快照。

## 决策

### 1. 值类型

- 新增 `DateTimeValue`，语义为**带时区的绝对时间点**，Go 中与 `time.Time` 同一类型。
- 公式输出统一转换为 **UTC**；JSON 序列化为 RFC3339（纳秒精度）。
- 字符串输入接受 RFC3339/RFC3339Nano，以及 `YYYY-MM-DD`（按 UTC 当日 00:00 解释）。

### 2. 函数

| 函数 | 签名 | 语义 |
| --- | --- | --- |
| `now()` | `now()` | 返回本次公式求值开始时刻（UTC，求值内固定）。 |
| `date_add(dt, amount, unit)` | 整数 `amount` | `unit` ∈ `year/month/week/day/hour/minute/second`；`amount` 可为负。 |
| `date_diff(unit, start, end)` | — | 返回 `end-start` 的**完整单位数**（向零截断）；`unit` ∈ `week/day/hour/minute/second`。 |

- `date_add` 的 `year/month` 按日历推进并**夹取到目标月最后一天**（`2026-01-31 + 1 month = 2026-02-28`；`2024-02-29 + 1 year = 2025-02-28`）。
- `date_diff` 的 `day` 按 24 小时绝对时长计算；跨 DST 的一天可能是 23/25 小时，这是明确语义。`month/year` 不支持差值，需用 `date_diff("day", ...)` 再换算。
- 参数为 `null`、非法字符串、非整数 amount 或未知单位时返回错误，不静默降级。

### 3. 比较与相等

- 任一侧为 `DateTimeValue` 或可解析日期字符串时，按时间点比较（`< <= > >= == !=`）。
- 两个普通字符串仍按字符串字典序比较，避免把业务字符串误判为日期。

### 4. 存储与兼容

- 公式字段类型为 `datetime` 时，结果直接作为 RFC3339 字符串进入 JSONB；重新读取得到字符串，重新写入时按上述规则再次求值。
- 既有公式不使用日期函数，行为不变；日期字符串参数是新增能力，不改变原字符串语义。
- 不支持日期字面量语法；日期以字符串传入，保持解析器与快照兼容。

## 后果

- SLA 可表达为 `date_add(createdAt, slaMinutes, "minute")` 与 `date_diff("minute", createdAt, now())`。
- 报表若需按本地时区展示，由调用方转换；服务端与存储保持 UTC。
- 前端 golden cases 仍需与前端栈一起冻结（DEF-021）。

## 验证

`internal/domain/formula/eval_test.go` 的 `TestDateTimeFunctions`、`TestDateTimeFunctionsRejectInvalidInput`；`internal/app/document/service_test.go` 的 `TestCreateEvaluatesDateTimeFormula`。
