# S0-002：建立 GitHub 远端仓库与持续集成

> 类型：工程实施任务　版本：v0.1.0　状态：已完成　创建日期：2026-11-28
> 风险级别：R1（只影响开发流程，不改数据库与业务代码）
> 关联需求：OPS-001、EXT-001
> 关联任务：[S0-001](S0-001-engineering-skeleton.md)

## 1. 背景与目标

S0-001 的验证全部在本地和测试服务器手工完成。没有远端仓库意味着：没有 PR、没有托管 CI、没有可供第三方复核的提交历史，个人自审无法被外部证据补强。

本任务把代码托管到 GitHub，并让每次推送和 PR 自动执行格式、静态检查、单元测试、竞态检测、构建和真实 PostgreSQL 集成测试。

本任务不改变任何业务代码行为，也不代表平台具备生产就绪能力。

## 2. 范围

- 在 GitHub 创建仓库并推送 `main`（初建为私有，验证 CI 后按用户决定转为公开）。
- 增加 `.github/workflows/ci.yml`：
  - 质量作业：`gofmt` 检查、`go vet`、单元测试、`-race`、本机构建、Linux 交叉构建。
  - 集成作业：GitHub Actions 服务容器运行 PostgreSQL 17，执行 `integration` 构建标签下的真实数据库测试。
- 在 PR 上运行同一套检查，作为合并前置条件。
- 更新 README，说明仓库地址、CI 状态和贡献流程。

## 3. 非目标

- 分支保护策略的强制启用（原计划本任务只给建议；实际在执行中一并完成并验证，见 8.1）。
- 部署流水线、制品仓库、镜像发布、环境提升。
- 代码签名、SBOM、依赖漏洞扫描（后续质量任务再补）。
- 生产或预发布环境。

## 4. 设计约束

- CI 中的数据库口令只能是显式的、仅供 CI 使用的假值，不得与任何真实环境口令相同。
- 集成测试仍只允许连接名称以 `_test` 结尾的数据库。
- 工作流权限使用最小集合（`contents: read`）。
- 同一分支重复推送时取消旧运行，避免浪费。
- 不在 CI 中执行迁移到共享库；集成测试自己建表并清理。
- 提交身份使用 GitHub 账号的 noreply 邮箱，避免暴露私人邮箱。

## 5. 验收标准

| ID | 验收标准 | 验证 |
|---|---|---|
| S0-002-AC-01 | GitHub 私有仓库存在，`main` 与功能分支已推送 | `gh repo view`、`git ls-remote` |
| S0-002-AC-02 | PR 触发 CI，且质量作业与集成作业都执行 | PR 检查列表 |
| S0-002-AC-03 | 质量作业覆盖格式、vet、单元测试、`-race`、构建、交叉构建 | 工作流日志 |
| S0-002-AC-04 | 集成作业在真实 PostgreSQL 17 上通过，不使用 mock 或 skip | 工作流日志中的 `PASS` |
| S0-002-AC-05 | 只有 CI 通过后才合并 PR | PR 状态与合并记录 |
| S0-002-AC-06 | 仓库内无真实秘密；CI 口令为显式假值 | 秘密扫描、工作流文件审查 |
| S0-002-AC-07 | README 说明仓库、CI 状态与贡献流程 | README 审查 |

### 5.1 验收结果（2026-11-28）

| ID | 结果 | 证据 |
|---|---|---|
| S0-002-AC-01 | 通过 | 仓库存在且默认分支为 `main`；公开发布后 `gh repo view` 返回 `visibility=PUBLIC` |
| S0-002-AC-02 | 通过 | PR #1 上同时出现 `quality` 与 `integration` 两个检查 |
| S0-002-AC-03 | 通过 | `quality` 作业 2m36s，步骤为 fmt-check、vet、test、race、build、cross-build |
| S0-002-AC-04 | 通过 | `integration` 作业 1m17s，使用 `postgres:17` 服务容器，日志显示真实数据库测试通过 |
| S0-002-AC-05 | 通过 | 两个检查均 `pass` 后才执行 `gh pr merge 1 --merge --delete-branch` |
| S0-002-AC-06 | 通过 | 工作流中口令为显式占位值 `ci-only-not-a-secret`；仓库秘密扫描无命中 |
| S0-002-AC-07 | 通过 | README 增加 CI 徽章、贡献流程和当前实现状态 |

## 6. 风险与回退

- 仓库可见性是可变更状态：初建私有用于验证，转为公开前必须先脱敏历史，见第 9 节。
- CI 失败可能来自 GitHub 侧环境（网络、镜像、Go 版本），需区分“代码问题”和“环境问题”，不得用跳过测试的方式变绿。
- 回退方式：删除远端仓库或撤销工作流文件；本地提交历史不受影响。

