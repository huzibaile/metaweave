import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from './api'
import { setApiAuth } from './client'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

describe('DMS 只读预览 API 客户端（DEF-050）', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    setApiAuth({ getToken: () => '', onUnauthorized: () => {} })
  })

  it('getDmsPreviewMeta 请求 /preview/meta 并解析元数据', async () => {
    setApiAuth({ getToken: () => 't', onUnauthorized: () => {} })
    const meta = {
      documentId: 'doc-1', versionNo: 2, sha256: 'abc', status: 'ready', format: 'pdf',
      filename: '报告.pdf', size: 123, cached: true,
    }
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(jsonResponse(meta))
    const result = await api.getDmsPreviewMeta('doc 1')
    expect(result).toEqual(meta)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/dms/documents/doc%201/preview/meta')
    expect(init.method).toBe('GET')
    expect(init.headers).toMatchObject({ Authorization: 'Bearer t' })
  })

  it('不支持的格式返回 status=unsupported 与原因', async () => {
    const info = { documentId: 'd', versionNo: 1, sha256: '', status: 'unsupported', format: 'pdf', filename: 'a.md', size: 1, cached: false, reason: '仅支持 Office 与 PDF' }
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(jsonResponse(info))
    await expect(api.getDmsPreviewMeta('d')).resolves.toMatchObject({ status: 'unsupported', reason: '仅支持 Office 与 PDF' })
  })
})
