# 测试环境部署拓扑

> 文档编号：EXE-ENV-001　版本：v0.1.0　状态：草案　创建日期：2026-11-28
> 关联任务：[S0-001](S0-001-engineering-skeleton.md)

## 1. 决策

> 仓库已公开发布：本文中的 `<TEST_HOST>`、`<SSH_PORT>`、`<user>` 是占位符，真实值保存在本地密码管理器或私有运维笔记中，不写入仓库。需要执行命令时从本地配置读取，不要把它们填回文档。

用户确认：**所有服务与数据库部署在同一台远程测试服务器**（`<TEST_HOST>`，SSH 端口 `<SSH_PORT>`，用户 `<user>`），本机只用于写代码和构建。

理由：

- 一台机器即可复现“服务 + 数据库”完整链路，符合当前单人开发阶段的成本约束。
- 数据库与服务同机可使用本地回环或 Unix socket，不必向公网暴露 5432。
- 后续拆分数据库机器时，本拓扑仍是子集，迁移成本可控。

## 2. 已知代价

| 代价 | 影响 | 缓解 |
|---|---|---|
| 开发反馈变慢 | 每次验证需 SSH 传输或远程构建 | 本机构建 Linux 二进制后传输；不在远程反复 `go build` |
| 单机故障即全断 | 服务与数据库同时不可用 | 明确这是测试环境，不承担可用性承诺 |
| 资源竞争 | 数据库与服务争抢 CPU/内存 | 限制连接池、内存参数；记录容量基线 |
| 环境与生产不同 | 不能据此声称生产就绪 | 发布前仍需独立预发布与信创矩阵验证 |

## 3. 目标形态（已实施）

```text
本机（macOS, arm64）
  └── 编辑代码、gofmt/vet/test、交叉编译 linux 二进制
        │ ssh / scp（端口 <SSH_PORT>）
        ▼
测试服务器（<TEST_HOST>, Ubuntu 26.04.1, x86_64, 4 vCPU / 14 GiB）
  ├── 容器 metaweave-postgres（postgres:17, --restart unless-stopped）
  │     ├── 绑定 127.0.0.1:5432，卷 metaweave-pgdata
  │     ├── metaweave        开发/演示库
  │     └── metaweave_test   集成测试库（名称以 _test 结尾，可被测试清理）
  └── 容器 metaweave（scratch 镜像, --network host, --restart unless-stopped）
        └── 127.0.0.1:8080  /healthz /readyz
```

- PostgreSQL **不**监听 `0.0.0.0`，不开放公网端口。
- 服务默认只监听回环；公网访问通过 `BIND_ADDR=0.0.0.0` 显式开启（见 7.2），默认不开启。
- 公网入口目前**没有认证、没有 TLS**，仅供短期测试演示；长期方案须加反向代理、TLS 与身份认证。
- 本地运行集成测试时使用 SSH 本地端口转发（见第 6 节），仍连接真实 PostgreSQL。
- 选择容器而不是 systemd 的原因：服务器 `<user>` 无免密 sudo，无法安装系统单元；Docker 27 组权限已具备。这是测试环境的临时手段，**不是**生产部署方案。

## 4. 环境前置检查（登录后首先执行）

在写任何文件、停任何服务之前，必须先完成清点：

1. 操作系统、架构、内核、可用内存与磁盘。
2. 是否已有 PostgreSQL、Go、Docker；版本与安装方式。
3. 已存在的 systemd 服务、容器、监听端口。
4. 已存在的数据库、数据库用户和数据目录。
5. 现有定时任务与反向代理配置。

**清点结果未记录前，不做删除操作。**

### 4.1 2026-11-28 清点结果

| 项目 | 结果 |
|---|---|
| 操作系统 | Ubuntu 26.04.1 LTS，Linux 7.0.0-44-generic，x86_64 |
| 资源 | 4 vCPU，约 14 GiB 内存，`/` 剩余约 426 GB |
| Go / make / psql | 均未安装 |
| Docker | 29.1.3，`<user>` 属于 `docker` 组，可免 sudo；**无** compose 插件 |
| 既有容器 / 镜像 / 卷 | 无（`docker ps -a`、`docker images`、卷列表均为空） |
| 既有 MetaWeave 服务 | 无 systemd 单元、无二进制、无监听端口占用 |
| sudo | 需要交互密码，自动化流程不可用 |
| 清理动作 | **没有可确认属于本项目的残留，因此未删除任何对象** |

## 5. 已有部署的清理策略

用户要求“如果已经部署请帮我清理掉”，执行时必须遵循：

