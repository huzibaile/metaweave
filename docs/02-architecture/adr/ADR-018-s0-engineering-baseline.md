# ADR-018：S0 Go 与 PostgreSQL 工程基线

> 状态：已接受（S0 本地开发基线）　决策日期：2026-11-28　版本：v1.0
> 决策者：项目负责人通过 S0-001 授权确定首个开发基线；AI 辅助设计与实施
> 独立评审：待完成　适用范围：S0-001 本地开发、测试和后续架构起点

## 1. 背景

MetaWeave 尚无 Go 工程。当前机器已安装 `go1.27.4 darwin/arm64`，没有 PostgreSQL 客户端、服务或 Docker。需要建立一个足够小但具备真实数据库验证、显式迁移和受控生命周期的后端骨架。

本决策只确定本地开发基线，不等于 TECH-TBD-01 的所有生产版本问题已经关闭，也不决定 TECH-TBD-02 的前端或公式双端执行方案。

## 2. 决策

1. Go 语言基线使用 1.27，本地验证工具链为 `go1.27.4`。
2. 初始本地模块路径使用 `metaweave`；正式公开发布前必须根据实际仓库地址重新评审模块路径。
3. 本地 PostgreSQL 基线使用 17，必须在真实服务上运行迁移和集成测试。
4. HTTP 使用 Go 标准库 `net/http`，不引入 Web 框架。
5. PostgreSQL 驱动使用 `github.com/jackc/pgx/v5`；首个锁定版本为 `v5.13.0`。
6. 迁移使用 `github.com/pressly/goose/v3`；首个锁定版本为 `v3.30.2`。
7. 迁移文件通过 `embed.FS` 嵌入并只读使用；只有显式 `migrate` 命令执行迁移，`serve` 不自动迁移。
8. 使用固定 PostgreSQL advisory lock 串行化迁移；锁只用于迁移互斥，不承担业务锁。
9. 服务提供 `/healthz` 和 `/readyz`，后者执行有超时的数据库 Ping。
10. 配置使用环境变量，无默认数据库密码，不向日志或 HTTP 响应输出连接串。

## 3. 备选方案与比较

| 方案 | 优点 | 缺点/风险 | 结论 |
|---|---|---|---|
| Go 1.27 + 标准库 | 与现有工具链一致，控制面小，适合学习内核 | 需要自行编写生命周期和配置边界 | 采用 |
| 引入完整 Web/后端框架 | 快速获得通用功能 | S0 难以区分平台能力与框架魔法，依赖面扩大 | 暂不采用 |
| pgx/v5 | PostgreSQL 原生支持成熟，可统一连接池与 stdlib | 是 PostgreSQL 专用依赖 | 采用 |
| database/sql + 通用 ORM | 表面可移植 | 容易隐藏 SQL、类型和迁移语义，不符合原生 PostgreSQL 方向 | 暂不采用 |
| goose/v3 | 显式 SQL 迁移、嵌入文件、版本历史清晰 | 需要管理锁和不可变规则 | 采用 |
| 启动时自动迁移 | 演示方便 | 多实例竞争、启动缓慢、生产风险不可控 | 禁止 |
| 手写迁移器 | 无额外迁移依赖 | 重复实现版本、校验和执行语义 | 不采用 |
| mock/SQLite 代替 PostgreSQL | 测试启动快 | 无法验证真实类型、锁、迁移和事务 | 只能补充，不能替代 |
| PostgreSQL 17 | 稳定、成熟、仍有长期支持窗口 | 不是每个信创目标的兼容结论 | 本地采用 |
| 等待所有生产版本确定 | 避免任何版本变化 | 无法开始真实工程验证 | 不采用 |

## 4. 理由

- S0 的目标是建立可验证的工程闭环，而不是一次性选完全部平台组件。
- 标准库和显式 SQL 便于理解请求、事务、配置和迁移边界。
- pgx 与 goose 都直接服务于原生 PostgreSQL 目标，依赖可以通过 go.mod/go.sum 锁定。
- 真实 PostgreSQL 测试能够暴露 mock 无法覆盖的锁、系统表、事务和错误语义。
- 本地版本基线与生产支持矩阵分离，使开发可以继续，同时保留信创适配决策。

## 5. 正面与负面后果

### 正面

- 工程入口少，依赖少，适合个人逐步掌握。
- 迁移是明确操作，可在发布链中独立审计。
- 单元测试和真实数据库测试职责清晰。
- 后续 HTTP、领域服务和平台内核可以复用相同生命周期边界。

### 负面与成本

- 需要自行维护配置、HTTP 错误和关闭逻辑。
- 本地模块路径在公开发布前可能需要一次统一重命名。
- goose 和 pgx 的版本升级需要回归，不应盲目跟随 latest。
- PostgreSQL advisory lock 是原生能力，未来其他数据库 Dialect 必须单独验证，不能假定等价。

