import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { login, state, uniqueSuffix } from './support'

// run.sh 默认值与 README 保持一致；环境变量由真实 E2E 运行器导出。
const OPS_TOKEN = process.env.METAWEAVE_E2E_OPERATIONS_TOKEN ?? 'metaweave-e2e-ops-token-0123456789'

async function openAiOps(page: Page): Promise<void> {
  await login(page)
  await page.getByRole('link', { name: 'AI 运维' }).click()
  await expect(page.getByRole('heading', { name: 'AI 运维看板' })).toBeVisible()
}

async function applyToken(page: Page, token: string): Promise<void> {
  await page.getByPlaceholder('输入服务端 METAWEAVE_OPERATIONS_TOKEN').fill(token)
  await page.getByTestId('ai-ops-token-apply').click()
}

interface ApiResponse {
  status: number
  body: any
}

async function call(
  request: APIRequestContext,
  method: string,
  path: string,
  headers: Record<string, string> = {},
  data?: unknown,
): Promise<ApiResponse> {
  const response = await request.fetch(`${state.baseUrl}/api/v1${path}`, {
    method,
    headers,
    data,
  })
  let body: any = null
  try {
    body = await response.json()
  } catch {
    body = null
  }
  return { status: response.status(), body }
}

function opsHeaders(extra: Record<string, string> = {}): Record<string, string> {
  return { 'x-operations-token': OPS_TOKEN, ...extra }
}

