import type { Route } from '@playwright/test'

/** 用 JSON 响应结束一个 Playwright route。 */
export async function json(route: Route, body: unknown, status = 200): Promise<void> {
  await route.fulfill({
    status,
    contentType: 'application/json; charset=utf-8',
    body: JSON.stringify(body),
  })
}

/** 登录页：输入令牌并提交，等待进入工作台。 */
export async function loginWithToken(page: import('@playwright/test').Page, token: string): Promise<void> {
  await page.goto('./')
  await page.getByPlaceholder('粘贴访问令牌').fill(token)
  await page.getByRole('button', { name: '进入工作台' }).click()
  await page.waitForURL(/\/app\/$/)
}
