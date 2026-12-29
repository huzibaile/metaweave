# 真实后端 E2E（web/e2e-real）

与 `web/e2e/`（浏览器内 `page.route` mock API）互补：这里的用例**不拦截任何 API**，全部打到真实
Go 服务 + PostgreSQL + 本地 DMS 对象目录，走 JWT 鉴权与 `METAWEAVE_DMS_ENFORCE_PERMISSIONS=true` 的 DMS 权限判定。

## 一键运行

```bash
make web-e2e-real
```

等价于 `bash web/e2e-real/run.sh`，步骤：

1. 对 `METAWEAVE_E2E_DB_URL` 指向的库执行 `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`（**只允许专用测试库**）；
2. `go build` 并 `metaweave migrate`（含 `000030` 授权资源键放宽为文本、`000031` 本地账号与会话、`000032` 设计草稿）；
3. 启动真实服务：JWT 模式、DMS 权限强制、独立 blob 目录；
4. `node web/e2e-real/seed.mjs` 造数据：两个真实主体（验收用户 + 复核人）、`e2e_operator` / `e2e_operator_lock`
   本地账号（`metaweave account create`，口令走 stdin）、角色与授权（含 `dms.*`、`design.manage` 与流程所需的
   `document.*`）、已发布元数据包 `e2e_inspection/inspection_order`、两条记录、DMS 空间/项目/文档/两版、
   工作流定义与待办实例；
5. `npx playwright test -c playwright.real.config.ts`；
6. 停掉服务（脚本内 trap）。

## 环境变量（默认值指向本机 .tools 里的 PostgreSQL 19 测试库）

| 变量 | 默认 | 说明 |
|---|---|---|
| `METAWEAVE_E2E_ADMIN_URL` | `postgresql://metaweave:metaweave@127.0.0.1:55432/postgres?sslmode=disable` | 管理连接（预留） |
| `METAWEAVE_E2E_DB_URL` | `postgresql://metaweave:metaweave@127.0.0.1:55432/metaweave_web_e2e?sslmode=disable` | 被重置的专用测试库 |
| `METAWEAVE_E2E_BASE_URL` | `http://127.0.0.1:18080` | 真实服务监听地址 |
| `METAWEAVE_AUTH_JWT_SECRET` | 本地固定测试密钥 | ≥32 字节 |
| `METAWEAVE_AUTH_JWT_ISSUER` | `metaweave` | |
| `PSQL` | PATH 中的 psql，否则 `.tools/postgresql-*/bin/psql` | 需要 PostgreSQL 客户端 |

状态文件写到 `.tmp/web-e2e-seed-state.json`（`METAWEAVE_E2E_STATE_FILE`），服务日志写到 `.tmp/web-e2e-server.log`。

## 用例

| 文件 | 覆盖 |
|---|---|
| `auth.real.spec.ts` | 未登录跳转、坏令牌被后端 401、正确令牌进入工作台并退出、令牌不落 Web Storage；`/me`；无令牌 401 |
| `account.real.spec.ts` | 本地账号用户名口令登录与登出吊销；错口令提示与连续失败锁定（`metaweave account unlock` 恢复）；预签发令牌入口仍可用；匿名 `/me` 401 |
| `generic.real.spec.ts` | 已发布 schema → 列表/筛选 → 新建记录落库（Idempotency-Key）→ 编辑记录（version=2）→ 列表可见 |
| `dms.real.spec.ts` | 空间树 → 文档详情 → 检出（真实锁）→ 上传 v3 → 四眼复核（上传者不可定稿，「定稿」禁用）→ 换复核人登录定稿 → 真实 API 校验版本 3、`state=finalized`、`finalizedBy=复核人` |
| `tasks.real.spec.ts` | 真实待办可见 → 关联文档链接 → 处理台 → `approve` 流转 → 待办消失、实例 `approved` |
| `design.real.spec.ts` | 可视化新建元数据设计（包/资源/3 字段含公式 `qty * 2`）→ 保存 → 另一用户只读（租约拦截）→ 发布 → 真实 `/schema` 可查；流程设计 JSON 非法被拦 → 修正 → 保存 → 发布注册（2 状态、1 流转） |

## 本轮真实联调发现并修复的缺陷

- `mw_grant.resource_id` 原为 UUID 外键指向 `mw_resource`，而 DMS 判定使用子系统键 `dms`；
  权限服务以 `resource_id = 'dms'` 查询时 PostgreSQL 报类型错，`/decisions` 500，DMS 强制权限下所有 DMS 动作失败。
  修复：迁移 `000030_grant_resource_key_text.sql` 把 `resource_id` 改为 `TEXT`（metadata 资源仍存 UUID 文本），
  seed 为角色授予 `dms.read/write/finalize/admin`。
- 真实 DMS 定稿有**四眼复核**约束（定稿人必须是当前版本上传者以外的成员），原 mock 用例未覆盖；
  真实用例创建第二个主体「E2E 复核人」，由上传者先验证按钮禁用与提示，再切换复核人完成定稿。
- DEF-034 联调：元数据注册/发布响应为 Go 结构体的 PascalCase 字段（无 json tag），前端发布编排直接读取
  `id/version` 等得到 undefined 导致发布报 `packageId is required`。修复：`web/src/api/normalize.ts`
  在 API 层归一化为 camelCase（同时兼容 camelCase 输入）；流程注册响应本身已是 camelCase。

当前用例数：12 条（2026-12-18：原 6 条 + 账号 4 条 + 设计 2 条）。
