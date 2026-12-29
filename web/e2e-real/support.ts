import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { expect, type Page } from '@playwright/test'

export interface SeedState {
  baseUrl: string
  principal: { id: string; kind: string; name: string; email: string }
  token: string
  reviewer: { id: string; name: string; email: string }
  reviewerToken: string
  reader: { id: string; name: string; email: string }
  readerToken: string
  resource: { namespace: string; resource: string; resourceId: string }
  recordIds: string[]
  dms: { spaceId: string; projectId: string; documentId: string; versionIds: string[] }
  search: {
    spaceId: string
    projectId: string
    templateId: string
    documentIds: { report: string; history: string; binary: string; template: string }
  }
  workflow: { id: string; instanceId: string; taskId: string }
  ai?: {
    actionId: string
    actionName: string
    jobs: { success: string; retryOnce: string; retryAlways: string }
    evalSuite: string
    evalRunIds: string[]
  }
  account?: { username: string; password: string; principalId: string }
  lockAccount?: { username: string; password: string; principalId: string }
}

// 由 web/e2e-real/seed.mjs 针对真实数据库写入；每次运行真实 E2E 前重新生成。
// 一键运行器（run.sh）会把状态文件放到 .tmp/；单独跑 seed 时默认写在本目录。
const statePath =
  process.env.METAWEAVE_E2E_STATE_FILE ||
  fileURLToPath(new URL('./.seed-state.json', import.meta.url))
export const state = JSON.parse(readFileSync(statePath, 'utf8')) as SeedState

export async function login(
  page: Page,
  token = state.token,
  principalId = state.principal.id,
): Promise<void> {
  await page.goto('./')
  await page.getByPlaceholder('粘贴访问令牌').fill(token)
  await page.getByRole('button', { name: '进入工作台' }).click()
  await expect(page.getByRole('heading', { name: '数据空间' })).toBeVisible()
  await expect(page.locator('.shell-user .principal')).toHaveText(principalId)
}

export function uniqueSuffix(): string {
  return `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`
}