- 只清理**可确认为 MetaWeave 项目自身**的残留：本项目部署的服务单元、容器、二进制、专用数据库和数据目录。
- 删除前先列出对象、路径、端口、数据量和归属判断依据，并向用户确认。
- 不批量删除“看起来没用”的服务、数据库或目录。
- 不删除系统包管理器安装的 PostgreSQL 数据目录，除非确认其为本项目创建。
- 不清理其他项目的数据、日志、证书、密钥或用户账号。
- 任何 `rm -rf`、`DROP DATABASE` 前必须核对绝对路径与对象名，并保留可恢复备份（测试库除外，需确认名称以 `_test` 结尾）。

## 6. 本地连接远程测试数据库

```bash
ssh -N -L 55432:127.0.0.1:5432 -p <SSH_PORT> <user>@<TEST_HOST>
```

随后在本机（密码通过 0600 文件注入，不写入仓库）：

```bash
set -a && . /tmp/mw-test.env && set +a
export METAWEAVE_TEST_DATABASE_URL="$METAWEAVE_DATABASE_URL"
go test -tags=integration -v ./internal/adapter/postgres/
```

连接串中的密码只通过本地环境变量或 `~/.pgpass` 提供，不写入仓库、不进入日志。

## 7. 服务与环境部署方式

已实现的可重复脚本位于 `deploy/test-env/`：

| 脚本 | 作用 |
|---|---|
| `provision-postgres.sh` | 幂等创建卷、`metaweave-postgres` 容器、两个数据库、两个角色和 0600 秘密文件 |
| `update-from-git.sh` | **推荐入口**：从 GitHub 拉取 `main`，构建镜像、执行迁移并重建服务容器 |
| `deploy-service.sh` | 用当前目录 `Dockerfile` 构建镜像，重建 `metaweave` 容器并等待 `/readyz` |
| `Dockerfile`（仓库根目录） | 多阶段构建：`golang` 镜像内编译，运行阶段为 scratch，无 shell、无 libc |
| `deploy/test-env/Dockerfile` | 只拷贝预编译二进制的运行镜像，供无 Go 工具链的离线构建使用 |
| `metaweave.service` | systemd 单元，**当前未使用**，待具备 sudo 后启用 |

- 运行用户：容器内无额外用户；宿主侧操作由 `<user>` 完成，不使用 root 登录。
- 配置：`~/metaweave/secrets/{app,migrate,test}.env`（`0600`），由 `provision-postgres.sh` 生成，秘密不打印、不入库。
- 迁移：`docker run --rm --network host --env-file ~/metaweave/secrets/migrate.env metaweave:test migrate`，服务启动不会自动迁移。
- 进程管理：`--restart unless-stopped`；日志通过 `docker logs metaweave` 查看。
- 局限：`--network host` 与容器内 root 仅用于测试环境；没有资源限制、没有日志轮转、没有 systemd 级别的开机顺序保证。

### 7.1 代码管理与发布流程（Git 拉取）

服务器不保存手工拷贝的二进制，而是从 GitHub 拉取源码后在服务器上构建：

```text
本机：编辑 → 测试 → 推送到 GitHub（main）
                              │
服务器：bash deploy/test-env/update-from-git.sh
        ├── 首次 git clone 到 ~/metaweave/app，之后 fetch + reset --hard origin/main
        ├── docker build（仓库根 Dockerfile，多阶段构建）
        ├── docker run --rm ... migrate（迁移账号）
        └── deploy-service.sh 重建容器并等待 /readyz
```

- 更新只需一条命令：`BIND_ADDR=0.0.0.0 bash deploy/test-env/update-from-git.sh`（仓库已在 `~/metaweave/app` 时）。
- 服务器工作区视为只读镜像：不要在服务器上直接改代码，所有变更走本机 → GitHub → 服务器拉取。
- 密钥仍放在 `~/metaweave/secrets`（`0600`），**不进仓库**；`update-from-git.sh` 通过 `SECRET_DIR` 读取。
- 首次部署或换机时才需要 `provision-postgres.sh`；日常发布走 `update-from-git.sh` 即可。
- 服务器无法访问 Docker Hub 时的准备（只需一次）：
  ```bash
  # 1) 安装 Go 工具链（国内从 goproxy.cn 取 toolchain 包）
  curl -fL -o /tmp/go-tc.zip \
    https://goproxy.cn/golang.org/toolchain/@v/v0.0.1-go1.27.4.linux-amd64.zip
  unzip -q /tmp/go-tc.zip -d /tmp/gotc
  mv /tmp/gotc/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64 ~/.local/go1.27
  # 2) 之后用原生构建模式发布（跳过 golang 基础镜像）
  METAWEAVE_BUILD_MODE=native METAWEAVE_GO_BIN=$HOME/.local/go1.27/bin/go \
    BIND_ADDR=127.0.0.1 bash deploy/test-env/update-from-git.sh
  ```

### 7.2 公网访问

