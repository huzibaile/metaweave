// /api/v1 端点封装。所有路径与响应形状均来自既有 Go handler 契约。

import { apiRequest, type QueryValue } from './client'
import {
  normalizePublishRecord,
  normalizeRegisteredField,
  normalizeRegisteredPackage,
  normalizeRegisteredResource,
} from './normalize'
import type {
  ActionDef,
  AsyncJob,
  AsyncJobCounts,
  AsyncJobStatus,
  ActionExecution,
  AggregateResult,
  Decision,
  DmsDocument,
  DmsDocumentLink,
  DmsNode,
  DmsPreviewInfo,
  DmsReindexReport,
  DmsSearchHit,
  DmsTemplate,
  DmsTemplateVersion,
  DmsVersion,
  DesignDraft,
  DesignDraftExport,
  DocumentRecord,
  EvalDashboard,
  EvalRun,
  ListResult,
  Principal,
  PublishRecord,
  RegisteredField,
  RegisteredPackage,
  RegisteredResource,
  UISchema,
  WorkflowDefinition,
  WorkflowHistory,
  WorkflowInstance,
  WorkflowTask,
  TransitionResult,
} from './types'

const enc = encodeURIComponent

export interface ListParams {
  limit?: number
  offset?: number
  sort?: string
  status?: number
  deleted?: string
  filters?: Record<string, string>
}

function dataPath(ns: string, res: string): string {
  return `/data/${enc(ns)}/${enc(res)}`
}

function listQuery(params: ListParams): Record<string, QueryValue> {
  const query: Record<string, QueryValue> = {
    limit: params.limit,
    offset: params.offset,
    sort: params.sort,
    status: params.status,
    deleted: params.deleted,
  }
  if (params.filters) {
    for (const [field, value] of Object.entries(params.filters)) {
      if (value !== '') query[`filter.${field}`] = value
    }
  }
  return query
}

export interface AggregateParams {
  agg: string
  field?: string
  groupBy?: string
  filters?: Record<string, string>
}

