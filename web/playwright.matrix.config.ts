import { defineConfig } from '@playwright/test'
import base from './playwright.config'

// 浏览器矩阵：用 Playwright 自带内核（chromium/firefox/webkit）跑同一套 mock E2E。
// 系统 Chrome 之外的引擎不依赖 system channel，需要先安装：
//   PLAYWRIGHT_BROWSERS_PATH=../.tools/ms-playwright npx playwright install firefox webkit
// 运行：PLAYWRIGHT_BROWSERS_PATH=../.tools/ms-playwright npx playwright test -c playwright.matrix.config.ts
export default defineConfig({
  ...base,
  use: { ...base.use, channel: undefined },
  projects: [
    { name: 'chromium', use: { browserName: 'chromium' } },
    { name: 'firefox', use: { browserName: 'firefox' } },
    { name: 'webkit', use: { browserName: 'webkit' } },
  ],
})
