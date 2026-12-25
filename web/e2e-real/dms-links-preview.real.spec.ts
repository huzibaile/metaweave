import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { login, state, uniqueSuffix } from './support'

const auth = () => ({ Authorization: `Bearer ${state.token}` })

async function createNode(request: APIRequestContext, type: string, name: string, parentId = '') {
  const res = await request.post(`${state.baseUrl}/api/v1/dms/nodes`, {
    headers: auth(),
    data: { parentId, type, name },
  })
  expect(res.status(), await res.text()).toBe(201)
  return (await res.json()) as { id: string; name: string }
}

async function createUploadedDoc(
  request: APIRequestContext,
  nodeId: string,
  title: string,
  filename: string,
  mimeType: string,
  buffer: Buffer,
) {
  const created = await request.post(`${state.baseUrl}/api/v1/dms/documents`, {
    headers: auth(),
    data: { nodeId, docType: '接口说明', title },
  })
  expect(created.status(), await created.text()).toBe(201)
  const doc = (await created.json()) as { id: string }
  const upload = await request.post(`${state.baseUrl}/api/v1/dms/documents/${doc.id}/versions`, {
    headers: auth(),
    multipart: {
      file: { name: filename, mimeType, buffer },
      label: 'v1',
      comment: 'E2E seed',
    },
  })
  expect(upload.status(), await upload.text()).toBe(201)
  return doc
}

async function pickOption(page: Page, label: string, optionText: string) {
  const item = page.locator('.el-dialog .el-form-item').filter({ hasText: label })
  await item.locator('.el-select').click()
  const option = page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: optionText }).first()
  await expect(option).toBeVisible()
  await option.click()
}

test.describe('真实后端 · DEF-052 文档多归属引用', () => {
  test('引用已有文档到另一节点、查看同一文档并移出引用', async ({ page, request }) => {
    const suffix = uniqueSuffix()
    const homeName = `多归属主节点-${suffix}`
    const targetName = `多归属引用节点-${suffix}`
    const title = `多归属共享文档-${suffix}`
    const home = await createNode(request, 'module', homeName)
    const target = await createNode(request, 'module', targetName)
    const doc = await createUploadedDoc(
      request, home.id, title, 'multihome.md', 'text/markdown', Buffer.from('# 多归属\n\n共享正文 v1'),
    )

    await login(page)
    await page.getByRole('link', { name: 'DMS 文档' }).click()
    await expect(page.getByRole('heading', { name: 'DMS 项目文档' })).toBeVisible()
    await page.locator('.el-tree-node__content', { hasText: targetName }).click()
    await expect(page.locator('.doc-row', { hasText: title })).toHaveCount(0)

    await page.getByRole('button', { name: '引用已有文档' }).click()
    const dialog = page.getByRole('dialog', { name: '引用已有文档到当前节点' })
    await expect(dialog).toBeVisible()
    await pickOption(page, '来源节点', homeName)
    await pickOption(page, '来源文档', title)
    await dialog.getByRole('button', { name: '确认引用' }).click()
    await expect(page.getByText('已引用到当前节点，文档本体与版本仍全局唯一')).toBeVisible()

    const row = page.locator('.doc-row', { hasText: title })
    await expect(row).toHaveCount(1)
    await expect(row.getByText('引用', { exact: true })).toBeVisible()
    const list = await request.get(`${state.baseUrl}/api/v1/dms/documents?nodeId=${target.id}`, { headers: auth() })
    expect(list.status()).toBe(200)
    const docs = (await list.json()).documents as Array<{ id: string; nodeId: string; linked?: boolean; currentVersion: number }>
    expect(docs).toHaveLength(1)
    expect(docs[0]).toMatchObject({ id: doc.id, nodeId: home.id, linked: true, currentVersion: 1 })
    const links = await request.get(`${state.baseUrl}/api/v1/dms/documents/${doc.id}/links`, { headers: auth() })
    expect((await links.json()).links).toHaveLength(1)

    await row.getByRole('button', { name: '查看' }).click()
    await expect(page.getByRole('heading', { name: new RegExp(title) })).toBeVisible()
    await expect(page.getByRole('heading', { name: '版本历史（1）' })).toBeVisible()
    await page.getByRole('button', { name: '返回文档区' }).click()
    await expect(page.getByRole('heading', { name: 'DMS 项目文档' })).toBeVisible()
    await page.locator('.el-tree-node__content', { hasText: targetName }).click()
    const rowAgain = page.locator('.doc-row', { hasText: title })
    await expect(rowAgain).toHaveCount(1)
    await rowAgain.getByRole('button', { name: '移出引用' }).click()
    await page.getByRole('button', { name: '移出引用' }).last().click()
    await expect(page.getByText('已移出引用')).toBeVisible()
    await expect(page.locator('.doc-row', { hasText: title })).toHaveCount(0)

    const gone = await request.get(`${state.baseUrl}/api/v1/dms/documents?nodeId=${target.id}`, { headers: auth() })
    expect((await gone.json()).documents ?? []).toHaveLength(0)
    const original = await request.get(`${state.baseUrl}/api/v1/dms/documents/${doc.id}`, { headers: auth() })
    expect(original.status()).toBe(200)
    expect((await original.json()).currentVersion).toBe(1)
  })
})

