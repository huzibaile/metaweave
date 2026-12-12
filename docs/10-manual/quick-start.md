# 快速上手

> 目标：用最短路径把平台跑起来，并跑通"安装样板包 → 录入主从单据 → 走审批流"的完整业务闭环。

## 1. 选择入口

| 入口 | 适用场景 | 说明 |
|---|---|---|
| 测试环境 | 只想体验 | 由部署方提供地址与 Basic Auth 账号；控制台在 `/console` |
| 本机运行 | 开发/联调 | 需要 Go 1.27+ 与 PostgreSQL 17（或兼容版本） |
| 离线安装包 | 内网/信创目标机 | 按 `deploy/offline-install.sh` 与发布包说明操作，见运维规范 |

下文以本机运行为例；测试环境只需跳过第 2 步，直接访问 `/console`。

## 2. 本机启动（约 3 分钟）

```bash
# 1) 准备空数据库
createdb metaweave
export METAWEAVE_DATABASE_URL='postgres://localhost/metaweave?sslmode=disable'

# 2) 构建并执行迁移，然后启动
make build
bin/metaweave migrate
bin/metaweave serve
```

服务默认监听 `127.0.0.1:8080`（可用 `METAWEAVE_HTTP_ADDR` 修改）。确认就绪：

```bash
curl -s http://127.0.0.1:8080/readyz
# {"status":"ready", ...}
```

常用环境变量：

| 变量 | 默认 | 说明 |
|---|---|---|
| `METAWEAVE_DATABASE_URL` | 必填 | PostgreSQL 连接串 |
| `METAWEAVE_HTTP_ADDR` | `127.0.0.1:8080` | 监听地址 |
| `METAWEAVE_LOG_LEVEL` | `info` | `debug`/`info`/`warn`/`error` |
| `METAWEAVE_ACTION_TIMEOUT` | `10s` | 动作执行超时（1s–1m） |
| `METAWEAVE_OTEL_ENDPOINT` | 空 | OTLP/gRPC 追踪端点；留空关闭追踪 |

> 身份说明：应用读取 `X-Actor-ID` 作为操作者；对外暴露时由前置反向代理做 Basic Auth 等认证并注入该头（测试环境即此形态），不要在没有外层认证的情况下直接暴露服务。

完整清单见 `.env.example` 与 `internal/platform/config/config.go`。

## 3. 安装第一个应用包

平台不内置业务表；先安装样板包（采购申请）：

```bash
curl -sS -X POST http://127.0.0.1:8080/api/v1/packages/install \
  -H 'Content-Type: application/json' \
  -H 'X-Actor-ID: operator' \
  --data @samples/purchase-request/package.json
```

返回安装日志记录（`outcome: success`）。维修工单样板同理：

```bash
curl -sS -X POST http://127.0.0.1:8080/api/v1/packages/install \
  -H 'Content-Type: application/json' \
  -H 'X-Actor-ID: operator' \
  --data @samples/repair-ticket/package.json
```

## 4. 在浏览器里跑通（推荐）

打开 `http://127.0.0.1:8080/console`，按提示操作即可：

1. 页面顶部显示"服务就绪"，并自动创建演示主体/角色（首次约 1 秒）
2. 板块 1 点"加载包列表"，能看到刚安装的 `purchase` 记录；点"加载 purchase_request 结构"
3. 板块 2 填主表字段、增删明细行，点"创建申请"——合计金额/税额由公式自动计算
4. 点"提交审批"，再点"启动审批流"；状态为 `submitted` 时"批准/驳回"可用
5. 点"批准"或"驳回"，点"查看流转历史"核对状态轨迹

逐按钮说明见 [控制台操作手册](console.md)。

## 5. 用 API 跑同一流程

```bash
BASE=http://127.0.0.1:8080/api/v1

# 1) 创建一个操作者（返回 UUID）
ACTOR=$(curl -sS -X POST $BASE/principals -H 'Content-Type: application/json' \
  -d '{"kind":"user","name":"张三"}' | python3 -c 'import json,sys;print(json.load(sys.stdin)["id"])')

# 2) 创建角色并分配给操作者
ROLE=$(curl -sS -X POST $BASE/roles -H 'Content-Type: application/json' \
  -H "X-Actor-ID: $ACTOR" -d '{"name":"采购审批人"}' | python3 -c 'import json,sys;print(json.load(sys.stdin)["id"])')
curl -sS -X POST $BASE/role-assignments -H 'Content-Type: application/json' \
  -H "X-Actor-ID: $ACTOR" -d "{\"principalId\":\"$ACTOR\",\"roleId\":\"$ROLE\"}" >/dev/null

# 3) 查结构，拿 resourceId 与工作流定义
curl -sS "$BASE/schema/purchase/purchase_request"
curl -sS "$BASE/workflows?resourceId=<RESOURCE_ID>"

# 4) 创建主从单据
curl -sS -X POST $BASE/data/purchase/purchase_request \
  -H 'Content-Type: application/json' -H "X-Actor-ID: $ACTOR" \
  -d '{"data":{"title":"办公用品","department":"IT","requester":"张三","lines":[{"item_name":"A4 纸","qty":10,"unit_price":25.5,"tax_rate":0.13}]}}'

# 5) 提交、启动审批流、批准
curl -sS -X POST $BASE/data/purchase/purchase_request/<DOC_ID>/submit \
  -H 'Content-Type: application/json' -H "X-Actor-ID: $ACTOR" -d '{"version":1}'
curl -sS -X POST $BASE/workflows/<WORKFLOW_ID>/instances \
  -H 'Content-Type: application/json' -H "X-Actor-ID: $ACTOR" -d '{"documentId":"<DOC_ID>"}'
curl -sS -X POST $BASE/workflows/instances/<INSTANCE_ID>/transitions \
  -H 'Content-Type: application/json' -H "X-Actor-ID: $ACTOR" -d '{"action":"approve"}'
```

> 提示：审批迁移需要角色授权。控制台会自动补授权；手工调用时用
> `POST /api/v1/grants`（`roleId`、`resourceId`、`action`、`effect: "allow"`）为角色放行对应迁移动作。

## 6. 常见问题

| 现象 | 原因与处理 |
|---|---|
| `readyz` 返回非 ready | 数据库不可达或迁移未执行；看日志中的 `database` 错误 |
| 安装包报 `conflict`/`dependency` | 同名包已存在或依赖未满足；先查 `GET /packages/{ns}/installations` |
| 创建文档 404 | 包未安装或命名空间/资源名拼错 |
| 审批迁移 403 | 操作者没有对应迁移动作授权；补 `POST /grants` |
| 提交/更新 409 | 版本冲突；重新加载文档拿到最新 `version` 再提交 |
| `X-Actor-ID` 报非法 | 工作流接口要求主体 UUID；先通过 `POST /principals` 创建 |
| 控制台一直"初始化失败" | 检查 `/principals`、`/roles` 是否可达；认证网关是否放行了写请求 |

## 7. 下一步

- 完整按钮说明与界面机制：[控制台操作手册](console.md)
- 采购/维修样板的字段、种子与边界：[采购 README](../samples/purchase-request/README.md)、[维修 README](../samples/repair-ticket/README.md)
- 部署到测试/生产：运维规范与 S5-004 离线制品说明
