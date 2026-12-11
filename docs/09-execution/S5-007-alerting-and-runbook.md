# S5-007：告警基线与运行手册

> 类型：运维实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-11
> 风险级别：R1（测试环境）
> 关联需求：OPS-001、NFR-OPS-01、NFR-OPS-02
> 关联：[S5-001 可观测性](S5-001-observability-baseline.md)、[S5-002 备份恢复](S5-002-backup-restore-drill.md)

## 1. 交付物

| 文件 | 作用 |
|---|---|
| `deploy/test-env/alert-check.sh` | 轻量告警检查：就绪状态、5xx 比例、平均延迟、连接池、磁盘、备份新鲜度 |
| `deploy/test-env/install-alert-cron.sh` | 安装每 2 分钟执行的 cron，并生成 `~/.local/bin/metaweave-alert-check` |
| `deploy/test-env/alert-rules.yml` | 接入 Prometheus 时使用的窗口化规则（目标宕机、错误率、P95、连接池） |
| 本文档 | 阈值、通知方式与常见事故运行手册 |

## 2. 告警项与阈值

| 告警键 | 条件 | 抑制窗口 |
|---|---|---|
| `readyz` | `/readyz` 非 200 | 30 分钟 |
| `error_rate` | 两次采样间 5xx 比例 ≥ 5%，且请求数 ≥ 20 | 30 分钟 |
| `latency_avg` | 两次采样间平均响应时间 > 0.5s，且请求数 ≥ 20 | 30 分钟 |
| `pool_exhausted` | `acquired >= max_conns` | 30 分钟 |
| `disk_full` | 磁盘使用率 ≥ 85% | 30 分钟 |
| `backup_stale` | 26 小时内无新备份文件 | 30 分钟 |
| `metrics` | `/metrics` 抓取失败 | 30 分钟 |

告警写入 `~/metaweave/state/alerts/alert.log`；配置 `ALERT_WEBHOOK_URL` 后同时 POST JSON 到该地址（通知失败只记日志，不影响检查结果）。检查脚本退出码：0 正常、1 有告警、2 自身失败，cron 日志位于 `~/metaweave/state/alerts/cron.log`。

## 3. 验证（本机 + N100）

- 本机健康桩：`readyz=200`，退出码 0，日志记为"正常"。
- 本机降级桩（40/240 为 5xx、连接池 10/10）：退出码 1，触发 `error_rate` 与 `pool_exhausted`。
- 本机服务关闭：退出码 1，触发 `readyz` 与 `metrics` 告警。

## 4. 运行手册

### 通用步骤
1. 先看 `curl -s localhost:8080/readyz` 与 `docker ps`/`docker logs metaweave --tail 100`。
2. 查 `alert.log` 与 `cron.log` 确认告警范围；确认是否与变更/演练时间重合。
3. 按对应条目处置，恢复后观察 10 分钟无重复告警再关闭。

### readyz / metrics 失败
- `docker ps` 无容器 → `bash deploy/test-env/update-from-git.sh` 重新部署；容器存在但退出 → 看日志。
- 数据库不可用 → 按 S5-005 恢复数据库；迁移失败 → 查看 apply 版本与备份。

### error_rate 升高
- 看访问日志定位错误路由（5xx 集中在哪个 `route`）。
- 对照最近合并的 PR 与数据库迁移；必要时回退（S5-006：pin 上一版本提交）。

### latency_avg 升高
- 检查数据库连接池、慢查询与机器负载；N100 单实例下优先排除备份/构建等资源竞争。
- 接入 Prometheus 后用 `alert-rules.yml` 的 P95 规则获得窗口化视图。

### pool_exhausted
- 检查是否有长事务或阻塞：`SELECT pid, state, wait_event, query FROM pg_stat_activity WHERE datname='metaweave';`
- 处置：终止明显阻塞的会话；确认应用未泄漏连接（`metaweave_db_pool_conns{state="acquired"}` 持续高位）。

### disk_full
- `docker system df`、日志目录与备份目录占用量；清理旧镜像/旧备份（保留策略见 S5-002）。
- 扩建磁盘或迁移备份目录后复查。

### backup_stale
- 检查 cron：`crontab -l | grep backup`；手动执行 `bash deploy/test-env/install-backup-cron.sh` 重新安装。
- 手动跑一次备份脚本确认权限与磁盘。

## 5. 边界

- 轻量检查为单实例轮询，无历史存储与分页机制；生产建议接入 Prometheus/Alertmanager 并加载 `alert-rules.yml`。
- 本文发布时未部署 Prometheus/Grafana/Tracing；后续 S5-008（仪表盘）、S5-009（追踪）、S5-010（Alertmanager 外发）已补齐。
- 告警只覆盖可用性、错误率、延迟、连接池、磁盘、备份；不覆盖业务指标（如 Outbox 积压、任务失败率）。