test.describe('真实后端 · DEF-050 文档只读在线预览', () => {
  test('PDF 在线预览 iframe、元数据与安全响应头；不支持的格式给出说明', async ({ page, request }) => {
    const suffix = uniqueSuffix()
    const nodeName = `预览节点-${suffix}`
    const pdfTitle = `PDF 在线预览-${suffix}`
    const textTitle = `文本不支持预览-${suffix}`
    const node = await createNode(request, 'module', nodeName)
    const pdfDoc = await createUploadedDoc(
      request, node.id, pdfTitle, 'preview.pdf', 'application/pdf',
      Buffer.from('%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[]/Count 0>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF\n'),
    )
    const textDoc = await createUploadedDoc(
      request, node.id, textTitle, 'preview.md', 'text/markdown', Buffer.from('# 只读文本\n\n不支持在线预览'),
    )

    const meta = await request.get(`${state.baseUrl}/api/v1/dms/documents/${pdfDoc.id}/preview/meta`, { headers: auth() })
    expect(meta.status()).toBe(200)
    expect(await meta.json()).toMatchObject({ documentId: pdfDoc.id, versionNo: 1, status: 'ready', format: 'pdf', filename: 'preview.pdf' })
    const pdf = await request.get(`${state.baseUrl}/api/v1/dms/documents/${pdfDoc.id}/preview`, { headers: auth() })
    expect(pdf.status()).toBe(200)
    expect(pdf.headers()['content-type']).toContain('application/pdf')
    expect(pdf.headers()['content-disposition']).toContain('inline')
    expect(pdf.headers()['x-content-type-options']).toBe('nosniff')
    expect(pdf.headers()['cache-control']).toContain('no-store')
    expect(pdf.headers()['content-security-policy']).toContain('sandbox')
    const unsupportedMeta = await request.get(`${state.baseUrl}/api/v1/dms/documents/${textDoc.id}/preview/meta`, { headers: auth() })
    expect(unsupportedMeta.status()).toBe(200)
    expect(await unsupportedMeta.json()).toMatchObject({ status: 'unsupported' })
    const unsupportedOpen = await request.get(`${state.baseUrl}/api/v1/dms/documents/${textDoc.id}/preview`, { headers: auth() })
    expect(unsupportedOpen.status()).toBe(415)

    await login(page)
    await page.getByRole('link', { name: 'DMS 文档' }).click()
    await page.locator('.el-tree-node__content', { hasText: nodeName }).click()
    await page.locator('.doc-row', { hasText: pdfTitle }).getByRole('button', { name: '查看' }).click()
    await page.getByRole('button', { name: '在线预览' }).click()
    const dialog = page.getByRole('dialog', { name: '文档只读在线预览' })
    await expect(dialog).toBeVisible()
    const frame = dialog.locator('iframe.preview-frame')
    await expect(frame).toBeVisible()
    await expect(frame).toHaveAttribute('src', /^blob:/)
    await expect(dialog.getByText(/当前版本 v1 · preview\.pdf · PDF/)).toBeVisible()
    await expect(dialog.getByText('只读预览由服务端转换，不修改文档内容，也不提供在线编辑。')).toBeVisible()
    await dialog.getByRole('button', { name: '关闭' }).click()
    await expect(dialog).toBeHidden()

    await page.getByRole('button', { name: '返回文档区' }).click()
    await page.locator('.el-tree-node__content', { hasText: nodeName }).click()
    await page.locator('.doc-row', { hasText: textTitle }).getByRole('button', { name: '查看' }).click()
    await page.getByRole('button', { name: '在线预览' }).click()
    const unsupportedDialog = page.getByRole('dialog', { name: '文档只读在线预览' })
    await expect(unsupportedDialog).toBeVisible()
    await expect(unsupportedDialog.getByText(/仅支持 Office 文档/)).toBeVisible()
    await expect(unsupportedDialog.locator('iframe.preview-frame')).toHaveCount(0)
    await unsupportedDialog.getByRole('button', { name: '关闭' }).click()
  })
})