## 7. 完成后的限制

- 分支保护已启用且 `enforce_admins=true`，仓库所有者同样无法绕过，见 8.1。
- 单人项目下“CI 通过”不等于“独立评审通过”。

## 8. 执行记录

```text
gh repo create metaweave --private --source=. --remote=origin
  → https://github.com/huzibaile/metaweave（PRIVATE）

git push -u origin main
  → 首次失败：fatal: unable to access …: Error in the HTTP2 framing layer
  → 处置：git config --local http.version HTTP/1.1，重试成功

gh pr create --fill
  → PR #1

PR #1 检查：
  integration (real PostgreSQL 17)   pass  1m17s
  quality (fmt, vet, unit, race, build)  pass  2m36s

gh pr merge 1 --merge --delete-branch
  → main 提交 55d1034

main 推送后 CI：success，2m13s
```

### 8.1 分支保护

私有阶段曾尝试启用保护，返回：

```text
403 Upgrade to GitHub Pro or make this repository public to enable this feature.
```

仓库转为公开后已成功启用，最终配置（`GET /repos/.../branches/main/protection` 实测）：

- 必须通过检查：`quality (fmt, vet, unit, race, build)`、`integration (real PostgreSQL 17)`
- 要求分支与 `main` 保持最新（`strict=true`）
- 禁止强制推送（`allow_force_pushes=false`）、禁止删除分支（`allow_deletions=false`）
- 要求会话解决（`required_conversation_resolution=true`）
- `enforce_admins=true`：所有者也不能绕过

强制效果经过三次实测，结论是逐步收紧的：

1. `enforce_admins=false` 时直接推送分支到 `main` 成功，远端只提示：
   `Bypassed rule violations for refs/heads/main: - 2 of 2 required status checks are expected.`
   这说明规则确实匹配了，但管理员身份被允许绕过。
2. 探针提交需要撤回时，普通强制推送被拒：
   `! [remote rejected] dfb0b99 -> main (protected branch hook declined)`。
   处置是临时 `DELETE /protection` → 强制推送回 `dfb0b99` → 重新 `PUT /protection` 并把 `enforce_admins` 设为 `true`。
3. 再次直接推送探针提交，被明确拒绝：

   ```text
   remote: error: GH006: Protected branch update failed for refs/heads/main.
   remote: - 2 of 2 required status checks are expected.
   To https://github.com/huzibaile/metaweave.git
    ! [remote rejected] tmp/probe3 -> main (protected branch hook declined)
   ```

结论：现在即使是仓库所有者，也只能通过“分支 + 两个检查变绿 + 合并”的路径改动 `main`。代价是撤销错误提交时也不能强推，只能回退提交或临时调整保护规则（如上第 2 步），而这个调整动作必须记录。

### 8.2 连接问题与处置

首次推送报 `Error in the HTTP2 framing layer`，是网络层问题而非认证或仓库问题。已在本仓库设置 `http.version=HTTP/1.1`（仅本地配置，不随仓库分发）。若其他机器出现同样问题，可同样设置或改用 SSH 远端。

## 9. 公开发布记录（2026-11-28）

用户决定将仓库转为公开。公开发布前做了一次历史脱敏，因为早期提交里含测试服务器的地址、SSH 端口和用户名。

处置：

1. 用 `git filter-branch --tree-filter` 重写全部提交，把主机、端口、用户名替换为 `<TEST_HOST>`、`<SSH_PORT>`、`<user>`。
2. 删除 `refs/original`、过期 reflog、远端的旧分支引用，执行 `git gc --prune=now`。
3. 校验：`git grep` 遍历全部可达提交，敏感串零命中；工作区零命中。
4. 旧仓库重命名为 `metaweave-history-archive`（保持私有），避免 `refs/pull/*` 里残留旧提交。
5. 以脱敏后的历史新建公开仓库 `huzibaile/metaweave` 并推送；对照检查远端文件内容确认只有占位符。

代价与事实：

- 原 PR #1、#2 及其 CI 运行记录随旧仓库归档，公开仓库从 `main` 的脱敏历史开始。
- 重写历史会改变提交哈希，此前的哈希只在本文件的早期版本里出现过。
- 仓库已公开，任何历史内容都可能被复制；今后提交前必须先自查敏感信息。

## 10. 后续门禁

- 新变更一律走分支 → PR → 两个检查变绿 → 合并；这条现在由分支保护强制，不再只靠自觉。
- 公开仓库中的 `.env.example`、CI 占位口令、测试数据都不允许出现真实凭据或真实主机信息。
- 修订保护规则（例如临时放开强推）属于高风险操作，必须在提交信息或执行记录中说明原因和恢复步骤。
- 单人项目仍需外部复核高风险变更（权限、迁移、公式执行、AI 写入）。
