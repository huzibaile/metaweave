import { Buffer } from 'node:buffer'
import { expect, test, type Download, type Page } from '@playwright/test'
import { login, state, uniqueSuffix } from './support'

async function readDownload(download: Download): Promise<string> {
  const stream = await download.createReadStream()
  const chunks: Buffer[] = []
  for await (const chunk of stream) chunks.push(Buffer.from(chunk))
  return Buffer.concat(chunks).toString('utf8')
}

async function openDesign(page: Page): Promise<void> {
  await page.getByRole('link', { name: '设计工作台' }).click()
  await expect(page.getByRole('heading', { name: '设计工作台' })).toBeVisible()
}

// 真实后端（设计草稿服务 + 权限判定 + 元数据/流程注册发布）：DEF-034 设计工作台。
test.describe('真实后端 · DEF-034 设计工作台', () => {
  test('可视化新建元数据设计 → 校验 → 保存 → 他人只读 → 发布后 schema 生效', async ({ page, browser, request }) => {
    const suffix = uniqueSuffix()
    const namespace = `e2e_design_${suffix}`
    const designName = `E2E 元数据设计 ${suffix}`
    const packageName = '设计工作台验收包'

    await login(page)
    await openDesign(page)
    await page.getByTestId('new-metadata-design').click()
    const dialog = page.getByRole('dialog', { name: '新建设计草稿' })
    await expect(dialog).toBeVisible()
    await dialog.getByPlaceholder('例如：检验单设计 / 检验复核流程').fill(designName)
    await dialog.getByRole('button', { name: '创建并进入编辑' }).click()
    await expect(page).toHaveURL(/\/app\/design\/[0-9a-f-]+$/)
    const draftId = page.url().split('/').pop() ?? ''
    await expect(page.getByTestId('design-presence')).toBeVisible()
    await expect(page.getByTestId('design-validation')).toBeVisible()

    // 元数据包（可视化表单）
    await page.getByLabel('包命名空间').fill(namespace)
    await page.getByLabel('包名称').fill(packageName)
    await page.getByLabel('资源标识').fill('order')
    await page.getByLabel('资源名称').fill('order')
    await page.getByLabel('资源显示名').fill('订单')
    await page.getByLabel('资源复数为').fill('订单')

    // 字段 1：code（string、必填、唯一、索引）
    await page.getByLabel('字段标识 1').fill('code')
    await page.getByLabel('字段名称 1').fill('code')
    await page.getByLabel('字段显示名 1').fill('订单编号')
    const field1 = page.locator('.design-field').nth(0)
    await field1.locator('.el-checkbox', { hasText: '必填 required' }).click()
    await field1.locator('.el-checkbox', { hasText: '唯一 unique' }).click()
    await field1.locator('.el-checkbox', { hasText: '索引 indexed' }).click()

    // 字段 2：qty（integer）
    await page.getByTestId('add-field-0').click()
    const field2 = page.locator('.design-field').nth(1)
    await page.getByLabel('字段标识 2').fill('qty')
    await page.getByLabel('字段名称 2').fill('qty')
    await page.getByLabel('字段显示名 2').fill('数量')
    await field2.locator('.el-select').click()
    await page.getByRole('listbox', { name: '字段类型 2' }).getByRole('option', { name: '整数（integer）' }).click()

    // 字段 3：amount（formula = qty * 2）
    await page.getByTestId('add-field-0').click()
    const field3 = page.locator('.design-field').nth(2)
    await page.getByLabel('字段标识 3').fill('amount')
    await page.getByLabel('字段名称 3').fill('amount')
    await page.getByLabel('字段显示名 3').fill('金额')
    await field3.locator('.el-select').click()
    await page.getByRole('listbox', { name: '字段类型 3' }).getByRole('option', { name: '公式（formula）' }).click()
    await page.getByLabel('公式 3').fill('qty * 2')

    // 可视化表单满足发布校验
    await expect(page.getByTestId('design-validation-ok')).toBeVisible()

    // 多人协作：另一位已认证用户（复核人）打开同一草稿——不再只读，可同时编辑。
    const reviewerContext = await browser.newContext({ baseURL: `${state.baseUrl}/app/` })
    const reviewerPage = await reviewerContext.newPage()
    await login(reviewerPage, state.reviewerToken, state.reviewer.id)
    await openDesign(reviewerPage)
    const row = reviewerPage.locator('.el-table__row', { hasText: designName })
    await expect(row).toBeVisible()
    await row.getByRole('button', { name: '打开编辑器' }).click()
    await expect(reviewerPage).toHaveURL(new RegExp(`/app/design/${draftId}$`))
    // 看到两人在线，且编辑表单可用（没有排他租约）。
    await expect(reviewerPage.getByTestId('design-presence')).toContainText('当前在线 2 人')
    await expect(reviewerPage.getByTestId('design-editor-tag')).toHaveCount(2)
    await expect(reviewerPage.getByLabel('包命名空间')).toBeEnabled()
    await expect(reviewerPage.getByTestId('design-save')).toBeEnabled()
    // 权限矩阵（ADR-058）：复核人有 design.write 但没有 design.publish，发布按钮禁用；创建者有发布角色。
    await expect(reviewerPage.getByTestId('design-delete')).toBeEnabled()
    await expect(reviewerPage.getByTestId('design-publish')).toBeDisabled()
    await expect(page.getByTestId('design-publish')).toBeEnabled()

    // 复核人先保存自己的修改（r1 → r2）。
    await reviewerPage.getByLabel('资源显示名').fill('订单-复核修改')
    await reviewerPage.getByTestId('design-save').click()
    await expect(reviewerPage.locator('[data-testid="design-saved"]:visible')).toBeVisible()

    // 创建者基于旧修订 r1 保存 → 409 修订冲突对话框 → 选择覆盖保存（r2 → r3）。
    await page.getByTestId('design-save').click()
    await expect(page.getByTestId('design-conflict-dialog')).toBeVisible()
    await page.getByTestId('design-conflict-overwrite').click()
    await expect(page.locator('[data-testid="design-saved"]:visible')).toBeVisible()

    // 复核人本地无未保存修改时，下一次心跳（≤15 秒）会自动同步创建者刚保存的新版本。
    await expect(reviewerPage.getByLabel('包命名空间')).toHaveValue(namespace, { timeout: 20_000 })
    await reviewerContext.close()

    // 创建者发布到真实运行态（原流程不变）
    await page.getByTestId('design-publish').click()
    await expect(page.getByTestId('design-notice')).toContainText(
      '已发布元数据包「设计工作台验收包」版本 1.0.0（1 个资源、3 个字段）',
    )

    // 已发布 schema 真实可查：字段与公式均已落库并进入 UI Schema
    const schemaResponse = await request.get(`${state.baseUrl}/api/v1/schema/${namespace}/order`, {
      headers: { authorization: `Bearer ${state.token}` },
    })
    expect(schemaResponse.status()).toBe(200)
    const schema = (await schemaResponse.json()) as { fields: Array<{ name: string; type: string; formula?: string }> }
    expect(schema.fields.map((f) => f.name)).toEqual(expect.arrayContaining(['code', 'qty', 'amount']))
    const amount = schema.fields.find((f) => f.name === 'amount')
    expect(amount?.type).toBe('formula')
    expect(amount?.formula).toBe('qty * 2')
  })

  test('JSON 源码模式：非法 JSON 被拦截，合法流程定义保存并发布', async ({ page }) => {
    const suffix = uniqueSuffix()
    const designName = `E2E 流程设计 ${suffix}`
    const flowName = 'E2E 设计流程'

    await login(page)
    await openDesign(page)
    await page.getByTestId('new-workflow-design').click()
    const dialog = page.getByRole('dialog', { name: '新建设计草稿' })
    await dialog.getByPlaceholder('例如：检验单设计 / 检验复核流程').fill(designName)
    await dialog.getByRole('button', { name: '创建并进入编辑' }).click()
    await expect(page).toHaveURL(/\/app\/design\/[0-9a-f-]+$/)
    await expect(page.getByTestId('design-presence')).toBeVisible()

    await page.getByTestId('design-mode').getByText('JSON 源码').click()
    const jsonInput = page.getByLabel('定义 JSON')
    await expect(jsonInput).toBeVisible()

    await jsonInput.fill('{not valid json')
    await expect(page.getByTestId('design-json-error')).toBeVisible()
    await page.getByTestId('design-save').click()
    await expect(page.getByTestId('design-json-error')).toBeVisible()
    await expect(page.getByTestId('design-dirty')).toBeVisible()

    const logicalId = `e2e_flow_${suffix}`
    const definition = {
      resourceId: state.resource.resourceId,
      logicalId,
      name: flowName,
      initialState: 'draft',
      states: [
        {
          code: 'draft',
          name: '草稿',
          final: false,
          assigneePermission: 'document.update',
          timeoutMinutes: 60,
          escalatePermission: 'document.admin',
        },
        { code: 'done', name: '已完成', final: true, assigneePermission: '', timeoutMinutes: 0, escalatePermission: '' },
      ],
      transitions: [{ action: 'complete', from: 'draft', to: 'done', permission: 'document.update' }],
    }
    await jsonInput.fill(JSON.stringify(definition, null, 2))
    await expect(page.getByTestId('design-json-error')).toBeHidden()
    await expect(page.getByTestId('design-validation-ok')).toBeVisible()

    // 自动保存：停止编辑约 2 秒后自动落库，无需点击保存按钮
    await expect(page.getByTestId('design-autosaved')).toBeVisible({ timeout: 15_000 })
    await expect(page.locator('[data-testid="design-saved"]:visible')).toBeVisible()
    await page.getByTestId('design-publish').click()
    await expect(page.getByTestId('design-notice')).toContainText(`已注册流程「${flowName}」`)
    await expect(page.getByTestId('design-notice')).toContainText('2 个状态、1 条流转')
  })

  test('只读查看者（仅 design.read）：可查看草稿，但新建/保存/发布/删除入口与写入均被拒绝', async ({ browser, request }) => {
    const suffix = uniqueSuffix()
    const designName = `E2E 只读草稿 ${suffix}`
    const definition = {
      namespace: `e2e_readonly_${suffix}`,
      name: '只读检查包',
      kind: 'application',
      version: '1.0.0',
      resources: [{ logicalId: 'order', name: 'order', label: '订单' }],
    }
    const created = await request.post(`${state.baseUrl}/api/v1/design/drafts`, {
      headers: { authorization: `Bearer ${state.token}` },
      data: { kind: 'metadata', name: designName, definition },
    })
    expect(created.status()).toBe(201)
    const draft = (await created.json()) as { id: string; revision: number }

    // 数据面：读者可列出/读取草稿，但保存被服务端 403 拒绝。
    const readerHeaders = { authorization: `Bearer ${state.readerToken}` }
    const listResp = await request.get(`${state.baseUrl}/api/v1/design/drafts`, { headers: readerHeaders })
    expect(listResp.status()).toBe(200)
    const getResp = await request.get(`${state.baseUrl}/api/v1/design/drafts/${draft.id}`, { headers: readerHeaders })
    expect(getResp.status()).toBe(200)
    const saveResp = await request.put(`${state.baseUrl}/api/v1/design/drafts/${draft.id}`, {
      headers: readerHeaders,
      data: { name: '越权修改', definition, baseRevision: draft.revision },
    })
    expect(saveResp.status()).toBe(403)
    const deleteResp = await request.delete(`${state.baseUrl}/api/v1/design/drafts/${draft.id}`, { headers: readerHeaders })
    expect(deleteResp.status()).toBe(403)

    // 界面：列表隐藏新建按钮并标记只读；编辑器表单禁用、无保存/发布/删除按钮、无在线协作心跳。
    const readerContext = await browser.newContext({ baseURL: `${state.baseUrl}/app/` })
    const readerPage = await readerContext.newPage()
    await login(readerPage, state.readerToken, state.reader.id)
    await openDesign(readerPage)
    await expect(readerPage.getByTestId('design-readonly-tag').first()).toBeVisible()
    await expect(readerPage.getByTestId('new-metadata-design')).toHaveCount(0)
    await expect(readerPage.getByTestId('new-workflow-design')).toHaveCount(0)
    // design.read 可导出草稿文件，但不能导入（导入会新建草稿，需要 design.write）。
    await expect(readerPage.getByTestId('design-import-open')).toHaveCount(0)
    const row = readerPage.locator('.el-table__row', { hasText: designName })
    await expect(row).toBeVisible()
    await row.getByRole('button', { name: '打开编辑器' }).click()
    await expect(readerPage).toHaveURL(new RegExp(`/app/design/${draft.id}$`))
    await expect(readerPage.getByTestId('design-readonly-hint')).toBeVisible()
    await expect(readerPage.getByLabel('包命名空间')).toBeDisabled()
    await expect(readerPage.getByLabel('设计名称')).toBeDisabled()
    await expect(readerPage.getByTestId('design-save')).toHaveCount(0)
    await expect(readerPage.getByTestId('design-publish')).toHaveCount(0)
    await expect(readerPage.getByTestId('design-delete')).toHaveCount(0)
    await expect(readerPage.getByTestId('design-presence')).toHaveCount(0)
    await readerContext.close()
  })

  test('草稿导出为 JSON → 非法文件被拦截 → 导入为新草稿（r1，不覆盖原稿）', async ({ page, request }) => {
    const suffix = uniqueSuffix()
    const designName = `E2E 导入导出 ${suffix}`
    const definition = {
      namespace: `e2e_transfer_${suffix}`,
      name: '导入导出验收包',
      kind: 'application',
      version: '1.0.0',
      resources: [{ logicalId: 'order', name: 'order', label: '订单' }],
    }
    const created = await request.post(`${state.baseUrl}/api/v1/design/drafts`, {
      headers: { authorization: `Bearer ${state.token}` },
      data: { kind: 'metadata', name: designName, definition },
    })
    expect(created.status()).toBe(201)
    const original = (await created.json()) as { id: string; revision: number }

    await login(page)
    await openDesign(page)
    const row = page.locator('.el-table__row', { hasText: designName })
    await expect(row).toBeVisible()
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      row.getByTestId('design-export-row').click(),
    ])
    expect(download.suggestedFilename()).toBe(`${designName}.design.json`)
    const exportedText = await readDownload(download)
    const exported = JSON.parse(exportedText) as Record<string, unknown>
    expect(exported).toEqual({ format: 'metaweave.design-draft.v1', kind: 'metadata', name: designName, definition })
    // 导出文件为稳定 2 空格缩进并以换行结尾，可重复作为导入输入。
    expect(exportedText).toBe(`${JSON.stringify(exported, null, 2)}\n`)

    await page.getByTestId('design-import-open').click()
    const dialog = page.getByRole('dialog', { name: '导入设计草稿' })
    await expect(dialog).toBeVisible()
    const input = dialog.getByTestId('design-import-file')
    await input.setInputFiles({
      name: 'invalid.design.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify({ format: 'other.format', kind: 'metadata', name: '坏文件', definition: {} })),
    })
    await expect(page.getByTestId('design-import-error')).toBeVisible()
    await expect(page.getByTestId('design-import-submit')).toBeDisabled()

    const copyName = `${designName} 副本`
    await input.setInputFiles({
      name: 'copy.design.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify({ ...exported, name: copyName, id: 'ignored-id', revision: 99 })),
    })
    await expect(page.getByTestId('design-import-preview')).toContainText(copyName)
    await expect(page.getByTestId('design-import-error')).toHaveCount(0)
    await page.getByTestId('design-import-submit').click()
    await expect(page).toHaveURL(/\/app\/design\/[0-9a-f-]+$/)
    const importedId = page.url().split('/').pop() ?? ''
    expect(importedId).not.toBe(original.id)
    await expect(page.getByTestId('design-presence')).toBeVisible()

    const headers = { authorization: `Bearer ${state.token}` }
    const originalResp = await request.get(`${state.baseUrl}/api/v1/design/drafts/${original.id}`, { headers })
    expect(originalResp.status()).toBe(200)
    const originalAfter = (await originalResp.json()) as { name: string; revision: number; definition: unknown }
    expect(originalAfter.name).toBe(designName)
    expect(originalAfter.revision).toBe(original.revision)
    expect(originalAfter.definition).toEqual(definition)

    const importedResp = await request.get(`${state.baseUrl}/api/v1/design/drafts/${importedId}`, { headers })
    expect(importedResp.status()).toBe(200)
    const imported = (await importedResp.json()) as {
      name: string
      revision: number
      definition: unknown
      createdBy: string
      updatedBy: string
    }
    expect(imported.name).toBe(copyName)
    expect(imported.revision).toBe(1)
    expect(imported.definition).toEqual(definition)
    expect(imported.createdBy).toBe(state.principal.id)
    expect(imported.updatedBy).toBe(state.principal.id)
  })
})
