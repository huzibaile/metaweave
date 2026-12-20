// 与后端 /api/v1 契约对应的 TypeScript 类型（只消费既有 API 与 ADD-UI 扩展）。

export interface UIField {
  id: string
  name: string
  label: string
  type: string
  required: boolean
  formula?: string
  readPermission?: string
  writePermission?: string
  sortOrder: number
  referenceResourceId?: string
  defaultValue?: string
  deprecated?: boolean
}

export interface UIListSchema {
  columns: string[]
  sort: string
  pageSize: number
  filters: string[]
}

export interface UIFormSchema {
  fields: string[]
  formula: string[]
}

export interface UISchema {
  resourceId: string
  namespace?: string
  resource?: string
  name: string
  label: string
  pluralLabel?: string
  description?: string
  fields: UIField[]
  list: UIListSchema
  form: UIFormSchema
}

export interface Principal {
  principalId: string
  kind: string
}

/** POST /auth/login 的响应（DEF-053 本地账号登录）。 */
export interface LoginResponse {
  token: string
  expiresAt: string
  principalId: string
  username: string
}

export interface DocumentRecord {
  id: string
  resourceId: string
  data: Record<string, unknown>
  version: number
  docStatus: number
  archivedAt: string | null
  deletedAt: string | null
  createdAt: string
  updatedAt: string
  createdBy: string
  updatedBy: string
  orgUnitId: string
}

export interface ListResult {
  items: DocumentRecord[]
  total: number
}

export interface AggregateRow {
  group?: string
  value: number
}

export interface AggregateResult {
  agg: string
  field?: string
  rows: AggregateRow[]
  truncated?: boolean
}

export interface ActionDef {
  id: string
  name: string
  kind: string
  resourceId: string
  permission: string
  description: string
  enabled: boolean
  createdAt: string
  updatedAt: string
}

export interface ActionExecution {
  id: string
  actionId: string
  idempotencyKey: string
  principalId: string
  input: Record<string, unknown>
  status: string
  result: Record<string, unknown>
  error?: string
  createdAt: string
}

export interface Decision {
  allowed: boolean
  effect?: string
  resourceId?: string
  action?: string
  reason?: string
}

export interface DmsNode {
  id: string
  parentId: string
  type: string
  name: string
  sequence: number
  createdBy: string
  createdAt: string
}

export interface DmsDocument {
  id: string
  nodeId: string
  docType: string
  title: string
  templateId?: string
  currentVersion: number
  state: string
  lockedBy?: string
  lockedAt?: string | null
  lockExpiresAt?: string | null
  createdBy: string
  createdAt: string
  updatedAt: string
  finalizedBy?: string
  finalizedAt?: string | null
  statusReason?: string
  /** true 表示当前节点只是该文档的引用，主归属仍是 nodeId。 */
  linked?: boolean
}

export interface DmsDocumentLink {
  documentId: string
  nodeId: string
  linkedBy: string
  linkedAt: string
}

export interface DmsPreviewInfo {
  documentId: string
  versionNo: number
  sha256: string
  status: 'ready' | 'unsupported' | 'failed' | string
  format: string
  filename: string
  size: number
  cached: boolean
  reason?: string
}

export interface DmsVersion {
  id: string
  documentId: string
  versionNo: number
  sha256: string
  size: number
  filename: string
  contentType: string
  label?: string
  comment?: string
  baseVersion?: number
  uploader: string
  createdAt: string
}

export interface DmsTemplate {
  id: string
  docType: string
  name: string
  currentVersion: number
  createdBy: string
  createdAt: string
}

export interface DmsTemplateVersion {
  id: string
  templateId: string
  versionNo: number
  sha256: string
  size: number
  filename: string
  contentType: string
  uploader: string
  createdAt: string
}

export interface DmsSearchHit {
  documentId: string
  nodeId: string
  nodeName: string
  title: string
  docType: string
  state: string
  currentVersion: number
  updatedAt: string
  snippet: string
  matchedIn: 'title' | 'content' | 'both' | string
  indexStatus?: string
}

export interface DmsReindexReport {
  total: number
  indexed: number
  empty: number
  unsupported: number
  failed: number
  skipped: number
}

export interface WorkflowState {
  code: string
  name: string
  final: boolean
  assigneePermission?: string
  timeoutMinutes?: number
  escalatePermission?: string
  /** single=单人处理（默认），all=指定会签人全部通过才离开该状态（DEF-017）。 */
  signMode?: 'single' | 'all'
  signers?: string[]
}

export interface WorkflowTransition {
  action: string
  from: string
  to: string
  permission?: string
  /** 会签状态下的否决权：任一有权限会签人可触发并直接完成流转。 */
  veto?: boolean
}

