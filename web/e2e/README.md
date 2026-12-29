# Web E2E（Playwright）

## 默认运行方式：浏览器内 mock API

```bash
cd web
npm run build                       # 生成 dist 供 vite preview 托管
npx playwright test                 # 自动拉起 vite preview --port 4173
```

`playwright.config.ts` 的 `webServer` 会执行 `npm run preview -- --port 4173 --strictPort`，
测试在页面里用 `page.route('**/api/v1/**')` 模拟后端响应。**不需要数据库、Go 服务或种子数据**，
因此可以在 CI 与空环境里稳定运行。覆盖范围：

| 用例 | 需求 | 断言要点 |
|---|---|---|
| `auth.spec.ts` | WEB-002 | 未登录跳登录页；错误令牌稳定提示；登录后进入工作台；令牌不写 localStorage/sessionStorage |
| `generic.spec.ts` | WEB-003 / AC-04 | 非 DMS 资源的 UI Schema 驱动列表与表单：列/筛选/排序/分页参数来自 Schema；创建请求携带 `Idempotency-Key` |
| `dms.spec.ts` | WEB-004 | 空间树 → 节点文档列表 → 文档详情：版本历史、上传入口、检出与定稿入口按权限显示 |
| `tasks.spec.ts` | WEB-005 | 待办行、超时升级标记、关联文档链接 |

默认使用系统 Chrome（`PLAYWRIGHT_CHANNEL=chrome`），不额外下载浏览器；如需其它通道可覆盖该变量。

## 浏览器矩阵

`playwright.matrix.config.ts` 用 Playwright 自带内核跑同一套 mock E2E：

```bash
PLAYWRIGHT_BROWSERS_PATH=../.tools/ms-playwright npx playwright install chromium firefox webkit
PLAYWRIGHT_BROWSERS_PATH=../.tools/ms-playwright npx playwright test -c playwright.matrix.config.ts
```

也可用环境变量逐个切换（mock 与 `playwright.real.config.ts` 都支持）：

- `PLAYWRIGHT_BROWSER=chromium|firefox|webkit`：Playwright 自带内核（不再用系统 Chrome）；
- `PLAYWRIGHT_EXECUTABLE_PATH=/path/to/browser`：国产 Chromium 内核浏览器（信创）可执行文件，配合 `PLAYWRIGHT_BROWSER=chromium` 使用。

2026-12-19 本机结果：chromium/firefox/webkit 各 4/4（mock）；真实后端 E2E（`web/e2e-real/`，12 条）也分别
chromium 12/12、firefox 12/12、webkit 12/12。
Firefox 在 workspace-write 沙箱下会报 "Could not find profile folder"（profile 目录被沙箱拦截），本机用更宽文件访问重跑通过。
信创 OS + 信创 Chromium 浏览器需在测试环境按同一命令补取证。

## 对真实服务运行

本目录的 `e2e/*.spec.ts` 始终用 `page.route` 拦截 `/api/v1`（`METAWEAVE_WEB_URL` 只改 baseURL，不能当作真实后端验证）。
真实后端 E2E 在 [`web/e2e-real/`](../e2e-real/README.md)：`make web-e2e-real` 会重置专用测试库、构建并迁移、
启动真实 Go 服务 + PostgreSQL、执行 `seed.mjs` 造数，再跑 12 条不 mock 的用例（认证、账号、通用元数据、DMS、任务箱、设计工作台）。

## 说明

- `dist/` 必须先构建（`make web-check` 或 `npm run build` 都会生成）。
- 失败时截图输出到 `web/test-results/`（已忽略提交）。
- 这些 mock 用例是浏览器层的界面流程覆盖；权限、并发、审计等仍由 Go 侧的单元/集成测试与 `web/e2e-real/` 真实后端用例负责。
