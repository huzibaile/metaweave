import { expect, test } from '@playwright/test'
import { login, state } from './support'

// 真实后端（JWT 模式）：/api/v1/me 由 Go 服务校验签名后返回主体信息。
test.describe('真实后端 · WEB-002 登录与认证', () => {
  test('未登录跳登录页，错误令牌被后端 401 拒绝，正确令牌进入工作台并可退出', async ({ page }) => {
    await page.goto('./')
    await expect(page).toHaveURL(/\/app\/login(\?|$)/)
    await expect(page.getByRole('heading', { name: 'MetaWeave 工作台' })).toBeVisible()

    await page.getByPlaceholder('粘贴访问令牌').fill('not-a-valid-jwt')
    await page.getByRole('button', { name: '进入工作台' }).click()
    await expect(page.locator('.login-alert')).toBeVisible()
    await expect(page).toHaveURL(/\/app\/login(\?|$)/)

    await page.getByPlaceholder('粘贴访问令牌').fill(state.token)
    await page.getByRole('button', { name: '进入工作台' }).click()
    await expect(page).toHaveURL(/\/app\/$/)
    await expect(page.getByRole('heading', { name: '数据空间' })).toBeVisible()
    await expect(page.locator('.shell-user .principal')).toHaveText(state.principal.id)

    const storage = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]))
    expect(storage).not.toContain(state.token)

    await page.getByRole('button', { name: '退出' }).click()
    await expect(page).toHaveURL(/\/app\/login(\?|$)/)
  })

  test('/me 返回的是服务端认证主体（与签发令牌的 sub 一致）', async ({ request }) => {
    const response = await request.get(`${state.baseUrl}/api/v1/me`, {
      headers: { authorization: `Bearer ${state.token}` },
    })
    expect(response.status()).toBe(200)
    expect((await response.json()).principalId).toBe(state.principal.id)
  })

  test('受保护接口在缺少令牌时返回 401', async ({ request }) => {
    const response = await request.get(`${state.baseUrl}/api/v1/schemas`)
    expect(response.status()).toBe(401)
  })
})
