import { expect, test } from '@playwright/test'
import { login, state } from './support'

// 真实后端（工作流服务 + 权限判定）：种子为验收主体授予了 e2e.review 与 document.* 权限，
// 因此任务箱能通过 ListMyTasks 的权限过滤看到真实待办，并可执行流转。
test.describe('真实后端 · WEB-005 任务箱', () => {
  test('真实待办可见 → 打开处理台 → 执行 approve 流转 → 待办消失、实例状态流出', async ({ page, request }) => {
    await login(page)
    await page.getByRole('link', { name: '任务箱' }).click()
    await expect(page.getByRole('heading', { name: '任务箱' })).toBeVisible()
    const row = page.locator('table tr', { hasText: state.workflow.instanceId })
    // 列表行不一定展示实例 ID：按关联文档链接定位。
    const docLink = page.locator('table a', { hasText: state.recordIds[0] })
    await expect(docLink.first()).toBeVisible()
    await expect(page.locator('table').getByText('e2e.review').first()).toBeVisible()
    if (await row.count()) await expect(row.first()).toBeVisible()

    // 点击关联文档链接跳转到真实记录详情。
    await docLink.first().click()
    await expect(page).toHaveURL(
      new RegExp(`/app/resources/${state.resource.namespace}/${state.resource.resource}/${state.recordIds[0]}$`),
    )
    await page.goBack()
    await expect(page.getByRole('heading', { name: '任务箱' })).toBeVisible()

    // 打开处理台并执行流转。
    await page.locator('table').getByRole('button', { name: '处理' }).first().click()
    const dialog = page.getByRole('dialog', { name: '处理待办任务' })
    await expect(dialog).toBeVisible()
    const action = dialog.getByRole('button', { name: /流转：approve/ })
    await expect(action).toBeVisible()
    await action.click()
    await page.getByRole('button', { name: '执行', exact: true }).click()
    await expect(page.getByText('已执行「approve」')).toBeVisible()

    // 待办完成：任务箱刷新后不再有该待办。
    await expect(page.locator('table').getByText('e2e.review')).toHaveCount(0)

    // 实例通过真实 API 已推进到 approved。
    const instance = await request.get(`${state.baseUrl}/api/v1/workflows/instances/${state.workflow.instanceId}`, {
      headers: { authorization: `Bearer ${state.token}` },
    })
    expect(instance.status()).toBe(200)
    expect((await instance.json()).currentState).toBe('approved')
  })
})
