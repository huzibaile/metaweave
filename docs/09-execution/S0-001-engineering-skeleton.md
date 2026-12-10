# S0-001：建立 Go + PostgreSQL 最小工程骨架

> 类型：工程实施任务　版本：v0.1.0　状态：进行中　创建日期：2026-11-28
> 风险级别：R2（涉及数据库生命周期，但不处理真实业务数据）
> 关联需求：GEN-001、DB-001、OPS-001
> 关联决策：[ADR-018](../02-architecture/adr/ADR-018-s0-engineering-baseline.md)

## 1. 背景与目标

MetaWeave 当前只有规划和规范文档，尚无 Git 基线和 Go 工程。本任务建立一个可构建、可测试、可显式迁移、可启动和可停止的最小后端骨架，为后续元数据平台提供工程基础。

本任务的完成不代表平台已具备低代码能力，也不代表可以部署到生产。

## 2. 用户与使用场景

当前使用者是项目开发者。开发者应能在不读取隐藏环境状态的情况下：

1. 按文档准备本地 PostgreSQL。
2. 通过显式命令执行版本化迁移。
3. 启动一个具有健康检查、就绪检查和优雅停止能力的 Go 服务。
4. 运行单元测试和真实 PostgreSQL 集成测试。
5. 从干净环境复现构建和测试结果。

## 3. 范围

- 建立 Git 仓库和独立功能分支。
- 确定并记录首个 Go、PostgreSQL、驱动及迁移工具基线。
- 建立模块化目录、依赖锁定和忽略秘密的配置。
- 实现环境变量配置及失败即停的校验。
- 实现最小 HTTP 服务：
  - `/healthz`：进程存活，不依赖数据库。
  - `/readyz`：通过有超时的数据库 Ping 判断就绪。
- 实现显式 `migrate` 命令和嵌入式只读迁移文件。
- 服务启动不自动执行迁移。
- 使用 PostgreSQL advisory lock 串行化迁移。
- 实现单元测试、真实 PostgreSQL 集成测试和重复/并发迁移测试。
- 提供常用开发命令、运行文档、提交和合并检查证据。

## 4. 非目标

- 前端和前后端公式执行方案。
- 元数据、动态模型和物理表自动生成。
- 业务认证、授权、多租户和组织数据范围。
- 工作流、规则、公式、应用包和 AI。
- 医院业务表、真实医院数据和个人信息。
- 容器化、Kubernetes、高可用和生产部署。
- 远端代码托管平台、远端 PR 和托管 CI 的最终选型。
- 对外兼容、信创认证或生产就绪声明。

### 4.1 经用户指示的例外

用户明确要求“所有服务与数据库都部署到远程测试服务器”（2026-11-28），因此本任务额外交付了**测试环境**的容器化部署脚本与冒烟验证，见[测试环境部署拓扑](test-environment-topology.md)。

该例外只覆盖单机测试环境的可运行性，不改变下列结论：没有生产部署、没有高可用、没有备份恢复演练、没有信创验证。上述内容仍在非目标之列。

## 5. 设计与约束

- 生产路径不得在启动时隐式修改数据库 Schema。
- 数据库连接串必须通过环境注入，不记录完整连接串或秘密。
- 未配置数据库时明确失败，不使用包含默认密码的连接串。
- 健康检查与就绪检查语义分离，未就绪时不泄露内部错误。
- 所有外部操作具备 Context 和超时；服务响应终止信号并优雅停止。
- 迁移文件编译进程序，只读使用，已发布后不可原地修改。
- 迁移命令可重复执行，并通过数据库锁避免多实例同时迁移。
- 测试只能使用名称以 `_test` 结尾的专用数据库，禁止连接生产库。
- 普通单元测试与真实数据库测试通过 `integration` build tag 区分；后者未运行时必须明确披露，不能算作通过。

## 6. 输入、处理与输出

### 配置输入

- `METAWEAVE_DATABASE_URL`：必填，PostgreSQL 连接串。
- `METAWEAVE_HTTP_ADDR`：可选，默认 `:8080`。
- `METAWEAVE_DB_CONNECT_TIMEOUT`：可选，默认 `5s`。
- `METAWEAVE_SHUTDOWN_TIMEOUT`：可选，默认 `10s`。
- `METAWEAVE_MIGRATION_TIMEOUT`：可选，默认 `5m`。
- `METAWEAVE_ACTION_TIMEOUT`：可选，默认 `10s`，同步 Action 单次执行的截止时间，允许 `1s`–`1m`。
- `METAWEAVE_TEST_DATABASE_URL`：仅集成测试使用，数据库名必须以 `_test` 结尾。

