# ADR-028：可观测性基线（Prometheus 指标与访问日志）

> 状态：已采纳　日期：2026-12-11　关联：S5-001、OPS-001、NFR-OPS-01

## 背景

S5 要求"可上线、可恢复"。在监控、告警与仪表盘之前，服务至少需要稳定的观测信号：请求量、错误率、延迟、连接池状态，以及能把一次请求串起来的请求标识。当前服务只有 `/healthz`、`/readyz` 与零散的 `slog` 错误日志，没有指标端点。

约束：

- 现场/离线部署，不希望为了几个指标引入完整的 Prometheus 客户端依赖；
- 指标基数必须可控，不能把路径参数、主体、单据号写进标签；
- 观测不能改变业务语义，也不能让指标端点成为新的攻击面。

## 决策

1. **自实现最小指标登记表**（`internal/platform/metrics`）：计数器、gauge、直方图，输出 Prometheus 文本格式。默认分桶覆盖 5ms–10s。gauge 支持抓取时求值。
2. **HTTP 中间件**（`internal/adapter/httpapi/observability.go`）：
   - 接受合法的 `X-Request-ID`（长度 ≤128、字符集受限），否则服务端生成 UUID；写入上下文与响应头；
   - `slog.Info("http request", request_id, method, route, status, duration_ms)`；
   - 指标 `metaweave_http_requests_total{method,route,status}` 与 `metaweave_http_request_duration_seconds{method,route}`；`route` 使用 `net/http` 的路由模板（`r.Pattern`），未匹配为 `unmatched`。
3. **`GET /metrics`** 由服务自身暴露。生产上经反向代理保护或仅由内网抓取；不在本层做认证，避免与代理的认证模型重复。
4. **数据库连接池 gauge** 由 `main` 通过 `WithCollectors` 注入，抓取时读取 `pgxpool.Stat()`。

## 不做什么

- 不引入 Prometheus/OpenTelemetry 依赖，不做分布式追踪（留 S5 后续增量）。
- 不做告警规则、仪表盘与 SLO 计算（需要与运维目标一起定义）。
- 不记录请求体、响应体、SQL 参数与主体名称（避免敏感信息与高基数）。

## 后果

- 可以从 `curl /metrics` 直接得到 RED 指标与连接池饱和度；
- 一次请求可以通过 `X-Request-ID` 同时出现在响应头与访问日志中；
- 指标为进程内聚合，重启归零；多实例部署时由抓取端按实例聚合；
- 中间件包装 `ResponseWriter`，通过 `Unwrap` 保留 `http.ResponseController` 的 Flush/Hijack 能力。
