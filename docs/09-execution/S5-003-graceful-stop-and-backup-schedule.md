# S5-003：优雅停机与备份调度证据

> 类型：运维实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-11
> 风险级别：R1（停机验证会短暂中断测试服务）
> 关联需求：OPS-001、NFR-OPS-01
> 关联：[S5-002 备份与恢复演练](S5-002-backup-restore-drill.md)、[测试环境拓扑](test-environment-topology.md)

## 1. 目标

补齐 OPS-001 中两项可执行证据：服务收到 SIGTERM 后能优雅停机并以 0 退出；数据库备份有每日调度而不仅是手工脚本。

## 2. 交付

- [`deploy/test-env/verify-graceful-shutdown.sh`](../../deploy/test-env/verify-graceful-shutdown.sh)：`docker stop --time 20` → 检查退出码为 0、日志出现停止记录 → `docker start` 并等待 `/readyz`。
- [`deploy/test-env/install-backup-cron.sh`](../../deploy/test-env/install-backup-cron.sh)：幂等安装当前用户的每日备份 cron（默认 03:17），日志追加到 `~/metaweave/backups/backup.log`。
- `cmd/metaweave/main.go`：停机时输出 `shutdown signal received` 与 `shutdown complete`（含超时值），便于停机验证与排障。

## 3. 证据（2026-12-11，N100）

优雅停机：

```
退出码：0；停止日志：0 → 1
服务已重新就绪：http://127.0.0.1:8080/readyz
```

备份调度：

```
17 3 * * * bash /home/daluo/metaweave/app/deploy/test-env/backup.sh >> /home/daluo/metaweave/backups/backup.log 2>&1
```

## 4. 说明与边界

- 停机验证会短暂中断测试环境 API，应在业务低峰执行；生产执行需要变更单。
- cron 失败不会告警，只有 `backup.log` 记录与保留策略；告警接入属于后续增量。
- 备份仍为单机保留 7 份，未加密、未异地；RPO/RTO 未定义（与 S5-002 边界一致）。
