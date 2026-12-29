import { expect, test } from '@playwright/test'
import { login, state, uniqueSuffix } from './support'

// 真实后端（S3-001 记录接口 + 元数据 UI Schema）：列表、筛选、新建、编辑落库。
test.describe('真实后端 · WEB-003 元数据驱动列表与表单', () => {
  test('已发布 schema → 列表与筛选 → 新建记录落库 → 编辑记录', async ({ page, request }) => {
    const listRequests: URL[] = []
    page.on('request', (req) => {
      const url = new URL(req.url())
      if (url.pathname === `/api/v1/data/${state.resource.namespace}/${state.resource.resource}` && req.method() === 'GET') {
        listRequests.push(url)
      }
    })

    await login(page)
    await page.locator('.schema-card', { hasText: '检验单' }).click()
    await expect(page).toHaveURL(new RegExp(`/app/resources/${state.resource.namespace}/${state.resource.resource}$`))
    await expect(page.getByRole('heading', { name: '检验单' })).toBeVisible()
    await expect(page.locator('table').getByText('INS-001').first()).toBeVisible()
    await expect(page.locator('table').getByText('INS-002').first()).toBeVisible()
    await expect(page.locator('table').getByText('12.50').first()).toBeVisible()

    // 请求分页来自 UI Schema list.pageSize=20，排序字段来自 list.sort。
    await expect.poll(() => listRequests.length).toBeGreaterThan(0)
    expect(listRequests[0]?.searchParams.get('sort')).toBe('-created_at')
    expect(listRequests[0]?.searchParams.get('limit')).toBe('20')

    // 真实筛选：已发布 UI Schema 给出的可过滤字段为 code/title；filter.code 由 PostgreSQL 侧过滤。
    const filterInput = page.locator('.filter-item', { hasText: '编号' }).locator('input')
    await filterInput.fill('INS-001')
    await page.getByRole('button', { name: '查询' }).click()
    await expect.poll(() => listRequests.some((u) => u.searchParams.get('filter.code') === 'INS-001')).toBe(true)
    await expect(page.locator('table').getByText('INS-002').first()).toBeHidden()
    await expect(page.locator('table').getByText('INS-001').first()).toBeVisible()

    // 新建记录：前端必须带 Idempotency-Key；服务端写入 mw_data_* 物理表。
    const suffix = uniqueSuffix()
    const code = `INS-${suffix}`
    let createKey: string | undefined
    page.on('request', (req) => {
      const url = new URL(req.url())
      if (url.pathname === `/api/v1/data/${state.resource.namespace}/${state.resource.resource}` && req.method() === 'POST') {
        createKey = req.headers()['idempotency-key']
      }
    })
    await page.getByRole('button', { name: '新建检验单' }).click()
    await expect(page).toHaveURL(new RegExp(`/app/resources/${state.resource.namespace}/${state.resource.resource}/new$`))
    const fieldCell = (label: string) => page.locator('.field-cell', { hasText: label })
    await fieldCell('编号').locator('input').fill(code)
    await fieldCell('标题').locator('input').fill('真实后端新建检验单')
    await fieldCell('状态').locator('input').fill('draft')
    await fieldCell('金额').locator('input').fill('88.80')
    await page.getByRole('button', { name: '创建', exact: true }).click()
    await expect(page.getByText('已创建')).toBeVisible()
    await expect(page).toHaveURL(
      new RegExp(`/app/resources/${state.resource.namespace}/${state.resource.resource}/[0-9a-f-]{36}$`),
    )
    expect(createKey).toBeTruthy()
    const createdId = page.url().split('/').pop() as string

    // 直接查真实 API 确认已落库（不依赖页面内存状态）。
    const created = await request.get(`${state.baseUrl}/api/v1/data/${state.resource.namespace}/${state.resource.resource}/${createdId}`, {
      headers: { authorization: `Bearer ${state.token}` },
    })
    expect(created.status()).toBe(200)
    expect((await created.json()).data.code).toBe(code)

    // 编辑并保存：版本号递增。
    await fieldCell('标题').locator('input').fill('真实后端编辑后的检验单')
    await page.getByRole('button', { name: '保存修改' }).click()
    await expect(page.getByText('已保存')).toBeVisible()
    const edited = await request.get(`${state.baseUrl}/api/v1/data/${state.resource.namespace}/${state.resource.resource}/${createdId}`, {
      headers: { authorization: `Bearer ${state.token}` },
    })
    const editedBody = await edited.json()
    expect(editedBody.data.title).toBe('真实后端编辑后的检验单')
    expect(editedBody.version).toBe(2)

    // 回到列表（SPA 内导航，令牌只在内存中）应能看到刚创建的记录。
    await page.locator('.shell-nav').getByRole('link', { name: '数据空间' }).click()
    await page.locator('.schema-card', { hasText: '检验单' }).click()
    await expect(page.locator('table').getByText(code).first()).toBeVisible()
  })
})
