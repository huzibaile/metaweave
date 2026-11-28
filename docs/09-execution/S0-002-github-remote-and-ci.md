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

- 在 GitHub 创建私有仓库并推送 `main`。
- 增加 `.github/workflows/ci.yml`：
  - 质量作业：`gofmt` 检查、`go vet`、单元测试、`-race`、本机构建、Linux 交叉构建。
  - 集成作业：GitHub Actions 服务容器运行 PostgreSQL 17，执行 `integration` 构建标签下的真实数据库测试。
- 在 PR 上运行同一套检查，作为合并前置条件。
- 更新 README，说明仓库地址、CI 状态和贡献流程。

## 3. 非目标

- 分支保护策略的强制启用（需要仓库管理员在网页或 API 侧确认，本任务只给出建议）。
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
| S0-002-AC-01 | 通过 | `gh repo view` 返回 `visibility=PRIVATE`，默认分支 `main`；`git ls-remote --heads origin` 列出 `main` 与功能分支 |
| S0-002-AC-02 | 通过 | PR #1 上同时出现 `quality` 与 `integration` 两个检查 |
| S0-002-AC-03 | 通过 | `quality` 作业 2m36s，步骤为 fmt-check、vet、test、race、build、cross-build |
| S0-002-AC-04 | 通过 | `integration` 作业 1m17s，使用 `postgres:17` 服务容器，日志显示真实数据库测试通过 |
| S0-002-AC-05 | 通过 | 两个检查均 `pass` 后才执行 `gh pr merge 1 --merge --delete-branch` |
| S0-002-AC-06 | 通过 | 工作流中口令为显式占位值 `ci-only-not-a-secret`；仓库秘密扫描无命中 |
| S0-002-AC-07 | 通过 | README 增加 CI 徽章、贡献流程和当前实现状态 |

## 6. 风险与回退

- 仓库为私有，误建公开仓库会泄露设计文档；创建时显式指定 `--private`，并在推送后核对可见性。
- CI 失败可能来自 GitHub 侧环境（网络、镜像、Go 版本），需区分“代码问题”和“环境问题”，不得用跳过测试的方式变绿。
- 回退方式：删除远端仓库或撤销工作流文件；本地提交历史不受影响。

## 7. 完成后的限制

- 仓库管理员仍可绕过检查强制合并；是否启用分支保护由项目负责人确认。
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

### 8.1 分支保护未能启用

```text
gh api -X PUT repos/huzibaile/metaweave/branches/main/protection
  → 403 Upgrade to GitHub Pro or make this repository public to enable this feature.
```

GitHub 免费账户的**私有**仓库不支持分支保护规则。可选处置：

1. 升级到 GitHub Pro（私有仓库可启用保护）；
2. 将仓库改为公开（文档不含秘密，但会公开设计与实施细节）；
3. 维持现状，靠流程约束：本地跑 `make check`、推送后等 CI 变绿、用 PR 合并。

在三者确定之前，`main` 仍是“无强制保护”状态，任何有写权限的人可以绕过检查直接推送。这是已知流程缺口，不得声称已受保护。

### 8.2 连接问题与处置

首次推送报 `Error in the HTTP2 framing layer`，是网络层问题而非认证或仓库问题。已在本仓库设置 `http.version=HTTP/1.1`（仅本地配置，不随仓库分发）。若其他机器出现同样问题，可同样设置或改用 SSH 远端。
