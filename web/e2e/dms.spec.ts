import { expect, test } from '@playwright/test'
import { json } from './support'

const nodes = [
  {
    id: 'n1',
    parentId: '',
    type: 'space',
    name: '交付一区',
    sequence: 1,
    createdBy: 'u-e2e',
    createdAt: '2026-12-01T08:00:00Z',
  },
  {
    id: 'n2',
    parentId: 'n1',
    type: 'project',
    name: '项目A',
    sequence: 1,
    createdBy: 'u-e2e',
    createdAt: '2026-12-01T08:00:00Z',
  },
]

const doc = {
  id: 'doc-1',
  nodeId: 'n2',
  docType: '设计说明',
  title: '架构设计说明',
  currentVersion: 2,
  state: 'editing',
  lockedBy: '',
  lockedAt: null,
  lockExpiresAt: null,
  createdBy: 'u-e2e',
  createdAt: '2026-12-01T08:00:00Z',
  updatedAt: '2026-12-02T08:00:00Z',
  finalizedBy: '',
  finalizedAt: null,
  statusReason: '',
}

const versions = [
  {
    id: 'v1',
    documentId: 'doc-1',
    versionNo: 1,
    sha256: 'a'.repeat(64),
    size: 1024,
    filename: '架构设计说明-v1.pdf',
    contentType: 'application/pdf',
    label: '初稿',
    comment: '初稿',
    baseVersion: 0,
    uploader: 'u-e2e',
    createdAt: '2026-12-01T08:00:00Z',
  },
  {
    id: 'v2',
    documentId: 'doc-1',
    versionNo: 2,
    sha256: 'b'.repeat(64),
    size: 2048,
    filename: '架构设计说明-v2.pdf',
    contentType: 'application/pdf',
    label: '评审稿',
    comment: '按评审意见修改',
    baseVersion: 1,
    uploader: 'u-e2e',
    createdAt: '2026-12-02T08:00:00Z',
  },
]

test('WEB-004 DMS：空间树 → 节点文档 → 文档详情（版本历史与检出入口）', async ({ page }) => {
  await page.route('**/api/v1/**', async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    const method = request.method()

    if (path === '/api/v1/me') return json(route, { principalId: 'u-e2e', kind: 'user' })
    if (path === '/api/v1/schemas') return json(route, { schemas: [] })
    if (path === '/api/v1/decisions') return json(route, { allowed: true })
    if (path === '/api/v1/dms/tree' && method === 'GET') return json(route, { nodes })
    if (path === '/api/v1/dms/documents' && method === 'GET') {
      return json(route, { documents: url.searchParams.get('nodeId') === 'n2' ? [doc] : [] })
    }
    if (path === '/api/v1/dms/documents/doc-1' && method === 'GET') return json(route, doc)
    if (path === '/api/v1/dms/documents/doc-1/versions' && method === 'GET') return json(route, { versions })
    if (path === '/api/v1/dms/templates' && method === 'GET') return json(route, { templates: [] })
    await json(route, { code: 'not_found', message: `e2e 未模拟的接口 ${method} ${path}` }, 404)
  })

  await page.goto('./')
  await page.getByPlaceholder('粘贴访问令牌').fill('e2e-token')
  await page.getByRole('button', { name: '进入工作台' }).click()
  await expect(page.getByRole('heading', { name: '数据空间' })).toBeVisible()

  await page.getByRole('link', { name: 'DMS 文档', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'DMS 项目文档' })).toBeVisible()

  // 空间树默认展开；点击项目节点后加载该节点文档。
  await expect(page.getByText('交付一区').first()).toBeVisible()
  await page.locator('.el-tree-node__content', { hasText: '项目A' }).click()
  await expect(page.getByText('架构设计说明').first()).toBeVisible()
  await expect(page.getByText('设计说明').first()).toBeVisible()

  await page.getByRole('button', { name: '查看', exact: true }).click()
  await expect(page).toHaveURL(/\/app\/dms\/documents\/doc-1$/)
  await expect(page.getByRole('heading', { name: '文档详情' })).toBeVisible()
  await expect(page.getByText('版本历史（2）')).toBeVisible()
  await expect(page.getByRole('button', { name: '上传新版本' })).toBeVisible()
  await expect(page.getByRole('button', { name: '检出', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: '定稿', exact: true })).toBeVisible()
})