// 真实后端（Go API + PostgreSQL + 异步 worker + 本机 OpenAI 兼容桩提供方）：DEF-049 端到端。
test.describe('真实后端 · DEF-049 异步 AI 任务与离线评测运维', () => {
  test('看板：错误令牌提示、正确令牌加载计数/任务/评测趋势与版本对比，且令牌仅存内存', async ({ page }) => {
    const ai = state.ai
    expect(ai).toBeTruthy()
    await openAiOps(page)

    // 未载入令牌：只有引导说明，不请求也不展示任务与评测数据。
    await expect(page.getByText('载入运维令牌后显示异步任务列表')).toBeVisible()
    await expect(page.getByTestId('ai-ops-jobs-card')).toHaveCount(0)
    await expect(page.getByTestId('ai-ops-eval-card')).toHaveCount(0)

    // 错误令牌：明确提示，不泄露任何运维数据。
    await applyToken(page, 'invalid-operations-token-0000')
    await expect(page.getByTestId('ai-ops-error')).toContainText('运维令牌无效')
    await expect(page.getByTestId('ai-ops-jobs-table')).toHaveCount(0)
    await expect(page.getByTestId('ai-ops-versions-table')).toHaveCount(0)

    // 正确令牌：计数、三个真实异步任务终态与完整评测聚合。
    await applyToken(page, OPS_TOKEN)
    await expect(page.getByTestId('ai-ops-error')).toHaveCount(0)
    await expect(page.getByTestId('ai-ops-token-loaded')).toContainText('已载入（仅内存）')
    await expect(page.getByTestId('ai-ops-count-queued').locator('.stat-value')).toHaveText('0')
    await expect(page.getByTestId('ai-ops-count-running').locator('.stat-value')).toHaveText('0')
    await expect(page.getByTestId('ai-ops-count-succeeded').locator('.stat-value')).toHaveText('2')
    await expect(page.getByTestId('ai-ops-count-failed').locator('.stat-value')).toHaveText('1')

    const jobsTable = page.getByTestId('ai-ops-jobs-table')
    await expect(jobsTable).toBeVisible()
    await expect(jobsTable.locator('tbody tr')).toHaveCount(3)
    const successRow = jobsTable.locator('tbody tr', { hasText: ai!.jobs.success })
    await expect(successRow).toHaveCount(1)
    await expect(successRow).toContainText('e2e.summarize')
    await expect(successRow).toContainText('成功')
    await expect(successRow).toContainText('1/2')
    await expect(successRow).toContainText('12 / 4')
    const retryOnceRow = jobsTable.locator('tbody tr', { hasText: ai!.jobs.retryOnce })
    await expect(retryOnceRow).toHaveCount(1)
    await expect(retryOnceRow).toContainText('成功')
    await expect(retryOnceRow).toContainText('2/2')
    const failedRow = jobsTable.locator('tbody tr', { hasText: ai!.jobs.retryAlways })
    await expect(failedRow).toHaveCount(1)
    await expect(failedRow).toContainText('失败')
    await expect(failedRow).toContainText('2/2')
    await expect(failedRow.locator('.ops-error-text')).toBeVisible()
    // 任务输入负载永不展示在运维看板中。
    for (const raw of ['需要成功摘要的验收文本', 'retry-once 需要一次重试后成功', 'retry-always 每次暂时失败']) {
      await expect(page.locator('body')).not.toContainText(raw)
    }

    // 评测按日趋势：昨天 2/4（50%），今天 7/8（87.5%）。
    const trend = page.getByTestId('ai-ops-trend-table')
    await expect(trend).toBeVisible()
    await expect(trend.locator('tbody tr')).toHaveCount(2)
    const yesterdayRow = trend.locator('tbody tr', { hasText: '2 / 4' })
    await expect(yesterdayRow).toContainText('1')
    await expect(yesterdayRow).toContainText('50.0%')
    await expect(yesterdayRow).toContainText('1100 ms')
    await expect(yesterdayRow).toContainText('1250 / 310')
    await expect(yesterdayRow).toContainText('$0.000280')
    const todayRow = trend.locator('tbody tr', { hasText: '7 / 8' })
    await expect(todayRow).toContainText('2')
    await expect(todayRow).toContainText('87.5%')
    await expect(todayRow).toContainText('810 ms')
    await expect(todayRow).toContainText('2200 / 550')
    await expect(todayRow).toContainText('$0.000480')

    // 版本对比：v1 两次 5/8（62.5%），v2 一次 4/4（100%）。
    const versions = page.getByTestId('ai-ops-versions-table')
    await expect(versions).toBeVisible()
    await expect(versions.locator('tbody tr')).toHaveCount(2)
    const v1Row = versions.locator('tbody tr', { hasText: 'v1' })
    await expect(v1Row).toContainText('summarization')
    await expect(v1Row).toContainText('e2e-fake')
    await expect(v1Row).toContainText('e2e-fake-model')
    await expect(v1Row).toContainText('5 / 8')
    await expect(v1Row).toContainText('62.5%')
    await expect(v1Row).toContainText('1000 ms')
    await expect(v1Row).toContainText('2450 / 610')
    await expect(v1Row).toContainText('$0.000550')
    const v2Row = versions.locator('tbody tr', { hasText: 'v2' })
    await expect(v2Row).toContainText('4 / 4')
    await expect(v2Row).toContainText('100.0%')
    await expect(v2Row).toContainText('720 ms')
    await expect(v2Row).toContainText('1000 / 250')
    await expect(v2Row).toContainText('$0.000210')

    // 最近评测留存：3 条种子记录，不展示评测明细（report）。
    const runs = page.getByTestId('ai-ops-runs-table')
    await expect(runs).toBeVisible()
    await expect(runs.locator('tbody tr')).toHaveCount(3)
    await expect(runs).toContainText('e2e-summarization')

    // 令牌只在组件内存：刷新/持久化存储中都不应出现。
    const storageDump = await page.evaluate(() =>
      JSON.stringify({
        local: Object.entries({ ...localStorage }),
        session: Object.entries({ ...sessionStorage }),
        cookies: document.cookie,
      }),
    )
    expect(storageDump).not.toContain(OPS_TOKEN)
    await page.reload()
    // 登录会话与运维令牌都只在内存：刷新后回到登录页，而非重新加载运维数据。
    await expect(page).toHaveURL(/\/login/)
    await expect(page.getByPlaceholder('粘贴访问令牌')).toBeVisible()
    await expect(page.getByTestId('ai-ops-jobs-table')).toHaveCount(0)
    const reloadedStorage = await page.evaluate(() =>
      JSON.stringify({ local: Object.entries({ ...localStorage }), session: Object.entries({ ...sessionStorage }) }),
    )
    expect(reloadedStorage).not.toContain(OPS_TOKEN)
  })

  test('筛选与清除令牌：失败任务筛选、动作过滤与清除后隐藏数据', async ({ page }) => {
    const ai = state.ai!
    await openAiOps(page)
    await applyToken(page, OPS_TOKEN)
    await expect(page.getByTestId('ai-ops-count-succeeded').locator('.stat-value')).toHaveText('2')

    const jobsTable = page.getByTestId('ai-ops-jobs-table')
    await expect(jobsTable.locator('tbody tr')).toHaveCount(3)

    // 状态筛选：失败 -> 仅剩重试耗尽的任务。
    await page.getByTestId('ai-ops-status-filter').click()
    await page.locator('.el-select-dropdown__item:visible', { hasText: '失败' }).click()
    await expect(jobsTable.locator('tbody tr')).toHaveCount(1)
    await expect(jobsTable.locator('tbody tr', { hasText: ai.jobs.retryAlways })).toHaveCount(1)

    // 动作名过滤 + 状态查询按钮：匹配时保留，不匹配时为空。
    const actionInput = page.getByPlaceholder('动作名，如 ticket.classify')
    await actionInput.fill('e2e.summarize')
    await page.getByTestId('ai-ops-jobs-refresh').click()
    await expect(jobsTable.locator('tbody tr')).toHaveCount(1)
    await actionInput.fill('not.matching.action')
    await page.getByTestId('ai-ops-jobs-refresh').click()
    await expect(page.getByText('暂无符合条件的异步任务')).toBeVisible()
    await expect(jobsTable).toHaveCount(0)

    // 清零令牌：立刻清空本地展示并回到未载入状态。
    await page.getByTestId('ai-ops-token-clear').click()
    await expect(page.getByText('载入运维令牌后显示异步任务列表')).toBeVisible()
    await expect(page.getByTestId('ai-ops-jobs-card')).toHaveCount(0)
    await expect(page.getByTestId('ai-ops-eval-card')).toHaveCount(0)
    await expect(page.getByTestId('ai-ops-token-loaded')).toHaveCount(0)
  })

  test('权限边界：运维令牌校验、用户 JWT 不通过、任务归属、入队权限与参数校验', async ({ request }) => {
    const ai = state.ai!

    // 无令牌、错误令牌、仅登录用户 JWT 均无法访问运维只读接口。
    for (const path of ['/ai/jobs', '/ai/eval-dashboard', '/ai/eval-runs']) {
      const missing = await call(request, 'GET', path)
      expect(missing.status, path).toBe(403)
      expect(missing.body.code).toBe('operations_forbidden')
      const wrong = await call(request, 'GET', path, { 'x-operations-token': 'wrong-operations-token-0000' })
      expect(wrong.status, path).toBe(403)
      expect(wrong.body.code).toBe('operations_forbidden')
      const bearerUser = await call(request, 'GET', path, { authorization: `Bearer ${state.token}` })
      expect(bearerUser.status, path).toBe(403)
      expect(bearerUser.body.code).toBe('operations_forbidden')
    }

    // 正确运维令牌：显式 X-Operations-Token 优先于用户 Bearer（浏览器同时携带两者的场景），
    // 纯 Authorization Bearer（脚本兼容）也可通过。
    const bothHeaders = await call(request, 'GET', '/ai/jobs', {
      authorization: `Bearer ${state.token}`,
      'x-operations-token': OPS_TOKEN,
    })
    expect(bothHeaders.status).toBe(200)
    expect(bothHeaders.body.counts.succeeded).toBe(2)
    const scriptHeader = await call(request, 'GET', '/ai/jobs', { authorization: `Bearer ${OPS_TOKEN}` })
    expect(scriptHeader.status).toBe(200)
    const wrongExplicitWins = await call(request, 'GET', '/ai/jobs', {
      authorization: `Bearer ${OPS_TOKEN}`,
      'x-operations-token': 'wrong-explicit-token-0000',
    })
    expect(wrongExplicitWins.status).toBe(403)

    // 运维任务列表：不泄露输入负载；状态/动作过滤生效；非法状态 400。
    const failedList = await call(request, 'GET', '/ai/jobs?status=failed&action=e2e.summarize', opsHeaders())
    expect(failedList.status).toBe(200)
    expect(failedList.body.jobs).toHaveLength(1)
    expect(failedList.body.jobs[0].id).toBe(ai.jobs.retryAlways)
    expect(failedList.body.counts).toEqual({ queued: 0, running: 0, succeeded: 2, failed: 1 })
    expect(JSON.stringify(failedList.body)).not.toContain('retry-always 每次暂时失败')
    const succeededList = await call(request, 'GET', '/ai/jobs?status=succeeded', opsHeaders())
    expect(succeededList.body.jobs).toHaveLength(2)
    const badStatus = await call(request, 'GET', '/ai/jobs?status=bogus', opsHeaders())
    expect(badStatus.status).toBe(400)
    expect(badStatus.body.code).toBe('invalid_status')

    // 任务归属：提交者本人可见（且无 input），其他登录用户即使有运维令牌也看不到任务详情。
    const ownJob = await call(request, 'GET', `/ai/jobs/${ai.jobs.success}`, {
      authorization: `Bearer ${state.token}`,
    })
    expect(ownJob.status).toBe(200)
    expect(ownJob.body.id).toBe(ai.jobs.success)
    expect(ownJob.body).not.toHaveProperty('input')
    expect(JSON.stringify(ownJob.body)).not.toContain('需要成功摘要的验收文本')
    const otherJob = await call(request, 'GET', `/ai/jobs/${ai.jobs.success}`, {
      authorization: `Bearer ${state.readerToken}`,
    })
    expect(otherJob.status).toBe(403)
    expect(otherJob.body.code).toBe('forbidden')

    // 入队仍走业务权限 ai.invoke：无授权的登录用户 403，未登录 401；合法用户非法输入 400 且不建任务。
    const enqueueByReader = await call(
      request,
      'POST',
      '/ai/actions/e2e.summarize/enqueue',
      { authorization: `Bearer ${state.readerToken}`, 'idempotency-key': `e2e-reader-${uniqueSuffix()}` },
      { input: { text: '读者无权入队' }, confirmed: false },
    )
    expect(enqueueByReader.status).toBe(403)
    expect(enqueueByReader.body.code).toBe('forbidden')
    const enqueueAnonymous = await call(
      request,
      'POST',
      '/ai/actions/e2e.summarize/enqueue',
      { 'idempotency-key': `e2e-anon-${uniqueSuffix()}` },
      { input: { text: '匿名无权入队' }, confirmed: false },
    )
    expect(enqueueAnonymous.status).toBe(401)
    const enqueueInvalidInput = await call(
      request,
      'POST',
      '/ai/actions/e2e.summarize/enqueue',
      { authorization: `Bearer ${state.token}`, 'idempotency-key': `e2e-invalid-${uniqueSuffix()}` },
      { input: {}, confirmed: false },
    )
    expect(enqueueInvalidInput.status).toBe(400)
    expect(enqueueInvalidInput.body.code).toBe('invalid_input')
    // 非法请求未创建任务：计数保持不变。
    const countsAfter = await call(request, 'GET', '/ai/jobs', opsHeaders())
    expect(countsAfter.body.counts).toEqual({ queued: 0, running: 0, succeeded: 2, failed: 1 })
  })

  test('评测留存只接受运维令牌写入，聚合趋势/版本，且列表不回传 report', async ({ request }) => {
    const suite = `e2e-summarization-api-${uniqueSuffix()}`
    const payload = {
      suite,
      capability: 'summarization',
      version: 'v9',
      provider: 'e2e-fake',
      model: 'e2e-fake-model',
      startedAt: new Date().toISOString(),
      total: 2,
      passed: 1,
      failed: 1,
      avgLatencyMs: 500,
      inputTokens: 30,
      outputTokens: 10,
      costMicroUsd: 42,
      report: { cases: [{ id: 'secret-test-case', ok: false }] },
    }

    // 仅登录用户 JWT 不能写入评测留存；无令牌同样拒绝。
    const withUserJwt = await call(request, 'POST', '/ai/eval-runs', { authorization: `Bearer ${state.token}` }, payload)
    expect(withUserJwt.status).toBe(403)
    expect(withUserJwt.body.code).toBe('operations_forbidden')
    const withoutToken = await call(request, 'POST', '/ai/eval-runs', {}, payload)
    expect(withoutToken.status).toBe(403)

    // 运维令牌写入成功（201）。
    const created = await call(request, 'POST', '/ai/eval-runs', opsHeaders(), payload)
    expect(created.status).toBe(201)
    expect(created.body.id).toBeTruthy()
    expect(created.body.suite).toBe(suite)
    expect(created.body.passRate).toBe(0.5)

    // 列表按套件过滤，字段完整但 report 永不回传。
    const listed = await call(
      request,
      'GET',
      `/ai/eval-runs?suite=${encodeURIComponent(suite)}&version=v9&capability=summarization&days=7`,
      opsHeaders(),
    )
    expect(listed.status).toBe(200)
    expect(listed.body.runs).toHaveLength(1)
    expect(listed.body.runs[0].id).toBe(created.body.id)
    expect(listed.body.runs[0]).not.toHaveProperty('report')
    expect(JSON.stringify(listed.body)).not.toContain('secret-test-case')
    expect(listed.body.runs[0]).toMatchObject({
      suite,
      capability: 'summarization',
      version: 'v9',
      total: 2,
      passed: 1,
      failed: 1,
      passRate: 0.5,
      avgLatencyMs: 500,
      inputTokens: 30,
      outputTokens: 10,
      costMicroUsd: 42,
    })

    // 看板按套件过滤后聚合到唯一趋势点和版本行。
    const dashboard = await call(
      request,
      'GET',
      `/ai/eval-dashboard?suite=${encodeURIComponent(suite)}&days=7`,
      opsHeaders(),
    )
    expect(dashboard.status).toBe(200)
    expect(dashboard.body.suite).toBe(suite)
    expect(dashboard.body.points).toHaveLength(1)
    expect(dashboard.body.points[0]).toMatchObject({
      runs: 1,
      passed: 1,
      total: 2,
      passRate: 0.5,
      avgLatencyMs: 500,
      inputTokens: 30,
      outputTokens: 10,
      costMicroUsd: 42,
    })
    expect(dashboard.body.versions).toHaveLength(1)
    expect(dashboard.body.versions[0]).toMatchObject({
      version: 'v9',
      capability: 'summarization',
      provider: 'e2e-fake',
      model: 'e2e-fake-model',
      runs: 1,
      passed: 1,
      total: 2,
      passRate: 0.5,
      avgLatencyMs: 500,
      inputTokens: 30,
      outputTokens: 10,
      costMicroUsd: 42,
    })
    expect(JSON.stringify(dashboard.body)).not.toContain('secret-test-case')

    // 种子套件不受新增留存影响。
    const seeded = await call(
      request,
      'GET',
      `/ai/eval-dashboard?suite=${encodeURIComponent(state.ai!.evalSuite)}&days=30`,
      opsHeaders(),
    )
    expect(seeded.status).toBe(200)
    expect(seeded.body.points).toHaveLength(2)
    expect(seeded.body.versions).toHaveLength(2)

    // 参数校验：缺必填、计数不一致、负数、非法 days 均 400。
    const missingFields = await call(request, 'POST', '/ai/eval-runs', opsHeaders(), { suite, total: 1, passed: 1 })
    expect(missingFields.status).toBe(400)
    expect(missingFields.body.code).toBe('invalid_input')
    const inconsistent = await call(request, 'POST', '/ai/eval-runs', opsHeaders(), {
      ...payload,
      suite: `${suite}-bad`,
      total: 3,
      passed: 1,
      failed: 1,
    })
    expect(inconsistent.status).toBe(400)
    expect(inconsistent.body.code).toBe('invalid_input')
    const negative = await call(request, 'POST', '/ai/eval-runs', opsHeaders(), {
      ...payload,
      suite: `${suite}-neg`,
      costMicroUsd: -1,
    })
    expect(negative.status).toBe(400)
    expect(negative.body.code).toBe('invalid_input')
    const badDays = await call(request, 'GET', '/ai/eval-dashboard?days=0', opsHeaders())
    expect(badDays.status).toBe(400)
    expect(badDays.body.code).toBe('invalid_days')
    const badDaysList = await call(request, 'GET', '/ai/eval-runs?days=0', opsHeaders())
    expect(badDaysList.status).toBe(400)
    expect(badDaysList.body.code).toBe('invalid_days')

    // 被拒绝的写入不落库。
    const afterRejected = await call(
      request,
      'GET',
      `/ai/eval-dashboard?suite=${encodeURIComponent(suite + '-bad')}&days=7`,
      opsHeaders(),
    )
    expect(afterRejected.status).toBe(200)
    expect(afterRejected.body.points).toHaveLength(0)
    expect(afterRejected.body.versions).toHaveLength(0)
  })
})
