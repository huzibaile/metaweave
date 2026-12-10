# S5-001：可观测性基线

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-11
> 风险级别：R1（新增只读端点与中间件）
> 关联需求：OPS-001、NFR-OPS-01
> 关联决策：ADR-028

## 1. 目标

为服务提供最小可用的观测信号：请求量、错误率、延迟、连接池状态、请求标识与结构化访问日志，作为 S5 监控/告警/仪表盘的基础。

## 2. 交付

- `internal/platform/metrics`：无第三方依赖的指标登记表（counter/gauge/histogram），Prometheus 文本输出；抓取时求值 gauge。
- `internal/adapter/httpapi/observability.go`：请求标识传播（`X-Request-ID`）、结构化访问日志、RED 指标；标签使用路由模板，未匹配记为 `unmatched`。
- `GET /metrics`：服务自身暴露；部署时经反向代理认证或只由内网抓取。
- 数据库连接池 gauge：`metaweave_db_pool_conns{state=acquired|idle|total}`、`metaweave_db_pool_max_conns`。

## 3. 验证

- 单元：`internal/platform/metrics/metrics_test.go` 覆盖格式、标签转义、gauge 每次抓取求值；`internal/adapter/httpapi/observability_test.go` 覆盖请求标识生成/透传/非法替换、状态与路由标签、`/metrics` 端点。
- `go vet ./...`、`go test ./...`、`-race` 通过。
- 部署后在 N100 上 `curl -s http://127.0.0.1:8080/metrics` 看到请求计数与连接池指标；访问日志包含 `request_id`。

## 4. 边界与后续

- 本次不做：告警规则、仪表盘、分布式追踪、SLO 计算、指标持久化。
- `/metrics` 在公网经 Basic Auth 保护；抓取端应直连回环地址。
- 下一步 S5 增量建议：备份与恢复演练（OPS-001/NFR-OPS-01 的核心证据）、Webhook/事件投递（INT-001）。
