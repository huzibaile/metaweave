# S5-006：升级与回退演练

> 类型：运维实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-12-11
> 风险级别：R1（测试环境滚动升级/回退）
> 关联需求：OPS-001、NFR-OPS-01
> 关联：[S5-004 离线制品](S5-004-immutable-offline-artifact.md)、[S5-003 优雅停机](S5-003-graceful-stop-and-backup-schedule.md)

## 1. 目标

证明"同一环境可以升级到新版本，也可以回到旧版本，且数据库迁移不阻塞回退"：本次从 `78f7bb6` 回退到引入可观测性之前的 `6cfcb42`，再升级回 `78f7bb6`。

## 2. 步骤（N100 实测）

回退：

```bash
cd ~/metaweave/app
git fetch --depth 50 origin main
git checkout --force 6cfcb42
# 复用 update-from-git.sh 的构建/迁移/启动步骤（native 模式）：
#   go build → docker build → metaweave migrate → grant-app-role.sh → deploy-service.sh
```

升级回最新：

```bash
cd ~/metaweave/app
METAWEAVE_BUILD_MODE=native METAWEAVE_GO_BIN=$HOME/.local/go1.27/bin/go \
  BIND_ADDR=127.0.0.1 bash deploy/test-env/update-from-git.sh
```

## 3. 证据

| 阶段 | 版本 | /healthz | /readyz | /metrics | 迁移 |
|---|---|---|---|---|---|
| 回退 | `6cfcb42` | 200 | 200 | **404**（该版本尚无指标端点） | version 13 |
| 升级 | `78f7bb6` | 200 | 200 | 200 | version 13 |

结论：旧版本二进制可以在当前 Schema（v13）上直接运行并恢复服务；升级流程可以重新回到主线且指标恢复。数据库迁移均为前向兼容，回退不需要向下迁移。

## 4. 边界与风险

- 当前回退是"手工 pin 提交 + 复用构建步骤"，未做成发布工具的一等命令；生产回退应使用已验证的上一版制品与摘要，而不是重新构建。
- 只验证了"代码回退 + 同一 Schema"；若新版本包含破坏性迁移，回退必须依赖备份恢复（S5-002），不能仅替换二进制。
- 回退窗口内服务短暂不可用；未做蓝绿/双实例灰度。
- 演练未覆盖应用包（行业包）版本回退，该能力由元数据 revision 与包安装机制覆盖（S4-003/S4-004）。
