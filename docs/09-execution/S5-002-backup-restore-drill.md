# S5-002：数据库备份与恢复演练

> 类型：运维实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-11
> 风险级别：R2（备份/恢复操作，演练使用临时库）
> 关联需求：OPS-001、NFR-OPS-01
> 关联环境：[测试环境拓扑](test-environment-topology.md)、[发布与运维](../05-operations/deployment-release-and-operations.md)

## 1. 目标

把"能备份、能恢复"从口头承诺变成可重复执行并有证据的流程：逻辑备份、完整性校验、恢复到临时库、逐表行数与迁移版本比对、清理临时库。

## 2. 交付

- [`deploy/test-env/backup.sh`](../../deploy/test-env/backup.sh)
  - `pg_dump -Fc` 自定义格式（压缩、支持选择性恢复）；
  - `pg_restore --list` 校验对象清单（少于 10 个对象视为失败）；
  - SHA-256 校验和；按时间戳保留最近 7 份（`KEEP` 可调）。
- [`deploy/test-env/restore.sh`](../../deploy/test-env/restore.sh)
  - 只恢复到临时库（拒绝 `metaweave`/`metaweave_test`，库名白名单校验）；
  - `pg_restore --exit-on-error` 全量恢复；
  - 比对 `goose_db_version` 最大版本与 5 张核心表行数（`mw_resource`、`mw_resource_table`、`mw_field`、`mw_audit`、`mw_metadata_revision`）；
  - 无论成败，`trap` 清理临时库。

## 3. 演练证据（2026-12-11，N100）

备份：

```
备份完成：/home/daluo/metaweave/backups/metaweave-20261210T185641Z.dump
大小：83080 bytes，对象数：179
校验和：a25d45519134f8a523908de8c8a79f69bd9d28c122bb7ca3d922e66cd542b538
```

恢复演练：

```
恢复校验：迁移版本 13
  mw_resource: 2 行（一致）
  mw_resource_table: 2 行（一致）
  mw_field: 13 行（一致）
  mw_audit: 20 行（一致）
  mw_metadata_revision: 1 行（一致）
恢复演练通过：metaweave-20261210T185641Z.dump → metaweave_restore_check（临时库已清理）
```

结论：备份可解析、可恢复，恢复后的迁移版本与关键数据行数与源库一致；临时库清理成功。

## 4. 运维说明

```bash
# 备份（在 N100 上）
bash ~/metaweave/app/deploy/test-env/backup.sh

# 恢复演练（不会影响业务库）
bash ~/metaweave/app/deploy/test-env/restore.sh ~/metaweave/backups/metaweave-<时间戳>.dump
```

- 备份文件默认在 `~/metaweave/backups/`，与制品、密钥同根目录，不进入 Git 仓库。
- 恢复演练使用临时库名（默认 `metaweave_restore_check`），脚本强制拒绝覆盖业务库。
- 当前为"演练级"证据：RPO/RTO 未定义、未接入定时任务、未做异地保存与加密；这些属于 S5 后续增量（调度、保留策略、加密与离线归档）。

## 5. 边界

- 单机逻辑备份，不能覆盖磁盘损坏场景；需要异地/对象存储作为下一步。
- 备份期间服务未停写，`pg_dump` 一致性由 PostgreSQL MVCC 快照保证；大规模数据需要评估锁与耗时。
- 未纳入自动告警（备份失败目前只有退出码与非零退出）。