export const api = {
  me(): Promise<Principal> {
    return apiRequest<Principal>('/me')
  },

  listSchemas(): Promise<{ schemas: UISchema[] }> {
    return apiRequest<{ schemas: UISchema[] }>('/schemas')
  },

  getSchema(namespace: string, resource: string): Promise<UISchema> {
    return apiRequest<UISchema>(`/schema/${enc(namespace)}/${enc(resource)}`)
  },

  listRecords(ns: string, res: string, params: ListParams = {}): Promise<ListResult> {
    return apiRequest<ListResult>(dataPath(ns, res), { query: listQuery(params) })
  },

  aggregate(ns: string, res: string, params: AggregateParams): Promise<AggregateResult> {
    const query: Record<string, QueryValue> = {
      agg: params.agg,
      field: params.field,
      groupBy: params.groupBy,
    }
    if (params.filters) {
      for (const [field, value] of Object.entries(params.filters)) {
        if (value !== '') query[`filter.${field}`] = value
      }
    }
    return apiRequest<AggregateResult>(`${dataPath(ns, res)}/aggregate`, { query })
  },

  getRecord(ns: string, res: string, id: string): Promise<DocumentRecord> {
    return apiRequest<DocumentRecord>(`${dataPath(ns, res)}/${enc(id)}`)
  },

  createRecord(
    ns: string,
    res: string,
    data: Record<string, unknown>,
    idempotencyKey: string,
  ): Promise<DocumentRecord> {
    return apiRequest<DocumentRecord>(dataPath(ns, res), {
      method: 'POST',
      body: { data },
      idempotencyKey,
    })
  },

  updateRecord(
    ns: string,
    res: string,
    id: string,
    data: Record<string, unknown>,
    version: number,
    idempotencyKey: string,
  ): Promise<DocumentRecord> {
    return apiRequest<DocumentRecord>(`${dataPath(ns, res)}/${enc(id)}`, {
      method: 'PUT',
      body: { data, version },
      idempotencyKey,
    })
  },

  deleteRecord(ns: string, res: string, id: string): Promise<{ id?: string; deleted?: boolean }> {
    return apiRequest<{ id?: string; deleted?: boolean }>(`${dataPath(ns, res)}/${enc(id)}`, {
      method: 'DELETE',
    })
  },

  listActions(resourceId: string): Promise<{ actions?: ActionDef[] } | ActionDef[]> {
    return apiRequest<{ actions?: ActionDef[] } | ActionDef[]>('/actions', {
      query: { resourceId },
    })
  },

  executeAction(
    name: string,
    input: Record<string, unknown>,
    idempotencyKey: string,
  ): Promise<ActionExecution> {
    return apiRequest<ActionExecution>(`/actions/${enc(name)}/execute`, {
      method: 'POST',
      body: { input },
      idempotencyKey,
    })
  },

  decide(principalId: string, resourceId: string, action: string): Promise<Decision> {
    return apiRequest<Decision>('/decisions', {
      query: { principalId, resourceId, action },
    })
  },

  // ---- DMS ----
  listTree(): Promise<{ nodes: DmsNode[] }> {
    return apiRequest<{ nodes: DmsNode[] }>('/dms/tree')
  },

  createNode(input: {
    parentId: string
    type: string
    name: string
    sequence?: number
  }): Promise<DmsNode> {
    return apiRequest<DmsNode>('/dms/nodes', { method: 'POST', body: input })
  },

  deleteNode(id: string): Promise<{ deleted: string }> {
    return apiRequest<{ deleted: string }>(`/dms/nodes/${enc(id)}`, { method: 'DELETE' })
  },

  listDmsDocuments(nodeId: string): Promise<{ documents: DmsDocument[] }> {
    return apiRequest<{ documents: DmsDocument[] }>('/dms/documents', {
      query: { nodeId },
    })
  },

  createDmsDocument(input: {
    nodeId: string
    docType: string
    title: string
    templateId?: string
  }): Promise<DmsDocument> {
    return apiRequest<DmsDocument>('/dms/documents', { method: 'POST', body: input })
  },

  getDmsDocument(id: string): Promise<DmsDocument> {
    return apiRequest<DmsDocument>(`/dms/documents/${enc(id)}`)
  },

  listDmsDocumentLinks(id: string): Promise<{ links: DmsDocumentLink[] }> {
    return apiRequest<{ links: DmsDocumentLink[] }>(`/dms/documents/${enc(id)}/links`)
  },

  getDmsPreviewMeta(id: string): Promise<DmsPreviewInfo> {
    return apiRequest<DmsPreviewInfo>(`/dms/documents/${enc(id)}/preview/meta`)
  },

  linkDmsDocument(id: string, nodeId: string): Promise<DmsDocumentLink> {
    return apiRequest<DmsDocumentLink>(`/dms/documents/${enc(id)}/links`, {
      method: 'POST',
      body: { nodeId },
    })
  },

  unlinkDmsDocument(id: string, nodeId: string): Promise<{ unlinked: boolean }> {
    return apiRequest<{ unlinked: boolean }>(`/dms/documents/${enc(id)}/links/${enc(nodeId)}`, {
      method: 'DELETE',
    })
  },

  renameDmsDocument(id: string, title: string): Promise<DmsDocument> {
    return apiRequest<DmsDocument>(`/dms/documents/${enc(id)}`, {
      method: 'PATCH',
      body: { title },
    })
  },

  listDmsVersions(id: string): Promise<{ versions: DmsVersion[] }> {
    return apiRequest<{ versions: DmsVersion[] }>(`/dms/documents/${enc(id)}/versions`)
  },

  uploadDmsVersion(
    id: string,
    file: File,
    options: { label?: string; comment?: string; baseVersion?: number } = {},
  ): Promise<DmsVersion> {
    const form = new FormData()
    form.append('file', file)
    if (options.label) form.append('label', options.label)
    if (options.comment) form.append('comment', options.comment)
    if (options.baseVersion !== undefined) form.append('baseVersion', String(options.baseVersion))
    return apiRequest<DmsVersion>(`/dms/documents/${enc(id)}/versions`, { method: 'POST', formData: form })
  },

  rollbackDmsDocument(id: string, versionNo: number, comment: string): Promise<DmsVersion> {
    return apiRequest<DmsVersion>(`/dms/documents/${enc(id)}/rollback`, {
      method: 'POST',
      body: { versionNo, comment },
    })
  },

  lockDmsDocument(id: string): Promise<DmsDocument> {
    return apiRequest<DmsDocument>(`/dms/documents/${enc(id)}/lock`, { method: 'POST' })
  },

  unlockDmsDocument(id: string, force: boolean): Promise<DmsDocument> {
    return apiRequest<DmsDocument>(`/dms/documents/${enc(id)}/unlock`, {
      method: 'POST',
      body: { force },
    })
  },

  finalizeDmsDocument(id: string): Promise<DmsDocument> {
    return apiRequest<DmsDocument>(`/dms/documents/${enc(id)}/finalize`, { method: 'POST' })
  },

  reopenDmsDocument(id: string, reason: string): Promise<DmsDocument> {
    return apiRequest<DmsDocument>(`/dms/documents/${enc(id)}/reopen`, {
      method: 'POST',
      body: { reason },
    })
  },

  listDmsTemplates(): Promise<{ templates: DmsTemplate[] }> {
    return apiRequest<{ templates: DmsTemplate[] }>('/dms/templates')
  },

  createDmsTemplate(input: { docType: string; name: string }): Promise<DmsTemplate> {
    return apiRequest<DmsTemplate>('/dms/templates', { method: 'POST', body: input })
  },

  listDmsTemplateVersions(id: string): Promise<{ versions: DmsTemplateVersion[] }> {
    return apiRequest<{ versions: DmsTemplateVersion[] }>(`/dms/templates/${enc(id)}/versions`)
  },

  uploadDmsTemplateVersion(id: string, file: File): Promise<DmsTemplateVersion> {
    const form = new FormData()
    form.append('file', file)
    return apiRequest<DmsTemplateVersion>(`/dms/templates/${enc(id)}/versions`, {
      method: 'POST',
      formData: form,
    })
  },

  searchDmsDocuments(query: string, limit?: number): Promise<{ items: DmsSearchHit[]; query: string }> {
    return apiRequest<{ items: DmsSearchHit[]; query: string }>('/dms/search', {
      query: { q: query, limit },
    })
  },

  reindexDmsSearch(): Promise<DmsReindexReport> {
    return apiRequest<DmsReindexReport>('/dms/search/reindex', { method: 'POST' })
  },

  // ---- 工作流 ----
  listWorkflows(resourceId?: string): Promise<{ workflows: WorkflowDefinition[] }> {
    return apiRequest<{ workflows: WorkflowDefinition[] }>('/workflows', {
      query: { resourceId },
    })
  },

  startWorkflow(workflowId: string, documentId: string): Promise<WorkflowInstance> {
    return apiRequest<WorkflowInstance>(`/workflows/${enc(workflowId)}/instances`, {
      method: 'POST',
      body: { documentId },
    })
  },

  getWorkflowInstance(id: string): Promise<WorkflowInstance> {
    return apiRequest<WorkflowInstance>(`/workflows/instances/${enc(id)}`)
  },

  getWorkflowHistory(id: string): Promise<{ items?: WorkflowHistory[]; history?: WorkflowHistory[] }> {
    return apiRequest<{ items?: WorkflowHistory[]; history?: WorkflowHistory[] }>(
      `/workflows/instances/${enc(id)}/history`,
    )
  },

  transition(instanceId: string, action: string, idempotencyKey: string): Promise<TransitionResult> {
    return apiRequest<TransitionResult>(`/workflows/instances/${enc(instanceId)}/transitions`, {
      method: 'POST',
      body: { action },
      idempotencyKey,
    })
  },

  listWorkflowTasks(): Promise<{ items: WorkflowTask[] }> {
    return apiRequest<{ items: WorkflowTask[] }>('/workflow-tasks')
  },

  // ---- 设计工作台草稿（DEF-034） ----
  listDesignDrafts(kind?: string): Promise<{ drafts: DesignDraft[] }> {
    return apiRequest<{ drafts: DesignDraft[] }>('/design/drafts', { query: { kind } })
  },

  getDesignDraft(id: string): Promise<DesignDraft> {
    return apiRequest<DesignDraft>(`/design/drafts/${enc(id)}`)
  },

  createDesignDraft(input: {
    kind: string
    name: string
    definition: Record<string, unknown>
  }): Promise<DesignDraft> {
    return apiRequest<DesignDraft>('/design/drafts', { method: 'POST', body: input })
  },

  saveDesignDraft(
    id: string,
    input: { name: string; definition: Record<string, unknown>; baseRevision: number },
  ): Promise<DesignDraft> {
    return apiRequest<DesignDraft>(`/design/drafts/${enc(id)}`, { method: 'PUT', body: input })
  },

  deleteDesignDraft(id: string): Promise<void> {
    return apiRequest<void>(`/design/drafts/${enc(id)}`, { method: 'DELETE' })
  },

  /** 加入编辑/心跳续期：记录本人在线状态，并返回带在线协作者列表的最新草稿。 */
  touchDesignPresence(id: string): Promise<DesignDraft> {
    return apiRequest<DesignDraft>(`/design/drafts/${enc(id)}/presence`, { method: 'POST' })
  },

  /** 离开编辑：移除本人在线状态（幂等）。 */
  releaseDesignPresence(id: string): Promise<void> {
    return apiRequest<void>(`/design/drafts/${enc(id)}/presence`, { method: 'DELETE' })
  },

  /** 导出可移植草稿文档（需 design.read 或 design.manage）。 */
  exportDesignDraft(id: string): Promise<DesignDraftExport> {
    return apiRequest<DesignDraftExport>(`/design/drafts/${enc(id)}/export`)
  },

  /** 导入草稿文档创建新草稿（需 design.write 或 design.manage；不会覆盖已有草稿）。 */
  importDesignDraft(payload: DesignDraftExport): Promise<DesignDraft> {
    return apiRequest<DesignDraft>('/design/drafts/import', { method: 'POST', body: payload })
  },

  // ---- 元数据注册（设计草稿发布） ----
  registerPackage(input: {
    namespace: string
    name: string
    kind: string
  }): Promise<RegisteredPackage> {
    return apiRequest<unknown>('/packages', { method: 'POST', body: input }).then(normalizeRegisteredPackage)
  },

  registerResource(input: {
    packageId: string
    logicalId: string
    name: string
    kind: string
    label: string
    pluralLabel?: string
  }): Promise<RegisteredResource> {
    return apiRequest<unknown>('/resources', { method: 'POST', body: input }).then(normalizeRegisteredResource)
  },

  registerField(input: {
    resourceId: string
    logicalId: string
    name: string
    label: string
    type: string
    required: boolean
    unique: boolean
    indexed: boolean
    defaultValue: string
    formula: string
    referenceResourceId: string
    readPermission: string
    writePermission: string
    sortOrder: number
  }): Promise<RegisteredField> {
    return apiRequest<unknown>('/fields', { method: 'POST', body: input }).then(normalizeRegisteredField)
  },

  publishPackage(id: string, version: string): Promise<PublishRecord> {
    return apiRequest<unknown>(`/packages/${enc(id)}/publish`, {
      method: 'POST',
      body: { version },
    }).then(normalizePublishRecord)
  },

  // ---- 运维只读：AI 异步任务与离线评测留存（DEF-049） ----
  listAiJobs(params: { status?: AsyncJobStatus | ''; action?: string; limit?: number }, opsToken: string): Promise<{ jobs: AsyncJob[]; counts: AsyncJobCounts }> {
    return apiRequest<{ jobs: AsyncJob[]; counts: AsyncJobCounts }>('/ai/jobs', {
      query: { status: params.status, action: params.action, limit: params.limit },
      opsToken,
    })
  },

  getAiEvalDashboard(params: { suite?: string; days?: number }, opsToken: string): Promise<EvalDashboard> {
    return apiRequest<EvalDashboard>('/ai/eval-dashboard', { query: { suite: params.suite, days: params.days }, opsToken })
  },

  listAiEvalRuns(
    params: { suite?: string; version?: string; capability?: string; days?: number; limit?: number },
    opsToken: string,
  ): Promise<{ runs: EvalRun[] }> {
    return apiRequest<{ runs: EvalRun[] }>('/ai/eval-runs', { query: params, opsToken })
  },

  registerWorkflow(input: {
    resourceId: string
    logicalId: string
    name: string
    initialState: string
    states: Array<{
      code: string
      name: string
      final: boolean
      assigneePermission?: string
      timeoutMinutes?: number
      escalatePermission?: string
    }>
    transitions: Array<{ action: string; from: string; to: string; permission?: string }>
  }): Promise<WorkflowDefinition> {
    return apiRequest<WorkflowDefinition>('/workflows', { method: 'POST', body: input })
  },
}

/** 幂等键：每次用户意图（提交/流转）只生成一次，重试复用；新意图重新生成。 */
export function newIdempotencyKey(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `${Date.now()}-${Math.random().toString(16).slice(2)}`
}
