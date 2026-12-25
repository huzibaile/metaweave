import { expect, test } from '@playwright/test'
import { json } from './support'

// 一份与 DMS 无关的虚构资源，用来验证 WEB-003 渲染器不包含业务特判。
const schema = {
  resourceId: 'res-inspection-order',
  namespace: 'e2e_inspection',
  resource: 'inspection_order',
  name: 'inspection_order',
  label: '检验单',
  pluralLabel: '检验单',
  description: 'E2E 虚构资源',
  fields: [
    { id: 'f1', name: 'code', label: '编号', type: 'string', required: true, sortOrder: 1 },
    { id: 'f2', name: 'title', label: '标题', type: 'string', required: false, sortOrder: 2 },
    { id: 'f3', name: 'status', label: '状态', type: 'string', required: false, sortOrder: 3 },
    { id: 'f4', name: 'amount', label: '金额', type: 'decimal', required: false, sortOrder: 4 },
  ],
  list: { columns: ['code', 'status', 'amount'], sort: '-created_at', pageSize: 20, filters: ['status'] },
  form: { fields: ['code', 'title', 'status', 'amount'], formula: [] },
}

interface RecordFixture {
  id: string
  resourceId: string
  data: Record<string, unknown>
  version: number
  docStatus: number
  archivedAt: null
  deletedAt: null
  createdAt: string
  updatedAt: string
  createdBy: string
  updatedBy: string
  orgUnitId: string
}

function record(id: string, data: Record<string, unknown>): RecordFixture {
  return {
    id,
    resourceId: schema.resourceId,
    data,
    version: 1,
    docStatus: 0,
    archivedAt: null,
    deletedAt: null,
    createdAt: '2026-12-01T08:00:00Z',
    updatedAt: '2026-12-02T08:00:00Z',
    createdBy: 'u-e2e',
    updatedBy: 'u-e2e',
    orgUnitId: '',
  }
}

test('WEB-003 元数据驱动列表与表单：筛选、排序、分页参数与幂等键来自 UI Schema', async ({ page }) => {
  const listRequests: URL[] = []
  const created: Array<{ data: Record<string, unknown>; idempotencyKey: string | null }> = []
  let records = [
    record('doc-1', { code: 'INS-001', title: '首件检验', status: 'open', amount: '12.50' }),
  ]

  await page.route('**/api/v1/**', async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    const method = request.method()

    if (path === '/api/v1/me') return json(route, { principalId: 'u-e2e', kind: 'user' })
    if (path === '/api/v1/schemas') return json(route, { schemas: [schema] })
    if (path === '/api/v1/schema/e2e_inspection/inspection_order') return json(route, schema)
    if (path === '/api/v1/decisions') return json(route, { allowed: true })
    if (path === '/api/v1/actions') return json(route, { actions: [] })

    if (path === '/api/v1/data/e2e_inspection/inspection_order' && method === 'GET') {
      listRequests.push(url)
      return json(route, { items: records, total: records.length })
    }
    if (path === '/api/v1/data/e2e_inspection/inspection_order' && method === 'POST') {
      const body = request.postDataJSON() as { data: Record<string, unknown> }
      created.push({ data: body.data, idempotencyKey: request.headers()['idempotency-key'] ?? null })
      const fresh = record('doc-2', body.data)
      records = [...records, fresh]
      return json(route, fresh)
    }
    if (path.startsWith('/api/v1/data/e2e_inspection/inspection_order/') && method === 'GET') {
      const id = decodeURIComponent(path.split('/').pop() ?? '')
      const found = records.find((item) => item.id === id)
      if (found) return json(route, found)
    }
    await json(route, { code: 'not_found', message: `e2e 未模拟的接口 ${method} ${path}` }, 404)
  })

  await page.goto('./')
  await page.getByPlaceholder('粘贴访问令牌').fill('e2e-token')
  await page.getByRole('button', { name: '进入工作台' }).click()
  await expect(page.getByRole('heading', { name: '数据空间' })).toBeVisible()

  // 数据空间卡片来自 GET /schemas；点击进入该资源的列表页。
  await page.locator('.schema-card', { hasText: '检验单' }).click()
  await expect(page).toHaveURL(/\/app\/resources\/e2e_inspection\/inspection_order$/)
  await expect(page.getByRole('heading', { name: '检验单' })).toBeVisible()
  await expect(page.locator('table').getByText('INS-001').first()).toBeVisible()
  await expect(page.locator('table').getByText('12.50').first()).toBeVisible()

  // 默认排序列/每页条数来自 UI Schema 的 list 元数据。
  expect(listRequests[0]?.searchParams.get('sort')).toBe('-created_at')
  expect(listRequests[0]?.searchParams.get('limit')).toBe('20')
  expect(listRequests[0]?.searchParams.get('offset')).toBe('0')

  // 可过滤字段也来自 UI Schema：状态筛选项通过 filter.status 传给后端。
  const filterInput = page.locator('.filter-item', { hasText: '状态' }).locator('input')
  await filterInput.fill('open')
  await page.getByRole('button', { name: '查询' }).click()
  await expect
    .poll(() => listRequests.some((url) => url.searchParams.get('filter.status') === 'open'))
    .toBe(true)

  // 新建走 S3-001 记录接口，必须带 Idempotency-Key。
  await page.getByRole('button', { name: '新建检验单' }).click()
  await expect(page).toHaveURL(/\/app\/resources\/e2e_inspection\/inspection_order\/new$/)
  const fieldCell = (label: string) => page.locator('.field-cell', { hasText: label })
  await fieldCell('编号').locator('input').fill('INS-002')
  await fieldCell('标题').locator('input').fill('出厂检验')
  await fieldCell('状态').locator('input').fill('draft')
  await fieldCell('金额').locator('input').fill('99.90')
  await page.getByRole('button', { name: '创建', exact: true }).click()

  await expect.poll(() => created.length).toBe(1)
  expect(created[0]?.idempotencyKey).toBeTruthy()
  expect(created[0]?.data.code).toBe('INS-002')
  expect(created[0]?.data.amount).toBe('99.90')
  await expect(page).toHaveURL(/\/app\/resources\/e2e_inspection\/inspection_order\/doc-2$/)
  await expect(page.getByRole('button', { name: '保存修改' })).toBeVisible()
})
