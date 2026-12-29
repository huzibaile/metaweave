# S9-002 Web 前端与元数据驱动 UI 实施记录

> 文档编号：S9-002　版本：v1.3.0　状态：已完成　完成日期：2026-12-18
> 关联需求：[REQ-WEB-001](../01-产品/Web前端与元数据驱动UI.md)（WEB-001～WEB-006）　关联 ADR：[ADR-053](../02-架构/决策记录/ADR-053-前端技术栈.md)、[ADR-054](../02-架构/决策记录/ADR-054-UI-Schema契约扩展与列表布局.md)、[ADR-052](../02-架构/决策记录/ADR-052-项目文档多版本管理.md)

## 1. 目标与范围

把平台已有的元数据驱动后端（UI Schema、通用 CRUD、受控动作、DMS、工作流、公式）交付为可用的浏览器工作台，并把前端质量门禁并入 `make check` 与 CI。本期交付 REQ-WEB-001 的 7 项工作：

- WEB-001 前端工程基线：`web/`（Vue 3 + TypeScript + Vite + Pinia + Vue Router + Element Plus）、Go `embed` 内嵌、质量门禁；
- WEB-002 v1 预签发令牌登录：运维 CLI `metaweave token issue` 与登录页；
- WEB-003 元数据驱动列表/表单渲染器：UI Schema 契约扩展（[ADR-054](../02-架构/决策记录/ADR-054-UI-Schema契约扩展与列表布局.md)）；
- WEB-004 DMS 业务界面：空间树、文档区、版本与锁流转、模板中心；
- WEB-005 任务箱界面：待处理任务、升级标记、关联文档跳转；
- WEB-006 前端公式求值器：TS 端口 + 共享 golden（Go 与 TS 双方执行）。

不在本期：正式账号/口令/OIDC 登录页（DEF-053）、可视化设计器与流程设计器（DEF-034）、全文检索/在线预览（DEF-050）、真实用户验收与信创浏览器矩阵取证。2026-12-18 追加：DEF-053 本地账号口令登录已由 [S9-003](S9-003-本地账号与登录会话.md) 交付（登录页增加用户名/口令表单，预签发令牌入口保留）；DEF-034 已由 [S9-004](S9-004-设计工作台.md) 交付（可视化设计工作台、自动保存、多人协作）。2026-12-19 追加：真实后端自动验收走查与 10 张截图见 [S9-005](S9-005-真实用户验收走查记录.md)；真人签收与信创实机取证仍待补。

## 2. 目录与构建

```
web/                          Vue 3 + TS 前端源码（独立 package.json，npm ci 可复现）
  src/api/                    HTTP 客户端（统一注入 Bearer / Idempotency-Key）、响应类型
  src/formula/                TS 公式词法/语法/求值器 + 单测 + golden 单测
  src/components/             FieldControl（类型→控件映射）、ReferenceSelect
  src/composables/            useFieldPermissions（字段级权限）、useFormulaPreview
  src/stores/                 auth（仅内存会话）、schema（UI Schema 缓存）、dmsPermissions
  src/views/                  Home / Login / ResourceList / ResourceForm / Dms / DmsDocument / TemplateCenter / TaskInbox
  src/styles/main.css         全站样式
  e2e/                        Playwright 浏览器流程用例（page.route mock API）
  scripts/sync-embed.mjs      把 dist 同步到 Go embed 目录
internal/adapter/httpapi/webui/   //go:embed dist，SPA 处理器（静态资源 + history 回退 + CSP）
tests/golden/formula-golden.json  Go 与 TS 共用的 84 条 golden cases
```

- `vite.config.ts`：`base: '/app/'`，`@` → `src`；开发代理 `/api` → `METAWEAVE_API_ORIGIN`（默认 `http://127.0.0.1:8080`）。
- `internal/adapter/httpapi/handler.go`：`/app/` 同源挂载新 SPA（`http.StripPrefix("/app/", webui.Handler())`）；根路径 `/` 302 到 `/app/`。既有 `/console`、`/dms` 演示页保留。
- `webui.Handler()`：命中嵌入文件直接返回（`assets/` 长期不可变缓存、`index.html` no-cache），其余路径回退 `index.html`；设置 `X-Content-Type-Options`、`Referrer-Policy`、CSP（`default-src 'self'`；`style-src` 允许内联以兼容 Element Plus 行内样式）。
- 构建产物 `internal/adapter/httpapi/webui/dist` 随仓库提交，`go build` 无需 Node；`make web-build`（`npm run build:embed`）重新生成。CI 用 `git diff --exit-code -- internal/adapter/httpapi/webui/dist` 防止产物与源码漂移。
- 构建期 `web/go.mod` 把 npm 依赖目录隔离出 `go test ./...` 的包扫描。

### 质量门禁

