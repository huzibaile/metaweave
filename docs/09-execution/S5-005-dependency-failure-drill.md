# S5-005：依赖故障演练

> 类型：运维实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-11
> 风险级别：R1（演练会短暂停止测试环境数据库）
> 关联需求：OPS-001、NFR-REL-01
> 关联：[S5-003](S5-003-graceful-stop-and-backup-schedule.md)、[S5-004](S5-004-immutable-offline-artifact.md)

## 1. 目标

验证"依赖故障时服务不崩溃、就绪检查如实降级、恢复后自动恢复"：PostgreSQL 停机、连接被终止两种场景。

## 2. 交付

[`deploy/test-env/verify-dependency-failure.sh`](../../deploy/test-env/verify-dependency-failure.sh)：

1. `docker stop` 数据库 → `/readyz` 必须 503、`/healthz` 保持 200（存活/就绪分离）；
2. 恢复数据库 → 60 秒内 `/readyz` 回到 200；
3. `pg_terminate_backend` 终止应用连接 → 连接池自动重建，`/readyz` 仍为 200；
4. 全流程检查应用日志无 `panic`。

## 3. 证据（2026-12-11，N100）

```
1) 停止 PostgreSQL ……
   /readyz=503 /healthz=200
2) 恢复 PostgreSQL 并等待就绪 ……
   /readyz=200
3) 终止应用数据库连接，验证连接池自动恢复 ……
   /readyz=200
依赖故障演练通过：停机期间 503、进程存活、恢复后就绪、连接自动重建、无 panic
```

## 4. 边界

- 只覆盖数据库停机与连接中断；磁盘写满、慢查询拖垮连接池、网络分区（半开连接）未覆盖。
- 演练期间服务不可用约数秒，生产执行需要变更单与回滚人。
- 结论是"技术验证"，不构成 SLA 承诺（NFR-TBD-01 未量化）。