- 默认 `127.0.0.1:8080`；设置 `BIND_ADDR=0.0.0.0` 后服务监听所有网卡，需同时在云安全组/防火墙放行 `8080`。
- 开启前必须知悉：当前 API 尚未接入正式身份认证（IAM 见 DEF-001），公网暴露意味着任何能访问该端口的人都可以调用接口。
- 仅限短期测试演示。对外长期开放前，MUST 至少增加：反向代理 + TLS、IP 允许清单或认证网关、请求限流与日志审计。
- 浏览器演示入口：`/console` 验收控制台（安装记录、主从文档、公式、审批流都可直接操作），`/` 会重定向到它。
- 部署后必须执行 `deploy/test-env/grant-app-role.sh`：包安装会创建文档物理表，运行时角色需要 schema CREATE、表 REFERENCES 与 DML 权限，否则安装会报权限不足。
- API 的操作者通过请求头 `X-Actor-ID` 传入主体 UUID；缺失或非 UUID 时返回 400 `invalid_actor`。验收控制台首次打开会自动创建演示主体、演示角色并授权工作流动作。

### 7.3 HTTPS + Basic Auth 反向代理

推荐保持后端仅监听 `127.0.0.1:8080`，由 `deploy/test-env/deploy-proxy.sh` 启动 Nginx 容器对外提供 443：

```bash
# 服务器上执行；首次会生成密码、htpasswd 与自签名证书
bash deploy/test-env/deploy-proxy.sh

# 查看 Basic Auth 密码
cat ~/metaweave/secrets/proxy.password

# 有域名与证书后（证书放到 secrets/tls/{cert,key}.pem）：
DOMAIN=metaweave.example.com bash deploy/test-env/deploy-proxy.sh
# 无法从 Docker Hub 拉取 nginx 镜像时，先用阿里云镜像源构建本地镜像：
curl -fL -o /tmp/alpine-rootfs.tgz \
  https://mirrors.aliyun.com/alpine/v3.22/releases/x86_64/alpine-minirootfs-3.22.8-x86_64.tar.gz
docker import /tmp/alpine-rootfs.tgz alpine:local
docker build -t metaweave-nginx:local deploy/test-env/nginx
METAWEAVE_NGINX_IMAGE=metaweave-nginx:local bash deploy/test-env/deploy-proxy.sh

服务器 `ufw` 处于启用状态，云安全组也只放行了特定端口；启用代理前需要放行 80/443：

```bash
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
```

同时在阿里云安全组放行入方向 TCP 80/443。只放行这两个端口即可，8080 保持仅回环。
```

- 80 端口 301 跳转到 443；443 启用 TLS 1.2/1.3、Basic Auth，并反代到 `127.0.0.1:8080`。
- 未提供域名时生成自签名证书，浏览器会告警；正式对外应换受信任证书。
- 后端服务**不要**再设 `BIND_ADDR=0.0.0.0`，避免绕过代理直接暴露 8080。
- Basic Auth 只是临时门禁，不等于平台身份认证；接入 IAM（DEF-001）后应移除。

### 7.4 SSH 连接被重置时的排查

症状：`ping` 正常、10022 端口 TCP 可连，但 `ssh` 立即报
`kex_exchange_identification: read: Connection reset by peer`，且多个客户端同时出现。

常见原因是 fail2ban/sshguard 或云安全组按源 IP 临时封禁（短时间大量连接、认证失败或传输中断会触发）。
处理顺序：

1. 停止重试：每次失败都可能让封禁续期。
2. 通过云控制台 VNC/远程连接登录，执行：
   ```bash
   systemctl status ssh --no-pager
   sudo ss -ltnp | grep 10022
   sudo fail2ban-client status sshd 2>/dev/null || true
   sudo fail2ban-client set sshd unbanip <出口IP> 2>/dev/null || true
   ```
3. 仍无法恢复时重启实例（会清掉临时封禁与会话态），再验证 `ssh`。
4. 恢复后避免密集重试：批量操作合并成一条 SSH 命令，传输使用可断点续传的方式。

## 8. 数据库账号分离

| 账号 | 用途 | 权限 |
|---|---|---|
| `metaweave_migrate` | 执行迁移；集成测试 | 两个库 owner，可 DDL |
| `metaweave_app` | 运行服务 | `USAGE` on schema public + DML，**无建表权限** |

已验证：以 `metaweave_app` 执行 `CREATE TABLE` 返回 `ERROR: permission denied for schema public`。集成测试使用 `metaweave_migrate`，因为测试本身要建表和清理；不得让服务运行账号拥有建库、改 Schema 或超级用户权限。

### 7.5 指标与访问日志

服务在 `GET /metrics` 暴露 Prometheus 文本格式指标（ADR-028）：

