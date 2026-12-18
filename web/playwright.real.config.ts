import { defineConfig } from '@playwright/test'

// 真实后端 E2E：对已启动的 MetaWeave 服务（Go API + PostgreSQL）运行，
// 不使用 page.route mock。运行前需准备好数据库并执行 seed（见 web/e2e-real/README.md），
// 通常通过 `make web-e2e-real` 或 `npm run e2e:real` 一键完成。
const baseUrl = process.env.METAWEAVE_E2E_BASE_URL ?? 'http://127.0.0.1:18080'

export default defineConfig({
  testDir: './e2e-real',
  timeout: 90_000,
  retries: 0,
  // 同一份种子数据被多个 spec 共享：单 worker 顺序执行，避免互相影响。
  workers: 1,
  fullyParallel: false,
  reporter: [['list']],
  use: {
    baseURL: `${baseUrl}/app/`,
    channel: process.env.PLAYWRIGHT_CHANNEL ?? 'chrome',
    headless: true,
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
  },
})