`make check` 追加 `web-check`：`web-type-check`（`vue-tsc --noEmit`）→ `web-lint`（ESLint）→ `web-test`（Vitest，2 文件 94 用例，含共享 golden）→ `web-build`（`vue-tsc` + Vite build + `sync-embed`）。`make web-e2e` 运行 Playwright（默认先构建，随后 `vite preview --port 4173` + 浏览器内 mock）；CI 在构建/产物校验后追加 `make web-e2e` 步骤。`.gitignore` 忽略 node_modules、dist、测试产物（仓库提交的 embed dist 例外）。

## 3. HTTP 消费面

- 认证：登录用 `GET /api/v1/me` 校验候选令牌 → 存 Pinia 内存；`apiRequest` 统一带 `Authorization: Bearer`；任意 401 清空会话并跳 `/app/login?redirect=...`；403 展示稳定「无权…」提示不重试；令牌只写请求头，不写 `localStorage`/`sessionStorage`。
- 资源：`GET /schemas`、`GET /schema/{ns}/{resource}`、`GET/POST /data/{ns}/{res}`、`GET/PUT/DELETE /data/{ns}/{res}/{id}`；列表 `limit/offset/sort/status/deleted/filter.<字段>` 来自 UI Schema 的 `list`。创建/更新每次尝试携带 `Idempotency-Key`（表单内容变化时重置，重试复用同一键）。`PUT` 带 `version` 乐观锁。
- 权限：`GET /decisions?principalId=&resourceId=&action=` 逐权限点判定；DMS 四个权限点 `dms.read/dms.write/dms.finalize/dms.admin`，字段级 `readPermission/writePermission` 逐项判定，未确认前按拒绝处理。前端权限仅控制显隐/可操作，服务端仍独立裁决。
- DMS：`/dms/tree`（节点 CRUD）、`/dms/documents`（列表/新建/详情/重命名/删除）、`/dms/documents/{id}/versions`（列表、multipart 上传）、`/versions/{n}/rollback`、`/lock`、`/unlock`（可 force）、`/finalize`、`/reopen`、`/dms/templates` 及版本。
- 工作流：`GET /workflows?resourceId=`、`POST /workflows/instances/{id}/transitions`、`GET /workflows/instances/{id}`、`GET .../history`、`GET /workflow-tasks`（`{items}`）。
- 动作：`GET /actions?resourceId=`、`POST /actions/{name}/execute`（前端只暴露「动作」定义读取/执行 API，本期界面未做动作面板）。

## 4. 功能实现要点

### 4.1 元数据驱动渲染器（WEB-003）

- `ResourceListView`：标题/说明/列/筛选项/默认排序/每页条数全部来自 `UISchema`（[ADR-054](../02-架构/决策记录/ADR-054-UI-Schema契约扩展与列表布局.md)）；支持列排序、筛选、分页、刷新、新建、行「查看/删除」；403 呈现「无权访问该资源」；对 route 参数变化立即重新初始化。
- `ResourceFormView`：新建/编辑共用；按 `fields[].type` 映射控件（string/text/integer/decimal/boolean/date/datetime/reference 等）；`required` 前端校验（服务端仍校验）；`defaultValue` 初始化；`deprecated` 不展示/不提交；`referenceResourceId` → `ReferenceSelect` 从目标资源列表加载候选；`readPermission/writePermission` → `useFieldPermissions` 调 `/decisions`；公式字段只读并用 `useFormulaPreview` 求值预览。
- 视图内无 DMS 或具体资源名特判：E2E 用虚构资源 `e2e_inspection/inspection_order` 走通列表→筛选→创建→详情。

### 4.2 DMS 界面（WEB-004）

- `DmsView`：左侧空间树（`el-tree`，默认展开）加载 `GET /dms/tree`；按 `dms.write` 显示新建空间/子节点，`dms.admin` 显示删除；右侧按选中节点加载 `GET /dms/documents?nodeId=`，每行补最新版本上传者，支持文档类型/流程状态/锁状态/更新人前端筛选；新建文档对话框可选模板；顶部「模板中心」入口。
- `DmsDocumentView`：文档头（标题/类型/当前版本/状态/锁定信息）、「下载当前版本」、重命名、上传新版本（multipart：file/label/comment/baseVersion，支持拖放/选择文件）、版本历史表（版本号、标签、说明、文件、SHA-256、上传者、时间，下载/回滚）、回滚（原因必填）、检出/续期检出/释放检出/强制解锁（admin）、定稿/取消定稿（finalize/admin，理由必填）、复制为新文档（读取当前版本字节后新建文档并上传 v1）。按钮按 `dms.read/write/finalize/admin` 与锁定/状态条件启用。
- `TemplateCenterView`：模板列表与版本历史、创建模板、上传新版本、下载模板版本。
- 旧的 `/dms` 演示页保留不动。