- `metaweave_http_requests_total{method,route,status}`：请求计数，`route` 为路由模板；
- `metaweave_http_request_duration_seconds{method,route}`：延迟直方图；
- `metaweave_db_pool_conns{state}` / `metaweave_db_pool_max_conns`：连接池状态。

抓取应在服务器本机进行，避免经过公网代理：

```bash
curl -s http://127.0.0.1:8080/metrics | head
```

访问日志为 JSON 之外的 slog 文本，包含 `request_id`；调用方传入合法的 `X-Request-ID` 时会原样回显，便于与网关日志对齐。

### 7.6 备份与恢复演练

数据库逻辑备份与恢复演练见 [S5-002](S5-002-backup-restore-drill.md)：

```bash
bash ~/metaweave/app/deploy/test-env/backup.sh           # 备份到 ~/metaweave/backups/
bash ~/metaweave/app/deploy/test-env/restore.sh <dump>   # 恢复到临时库并校验后清理
```

备份文件与密钥同在 `~/metaweave/` 下，不进入 Git；恢复演练拒绝覆盖业务库。

每日备份调度与优雅停机验证见 [S5-003](S5-003-graceful-stop-and-backup-schedule.md)：

```bash
bash ~/metaweave/app/deploy/test-env/install-backup-cron.sh   # 每日 03:17 备份
bash ~/metaweave/app/deploy/test-env/verify-graceful-shutdown.sh
```

## 9. 验收与限制

本环境完成后可以声明：

- 在真实 PostgreSQL 17 上迁移、并发迁移、就绪检查通过。
- 服务可在 Linux 上启动、响应健康检查、优雅停止。

本环境**不能**支持以下声明：

- 生产就绪、高可用、信创兼容、性能容量达标。
- 独立安全评审通过。
- 仅单机验证过的数据备份恢复能力。

### 7.7 依赖故障演练

```bash
bash ~/metaweave/app/deploy/test-env/verify-dependency-failure.sh
```

按 S5-005 验证数据库停机、连接中断与恢复；演练期间 API 短暂不可用。

### 7.8 升级与回退

回退/升级演练见 [S5-006](S5-006-upgrade-rollback-drill.md)。回退时手工 pin 提交并复用
`update-from-git.sh` 的构建、迁移与启动步骤；升级回主线直接运行
`update-from-git.sh`。S5-006 结论：旧版本可在当前 Schema 上运行，回退不需要向下迁移。

### 7.9 告警检查

轻量告警每 2 分钟执行一次（`deploy/test-env/alert-check.sh`，由 `install-alert-cron.sh` 安装），
覆盖就绪探针、5xx 比例、平均延迟、连接池、磁盘与备份新鲜度；告警写 `~/metaweave/state/alerts/alert.log`，
可配置 `ALERT_WEBHOOK_URL` 外发。阈值与处置见 [S5-007](S5-007-alerting-and-runbook.md)。

### 7.10 监控仪表盘

Prometheus（127.0.0.1:19090）与 Grafana（127.0.0.1:3000）由
`deploy/test-env/monitoring/install-monitoring.sh` 幂等部署；Grafana 经 Nginx 以
`/grafana/` 子路径暴露（Basic Auth 继承）。仪表盘与告警规则自动供给，详见
[S5-008](S5-008-monitoring-dashboards.md)。管理员密码位于 `~/metaweave/secrets/grafana.admin.password`。

### 7.11 链路追踪

应用通过 OTLP/gRPC 导出 OpenTelemetry span：`METAWEAVE_OTEL_ENDPOINT=127.0.0.1:4317`
启用（留空关闭），`METAWEAVE_OTEL_INSECURE=true` 明文连接。Tempo（127.0.0.1:3200 查询、
4317/4318 接收）由同一安装脚本部署，Grafana 预置 `tempo` 数据源；详见
[S5-009](S5-009-tracing.md)。保留 24 小时、单实例、本地存储。

### 7.12 告警外发

Alertmanager（127.0.0.1:19093）由同一安装脚本部署，Prometheus 告警规则经其路由；
默认 null receiver（仅本机 UI/API 可见），安装时传入 `ALERT_WEBHOOK_URL` 即外发，
含恢复通知与 critical 抑制 warning。详见 [S5-010](S5-010-alertmanager.md)。


## 10. 待补充

- 二进制校验和与部署时间（发布流水线建立后自动记录）。
- 资源上限（容器 `--memory`/`--cpus`）与日志轮转策略。
- 具备 sudo 后切换到 systemd 单元并停用容器，或正式采用容器化部署并补 compose。
- 备份恢复演练（已完成：见 [S5-002](S5-002-backup-restore-drill.md)）；每日调度与优雅停机已验证（[S5-003](S5-003-graceful-stop-and-backup-schedule.md)）；依赖故障演练已通过（[S5-005](S5-005-dependency-failure-drill.md)）；异地与加密待补。