### 命令输出

- `metaweave migrate`：执行尚未执行的迁移并输出版本结果。
- `metaweave serve`：启动 HTTP 服务，收到 SIGINT/SIGTERM 后优雅停止。
- HTTP 返回稳定的 JSON 状态和适当状态码，不返回连接串、SQL 或堆栈。

## 7. DoR 检查

| 检查项 | 结果 |
|---|---|
| 问题、目标和用户场景明确 | 通过 |
| 功能范围和非目标明确 | 通过 |
| 验收条件可执行 | 通过 |
| 需求与架构约束已关联 | 通过 |
| Go 环境已确认 | 通过：go1.27.4 darwin/arm64 |
| 数据库依赖已识别 | 通过：需准备真实 PostgreSQL 17 |
| 技术选择已记录 | 通过：ADR-018 |
| 测试数据和数据库隔离规则明确 | 通过 |
| 高风险项和独立评审限制明确 | 通过 |
| 生产发布不在本任务范围 | 通过 |

## 8. 验收标准与测试映射

| ID | 验收标准 | 验证 |
|---|---|---|
| S0-001-AC-01 | 空配置无默认生产秘密；非法配置明确失败 | TC-01 配置单元测试 |
| S0-001-AC-02 | 存活与就绪语义分离，数据库失败返回 503 且不泄露内部错误 | TC-02 HTTP 单元测试；TC-05 真实数据库检查 |
| S0-001-AC-03 | 显式迁移可执行、可重复，多实例调用不会并发穿透 | TC-03/04 PostgreSQL 集成测试 |
| S0-001-AC-04 | 服务启动不自动执行迁移 | 代码审查、全新数据库启动验证 |
| S0-001-AC-05 | SIGINT/SIGTERM 触发有超时的优雅停止 | TC-06 远程容器冒烟（`docker stop` 发送 SIGTERM） |
| S0-001-AC-06 | 格式化、静态检查、单元测试和构建通过 | 本地命令证据 |
| S0-001-AC-07 | 按文档可准备数据库、迁移、启动并测试 | 干净命令链和运行文档验证 |
| S0-001-AC-08 | 无真实秘密、医院数据、调试残留和无关文件 | Git diff、状态及秘密扫描 |

## 9. 测试清单

| 测试 ID | 内容 | 结果/证据 |
|---|---|---|
| TC-01 | 配置默认值、必填项、URL、非法时长 | **通过**：默认值、覆盖、9 类非法输入、秘密不泄露均覆盖 |
| TC-02 | health/ready 的状态码、方法、JSON 和错误隐藏 | **通过**：健康不依赖数据库、就绪三种状态、超时、405 |
| TC-03 | 真实 PostgreSQL 首次迁移及重复迁移 | **通过**：远程 PostgreSQL 17，首次迁移 `000001_bootstrap.sql` 成功；第二次输出 `no migrations to run. current version: 1`，版本保持 1 |
| TC-04 | 两个迁移调用并发执行，最终版本一致 | **通过**：两个 worker 并发调用 `Migrate` 均返回 1，advisory lock 串行化生效 |
| TC-05 | 真实数据库 Ping 和就绪接口 | **通过**：真实库 `/readyz` 200；连接池关闭后 503 |
| TC-06 | 启动、健康检查、终止信号和退出 | **通过**：远程容器 `/healthz` 200 `{"status":"ok"}`、`/readyz` 200 `{"status":"ready"}`；`docker stop` 后 `ExitCode=0`、`OOMKilled=false`；重启后 `/readyz` 恢复 200 |
| TC-07 | Go 格式、vet、test、race、build | **通过**：`make fmt-check vet test race build cross-build` 退出码 0 |

### TC-07 命令与输出摘要（2026-11-28）

```text
go vet ./...                                              → 无输出
go test ./...                                             → httpapi ok 1.417s, config ok 0.927s
go test -race ./...                                       → httpapi ok 1.823s, config ok 2.221s
go test -tags=integration ./internal/adapter/postgres/     → ok 7.609s（远程 PostgreSQL 17）
go build -trimpath -o bin/metaweave ./cmd/metaweave        → 16,708,914 字节
GOOS=linux GOARCH=amd64                                   → bin/metaweave-linux-amd64  17,121,950 字节
GOOS=linux GOARCH=arm64                                   → bin/metaweave-linux-arm64  16,118,789 字节
```

