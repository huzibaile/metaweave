import { defineConfig } from '@playwright/test'

// 真实后端 E2E：对已启动的 MetaWeave 服务（Go API + PostgreSQL）运行，
// 不使用 page.route mock。运行前需准备好数据库并执行 seed（见 web/e2e-real/README.md），
// 通常通过 `make web-e2e-real` 或 `npm run e2e:real` 一键完成。
// PLAYWRIGHT_BROWSER=chromium|firefox|webkit 切换 Playwright 自带内核（默认系统 Chrome）。
// 需要先安装对应内核：PLAYWRIGHT_BROWSERS_PATH=../.tools/ms-playwright npx playwright install chromium firefox webkit
// PLAYWRIGHT_EXECUTABLE_PATH 可指向国产 Chromium 内核浏览器（信创）的可执行文件。
const executablePath = process.env.PLAYWRIGHT_EXECUTABLE_PATH || undefined
const browserName = process.env.PLAYWRIGHT_BROWSER as 'chromium' | 'firefox' | 'webkit' | undefined
const baseUrl = process.env.METAWEAVE_E2E_BASE_URL ?? 'http://127.0.0.1:18080'

export default defineConfig({
  testDir: './e2e-real',
  // 验收走查用例（带截图、会新建一个演示草稿）仅在显式开启时纳入，不影响默认真实 E2E 计数。
  testIgnore: process.env.METAWEAVE_E2E_ACCEPTANCE === '1' ? undefined : /acceptance\.real\.spec\.ts$/,
  timeout: 90_000,
  retries: 0,
  // 同一份种子数据被多个 spec 共享：单 worker 顺序执行，避免互相影响。
  workers: 1,
  fullyParallel: false,
  reporter: [['list']],
  use: {
    baseURL: `${baseUrl}/app/`,
    channel: browserName ? undefined : (process.env.PLAYWRIGHT_CHANNEL ?? 'chrome'),
    browserName,
    launchOptions: executablePath ? { executablePath } : undefined,
    headless: true,
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
  },
})
