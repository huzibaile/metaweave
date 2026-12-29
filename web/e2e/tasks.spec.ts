import { expect, test } from '@playwright/test'
import { json } from './support'

test('WEB-005 任务箱：展示待办、超时升级标记与关联文档跳转', async ({ page }) => {
  const task = {
    id: 'task-1',
    instanceId: 'inst-12345678',
    resourceId: 'res-inspection-order',
    documentId: 'doc-1',
    state: 'pending_review',
    requiredPermission: 'inspection.review',
    dueAt: '2026-12-01T08:00:00Z',
    escalatedAt: '2026-12-02T08:00:00Z',
    createdAt: '2026-12-01T08:00:00Z',
    updatedAt: '2026-12-02T08:00:00Z',
  }

  await page.route('**/api/v1/**', async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname

    if (path === '/api/v1/me') return json(route, { principalId: 'u-e2e', kind: 'user' })
    if (path === '/api/v1/schemas') {
      return json(route, {
        schemas: [
          {
            resourceId: 'res-inspection-order',
            namespace: 'e2e_inspection',
            resource: 'inspection_order',
            name: 'inspection_order',
            label: '检验单',
            fields: [],
            list: { columns: [], sort: '-created_at', pageSize: 20, filters: [] },
            form: { fields: [], formula: [] },
          },
        ],
      })
    }
    if (path === '/api/v1/decisions') return json(route, { allowed: true })
    if (path === '/api/v1/workflow-tasks') return json(route, { items: [task] })
    if (path === '/api/v1/workflows') return json(route, { workflows: [] })
    await json(route, { code: 'not_found', message: `e2e 未模拟的接口 ${request.method()} ${path}` }, 404)
  })

  await page.goto('./')
  await page.getByPlaceholder('粘贴访问令牌').fill('e2e-token')
  await page.getByRole('button', { name: '进入工作台' }).click()
  await expect(page.getByRole('heading', { name: '数据空间' })).toBeVisible()

  await page.getByRole('link', { name: '任务箱', exact: true }).click()
  await expect(page.getByRole('heading', { name: '任务箱' })).toBeVisible()
  await expect(page.getByText('已升级 ·')).toBeVisible()
  await expect(page.getByText('inspection.review')).toBeVisible()
  await expect(page.getByRole('link', { name: 'doc-1' })).toBeVisible()
})