### 环境误判与纠正

初次运行出现 `package testing/internal/testdeps is not in std` 和 `package runtime/race: cannot find package`，曾被误判为 Homebrew `go1.27.4` 工具链缺陷。在正常文件权限下复验后，`go list testing/internal/testdeps` 正常解析、`-race` 与 Linux 交叉编译均成功，证明问题来自受限执行环境而非工具链，已撤回固定旧工具链的做法，详见 [ADR-018 第 13 节](../02-architecture/adr/ADR-018-s0-engineering-baseline.md)。

## 10. 依赖、风险与回退

- 测试环境确定为单台远程服务器（服务与数据库同机），拓扑见[测试环境部署拓扑](test-environment-topology.md)。
- 本机未安装 PostgreSQL；集成测试通过 SSH 隧道连接远程真实 PostgreSQL 执行，不使用 mock 或 skip 冒充通过。
- 用户已为本机公钥授权，SSH 后续可免密自动化（`BatchMode=yes` 验证通过）。
- 远程服务器无免密 sudo，服务与数据库以 Docker 容器运行；这是测试环境手段，不是生产部署方案。
- 数据库迁移属于不可逆性较高的操作；测试库允许清理，开发库当前无业务数据。
- 应用回退是停止并删除 `metaweave` 容器；数据库回退需删卷重建（仅测试环境可接受）。
- 本任务没有生产数据备份对象，不执行生产恢复或回退。

### 10.1 真实数据库测试发现的问题

首次在真实 PostgreSQL 上运行集成测试即失败：

```text
read migration version: ERROR: column "version" does not exist (SQLSTATE 42703)
```

原因：goose v3 的历史表列名是 `version_id`，代码手写 SQL 用了 `version`。单元测试和编译都无法发现这类问题，只有真实数据库能暴露。

处理：`Migrate` 改用 `goose.GetDBVersionContext`，不再依赖历史表列名；测试断言改为只统计 `version_id > 0` 的行（goose 会写一条 `version_id = 0` 的基线行，这一点也在首轮断言错误中被发现）。

## 11. 审批、完成与限制

- 用户已通过“开始 S0-001”批准本任务开始。
- 独立评审：未完成。本任务只有开发者自审和自动化检查，因此只声明“本地与测试环境验证通过”，不声明生产就绪。
- 远端托管与 CI：仓库目前只有本地 Git，没有远端，因此没有远端 PR 和托管 CI；变更通过本地分支、提交前检查和合并记录留痕。
- 完成证据：见第 9 节测试结果、第 12 节命令记录和 Git 提交。
- 遗留：无 compose、无资源限制、无日志轮转、容器 root 与 host 网络等测试环境欠缺，已记入拓扑文档第 10 节。

## 12. 执行记录（2026-11-28）

```text
# 1. 远程库与角色（幂等脚本，秘密只落在服务器 0600 文件）
bash ~/metaweave/deploy/provision-postgres.sh
  → postgres:17 容器 127.0.0.1:5432，库 metaweave / metaweave_test

# 2. 真实数据库集成测试（本机经 SSH 隧道 55432 → 远程 5432）
go test -tags=integration -v -count=1 ./internal/adapter/postgres/
  → PASS  7.609s

# 3. 交叉编译并上传
make cross-build
scp bin/metaweave-linux-amd64 …:~/metaweave/service/metaweave

# 4. 显式迁移（迁移角色，非服务启动时）
docker run --rm --network host --env-file ~/metaweave/secrets/migrate.env \
  metaweave:test migrate
  → goose: successfully migrated database to version: 1

# 5. 部署与冒烟
bash ~/metaweave/deploy/deploy-service.sh
  → service ready
curl /healthz → 200 {"status":"ok"}
curl /readyz  → 200 {"status":"ready"}
docker stop -t 15 metaweave → ExitCode=0, OOMKilled=false
docker start metaweave; curl /readyz → 200

# 6. 权限边界
psql "$METAWEAVE_DATABASE_URL"(metaweave_app) -c "create table forbidden_probe(id int)"
  → ERROR: permission denied for schema public
```
