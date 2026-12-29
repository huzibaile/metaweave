// 真实后端 E2E 的本机 OpenAI 兼容桩提供方：
// 让真实 Go 网关/异步 worker 走完整 HTTP 调用，测试成功、一次重试后成功与重试耗尽失败。
// 仅用于本机 E2E，不进入生产镜像；通过 body 中的标记控制 503，不读取任何真实密钥。
import http from 'node:http'

const port = Number(process.env.METAWEAVE_E2E_FAKE_AI_PORT ?? 18091)
const retryOnceSeen = new Map()

function reply(res, status, payload) {
  const body = JSON.stringify(payload)
  res.writeHead(status, { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(body) })
  res.end(body)
}

const server = http.createServer((req, res) => {
  if (req.method === 'GET' && req.url === '/healthz') {
    reply(res, 200, { status: 'ok' })
    return
  }
  if (req.method !== 'POST' || req.url !== '/v1/chat/completions') {
    reply(res, 404, { error: 'not found' })
    return
  }
  let raw = ''
  req.setEncoding('utf8')
  req.on('data', (chunk) => {
    raw += chunk
    if (raw.length > 1_000_000) req.destroy()
  })
  req.on('end', () => {
    let parsed
    try {
      parsed = JSON.parse(raw)
    } catch {
      reply(res, 400, { error: 'invalid json' })
      return
    }
    const marker = JSON.stringify(parsed.messages ?? parsed)
    let content = '{"summary":"E2E 异步 AI 成功摘要"}'
    if (marker.includes('retry-always')) {
      reply(res, 503, { error: 'E2E stub transient failure (always)' })
      return
    }
    if (marker.includes('retry-once')) {
      const key = parsed.model ?? 'e2e-fake-model'
      const count = (retryOnceSeen.get(key) ?? 0) + 1
      retryOnceSeen.set(key, count)
      if (count === 1) {
        reply(res, 503, { error: 'E2E stub transient failure (once)' })
        return
      }
      content = '{"summary":"E2E 异步 AI 重试后成功摘要"}'
    }
    reply(res, 200, {
      id: 'e2e-fake-completion',
      model: parsed.model ?? 'e2e-fake-model',
      choices: [{ index: 0, message: { role: 'assistant', content }, finish_reason: 'stop' }],
      usage: { prompt_tokens: 12, completion_tokens: 4, total_tokens: 16 },
    })
  })
})

server.listen(port, '127.0.0.1', () => {
  process.stdout.write(`fake-ai-provider listening on http://127.0.0.1:${port}\n`)
})

function shutdown() {
  server.close(() => process.exit(0))
  setTimeout(() => process.exit(0), 500).unref()
}
process.on('SIGTERM', shutdown)
process.on('SIGINT', shutdown)