## 6. 安全与隐私

- 连接串是秘密载体，不进入源码、Issue、日志、测试输出和 HTTP 响应。
- `.env` 被忽略，只提交不含真实秘密的 `.env.example`。
- 就绪接口只返回稳定错误代码，不返回数据库内部错误。
- 集成测试强制 `_test` 数据库名，降低误删非测试数据的风险。
- 本任务不处理医院业务数据或个人信息。

## 7. 验证与实施步骤

1. 建立 Issue、ADR、Git 基线和功能分支。
2. 锁定 Go 模块依赖并生成 go.sum。
3. 实现配置、HTTP、连接池、迁移和主程序。
4. 编写单元测试和 `_test` 数据库保护的集成测试。
5. 在真实 PostgreSQL 17 上验证首次、重复和并发迁移。
6. 运行 gofmt、go vet、go test、race 和 build。
7. 启动服务，验证 health/ready 和终止信号。
8. 检查完整 diff、秘密和文档，再留下提交/合并证据。

## 8. 过渡与回退

- 这是新工程，没有生产数据迁移或客户停机窗口。
- 二进制可通过删除构建产物回退。
- 测试数据库只允许清理 `_test` 数据库；不得把此规则扩展为生产回退方案。
- 若 goose 或 pgx 验证失败，保持 ADR 和 Issue 证据，记录具体错误后评审替代版本或工具。

## 9. 替代方案处置

- ORM、Web 框架和自动迁移方案保留为已评估但未采用方案。
- 其他 PostgreSQL 主版本、国产数据库、前端和公式方案继续由各自 ADR/兼容矩阵管理。
- 本决策不要求未来所有服务永远使用同一组件。

## 10. 状态与复审

该基线可在以下条件触发复审：

- 公开仓库地址确定，需要稳定模块路径。
- Go/PostgreSQL 安全支持政策或目标信创环境变化。
- pgx/goose 出现安全、兼容性或许可证问题。
- S1 证明当前边界无法承载元数据迁移或多实例部署。

## 11. 关联事项

- [S0-001 Issue](../../09-execution/S0-001-engineering-skeleton.md)
- [总体架构](../overall-architecture.md)
- [数据与 PostgreSQL 设计](../data-and-postgresql-design.md)
- [开发工程规范](../../03-engineering/development-standards.md)
- [测试策略与标准](../../04-quality/test-strategy-and-standards.md)

## 12. 证据与修订

- 当前实际环境：`go1.27.4 darwin/arm64`、Git 2.54.0、Homebrew 7.0.13。
- 依赖查询：pgx `v5.13.0`、goose `v3.30.2`。
- PostgreSQL、测试和构建证据在 S0-001 完成后补充。
- 本 ADR 的独立评审和本地验证限制不得从完成记录中省略。

## 13. 修订：关于标准库包缺失的误判（2026-11-28）

### 最初现象

在受限文件沙箱中执行 Go 命令时出现下列错误，最初被误判为 Homebrew `go1.27.4` 工具链缺陷：

```text
testing/internal/testdeps: package testmain: cannot find package
package testing/internal/testdeps is not in std (/Users/<user>/.brew/Cellar/go/1.27.4/libexec/src/testing/internal/testdeps)
package metaweave/cmd/metaweave: cannot find package
```

随后在相同命令加 `GOTOOLCHAIN=go1.27.3` 后部分测试通过，加剧了误判。

### 复核结果

在正常文件权限下用**原始**工具链复验：

```text
$ go list testing/internal/testdeps
testing/internal/testdeps /Users/<user>/.brew/Cellar/go/1.27.4/libexec/src/testing/internal/testdeps
$ go test -race ./...
ok  metaweave/internal/adapter/httpapi 2.210s
ok  metaweave/internal/platform/config  1.705s
$ GOOS=linux GOARCH=amd64 go build ./cmd/metaweave
CROSS_OK  16M
```

标准库目录在两套工具链中均完整存在，`-race` 与 Linux 交叉编译在正常权限下均成功。

### 结论

1. **`go1.27.4` 不存在已证实的工具链缺陷**，不固定旧工具链。
2. 该错误是受限执行环境下 Go 模块加载器误报，属于执行环境问题，不是项目代码问题。
3. 因此撤回此前“固定 `GOTOOLCHAIN=go1.27.3`”的做法，`Makefile` 恢复使用默认工具链。
4. 若该现象在 CI 或正常终端重现，再按工具链问题重启调查，需要的证据是：是否处于受限沙箱、`go env` 输出、`GOROOT/src` 可读性。
5. 教训：环境类失败必须在最小隔离变量下复验，不能在单一受限环境中直接下“工具链损坏”结论并写入 ADR。
