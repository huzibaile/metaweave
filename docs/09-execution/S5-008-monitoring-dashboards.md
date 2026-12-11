# S5-008：Prometheus + Grafana 监控仪表盘

> 类型：运维实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-11
> 风险级别：R1（测试环境）
> 关联需求：OPS-001、NFR-OPS-01
> 关联：[S5-001 可观测性](S5-001-observability-baseline.md)、[S5-007 告警与运行手册](S5-007-alerting-and-runbook.md)

## 1. 目标

把平台已有 `/metrics` 与告警规则接入 Prometheus/Grafana：Prometheus 采集并评估 `alert-rules.yml`，Grafana 提供 API 概览仪表盘；两者只监听 127.0.0.1，经现有 Nginx（Basic Auth）以 `/grafana/` 子路径对外。

## 2. 交付物

| 文件 | 作用 |
|---|---|
| `deploy/test-env/monitoring/prometheus.yml` | 采集配置：metaweave `/metrics` 与 Prometheus 自身，15s 间隔 |
| `deploy/test-env/monitoring/install-monitoring.sh` | 幂等部署两个容器（host 网络、127.0.0.1 监听、restart unless-stopped） |
| `deploy/test-env/monitoring/grafana/provisioning/` | 数据源（uid `prometheus`）与仪表盘自动加载 |
| `deploy/test-env/monitoring/grafana/dashboards/metaweave-api.json` | API 概览：请求速率、5xx 比例、P50/P95/P99、连接池、小时汇总 |
| `deploy/test-env/nginx/metaweave.conf` | 新增 `/grafana/` 反向代理（Basic Auth 继承） |
| `deploy/test-env/alert-rules.yml` | Prometheus 加载的告警规则（S5-007 交付） |

## 3. 部署步骤（N100）

```bash
cd ~/metaweave/app
bash deploy/test-env/monitoring/install-monitoring.sh
bash deploy/test-env/deploy-proxy.sh   # 重新加载 Nginx 配置
```

Grafana 管理员密码自动生成在 `~/metaweave/secrets/grafana.admin.password`（0600），不在仓库与文档中出现。

## 4. 验证

- `curl -s 127.0.0.1:19090/-/ready` 返回 `Prometheus Server is Ready.`
- Prometheus targets 中 `metaweave` 为 UP
- `curl -s 127.0.0.1:3000/api/health` 正常，仪表盘 `MetaWeave API 概览` 已自动加载
- 经代理访问 `/grafana/`：未带凭据 401，带 Basic Auth 后进入登录页并可用管理员账号登录

## 5. 边界与风险

- 单实例部署，Prometheus 数据保留 15 天，无远程存储与高可用。
- Alertmanager 未部署：规则在 Prometheus 内评估并显示 Firing，但不会主动外发；外发仍由 S5-007 的 `alert-check.sh`（cron）负责。
- 仪表盘为只读供给（`allowUiUpdates: false`），修改需改 JSON 后重新部署。
- N100 磁盘与内存余量需要关注（Prometheus/Grafana 增量占用约数百 MB）。