### 4.3 任务箱（WEB-005）

`TaskInboxView` 调用 `GET /workflow-tasks` → `{items}` 列表，展示状态、所属资源（读 `GET /workflows?resourceId=` 定义取名）、关联文档链接（Schema 已发布时跳资源详情）、所需权限点、到期/升级（有 `escalatedAt` 显示「已升级 · 时间」、`dueAt` 过期显示「已超时」）、创建时间；「处理」对话框可执行流转并查看历史。空态与权限错误有稳定文案。未引入通知/推送（符合需求非目标）。

### 4.4 公式求值器与双端 golden（WEB-006）

- `web/src/formula/{values,lexer,parser,eval,index}.ts` 是 Go `internal/domain/formula` 的 TS 端口：精确十进制（大整数/有理数）、null 三值逻辑、条件/比较/算术/字符串函数、日期时间函数、聚合函数、错误类别与资源上限（AST 节点数等）与 Go 侧保持一致；不在浏览器计算服务端聚合（依赖集合上下文时给出原因，最终值以服务端为准）。
- `tests/golden/formula-golden.json`：`version=1`，固定 `now=2026-12-13T08:00:00Z`，84 条用例（70 条成功：decimal 22、bool 13、string 13、int 12、datetime 6、null 4；14 条错误用例断言错误子串；10 条带集合上下文）。Go 侧 `internal/domain/formula/golden_test.go`（`TestGoldenFormulaCases`）与 TS 侧 `web/src/formula/golden.test.ts` 读取同一文件逐条断言，任一端不一致 CI 失败。
- 仅改其中一端语义会直接导致另一端的 golden 失败（接受标准 AC-05 的阻断机制）。

## 5. 验证证据

| 命令 | 结果（2026-12-17） |
|---|---|
| `make check` | 通过：fmt-check、vet、comment-check、link-check、go test ./...、race、build、web-check（type-check、lint、Vitest 94 passed、build+sync embed）、`go build ./...` |
| `make web-e2e` | 4 passed：auth（未登录跳登录、坏令牌提示、登录后进工作台、令牌不落 Web Storage）、generic（UI Schema 驱动列表/筛选/创建 + Idempotency-Key）、dms（树→文档→详情+版本历史/检出/定稿入口）、tasks（升级标记+关联文档链接） |
| 共享 golden | Go `TestGoldenFormulaCases` 与 TS `golden.test.ts` 均通过（84 cases） |
| Go 新增单测 | `cmd/metaweave/token_test.go`（参数校验、aud/iss/exp、审计调用）、`internal/domain/formula/golden_test.go`、metadata UI Schema 扩展、action `List` 等 |

本地运行需要 Go 1.27.x 与 Node 24（`npm --prefix web ci`）。E2E 默认不依赖后端/数据库（页面内 mock `/api/v1`），也可用 `METAWEAVE_WEB_URL` 指向真实服务运行（需要已发布资源与种子数据）。

### 5.1 真实后端 E2E（2026-12-18 追加）

`make web-e2e-real`（`web/e2e-real/run.sh`）一键重建专用测试库 schema → `migrate` → 启动真实 Go 服务（JWT + `METAWEAVE_DMS_ENFORCE_PERMISSIONS=true`）→ `seed.mjs` 造真实数据 → Playwright（`web/playwright.real.config.ts`，不拦截任何 API）→ 停服。

| 文件 | 覆盖 |
|---|---|
| `web/e2e-real/auth.real.spec.ts` | 未登录跳转、坏令牌被后端 401、正确令牌进入工作台并退出、令牌不落 Web Storage；`/me` 为服务端主体；无令牌 401 |
| `web/e2e-real/generic.real.spec.ts` | 已发布 schema → 列表/筛选 → 新建记录落库（Idempotency-Key）→ 编辑（version=2）→ 列表可见 |
| `web/e2e-real/dms.real.spec.ts` | 空间树 → 文档详情 → 检出（真实锁）→ 上传 v3 → 上传者不可定稿（四眼复核）→ 换复核人登录定稿 → API 校验 `currentVersion=3`、`state=finalized`、`finalizedBy=复核人` |
| `web/e2e-real/tasks.real.spec.ts` | 真实待办 → 关联文档 → 处理台 → `approve` 流转 → 待办消失、实例 `approved` |
| `web/e2e-real/account.real.spec.ts` | 本地账号口令登录（S9-003）→ 登出后旧令牌 401；错口令 4 次提示、第 5 次锁定 → `account unlock` 恢复；预签发令牌入口仍可用；匿名 `/me` 401 |

结果（2026-12-18）：**6 passed**；追加 S9-003 账号用例后 **10 passed**。真实联调发现并修复两处此前 mock 未覆盖的问题：

