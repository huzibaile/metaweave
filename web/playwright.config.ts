import { defineConfig } from '@playwright/test'

// 默认用 Vite preview 托管已构建的前端，并在浏览器里用 page.route mock /api/v1：
// 不依赖后端与数据库即可覆盖登录、元数据驱动渲染与 DMS 界面（见 web/e2e/README.md）。
// 设置 METAWEAVE_WEB_URL 可改为对已启动的服务运行（此时不启动 webServer）。
// 使用系统 Chrome，避免在受限环境额外下载浏览器。
export default defineConfig({
  testDir: './e2e',
  timeout: 60_000,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: process.env.METAWEAVE_WEB_URL ?? 'http://127.0.0.1:4173/app/',
    channel: process.env.PLAYWRIGHT_CHANNEL ?? 'chrome',
    headless: true,
    screenshot: 'only-on-failure',
  },
  webServer: process.env.METAWEAVE_WEB_URL
    ? undefined
    : {
        command: 'npm run preview -- --port 4173 --strictPort --host 127.0.0.1',
        url: 'http://127.0.0.1:4173/app/',
        reuseExistingServer: true,
        timeout: 30_000,
      },
})
