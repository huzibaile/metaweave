import { expect, test } from '@playwright/test'
import { json } from './support'

test.describe('WEB-002 登录与认证', () => {
  test('未登录跳登录页，错误令牌提示稳定，正确令牌进入工作台且不写 Web Storage', async ({ page }) => {
    await page.route('**/api/v1/**', async (route) => {
      const request = route.request()
      const url = new URL(request.url())
      if (url.pathname === '/api/v1/me') {
        if (request.headers()['authorization'] === 'Bearer e2e-good-token') {
          await json(route, { principalId: 'u-e2e', kind: 'user' })
        } else {
          await json(route, { code: 'unauthorized', message: 'unauthorized' }, 401)
        }
        return
      }
      if (url.pathname === '/api/v1/schemas') {
        await json(route, { schemas: [] })
        return
      }
      await json(route, {})
    })

    await page.goto('./')
    await expect(page).toHaveURL(/\/app\/login\?/)
    await expect(page.getByRole('heading', { name: 'MetaWeave 工作台' })).toBeVisible()

    await page.getByPlaceholder('粘贴访问令牌').fill('e2e-bad-token')
    await page.getByRole('button', { name: '进入工作台' }).click()
    await expect(page.getByText('令牌无效或已过期，请重新获取。')).toBeVisible()

    await page.getByPlaceholder('粘贴访问令牌').fill('e2e-good-token')
    await page.getByRole('button', { name: '进入工作台' }).click()
    await expect(page).toHaveURL(/\/app\/$/)
    await expect(page.getByRole('heading', { name: '数据空间' })).toBeVisible()
    await expect(page.locator('.shell-user .principal')).toHaveText('u-e2e')

    const storage = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]))
    expect(storage).not.toContain('e2e-good-token')
    expect(storage).not.toContain('e2e-bad-token')
  })
})
