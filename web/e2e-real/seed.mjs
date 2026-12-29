// 真实后端 E2E 种子：只通过公开 HTTP API（+ 与后端共享的 JWT 密钥签发测试令牌）
// 在一个全新的数据库上创建验收数据。脚本可重复执行之前应先重建数据库。
//
// 用法：METAWEAVE_AUTH_JWT_SECRET=... node web/e2e-real/seed.mjs
import { execFileSync } from 'node:child_process'
import { createHmac, randomUUID } from 'node:crypto'
import { mkdirSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const BASE = process.env.METAWEAVE_E2E_BASE_URL ?? 'http://127.0.0.1:18080'
const SECRET = process.env.METAWEAVE_AUTH_JWT_SECRET ?? ''
const ISSUER = process.env.METAWEAVE_AUTH_JWT_ISSUER || 'metaweave'
const STATE_FILE = process.env.METAWEAVE_E2E_STATE_FILE ?? join(dirname(fileURLToPath(import.meta.url)), '.seed-state.json')
if (SECRET.length < 32) throw new Error('METAWEAVE_AUTH_JWT_SECRET (>=32 bytes) is required')

function b64url(value) {
  return Buffer.from(value).toString('base64url')
}

function sign(subject, kind = 'user', ttlSeconds = 7200) {
  const now = Math.floor(Date.now() / 1000)
  const header = b64url(JSON.stringify({ alg: 'HS256', typ: 'JWT' }))
  const payload = b64url(JSON.stringify({ sub: subject, iss: ISSUER, kind, exp: now + ttlSeconds }))
  const signature = createHmac('sha256', SECRET).update(`${header}.${payload}`).digest('base64url')
  return `${header}.${payload}.${signature}`
}

async function api(method, path, { token, body, headers = {}, expect = [200, 201, 204] } = {}) {
  const init = { method, headers: { authorization: `Bearer ${token}`, ...headers } }
  if (body instanceof FormData) init.body = body
  else if (body !== undefined) {
    init.body = JSON.stringify(body)
    init.headers['content-type'] = 'application/json'
  }
  const response = await fetch(`${BASE}/api/v1${path}`, init)
  const text = await response.text()
  let parsed = null
  try { parsed = text ? JSON.parse(text) : null } catch { parsed = text }
  if (!expect.includes(response.status)) {
    throw new Error(`${method} ${path} -> ${response.status}: ${text}`)
  }
  return { status: response.status, body: parsed }
}

const bootstrapSubject = randomUUID()
const bootstrap = sign(bootstrapSubject)

// 1. 主体（验收用户）。后续令牌的 sub 使用服务端生成的 principal.id。
const principal = (await api('POST', '/principals', {
  token: bootstrap,
  body: { kind: 'user', name: 'E2E 验收用户', email: 'e2e@metaweave.local' },
})).body
const token = sign(principal.id)
const operator = token

// 角色、DMS 授权要早于任何 DMS 操作（METAWEAVE_DMS_ENFORCE_PERMISSIONS=true 时服务端会判定）。
const role = (await api('POST', '/roles', { token: operator, body: { name: 'e2e_reviewer', description: '真实 E2E 评审角色' } })).body
for (const action of ['dms.read', 'dms.write', 'dms.finalize', 'dms.admin']) {
  await api('POST', '/grants', { token: operator, body: { roleId: role.id, resourceId: 'dms', action, effect: 'allow' } })
}
// 设计工作台（DEF-034）：按 ADR-058 细粒度权限授予读写；管理兼容别名 design.manage 不再使用。
for (const action of ['design.read', 'design.write']) {
  await api('POST', '/grants', { token: operator, body: { roleId: role.id, resourceId: 'design', action, effect: 'allow' } })
}
await api('POST', '/role-assignments', { token: operator, body: { principalId: principal.id, roleId: role.id } })
// 验收用户（operator）另有发布角色；复核人故意没有 design.publish，验证发布入口门控。
const publisherRole = (await api('POST', '/roles', { token: operator, body: { name: 'e2e_design_publisher', description: '真实 E2E 设计发布角色' } })).body
await api('POST', '/grants', { token: operator, body: { roleId: publisherRole.id, resourceId: 'design', action: 'design.publish', effect: 'allow' } })
await api('POST', '/role-assignments', { token: operator, body: { principalId: principal.id, roleId: publisherRole.id } })
// 只读验收用户（仅 design.read），验证只读查看者看不到新建/保存/发布入口。
const reader = (await api('POST', '/principals', {
  token: operator,
  body: { kind: 'user', name: 'E2E 只读设计师', email: 'e2e-designer-reader@metaweave.local' },
})).body
const readerToken = sign(reader.id)
const readerRole = (await api('POST', '/roles', { token: operator, body: { name: 'e2e_design_reader', description: '真实 E2E 设计只读角色' } })).body
await api('POST', '/grants', { token: operator, body: { roleId: readerRole.id, resourceId: 'design', action: 'design.read', effect: 'allow' } })
await api('POST', '/role-assignments', { token: operator, body: { principalId: reader.id, roleId: readerRole.id } })

// 第二个真实用户：定稿遵循四眼复核（定稿人必须是当前版本上传者以外的成员），
// 所以真实流程里必须由另一个已认证主体完成「定稿」。给复核人同样的角色。
const reviewer = (await api('POST', '/principals', {
  token: operator,
  body: { kind: 'user', name: 'E2E 复核人', email: 'e2e-reviewer@metaweave.local' },
})).body
const reviewerToken = sign(reviewer.id)
await api('POST', '/role-assignments', { token: operator, body: { principalId: reviewer.id, roleId: role.id } })

// 2. 虚构但真实发布的元数据包 e2e_inspection / inspection_order。
const pkg = (await api('POST', '/packages', {
  token: operator,
  body: { namespace: 'e2e_inspection', name: 'E2E 检验单', kind: 'industry' },
})).body
const resource = (await api('POST', '/resources', {
  token: operator,
  body: { packageId: pkg.ID, logicalId: 'inspection_order', name: 'inspection_order', kind: 'document', label: '检验单', pluralLabel: '检验单' },
})).body
const fieldDefs = [
  { logicalId: 'code', name: 'code', label: '编号', type: 'string', required: true, sortOrder: 1 },
  { logicalId: 'title', name: 'title', label: '标题', type: 'string', sortOrder: 2 },
  { logicalId: 'status', name: 'status', label: '状态', type: 'string', sortOrder: 3 },
  { logicalId: 'amount', name: 'amount', label: '金额', type: 'decimal', sortOrder: 4 },
]
for (const f of fieldDefs) {
  await api('POST', '/fields', { token: operator, body: { resourceId: resource.ID, ...f } })
}
await api('POST', `/packages/${pkg.ID}/publish`, { token: operator, body: { version: '1.0.0' } })
const schemas = (await api('GET', '/schemas', { token: operator })).body.schemas
if (!schemas.some((s) => s.namespace === 'e2e_inspection' && s.resource === 'inspection_order')) {
  throw new Error('published schema e2e_inspection/inspection_order not listed by /schemas')
}

// 3. 两条真实记录（第一条来自表单，第二条由种子创建，供列表/详情/编辑使用）。
const record1 = (await api('POST', '/data/e2e_inspection/inspection_order', {
  token: operator,
  headers: { 'idempotency-key': randomUUID() },
  body: { data: { code: 'INS-001', title: '首件检验', status: 'open', amount: '12.50' } },
})).body
const record2 = (await api('POST', '/data/e2e_inspection/inspection_order', {
  token: operator,
  headers: { 'idempotency-key': randomUUID() },
  body: { data: { code: 'INS-002', title: '出厂检验', status: 'draft', amount: '99.90' } },
})).body

// 4. DMS：空间 → 项目 → 文档 → 两个版本。
const space = (await api('POST', '/dms/nodes', {
  token: operator, body: { parentId: '', type: 'space', name: '交付一区', sequence: 1 },
})).body
const project = (await api('POST', '/dms/nodes', {
  token: operator, body: { parentId: space.id, type: 'project', name: '项目A', sequence: 1 },
})).body
const dmsDoc = (await api('POST', '/dms/documents', {
  token: operator, body: { nodeId: project.id, docType: '设计说明', title: '架构设计说明' },
})).body
async function upload(documentId, filename, content, label, comment, baseVersion) {
  const form = new FormData()
  form.append('file', new Blob([content], { type: 'text/plain' }), filename)
  form.append('label', label)
  form.append('comment', comment)
  form.append('baseVersion', String(baseVersion))
  return (await api('POST', `/dms/documents/${documentId}/versions`, { token: operator, body: form })).body
}
const version1 = await upload(dmsDoc.id, '架构设计说明-v1.txt', '初稿内容', '初稿', '初稿', 0)
const version2 = await upload(dmsDoc.id, '架构设计说明-v2.txt', '评审稿内容', '评审稿', '按评审意见修改', 1)

// 4b. DMS 全文检索（DEF-051）验收数据：独立空间/项目/模板，不改变既有验收文档与计数。
const searchSpace = (await api('POST', '/dms/nodes', {
  token: operator, body: { parentId: '', type: 'space', name: '检索空间', sequence: 2 },
})).body
const searchProject = (await api('POST', '/dms/nodes', {
  token: operator, body: { parentId: searchSpace.id, type: 'project', name: '检索项目', sequence: 1 },
})).body
async function uploadSearch(documentId, filename, content, mimeType, label, comment, baseVersion) {
  const form = new FormData()
  form.append('file', new Blob([content], { type: mimeType }), filename)
  form.append('label', label)
  form.append('comment', comment)
  form.append('baseVersion', String(baseVersion))
  return (await api('POST', `/dms/documents/${documentId}/versions`, { token: operator, body: form })).body
}
const searchTemplate = (await api('POST', '/dms/templates', {
  token: operator, body: { docType: '检索模板类型', name: '带背景的验收模板' },
})).body
{
  const form = new FormData()
  form.append('file', new Blob(['# 模板背景：检索模板初始化背景说明'], { type: 'text/markdown' }), 'search-template.md')
  await api('POST', `/dms/templates/${searchTemplate.id}/versions`, { token: operator, body: form })
}
const searchReport = (await api('POST', '/dms/documents', {
  token: operator, body: { nodeId: searchProject.id, docType: '测试报告', title: '项目验收测试报告' },
})).body
await uploadSearch(
  searchReport.id,
  '验收测试报告.md',
  '# 第一章 项目验收标准\n接口设计回归验证，掌上验收流程说明。',
  'text/markdown',
  '初稿',
  '检索种子 v1',
  0,
)
const searchHistory = (await api('POST', '/dms/documents', {
  token: operator, body: { nodeId: searchProject.id, docType: '设计说明', title: '历史版本说明文档' },
})).body
await uploadSearch(searchHistory.id, 'history-v1.txt', '旧版唯一词条只存在于历史归档', 'text/plain', '初版', '检索种子旧版', 0)
await uploadSearch(searchHistory.id, 'history-v2.txt', '当前正文改写为在线审批与新版交付说明', 'text/plain', '改版', '检索种子新版', 1)
const searchBinary = (await api('POST', '/dms/documents', {
  token: operator, body: { nodeId: searchProject.id, docType: '其他资料', title: '归档扫描件汇编' },
})).body
await uploadSearch(searchBinary.id, 'scan.bin', '二进制唯一词条不会入库', 'application/octet-stream', '扫描件', '不可提取正文', 0)
const searchTemplateDoc = (await api('POST', '/dms/documents', {
  token: operator,
  body: { nodeId: searchProject.id, docType: '检索模板类型', title: '模板初始化需求说明', templateId: searchTemplate.id },
})).body

// 5. 工作流：待评审状态给 e2e.review 权限，授权给验收用户，启动实例生成真实待办。
const workflow = (await api('POST', '/workflows', {
  token: operator,
  body: {
    resourceId: resource.ID,
    logicalId: 'inspection_review',
    name: '检验单评审',
    initialState: 'pending_review',
    states: [
      { code: 'pending_review', name: '待评审', assigneePermission: 'e2e.review', escalatePermission: 'e2e.review', timeoutMinutes: 60 },
      { code: 'approved', name: '已通过', final: true },
    ],
    transitions: [{ action: 'approve', from: 'pending_review', to: 'approved', permission: 'e2e.review' }],
  },
})).body
for (const action of ['e2e.review', 'document.update', 'document.read', 'document.create']) {
  await api('POST', '/grants', { token: operator, body: { roleId: role.id, resourceId: resource.ID, action, effect: 'allow' } })
}
const instance = (await api('POST', `/workflows/${workflow.id}/instances`, {
  token: operator, body: { documentId: record1.id },
})).body
const tasks = (await api('GET', '/workflow-tasks', { token: operator })).body.items
if (!tasks.some((t) => t.instanceId === instance.id)) throw new Error('workflow task was not created for the e2e principal')

// 6. 本地账号（DEF-053）：通过运维 CLI 创建账号（口令只经 stdin 传递），
// 再把它加入同一个角色，使账号登录后的权限与令牌登录一致。
let accountState
let lockAccountState
if (process.env.METAWEAVE_E2E_BIN) {
  const accountUsername = process.env.METAWEAVE_E2E_ACCOUNT_USERNAME ?? 'e2e_operator'
  const accountPassword = process.env.METAWEAVE_E2E_ACCOUNT_PASSWORD ?? 'E2E-account-pass-2026'
  const lockUsername = `${accountUsername}_lock`
  const lockPassword = process.env.METAWEAVE_E2E_LOCK_PASSWORD ?? 'E2E-lock-pass-2026'
  const createAccount = (username, displayName, email, password) => {
    const output = execFileSync(process.env.METAWEAVE_E2E_BIN, [
      'account', 'create', '--username', username, '--display-name', displayName, '--email', email,
    ], { input: `${password}\n`, env: process.env, encoding: 'utf8' })
    const match = /principal id: ([0-9a-f-]+)/.exec(output)
    if (!match) throw new Error(`account create output unexpected: ${output}`)
    return match[1]
  }
  const accountPrincipalId = createAccount(accountUsername, 'E2E 账号用户', 'e2e-account@metaweave.local', accountPassword)
  const lockPrincipalId = createAccount(lockUsername, 'E2E 锁定演练', 'e2e-lock@metaweave.local', lockPassword)
  for (const principalId of [accountPrincipalId, lockPrincipalId]) {
    await api('POST', '/role-assignments', { token: operator, body: { principalId, roleId: role.id } })
  }
  accountState = { username: accountUsername, password: accountPassword, principalId: accountPrincipalId }
  lockAccountState = { username: lockUsername, password: lockPassword, principalId: lockPrincipalId }
}

// 7. AI 异步任务与评测留存（DEF-049）：真实网关 HTTP 调用本机桩提供方。
// 验收角色获 ai.invoke 授权；动作绑定真实资源，权限检查走真实授权决策。
await api('POST', '/grants', { token: operator, body: { roleId: role.id, resourceId: resource.ID, action: 'ai.invoke', effect: 'allow' } })
const aiAction = (await api('POST', '/ai/actions', {
  token: operator,
  body: {
    name: 'e2e.summarize',
    description: 'E2E 异步摘要动作',
    promptVersion: 'v1',
    promptTemplate: '请用一句话总结输入内容',
    capability: 'summarization',
    inputSchema: { type: 'object', required: ['text'], properties: { text: { type: 'string' } } },
    outputSchema: { type: 'object', required: ['summary'], properties: { summary: { type: 'string' } } },
    permission: 'ai.invoke',
    resourceId: resource.ID,
    dataClassification: 'internal',
    requiresConfirmation: false,
    maxContextTokens: 1024,
    timeoutMillis: 5000,
    maxRetries: 1,
    quotaPerMinute: 0,
    fallback: 'manual',
    enabled: true,
  },
})).body

async function enqueueJob(key, text) {
  const response = await api('POST', '/ai/actions/e2e.summarize/enqueue', {
    token: operator,
    headers: { 'idempotency-key': key },
    body: { input: { text }, confirmed: false },
    expect: [202],
  })
  return response.body
}
const successJob = await enqueueJob('e2e-ai-success-1', '需要成功摘要的验收文本')
const retryOnceJob = await enqueueJob('e2e-ai-retry-once-1', 'retry-once 需要一次重试后成功')
const retryAlwaysJob = await enqueueJob('e2e-ai-retry-always-1', 'retry-always 每次暂时失败')

async function waitJob(id, label, predicate) {
  const deadline = Date.now() + 25000
  let last = null
  while (Date.now() < deadline) {
    last = (await api('GET', `/ai/jobs/${id}`, { token: operator })).body
    if (predicate(last)) return last
    await new Promise((resolve) => setTimeout(resolve, 150))
  }
  throw new Error(`AI async job ${label} (${id}) did not reach expected state: ${JSON.stringify(last)}`)
}
const successFinal = await waitJob(successJob.id, 'success', (j) => j.status === 'succeeded')
if (successFinal.attempts !== 1 || successFinal.inputTokens !== 12 || successFinal.outputTokens !== 4 || successFinal.invocationId === undefined) {
  throw new Error(`unexpected success job final state: ${JSON.stringify(successFinal)}`)
}
if ('input' in successFinal) throw new Error('async job response must not expose input payload')
const retryOnceFinal = await waitJob(retryOnceJob.id, 'retry-once', (j) => j.status === 'succeeded')
if (retryOnceFinal.attempts !== 2) throw new Error(`retry-once should need 2 attempts: ${JSON.stringify(retryOnceFinal)}`)
const retryAlwaysFinal = await waitJob(retryAlwaysJob.id, 'retry-always', (j) => j.status === 'failed')
if (retryAlwaysFinal.attempts !== 2 || !retryAlwaysFinal.error) {
  throw new Error(`retry-always should exhaust 2 attempts with error: ${JSON.stringify(retryAlwaysFinal)}`)
}
// 幂等重放：相同幂等键返回同一任务，不新建任务。
const replayed = await api('POST', '/ai/actions/e2e.summarize/enqueue', {
  token: operator,
  headers: { 'idempotency-key': 'e2e-ai-success-1' },
  body: { input: { text: '重复提交不应新建任务' }, confirmed: false },
  expect: [202],
})
if (replayed.body.id !== successJob.id) throw new Error('async enqueue idempotency replay returned a different job')

// 评测留存只经受控运维端点写入（X-Operations-Token），只读看板由此聚合趋势和版本对比。
const OPS_TOKEN = process.env.METAWEAVE_E2E_OPERATIONS_TOKEN ?? ''
if (OPS_TOKEN.length < 16) throw new Error('METAWEAVE_E2E_OPERATIONS_TOKEN (>=16 bytes) is required')
async function opsApi(method, path, body) {
  const response = await fetch(`${BASE}/api/v1${path}`, {
    method,
    headers: { 'content-type': 'application/json', 'x-operations-token': OPS_TOKEN },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await response.text()
  let parsed = null
  try { parsed = text ? JSON.parse(text) : null } catch { parsed = text }
  if (response.status < 200 || response.status >= 300) throw new Error(`ops ${method} ${path} -> ${response.status}: ${text}`)
  return parsed
}
const nowMs = Date.now()
const evalSuite = 'e2e-summarization'
const evalRuns = [
  { version: 'v1', startedAt: new Date(nowMs - 24 * 3600 * 1000).toISOString(), total: 4, passed: 2, failed: 2, avgLatencyMs: 1100, inputTokens: 1250, outputTokens: 310, costMicroUsd: 280, report: { cases: [{ id: 'v1-old', ok: false }] } },
  { version: 'v1', startedAt: new Date(nowMs - 30 * 60 * 1000).toISOString(), total: 4, passed: 3, failed: 1, avgLatencyMs: 900, inputTokens: 1200, outputTokens: 300, costMicroUsd: 270, report: { cases: [{ id: 'v1-new', ok: true }] } },
  { version: 'v2', startedAt: new Date(nowMs - 10 * 60 * 1000).toISOString(), total: 4, passed: 4, failed: 0, avgLatencyMs: 720, inputTokens: 1000, outputTokens: 250, costMicroUsd: 210, report: { cases: [{ id: 'v2-a', ok: true }] } },
]
const recordedEval = []
for (const item of evalRuns) {
  recordedEval.push(await opsApi('POST', '/ai/eval-runs', {
    suite: evalSuite,
    capability: 'summarization',
    version: item.version,
    provider: 'e2e-fake',
    model: 'e2e-fake-model',
    startedAt: item.startedAt,
    total: item.total,
    passed: item.passed,
    failed: item.failed,
    avgLatencyMs: item.avgLatencyMs,
    inputTokens: item.inputTokens,
    outputTokens: item.outputTokens,
    costMicroUsd: item.costMicroUsd,
    report: item.report,
  }))
}
const ai = {
  actionId: aiAction.ID ?? aiAction.id,
  actionName: 'e2e.summarize',
  jobs: { success: successJob.id, retryOnce: retryOnceJob.id, retryAlways: retryAlwaysJob.id },
  evalSuite,
  evalRunIds: recordedEval.map((r) => r.id),
}

const state = {
  baseUrl: BASE,
  principal,
  token,
  reviewer: { id: reviewer.id, name: reviewer.name, email: reviewer.email },
  reviewerToken,
  reader: { id: reader.id, name: reader.name, email: reader.email },
  readerToken,
  resource: { namespace: 'e2e_inspection', resource: 'inspection_order', resourceId: resource.ID },
  recordIds: [record1.id, record2.id],
  dms: { spaceId: space.id, projectId: project.id, documentId: dmsDoc.id, versionIds: [version1.id, version2.id] },
  search: {
    spaceId: searchSpace.id,
    projectId: searchProject.id,
    templateId: searchTemplate.id,
    documentIds: {
      report: searchReport.id,
      history: searchHistory.id,
      binary: searchBinary.id,
      template: searchTemplateDoc.id,
    },
  },
  workflow: { id: workflow.id, instanceId: instance.id, taskId: tasks.find((t) => t.instanceId === instance.id)?.id },
  account: accountState,
  lockAccount: lockAccountState,
  ai,
}
mkdirSync(dirname(STATE_FILE), { recursive: true })
writeFileSync(STATE_FILE, JSON.stringify(state, null, 2))
process.stdout.write(`${JSON.stringify(state)}\n`)
