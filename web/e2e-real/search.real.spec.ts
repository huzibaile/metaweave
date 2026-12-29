import { expect, test, type Page } from '@playwright/test'
import { login, state } from './support'

async function openSearch(page: Page, keyword: string): Promise<void> {
  const input = page.getByPlaceholder('输入关键词，例如：验收、接口设计、Report')
  await input.fill(keyword)
  await page.getByRole('button', { name: '搜索', exact: true }).click()
  await expect(page.getByTestId('dms-search-results')).toBeVisible()
}

// 真实后端（DMS 服务 + PostgreSQL 全文索引 + 本地对象存储）：全文检索端到端。
test.describe('真实后端 · DEF-051 DMS 全文检索', () => {
  test.beforeEach(async ({ page }) => {
    await login(page)
    await page.getByRole('link', { name: 'DMS 文档' }).click()
    await expect(page.getByRole('heading', { name: '全文检索' })).toBeVisible()
  })

  test('正文命中：片段、版本与跳转文档详情', async ({ page }) => {
    await openSearch(page, '验收标准')
    await expect(page.getByText('关键词「验收标准」命中 1 篇文档（最多显示 50 条）。')).toBeVisible()
    const row = page.locator('.search-row')
    await expect(row).toHaveCount(1)
    await expect(row.getByText('项目验收测试报告')).toBeVisible()
    await expect(row.getByText('正文命中', { exact: true })).toBeVisible()
    await expect(row.getByText('v1', { exact: true })).toBeVisible()
    await expect(row.locator('.search-snippet')).toContainText('项目验收标准')
    await row.getByRole('button', { name: '查看' }).click()
    await expect(page).toHaveURL(new RegExp(`/app/dms/documents/${state.search.documentIds.report}$`))
    await expect(page.getByRole('heading', { name: '文档详情' })).toBeVisible()
    await expect(page.getByRole('heading', { name: '项目验收测试报告' })).toBeVisible()
  })

  test('当前版本语义：旧版正文失效，改版后按新版正文与版本号命中', async ({ page }) => {
    // v1 中的“旧版唯一”在当前 v2 已不存在，不应命中。
    await openSearch(page, '旧版唯一')
    await expect(page.getByText('关键词「旧版唯一」命中 0 篇文档（最多显示 50 条）。')).toBeVisible()
    await expect(page.getByText('没有找到匹配的文档')).toBeVisible()

    await openSearch(page, '当前正文改写')
    const row = page.locator('.search-row')
    await expect(row).toHaveCount(1)
    await expect(row.getByText('历史版本说明文档')).toBeVisible()
    await expect(row.getByText('正文命中', { exact: true })).toBeVisible()
    await expect(row.getByText('v2', { exact: true })).toBeVisible()
    await expect(row.locator('.search-snippet')).toContainText('当前正文改写')
  })

  test('标题命中、正文不可提取与模板初始化版本', async ({ page }) => {
    // 标题「项目验收测试报告」含“验收测试”，当前正文不含连续“验收测试”。
    await openSearch(page, '验收测试')
    let row = page.locator('.search-row')
    await expect(row).toHaveCount(1)
    await expect(row.getByText('标题命中', { exact: true })).toBeVisible()
    await expect(row.getByText('标题命中；当前版本没有可展示的正文摘要。')).toBeVisible()
    await expect(row.locator('.search-snippet')).toHaveCount(0)

    // 二进制扫描件：标题可命中，正文不提取，界面给出索引状态。
    await openSearch(page, '扫描件汇编')
    row = page.locator('.search-row')
    await expect(row).toHaveCount(1)
    await expect(row.getByText('归档扫描件汇编')).toBeVisible()
    await expect(row.getByText('标题命中', { exact: true })).toBeVisible()
    await expect(row.getByText('不支持提取正文', { exact: true })).toBeVisible()
    await expect(row.getByText('标题命中；当前版本没有可展示的正文摘要。')).toBeVisible()

    // 二进制文件的载荷内容不进入索引。
    await openSearch(page, '二进制唯一词条')
    await expect(page.getByText('没有找到匹配的文档')).toBeVisible()

    // 模板初始化生成的 v1 正文可被检索。
    await openSearch(page, '检索模板初始化背景')
    row = page.locator('.search-row')
    await expect(row).toHaveCount(1)
    await expect(row.getByText('模板初始化需求说明')).toBeVisible()
    await expect(row.getByText('正文命中', { exact: true })).toBeVisible()
    await expect(row.locator('.search-snippet')).toContainText('检索模板初始化背景')
  })

  test('重建索引按钮与审计事实：管理员可操作，结果报告落库', async ({ page, request }) => {
    await page.getByRole('button', { name: '重建索引' }).click()
    const confirm = page.getByRole('dialog', { name: '重建索引' })
    await expect(confirm).toBeVisible()
    await confirm.getByRole('button', { name: '开始重建' }).click()
    await expect(page.getByText(/索引重建完成：共 5 篇，可检索 4，空文本 0，不支持提取 1，失败 0，跳过 0/)).toBeVisible()

    // 重建后检索语义保持不变。
    await openSearch(page, '验收标准')
    await expect(page.locator('.search-row')).toHaveCount(1)
    await expect(page.locator('.search-row').getByText('项目验收测试报告')).toBeVisible()
  })

  test('检索权限与 API 契约：dms.read 必需，响应字段与限制生效', async ({ request }) => {
    const url = `${state.baseUrl}/api/v1/dms/search`
    const ok = await request.get(`${url}?q=${encodeURIComponent('验收标准')}`, {
      headers: { authorization: `Bearer ${state.token}` },
    })
    expect(ok.status()).toBe(200)
    const body = await ok.json()
    expect(body.query).toBe('验收标准')
    expect(body.items).toHaveLength(1)
    expect(body.items[0]).toMatchObject({
      documentId: state.search.documentIds.report,
      title: '项目验收测试报告',
      matchedIn: 'content',
      currentVersion: 1,
      indexStatus: 'ok',
    })
    expect(body.items[0].snippet).toContain('验收标准')
    expect(body.items[0].nodeName).toBe('检索项目')

    // 有 dms.read 的复核人可检索。
    const reviewer = await request.get(`${url}?q=${encodeURIComponent('验收标准')}`, {
      headers: { authorization: `Bearer ${state.reviewerToken}` },
    })
    expect(reviewer.status()).toBe(200)
    expect((await reviewer.json()).items).toHaveLength(1)

    // 只读设计师仅持有 design.read，没有 dms.read → 403。
    const denied = await request.get(`${url}?q=${encodeURIComponent('验收标准')}`, {
      headers: { authorization: `Bearer ${state.readerToken}` },
    })
    expect(denied.status()).toBe(403)

    // 未认证 → 401。
    const anonymous = await request.get(`${url}?q=test`)
    expect(anonymous.status()).toBe(401)

    // limit 必须是正整数；title 命中不返回正文片段。
    const badLimit = await request.get(`${url}?q=${encodeURIComponent('验收标准')}&limit=0`, {
      headers: { authorization: `Bearer ${state.token}` },
    })
    expect(badLimit.status()).toBe(400)
    const titleOnly = await request.get(`${url}?q=${encodeURIComponent('验收测试')}`, {
      headers: { authorization: `Bearer ${state.token}` },
    })
    expect(titleOnly.status()).toBe(200)
    const titleBody = await titleOnly.json()
    expect(titleBody.items).toHaveLength(1)
    expect(titleBody.items[0].matchedIn).toBe('title')
    expect(titleBody.items[0].snippet).toBe('')
  })
})
