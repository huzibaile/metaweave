import { mkdirSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test, type Page } from '@playwright/test'
import { login, state } from './support'

// 验收走查（自动部分）：对真实后端跑一遍实施人员会走的主路径并截图，作为验收走查记录的证据。
// 仅在 METAWEAVE_E2E_ACCEPTANCE=1 时纳入；默认真实 E2E 不执行。
// 运行：METAWEAVE_E2E_ACCEPTANCE=1 bash web/e2e-real/run.sh acceptance.real.spec.ts
// 说明：本用例只读为主；会在测试库新建一个名为「验收走查演示设计」的草稿（每轮 run.sh 会重建库）。
const SHOT_DIR =
  process.env.METAWEAVE_E2E_SHOT_DIR ||
  fileURLToPath(new URL('../../docs/09-实施/验收截图/', import.meta.url))
mkdirSync(SHOT_DIR, { recursive: true })

async function shot(page: Page, name: string): Promise<void> {
  await page.waitForTimeout(250)
  await page.screenshot({ path: join(SHOT_DIR, name), fullPage: false })
}

test.describe('真实后端 · 验收走查（自动 + 截图）', () => {
  test('账号登录 → 元数据列表/表单 → DMS → 任务箱 → 设计工作台（双用户在线协作）', async ({
    page,
    browser,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })

    // 1. 登录页（账号口令 + 预签发令牌两种入口）
    await page.goto('./')
    await expect(page).toHaveURL(/\/app\/login(\?|$)/)
    await expect(page.getByPlaceholder('用户名')).toBeVisible()
    await shot(page, '01-登录页.png')

    // 2. 真实本地账号登录 → 工作台首页
    await page.getByPlaceholder('用户名').fill(state.account!.username)
    await page.getByPlaceholder('口令').fill(state.account!.password)
    await page.getByRole('button', { name: '登录', exact: true }).click()
    await expect(page).toHaveURL(/\/app\/$/)
    await expect(page.getByRole('heading', { name: '数据空间' })).toBeVisible()
    await expect(page.locator('.shell-user .principal')).toHaveText(state.account!.username)
    await shot(page, '02-工作台首页.png')

    // 3. 元数据驱动列表（真实已发布 UI Schema + 记录）
    await page.locator('.schema-card', { hasText: '检验单' }).click()
    await expect(page.getByRole('heading', { name: '检验单' })).toBeVisible()
    await expect(page.locator('table').getByText('INS-001').first()).toBeVisible()
    await shot(page, '03-元数据驱动列表.png')

    // 4. 元数据驱动表单（新建）
    await page.getByRole('button', { name: '新建检验单' }).click()
    await expect(page.locator('.field-cell', { hasText: '编号' })).toBeVisible()
    await shot(page, '04-元数据驱动表单.png')
    await page.locator('.shell-nav').getByRole('link', { name: '数据空间' }).click()
    await expect(page.getByRole('heading', { name: '数据空间' })).toBeVisible()

    // 5. DMS 空间树与文档区
    await page.getByRole('link', { name: 'DMS 文档' }).click()
    await expect(page.getByRole('heading', { name: 'DMS 项目文档' })).toBeVisible()
    await page.locator('.el-tree-node__content', { hasText: '项目A' }).click()
    await expect(page.locator('.doc-row', { hasText: '架构设计说明' }).first()).toBeVisible()
    await shot(page, '05-DMS空间与文档.png')

    // 6. DMS 文档详情（版本历史 + 检出/定稿入口）
    await page
      .locator('.doc-row', { hasText: '架构设计说明' })
      .first()
      .getByRole('button', { name: '查看' })
      .click()
    await expect(page).toHaveURL(new RegExp(`/app/dms/documents/${state.dms.documentId}$`))
    await expect(page.getByRole('heading', { name: '版本历史（2）' })).toBeVisible()
    await shot(page, '06-DMS文档详情与版本.png')
    await page.locator('.shell-nav').getByRole('link', { name: '数据空间' }).click()

    // 7. 任务箱（真实待办与超时/权限信息）
    await page.getByRole('link', { name: '任务箱' }).click()
    await expect(page.getByRole('heading', { name: '任务箱' })).toBeVisible()
    await expect(page.locator('table').getByText('e2e.review').first()).toBeVisible()
    await shot(page, '07-任务箱.png')

    // 8. 设计工作台列表 + 新建元数据设计草稿
    await page.getByRole('link', { name: '设计工作台' }).click()
    await expect(page.getByRole('heading', { name: '设计工作台' })).toBeVisible()
    await shot(page, '08-设计工作台列表.png')
    await page.getByTestId('new-metadata-design').click()
    const dialog = page.getByRole('dialog', { name: '新建设计草稿' })
    await expect(dialog).toBeVisible()
    await dialog.getByPlaceholder('例如：检验单设计 / 检验复核流程').fill('验收走查演示设计')
    await dialog.getByRole('button', { name: '创建并进入编辑' }).click()
    await expect(page).toHaveURL(/\/app\/design\/[0-9a-f-]+$/)
    await expect(page.getByTestId('design-presence')).toBeVisible()
    await page.getByLabel('包命名空间').fill('walkthrough')
    await page.getByLabel('包名称').fill('验收走查演示包')
    await shot(page, '09-设计工作台编辑器.png')

    // 9. 第二真实用户打开同一草稿：看到两人同时在线且表单可用（多人协作）
    const reviewerContext = await browser.newContext({ baseURL: `${state.baseUrl}/app/` })
    const reviewerPage = await reviewerContext.newPage()
    await reviewerPage.setViewportSize({ width: 1440, height: 900 })
    await login(reviewerPage, state.reviewerToken, state.reviewer.id)
    await reviewerPage.getByRole('link', { name: '设计工作台' }).click()
    const row = reviewerPage.locator('.el-table__row', { hasText: '验收走查演示设计' })
    await expect(row).toBeVisible()
    await row.getByRole('button', { name: '打开编辑器' }).click()
    await expect(reviewerPage.getByTestId('design-presence')).toContainText('当前在线 2 人')
    // 创建者页面在下一次心跳（≤15 秒）后也显示 2 人，同屏证明：两名用户、同一草稿。
    await expect(page.getByTestId('design-editor-tag')).toHaveCount(2, { timeout: 20_000 })
    await shot(page, '10-协作在线双用户.png')
    await reviewerContext.close()
  })
})
