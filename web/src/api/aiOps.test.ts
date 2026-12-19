import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from './api'
import { ApiError, setApiAuth } from './client'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('AI 运维只读 API 客户端（DEF-049）', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    setApiAuth({ getToken: () => '', onUnauthorized: () => {} })
  })

  it('listAiJobs 传递过滤条件、Bearer 令牌与 X-Operations-Token，且不混入请求体', async () => {
    setApiAuth({ getToken: () => 'jwt-token', onUnauthorized: () => {} })
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      jsonResponse({
        jobs: [
          {
            id: 'job-1',
            actionId: 'act-1',
            actionName: 'ticket.classify',
            principalId: 'user-1',
            status: 'queued',
            attempts: 0,
            maxAttempts: 2,
            confirmed: true,
            inputHash: 'abc',
            availableAt: '2026-12-19T10:00:00Z',
            inputTokens: 0,
            outputTokens: 0,
            createdAt: '2026-12-19T10:00:00Z',
            updatedAt: '2026-12-19T10:00:00Z',
          },
        ],
        counts: { queued: 1, running: 0, succeeded: 0, failed: 0 },
      }),
    )

    const result = await api.listAiJobs({ status: 'queued', action: 'ticket.classify', limit: 100 }, 'ops-secret')

    expect(result.jobs).toHaveLength(1)
    expect(result.jobs[0].status).toBe('queued')
    expect(result.counts.queued).toBe(1)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/ai/jobs?status=queued&action=ticket.classify&limit=100')
    expect(init.method).toBe('GET')
    expect(init.body).toBeUndefined()
    expect(init.headers).toMatchObject({
      Authorization: 'Bearer jwt-token',
      'X-Operations-Token': 'ops-secret',
    })
  })

  it('getAiEvalDashboard 与 listAiEvalRuns 均只发送运维令牌并透传 suite/days', async () => {
    setApiAuth({ getToken: () => '', onUnauthorized: () => {} })
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        jsonResponse({
          suite: '工单分类',
          points: [
            {
              day: '2026-12-19',
              runs: 2,
              passed: 3,
              total: 4,
              passRate: 0.75,
              avgLatencyMs: 800,
              inputTokens: 1000,
              outputTokens: 200,
              costMicroUsd: 18,
            },
          ],
          versions: [],
        }),
      )
      .mockResolvedValueOnce(jsonResponse({ runs: [] }))

    const dashboard = await api.getAiEvalDashboard({ suite: '工单分类', days: 7 }, 'ops-secret')
    const recent = await api.listAiEvalRuns({ suite: '工单分类', days: 7, limit: 30 }, 'ops-secret')

    expect(dashboard.points[0].passRate).toBe(0.75)
    expect(recent.runs).toEqual([])
    const [dashboardUrl, dashboardInit] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(dashboardUrl).toBe('/api/v1/ai/eval-dashboard?suite=%E5%B7%A5%E5%8D%95%E5%88%86%E7%B1%BB&days=7')
    expect(dashboardInit.headers).toMatchObject({ 'X-Operations-Token': 'ops-secret' })
    expect(dashboardInit.headers).not.toHaveProperty('Authorization')
    const [runsUrl, runsInit] = fetchMock.mock.calls[1] as [string, RequestInit]
    expect(runsUrl).toBe('/api/v1/ai/eval-runs?suite=%E5%B7%A5%E5%8D%95%E5%88%86%E7%B1%BB&days=7&limit=30')
    expect(runsInit.method).toBe('GET')
  })

  it('运维令牌被拒（403）抛出 ApiError 且不触发登录失效处理', async () => {
    const onUnauthorized = vi.fn()
    setApiAuth({ getToken: () => 'jwt-token', onUnauthorized })
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      jsonResponse({ code: 'operations_forbidden', message: 'invalid operations token' }, 403),
    )

    await expect(api.listAiJobs({}, 'wrong-token')).rejects.toMatchObject({
      status: 403,
      code: 'operations_forbidden',
    } satisfies Partial<ApiError>)
    expect(onUnauthorized).not.toHaveBeenCalled()
  })
})
