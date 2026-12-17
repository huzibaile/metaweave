// /api/v1 端点封装。所有路径与响应形状均来自既有 Go handler 契约。

import { apiRequest, type QueryValue } from './client'
import type {
  ActionDef,
  ActionExecution,
  AggregateResult,
  Decision,
  DmsDocument,
  DmsNode,
  DmsTemplate,
  DmsTemplateVersion,
  DmsVersion,
  DocumentRecord,
  ListResult,
  Principal,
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
}

/** 幂等键：每次用户意图（提交/流转）只生成一次，重试复用；新意图重新生成。 */
export function newIdempotencyKey(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `${Date.now()}-${Math.random().toString(16).slice(2)}`
}
