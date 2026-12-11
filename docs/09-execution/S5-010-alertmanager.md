# S5-010：Alertmanager 告警外发

> 类型：运维/可观测性实施　版本：v0.1.0　状态：已完成　创建日期：2026-12-11
> 风险级别：R1（测试环境）
> 关联需求：OPS-001、NFR-OPS-01
> 关联：[S5-007 告警基线](S5-007-alerting-and-runbook.md)、[S5-008 监控仪表盘](S5-008-monitoring-dashboards.md)

## 1. 目标

补齐 DEF-025 的告警外发：Prometheus 告警规则接入 Alertmanager，默认仅在本机 UI/API 可见；提供 `ALERT_WEBHOOK_URL` 即向 webhook 外发（含恢复通知），并配置 critical 抑制 warning 的规则。

## 2. 部署

`install-monitoring.sh` 一并部署单实例 Alertmanager（`prom/alertmanager:v0.28.1`）：

- 监听 `127.0.0.1:19093`，仅本机访问，不新增对外入口。
- 配置在每次安装时生成到 `~/metaweave/monitoring/alertmanager.yml`：
  - 默认 receiver 为 null（无 webhook）：告警仍可在 `http://127.0.0.1:19093` 的 UI/API 查看。
  - 传入 `ALERT_WEBHOOK_URL` 时生成 `webhook_configs`（`send_resolved: true`）。
- 路由：按 `alertname, severity` 分组，`group_wait=10s`、`group_interval=1m`、`repeat_interval=4h`、`resolve_timeout=5m`。
- 抑制：同 `alertname` 的 critical 抑制 warning。
- Prometheus `alerting.alertmanagers` 指向 `127.0.0.1:19093`，并新增 Alertmanager 自身的抓取任务。

```bash
# 默认（仅 UI/API）
bash deploy/test-env/monitoring/install-monitoring.sh

# 外发到 webhook（示例）
ALERT_WEBHOOK_URL='https://hooks.example.internal/alert' \
  bash deploy/test-env/monitoring/install-monitoring.sh
```

## 3. 验证

1. `curl -s 127.0.0.1:19093/-/ready` → `OK`。
2. `curl -s 127.0.0.1:19093/api/v2/status` 返回版本与集群状态。
3. 注入测试告警：

```bash
curl -s -XPOST 127.0.0.1:19093/api/v2/alerts -H 'Content-Type: application/json' -d '[{
  "labels": {"alertname": "MetaweaveTest", "severity": "warning"},
  "annotations": {"summary": "test alert"},
  "endsAt": "2026-12-12T00:00:00Z"
}]'
curl -s 127.0.0.1:19093/api/v2/alerts
```

4. 外发链路验证：在服务器起一个临时 HTTP 接收器（如 `python3 -m http.server` 或 netcat），以
   `ALERT_WEBHOOK_URL` 指向它重装，注入上述测试告警，`group_wait` 后接收器应收到 POST（JSON 含 `alerts[].labels.alertname`）；验证后以默认（无 URL）重装恢复。

## 4. 边界

- webhook 由部署时环境变量决定，未接真实 IM/邮件渠道；生产应使用 HTTPS 且避免在命令历史中暴露 URL（可用临时环境文件）。
- 单实例，无 HA；数据目录保留默认 120h。
- 抑制规则只覆盖同 `alertname` 的 critical→warning，未定义业务级聚合。
- Docker Hub 拉取受限时可用发布二进制构建本地镜像；注意二进制不要放在 `/alertmanager`（该路径是数据目录挂载点，会与文件冲突），放到 `/bin/alertmanager` 并在镜像内 `ENTRYPOINT` 指过去。

## 5. 验证记录（N100）

- Alertmanager 就绪、`/-/ready` 返回 `OK`；Prometheus `activeAlertmanagers` 指向 `127.0.0.1:19093`，target `alertmanager` up。
- 注入测试告警后出现在 `/api/v2/alerts`（state=active）。
- 以临时本地接收器验证外发：`ALERT_WEBHOOK_URL=http://127.0.0.1:19099/hook` 重装后注入 `MetaweaveWebhookTest`，接收器收到 638 字节 JSON（`receiver=default`、`status=firing`、含 `labels.alertname`）；随后清空测试告警并以默认 null receiver 重装恢复。