export interface WorkflowDefinition {
  id: string
  resourceId: string
  logicalId: string
  name: string
  initialState: string
  version: number
  states: WorkflowState[]
  transitions: WorkflowTransition[]
  createdAt: string
  createdBy: string
}

export interface WorkflowInstance {
  id: string
  workflowId: string
  workflowVersion: number
  documentId: string
  currentState: string
  version: number
  createdAt: string
  updatedAt: string
  createdBy: string
  disposedAt?: string | null
  disposeReason?: string
}

export interface WorkflowHistory {
  id: string
  instanceId: string
  action: string
  fromState: string
  toState: string
  actor: string
  createdAt: string
}

export interface WorkflowTask {
  id: string
  instanceId: string
  resourceId: string
  documentId: string
  state: string
  requiredPermission: string
  escalatePermission?: string
  dueAt?: string | null
  escalatedAt?: string | null
  signMode?: 'single' | 'all'
  signers?: string[]
  signoffs?: Signoff[]
  createdAt: string
  updatedAt: string
}

export interface Signoff {
  taskId: string
  signerId: string
  decision: 'approve' | 'veto'
  createdAt: string
}

export interface TransitionResult {
  instance: WorkflowInstance
  history: WorkflowHistory
}

/** 设计工作台草稿（DEF-034）。metadata=元数据设计，workflow=流程设计。 */
export type DesignKind = 'metadata' | 'workflow'

/** 正在编辑某份设计草稿的在线协作者（由页面心跳维持，超过 TTL 自动消失）。 */
export interface DesignEditor {
  principalId: string
  lastSeenAt: string
}

/** 可移植设计草稿导出/导入文档（不含 id、修订号、归属与在线状态等服务器字段）。 */
export interface DesignDraftExport {
  format: 'metaweave.design-draft.v1'
  kind: DesignKind
  name: string
  definition: Record<string, unknown>
}

export interface DesignDraft {
  id: string
  kind: DesignKind
  name: string
  definition: Record<string, unknown>
  revision: number
  /** 当前在线的协作者（含本人）；不排他，多人可同时编辑。 */
  editors?: DesignEditor[]
  createdBy: string
  updatedBy: string
  createdAt: string
  updatedAt: string
}

/** 已注册的元数据实体（发布设计草稿时由既有 POST /packages 等端点返回）。 */
export interface RegisteredPackage {
  id: string
  namespace: string
  name: string
  kind: string
}

export interface RegisteredResource {
  id: string
  packageId: string
  logicalId: string
  name: string
  kind: string
  label: string
  pluralLabel?: string
}

export interface RegisteredField {
  id: string
  resourceId: string
  logicalId: string
  name: string
  type: string
}

export interface PublishRecord {
  id: string
  packageId: string
  revisionId: string
  version: string
  publishedAt: string
  publishedBy: string
}

/** AI 异步任务状态（DEF-049）。 */
export type AsyncJobStatus = 'queued' | 'running' | 'succeeded' | 'failed'

/** 持久化异步 AI 任务；input 负载永不出现在对外 JSON 中。 */
export interface AsyncJob {
  id: string
  actionId: string
  actionName: string
  principalId: string
  idempotencyKey?: string
  status: AsyncJobStatus
  attempts: number
  maxAttempts: number
  confirmed: boolean
  inputHash: string
  invocationId?: string
  leaseExpiresAt?: string
  availableAt: string
  error?: string
  inputTokens: number
  outputTokens: number
  createdAt: string
  updatedAt: string
  startedAt?: string
  finishedAt?: string
}

export type AsyncJobCounts = Record<AsyncJobStatus, number>

/** 一次离线评测留存（不含可能很大的 report，弹窗/详情请查源报告）。 */
export interface EvalRun {
  id: string
  suite: string
  capability: string
  version: string
  provider?: string
  model?: string
  startedAt: string
  total: number
  passed: number
  failed: number
  passRate: number
  avgLatencyMs: number
  inputTokens: number
  outputTokens: number
  costMicroUsd: number
  createdAt: string
}

export interface EvalTrendPoint {
  day: string
  runs: number
  passed: number
  total: number
  passRate: number
  avgLatencyMs: number
  inputTokens: number
  outputTokens: number
  costMicroUsd: number
}

export interface EvalVersionSummary {
  version: string
  capability: string
  provider?: string
  model?: string
  runs: number
  passed: number
  total: number
  passRate: number
  avgLatencyMs: number
  inputTokens: number
  outputTokens: number
  costMicroUsd: number
  latestAt: string
}

export interface EvalDashboard {
  suite?: string
  points: EvalTrendPoint[]
  versions: EvalVersionSummary[]
}