- **DMS 授权资源键缺陷**：`mw_grant.resource_id` 为 UUID 外键，而 DMS 权限判定使用子系统键 `dms`；`/decisions?resourceId=dms` 500，`METAWEAVE_DMS_ENFORCE_PERMISSIONS=true` 下所有 DMS 判定失败。迁移 `migrations/000030_grant_resource_key_text.sql` 把 `resource_id` 改为 `TEXT`（metadata 资源仍为 UUID 文本），`seed.mjs` 给角色授予 `dms.read/write/finalize/admin`；修复后四个判定均 `allowed:true`。
- **DMS 定稿四眼复核**：真实服务要求定稿人 ≠ 当前版本上传者（原 mock 用例直接定稿掩盖了它）。真实用例改为两个真实主体（验收用户 + 复核人）：上传者看到禁用「定稿」与提示后退出，复核人登录完成定稿。

### 5.2 浏览器矩阵（2026-12-18 追加）

- 配置：`web/playwright.matrix.config.ts`（chromium/firefox/webkit 三个 project，同一套 mock E2E）；mock 与真实 E2E 的 `playwright*.config.ts` 均支持 `PLAYWRIGHT_BROWSER=chromium|firefox|webkit`（改走 Playwright 自带内核，不再用系统 Chrome）与 `PLAYWRIGHT_EXECUTABLE_PATH`（指向国产 Chromium 内核浏览器可执行文件，信创环境用）。
- 本机结果：mock E2E 三内核各 4/4；真实后端 E2E 三内核各 6/6（`PLAYWRIGHT_BROWSER=chromium|firefox|webkit make web-e2e-real`）。加上此前系统 Chrome 的 mock 4/4 与真实 6/6。
- 说明：Firefox 在 workspace-write 沙箱下报 `Could not find profile folder`（profile 目录访问被沙箱拦截），宽文件访问下重跑通过；普通开发机无此限制。
- **仍未取证**：信创操作系统（统信 UOS/麒麟等）+ 信创 Chromium 内核浏览器（奇安信/360 等）在 macOS 开发机上无法安装。测试环境执行步骤：`npm ci && npm run build` → `PLAYWRIGHT_BROWSER=chromium PLAYWRIGHT_EXECUTABLE_PATH=<浏览器可执行文件> npx playwright test`（mock）与同环境变量的 `bash web/e2e-real/run.sh`（真实后端）；记录浏览器版本、OS 版本与通过截图，回填本节。

## 6. 已知边界与遗留

- **真实用户签收与信创浏览器矩阵取证待补**：真实后端 E2E 已覆盖（见 §5.1；2026-12-19 共 12 条，另有默认不纳入的 `acceptance.real.spec.ts` 验收走查 1 条），Chromium/Firefox/WebKit 三内核已通过（见 §5.2），自动验收走查与逐屏截图见 [S9-005](S9-005-真实用户验收走查记录.md)；但真人签收尚未完成，信创环境尚未实机取证。
- **OIDC 登录跳转**未实现独立登录页；正式本地账号体系已由 [S9-003](S9-003-本地账号与登录会话.md) 交付（DEF-053 关闭，2026-12-18），预签发令牌保留。
- **动作 UI**：API 客户端具备 `listActions/executeAction`，但本期未提供通用动作面板；受控动作仍可经 API 使用。
- **DMS 界面权限点**按 `dms.*` 四级判定，文档级/组织范围等更细粒度由服务端独立拦截；界面按钮禁用态以 `dms.*` + 锁状态为准。
- **可视化设计器、流程设计器、草稿自动保存**已于 2026-12-18/19 由 [S9-004](S9-004-设计工作台.md) 交付；DEF-034 仍余多人实时协作编辑（CRDT/OT）/离线合并与设计器专用角色矩阵暂缓。
- 前端只有公式部分单测（94 用例）；渲染器/界面主要靠 4 条 E2E 与 `vue-tsc` 类型检查覆盖，尚无组件级单测。

## 7. 变更记录

| 日期 | 变更 |
|---|---|
| 2026-12-17 | 初版：交付 WEB-001～WEB-006；新增 ADR-054；更新需求追踪矩阵与暂缓工作登记册（DEF-021 关闭前端部分）。 |
| 2026-12-18 | v1.1.0：新增真实后端 E2E（`make web-e2e-real`，6 passed）；修复 DMS 授权资源键缺陷（迁移 000030）并覆盖四眼复核真实流程。 |
| 2026-12-18 | v1.2.0：新增跨浏览器矩阵（chromium/firefox/webkit，mock 4/4 与真实 6/6），`PLAYWRIGHT_BROWSER`/`PLAYWRIGHT_EXECUTABLE_PATH` 支持信创浏览器补证。 |
| 2026-12-18 | v1.3.0：S9-003 交付 DEF-053 本地账号口令登录；真实后端 E2E 追加 `account.real.spec.ts` 4 条，共 10 passed。 |
