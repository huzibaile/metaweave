import { expect, test } from '@playwright/test'
import { login, state } from './support'

// 真实后端（DMS 服务 + 本地对象存储目录）：空间树 → 文档详情 → 检出 → 上传新版本 → 定稿。
test.describe('真实后端 · WEB-004 DMS 业务界面', () => {
  test('空间树 → 文档详情 → 检出 → 上传新版本 → 定稿', async ({ page, request }) => {
    await login(page)
    await page.getByRole('link', { name: 'DMS 文档' }).click()
    await expect(page.getByRole('heading', { name: 'DMS 项目文档' })).toBeVisible()
    await page.locator('.el-tree-node__content', { hasText: '项目A' }).click()
    const docRow = page.locator('.doc-row', { hasText: '架构设计说明' })
    await expect(docRow.first()).toBeVisible()
    await docRow.first().getByRole('button', { name: '查看' }).click()
    await expect(page).toHaveURL(new RegExp(`/app/dms/documents/${state.dms.documentId}$`))
    await expect(page.getByRole('heading', { name: '文档详情' })).toBeVisible()
    await expect(page.getByRole('heading', { name: '版本历史（2）' })).toBeVisible()
    await expect(page.locator('table').getByText('初稿').first()).toBeVisible()
    await expect(page.locator('table').getByText('评审稿').first()).toBeVisible()

    // 检出：写入真实 dms_document.locked_by / lock_expires_at。
    await page.getByRole('button', { name: '检出', exact: true }).click()
    await expect(page.getByText('已检出', { exact: true })).toBeVisible()
    await expect(page.getByText('你已检出该文档')).toBeVisible()
    await expect(page.getByRole('button', { name: '续期检出' })).toBeVisible()

    // 上传新版本：multipart 到真实 DMS 存储，生成 v3 并释放检出锁。
    await page.getByRole('button', { name: '上传新版本' }).first().click()
    const dialog = page.getByRole('dialog', { name: '上传新版本' })
    await expect(dialog).toBeVisible()
    const name = `真实后端评审稿-${Date.now()}.txt`
    await dialog.locator('input[type=file]').setInputFiles({
      name,
      mimeType: 'text/plain',
      buffer: Buffer.from('这是真实后端 E2E 上传的新版本内容。'),
    })
    await dialog.getByPlaceholder('例如：评审稿 v2').fill('真实 E2E v3')
    await dialog.locator('textarea').fill('真实后端 E2E 上传')
    await dialog.getByRole('button', { name: '上传', exact: true }).click()
    await expect(page.getByText(/已上传为 v3/)).toBeVisible()
    await expect(page.getByRole('heading', { name: '版本历史（3）' })).toBeVisible()
    await expect(page.locator('table').getByText(name).first()).toBeVisible()

    // 直接查真实 API 校验版本 3 已落库且锁已释放。
    const versions = await request.get(`${state.baseUrl}/api/v1/dms/documents/${state.dms.documentId}/versions`, {
      headers: { authorization: `Bearer ${state.token}` },
    })
    expect(versions.status()).toBe(200)
    const versionBody = await versions.json()
    const items = versionBody.versions ?? versionBody.items ?? versionBody
    expect(Array.isArray(items) ? items.length : -1).toBe(3)

    // 四眼复核：当前上传者（验收用户）不能定稿，按钮禁用且给出说明。
    await expect(
      page.getByText('你是当前版本的上传者，定稿需由其他成员执行（四眼复核）。'),
    ).toBeVisible()
    await expect(page.getByRole('button', { name: '定稿', exact: true })).toBeDisabled()

    // 换第二个真实用户（复核人）登录并定稿：确认框 → 文档只读。
    await page.getByRole('button', { name: '退出' }).click()
    await expect(page).toHaveURL(/\/app\/login(\?|$)/)
    await login(page, state.reviewerToken, state.reviewer.id)
    await page.getByRole('link', { name: 'DMS 文档' }).click()
    await page.locator('.el-tree-node__content', { hasText: '项目A' }).click()
    const reviewerRow = page.locator('.doc-row', { hasText: '架构设计说明' })
    await expect(reviewerRow.first()).toBeVisible()
    await reviewerRow.first().getByRole('button', { name: '查看' }).click()
    await expect(page.getByRole('heading', { name: '版本历史（3）' })).toBeVisible()
    await page.getByRole('button', { name: '定稿', exact: true }).click()
    await page.getByRole('button', { name: '定稿', exact: true }).last().click()
    await expect(page.getByText('文档已定稿', { exact: true })).toBeVisible()
    await expect(page.getByText('文档已定稿（', { exact: false })).toBeVisible()
    const doc = await request.get(`${state.baseUrl}/api/v1/dms/documents/${state.dms.documentId}`, {
      headers: { authorization: `Bearer ${state.token}` },
    })
    expect(doc.status()).toBe(200)
    const docBody = await doc.json()
    expect(docBody.currentVersion).toBe(3)
    expect(docBody.state).toBe('finalized')
    expect(docBody.finalizedBy).toBe(state.reviewer.id)
  })
})
