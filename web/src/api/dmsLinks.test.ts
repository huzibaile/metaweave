import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from './api'
import { setApiAuth } from './client'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('DMS 多归属引用 API 客户端（DEF-052）', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    setApiAuth({ getToken: () => '', onUnauthorized: () => {} })
  })

  it('linkDmsDocument POST /dms/documents/{id}/links 并编码路径中的节点 ID', async () => {
    setApiAuth({ getToken: () => 't', onUnauthorized: () => {} })
    const link = { documentId: 'doc-1', nodeId: 'node/a', linkedBy: 'u1', linkedAt: '2026-12-20T00:00:00Z' }
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(jsonResponse(link, 201))

    const result = await api.linkDmsDocument('doc-1', 'node/a')

    expect(result).toEqual(link)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/dms/documents/doc-1/links')
    expect(init.method).toBe('POST')
    expect(init.body).toBe(JSON.stringify({ nodeId: 'node/a' }))
    expect(init.headers).toMatchObject({ Authorization: 'Bearer t' })
  })

  it('unlinkDmsDocument 对文档与节点 ID 做 URL 编码并使用 DELETE', async () => {
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(jsonResponse({ unlinked: true, documentId: 'doc 1', nodeId: 'node/2' }))

    const result = await api.unlinkDmsDocument('doc 1', 'node/2')

    expect(result.unlinked).toBe(true)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/dms/documents/doc%201/links/node%2F2')
    expect(init.method).toBe('DELETE')
  })

  it('listDmsDocumentLinks GET 引用列表并解析', async () => {
    const links = [{ documentId: 'd1', nodeId: 'n1', linkedBy: 'u', linkedAt: '2026-12-20T00:00:00Z' }]
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(jsonResponse({ links }))
    const result = await api.listDmsDocumentLinks('d1')
    expect(result.links).toEqual(links)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/dms/documents/d1/links')
    expect(init.method).toBe('GET')
  })
})
