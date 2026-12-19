import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from './api'
import { setApiAuth } from './client'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('DMS 全文检索 API 客户端（DEF-051）', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    setApiAuth({ getToken: () => '', onUnauthorized: () => {} })
  })

  it('searchDmsDocuments 以 GET /dms/search 传递 q 与 limit，并解析命中列表', async () => {
    setApiAuth({ getToken: () => 'token-1', onUnauthorized: () => {} })
    const hit = {
      documentId: 'doc-1',
      nodeId: 'node-1',
      nodeName: '项目A',
      title: '项目验收测试报告',
      docType: '测试报告',
      state: 'draft',
      currentVersion: 1,
      updatedAt: '2026-12-19T00:00:00Z',
      snippet: '第一章 项目验收标准',
      matchedIn: 'content',
      indexStatus: 'ok',
    }
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(jsonResponse({ items: [hit], query: '验收 标准' }))

    const result = await api.searchDmsDocuments('验收 标准', 20)

    expect(result.items).toHaveLength(1)
    expect(result.items[0].matchedIn).toBe('content')
    expect(result.query).toBe('验收 标准')
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/dms/search?q=%E9%AA%8C%E6%94%B6+%E6%A0%87%E5%87%86&limit=20')
    expect(init.method).toBe('GET')
    expect(init.headers).toMatchObject({ Authorization: 'Bearer token-1' })
  })

  it('searchDmsDocuments 不传 limit 时省略该查询参数，空结果正常返回', async () => {
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(jsonResponse({ items: [], query: '不存在' }))

    const result = await api.searchDmsDocuments('不存在')

    expect(result.items).toEqual([])
    const [url] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/dms/search?q=%E4%B8%8D%E5%AD%98%E5%9C%A8')
  })

  it('reindexDmsSearch 以 POST /dms/search/reindex 触发重建并解析报告', async () => {
    setApiAuth({ getToken: () => 'admin-token', onUnauthorized: () => {} })
    const report = { total: 5, indexed: 4, empty: 0, unsupported: 1, failed: 0, skipped: 0 }
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(jsonResponse(report))

    const result = await api.reindexDmsSearch()

    expect(result).toEqual(report)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/dms/search/reindex')
    expect(init.method).toBe('POST')
    expect(init.headers).toMatchObject({ Authorization: 'Bearer admin-token' })
  })

  it('无检索权限时抛出带状态码与错误码的 ApiError', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      jsonResponse({ code: 'forbidden', message: '没有执行该操作的权限' }, 403),
    )
    await expect(api.searchDmsDocuments('验收')).rejects.toMatchObject({
      status: 403,
      code: 'forbidden',
    })
  })
})
