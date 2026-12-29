import { execFileSync } from 'node:child_process'
import { expect, test } from '@playwright/test'
import { login, state } from './support'

// 真实后端（JWT 模式 + 本地账号，DEF-053）：口令登录、会话吊销与失败锁定。
test.describe('真实后端 · DEF-053 本地账号登录', () => {
  test('用户名口令登录成功，登出后服务端会话被吊销', async ({ page }) => {
    await page.goto('./')
    await expect(page).toHaveURL(/\/app\/login(\?|$)/)
    await page.getByPlaceholder('用户名').fill(state.account!.username)
    await page.getByPlaceholder('口令').fill(state.account!.password)
    const loginResponsePromise = page.waitForResponse(
      (response) => response.url().endsWith('/api/v1/auth/login') && response.request().method() === 'POST',
    )
    await page.getByRole('button', { name: '登录', exact: true }).click()
    const loginResponse = await loginResponsePromise
    expect(loginResponse.status()).toBe(200)
    const { token } = (await loginResponse.json()) as { token: string }
    expect(token.split('.')).toHaveLength(3)

    await expect(page).toHaveURL(/\/app\/$/)
    await expect(page.getByRole('heading', { name: '数据空间' })).toBeVisible()
    await expect(page.locator('.shell-user .principal')).toHaveText(state.account!.username)

    const meUrl = `${state.baseUrl}/api/v1/me`
    const before = await page.request.get(meUrl, { headers: { authorization: `Bearer ${token}` } })
    expect(before.status()).toBe(200)

    await page.getByRole('button', { name: '退出' }).click()
    await expect(page).toHaveURL(/\/app\/login(\?|$)/)

    const after = await page.request.get(meUrl, { headers: { authorization: `Bearer ${token}` } })
    expect(after.status()).toBe(401)
  })

  test('错误口令有明确提示；连续失败触发锁定，运维 unlock 后恢复', async ({ page }) => {
    const lock = state.lockAccount!
    await page.goto('./')
    for (let attempt = 1; attempt <= 4; attempt++) {
      await page.getByPlaceholder('用户名').fill(lock.username)
      await page.getByPlaceholder('口令').fill('definitely-wrong-password')
      await page.getByRole('button', { name: '登录', exact: true }).click()
      await expect(page.locator('.login-alert')).toContainText('用户名或密码错误')
    }
    await page.getByPlaceholder('口令').fill('definitely-wrong-password')
    await page.getByRole('button', { name: '登录', exact: true }).click()
    await expect(page.locator('.login-alert')).toContainText('账号已暂时锁定')

    expect(process.env.METAWEAVE_E2E_BIN).toBeTruthy()
    execFileSync(process.env.METAWEAVE_E2E_BIN!, ['account', 'unlock', '--username', lock.username], {
      env: process.env,
      encoding: 'utf8',
    })

    await page.getByPlaceholder('口令').fill(lock.password)
    await page.getByRole('button', { name: '登录', exact: true }).click()
    await expect(page).toHaveURL(/\/app\/$/)
    await expect(page.locator('.shell-user .principal')).toHaveText(lock.username)
    await page.getByRole('button', { name: '退出' }).click()
    await expect(page).toHaveURL(/\/app\/login(\?|$)/)
  })

  test('预签发令牌入口仍可用（兼容路径）', async ({ page }) => {
    await login(page)
  })

  test('未登录访问受保护接口返回 401，登录页无需令牌即可访问', async ({ request }) => {
    const response = await request.get(`${state.baseUrl}/api/v1/me`)
    expect(response.status()).toBe(401)
  })
})
