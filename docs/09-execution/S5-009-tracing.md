# S5-009：OpenTelemetry 链路追踪

> 类型：运维/可观测性实施　版本：v0.1.0　状态：已完成　创建日期：2026-12-11
> 风险级别：R1（测试环境）
> 关联需求：OPS-001、NFR-OPS-01
> 关联：[S5-001 可观测性](S5-001-observability-baseline.md)、[S5-008 监控仪表盘](S5-008-monitoring-dashboards.md)

## 1. 目标

补齐路线图 S5 "指标、日志、追踪、告警、仪表盘"中的追踪：服务通过 OTLP/gRPC 导出 span，测试环境以 Grafana Tempo 单实例接收并在 Grafana 中查询。

## 2. 应用侧

- `internal/platform/telemetry`：`Setup(ctx, endpoint, version, insecure)` 初始化全局 TracerProvider 与 W3C（traceparent/baggage）传播；`endpoint` 为空时保持 noop。
- HTTP 中间件：每请求一个 server span（`http.request`，最终名为路由模板，如 `GET /metrics`），属性含 `http.request.method`、`url.path`、`http.route`、`http.response.status_code`；上游 `traceparent` 会被提取并续接；5xx 标记 Error。
- 进程版本：`main.version` 由发布构建 `-ldflags "-X main.version=..."` 注入，作为 `service.version` 资源属性。
- 配置：
  - `METAWEAVE_OTEL_ENDPOINT`（host:port，空=关闭）
  - `METAWEAVE_OTEL_INSECURE`（默认 true，测试环境明文 gRPC）
- 关闭：进程退出时刷新并关闭 TracerProvider（超时 5s）。

## 3. 测试环境侧

- `deploy/test-env/monitoring/tempo.yml`：Tempo 单实例，OTLP gRPC `127.0.0.1:4317`、HTTP `127.0.0.1:4318`、查询 `127.0.0.1:3200`，块保留 24h，本地存储。
- `install-monitoring.sh` 同时部署 Prometheus、Grafana、Tempo，数据目录放宽至容器用户可写，`--restart unless-stopped`。
- Grafana 数据源供给新增 Tempo（uid `tempo`），并配置 traces→metrics 关联到 Prometheus。
- 应用容器需在 `~/metaweave/secrets/app.env` 配置 `METAWEAVE_OTEL_ENDPOINT=127.0.0.1:4317`（宿主与容器同为 host 网络）。

## 4. 验证

1. 部署后访问 `/healthz`、`/console` 与一次 API 请求产生流量。
2. `curl -s 127.0.0.1:3200/ready` → `ready`。
3. Tempo 查询 API 能按 `service.name=metaweave` 检索到 trace（`/api/search?service.name=metaweave`）。
4. Grafana Explore 选择 Tempo 数据源可看到 `GET /healthz` 等 span；上游带 `traceparent` 时 traceID 保持一致。
5. 验收实测：`service.version=ed2c377`，span 名 `GET /healthz`，上游 traceID 命中；Grafana `tempo` 数据源经代理可检索到 trace。

## 5. 部署备注

- Docker Hub 拉取 `grafana/tempo:2.6.1` 在当前网络极慢/受限时，可先用 Tempo 发布二进制
  构建等价的本地镜像（`FROM scratch` + 二进制），再运行安装脚本（脚本检测到本地镜像
  即直接使用）：`docker build -t grafana/tempo:2.6.1 <含 tempo 二进制的上下文>`。
- native 部署模式通过 `git describe` 注入 `main.version`，Tempo 中 `service.version`
  即为部署提交（如 `ed2c377`）；release 构建同样注入。

## 6. 边界

- 仅 HTTP 层有 span；pgx 查询、Outbox 中继、动作执行内部尚无子 span（后续增量）。
- 采样为默认 parent-based/always-on（测试环境流量低）；生产需调整采样率。
- Tempo 单实例、本地存储、24h 保留；无 Alertmanager 外发。
