// 设计工作台的定义模型、默认值、JSON 互转与校验（DEF-034）。
// 纯函数、无 Vue 依赖，便于单元测试；发布时映射到既有元数据/工作流注册端点。

export type DesignDraftKind = 'metadata' | 'workflow'

export const DESIGN_KINDS: Array<{ value: DesignDraftKind; label: string; hint: string }> = [
  { value: 'metadata', label: '元数据设计', hint: '应用包、资源与字段（含公式字段）' },
  { value: 'workflow', label: '流程设计', hint: '状态、操作与流转条件' },
]

export const PACKAGE_KINDS = [
  { value: 'application', label: '应用包（application）' },
  { value: 'industry', label: '行业包（industry）' },
  { value: 'common', label: '公共包（common）' },
  { value: 'customer_extension', label: '客户扩展包（customer_extension）' },
  { value: 'kernel', label: '内核包（kernel）' },
]

export const RESOURCE_KINDS = [
  { value: 'entity', label: '实体（entity）' },
  { value: 'document', label: '文档（document）' },
  { value: 'workflow_task', label: '流程任务（workflow_task）' },
]

export const FIELD_TYPES = [
  { value: 'string', label: '短文本（string）' },
  { value: 'text', label: '长文本（text）' },
  { value: 'integer', label: '整数（integer）' },
  { value: 'decimal', label: '小数（decimal）' },
  { value: 'boolean', label: '布尔（boolean）' },
  { value: 'date', label: '日期（date）' },
  { value: 'datetime', label: '日期时间（datetime）' },
  { value: 'reference', label: '引用（reference）' },
  { value: 'formula', label: '公式（formula）' },
]

export interface MetadataFieldDef {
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
}

export interface MetadataResourceDef {
  logicalId: string
  name: string
  kind: string
  label: string
  pluralLabel: string
  fields: MetadataFieldDef[]
}

export interface MetadataDefinition {
  namespace: string
  name: string
  kind: string
  version: string
  resources: MetadataResourceDef[]
}

export interface WorkflowStateDef {
  code: string
  name: string
  final: boolean
  assigneePermission: string
  timeoutMinutes: number
  escalatePermission: string
  signMode?: string
  signers?: string[]
}

export interface WorkflowTransitionDef {
  action: string
  from: string
  to: string
  permission: string
  veto?: boolean
}

export interface WorkflowDefinitionDraft {
  resourceId: string
  logicalId: string
  name: string
  initialState: string
  states: WorkflowStateDef[]
  transitions: WorkflowTransitionDef[]
}

export type DesignDefinition = MetadataDefinition | WorkflowDefinitionDraft

export function newField(sortOrder = 1): MetadataFieldDef {
  return {
    logicalId: '',
    name: '',
    label: '',
    type: 'string',
    required: false,
    unique: false,
    indexed: false,
    defaultValue: '',
    formula: '',
    referenceResourceId: '',
    readPermission: '',
    writePermission: '',
    sortOrder,
  }
}

export function newResource(): MetadataResourceDef {
  return {
    logicalId: '',
    name: '',
    kind: 'entity',
    label: '',
    pluralLabel: '',
    fields: [newField(1)],
  }
}

export function newMetadataDefinition(): MetadataDefinition {
  return {
    namespace: '',
    name: '',
    kind: 'application',
    version: '1.0.0',
    resources: [newResource()],
  }
}

export function newWorkflowState(code = ''): WorkflowStateDef {
  return {
    code,
    name: '',
    final: false,
    assigneePermission: '',
    timeoutMinutes: 0,
    escalatePermission: '',
    signMode: 'single',
    signers: [],
  }
}

export function newWorkflowTransition(): WorkflowTransitionDef {
  return { action: '', from: '', to: '', permission: '', veto: false }
}

export function newWorkflowDefinition(): WorkflowDefinitionDraft {
  return {
    resourceId: '',
    logicalId: '',
    name: '',
    initialState: 'draft',
    states: [
      { ...newWorkflowState('draft'), name: '草稿' },
      { ...newWorkflowState('done'), name: '已完成', final: true },
    ],
    transitions: [{ action: 'complete', from: 'draft', to: 'done', permission: '', veto: false }],
  }
}

/** 新建设计草稿时使用的初始定义。 */
export function defaultDefinition(kind: DesignDraftKind): DesignDefinition {
  return kind === 'workflow' ? newWorkflowDefinition() : newMetadataDefinition()
}

function asText(value: unknown, fallback = ''): string {
  return typeof value === 'string' ? value : fallback
}

function asNumber(value: unknown, fallback = 0): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback
}

function asBool(value: unknown, fallback = false): boolean {
  return typeof value === 'boolean' ? value : fallback
}

function asRecord(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {}
}

function asArray(value: unknown): unknown[] {
  return Array.isArray(value) ? value : []
}

function fieldFromUnknown(raw: unknown): MetadataFieldDef {
  const r = asRecord(raw)
  return {
    logicalId: asText(r.logicalId),
    name: asText(r.name),
    label: asText(r.label),
    type: asText(r.type, 'string'),
    required: asBool(r.required),
    unique: asBool(r.unique),
    indexed: asBool(r.indexed),
    defaultValue: asText(r.defaultValue),
    formula: asText(r.formula),
    referenceResourceId: asText(r.referenceResourceId),
    readPermission: asText(r.readPermission),
    writePermission: asText(r.writePermission),
    sortOrder: asNumber(r.sortOrder, 1),
  }
}

function resourceFromUnknown(raw: unknown): MetadataResourceDef {
  const r = asRecord(raw)
  const fields = asArray(r.fields).map(fieldFromUnknown)
  return {
    logicalId: asText(r.logicalId),
    name: asText(r.name),
    kind: asText(r.kind, 'entity'),
    label: asText(r.label),
    pluralLabel: asText(r.pluralLabel),
    fields: fields.length > 0 ? fields : [newField(1)],
  }
}

/** 把服务端返回的任意 JSON 定义收敛为可编辑的元数据设计结构（缺省补默认值）。 */
export function metadataFromUnknown(raw: Record<string, unknown>): MetadataDefinition {
  const r = asRecord(raw)
  const resources = asArray(r.resources).map(resourceFromUnknown)
  return {
    namespace: asText(r.namespace),
    name: asText(r.name),
    kind: asText(r.kind, 'application'),
    version: asText(r.version, '1.0.0'),
    resources: resources.length > 0 ? resources : [newResource()],
  }
}

function stateFromUnknown(raw: unknown): WorkflowStateDef {
  const r = asRecord(raw)
  const signMode = asText(r.signMode)
  return {
    code: asText(r.code),
    name: asText(r.name),
    final: asBool(r.final),
    assigneePermission: asText(r.assigneePermission),
    timeoutMinutes: asNumber(r.timeoutMinutes, 0),
    escalatePermission: asText(r.escalatePermission),
    signMode: signMode === 'all' ? 'all' : 'single',
    signers: asArray(r.signers)
      .map((item) => asText(item))
      .filter((item) => item.length > 0),
  }
}

function transitionFromUnknown(raw: unknown): WorkflowTransitionDef {
  const r = asRecord(raw)
  return {
    action: asText(r.action),
    from: asText(r.from),
    to: asText(r.to),
    permission: asText(r.permission),
    veto: asBool(r.veto),
  }
}

/** 把服务端返回的任意 JSON 定义收敛为可编辑的流程设计结构（缺省补默认值）。 */
export function workflowFromUnknown(raw: Record<string, unknown>): WorkflowDefinitionDraft {
  const r = asRecord(raw)
  const states = asArray(r.states).map(stateFromUnknown)
  const transitions = asArray(r.transitions).map(transitionFromUnknown)
  const fallback = newWorkflowDefinition()
  return {
    resourceId: asText(r.resourceId),
    logicalId: asText(r.logicalId),
    name: asText(r.name),
    initialState: asText(r.initialState, states[0]?.code ?? ''),
    states: states.length > 0 ? states : fallback.states,
    transitions: Array.isArray(r.transitions) ? transitions : fallback.transitions,
  }
}

/** 依据草稿类型把服务端 JSON 定义收敛为可编辑结构。 */
export function definitionFromDraft(
  kind: DesignDraftKind,
  raw: Record<string, unknown>,
): DesignDefinition {
  return kind === 'workflow' ? workflowFromUnknown(raw) : metadataFromUnknown(raw)
}

/** 深拷贝为可提交的纯 JSON 对象（与可视化表单解耦）。 */
export function serializeDefinition(def: DesignDefinition): Record<string, unknown> {
  return JSON.parse(JSON.stringify(def)) as Record<string, unknown>
}

export function definitionToJson(def: DesignDefinition): string {
  return JSON.stringify(def, null, 2)
}

export interface ParsedDefinition {
  ok: boolean
  definition?: DesignDefinition
  raw?: Record<string, unknown>
  error?: string
}

/** 解析 JSON 编辑区文本；必须是 JSON 对象，否则返回可展示的错误。 */
export function parseDefinitionJson(kind: DesignDraftKind, text: string): ParsedDefinition {
  let parsed: unknown
  try {
    parsed = JSON.parse(text)
  } catch (caught) {
    const detail = caught instanceof Error ? caught.message : '语法错误'
    return { ok: false, error: `定义不是合法的 JSON：${detail}` }
  }
  if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { ok: false, error: '定义必须是 JSON 对象（以 { 开头）。' }
  }
  const raw = parsed as Record<string, unknown>
  return { ok: true, definition: definitionFromDraft(kind, raw), raw }
}

const IDENT = /^[a-z][a-z0-9_]{0,47}$/
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

const IDENT_HINT = '只能包含小写字母、数字和下划线，以字母开头且不超过 48 个字符'

/** 校验元数据设计；返回人类可读的问题清单（空数组表示可发布）。 */
export function validateMetadataDefinition(def: MetadataDefinition): string[] {
  const errors: string[] = []
  const namespace = def.namespace.trim()
  if (!namespace) errors.push('包命名空间（namespace）必填')
  else if (!IDENT.test(namespace)) errors.push(`包命名空间${IDENT_HINT}`)
  if (!def.name.trim()) errors.push('包名称必填')
  if (!PACKAGE_KINDS.some((k) => k.value === def.kind)) {
    errors.push(`包类型 ${def.kind} 不在允许取值内`)
  }
  if (!def.version.trim()) errors.push('发布版本（version）必填')
  if (def.resources.length === 0) errors.push('至少需要一个资源')

  const resourceIds = new Set<string>()
  def.resources.forEach((res, index) => {
    const prefix = `资源 #${index + 1}`
    const logicalId = res.logicalId.trim()
    if (!logicalId) errors.push(`${prefix}：资源标识（logicalId）必填`)
    else if (!IDENT.test(logicalId)) errors.push(`${prefix}：资源标识${IDENT_HINT}`)
    else if (resourceIds.has(logicalId)) errors.push(`${prefix}：资源标识 ${logicalId} 重复`)
    else resourceIds.add(logicalId)
    if (!res.name.trim()) errors.push(`${prefix}：资源名称（name）必填`)
    if (!RESOURCE_KINDS.some((k) => k.value === res.kind)) {
      errors.push(`${prefix}：资源类型 ${res.kind} 不在允许取值内`)
    }
    if (!res.label.trim()) errors.push(`${prefix}：显示名（label）必填`)
    if (res.fields.length === 0) errors.push(`${prefix}：至少需要一个字段`)

    const fieldIds = new Set<string>()
    res.fields.forEach((field, fieldIndex) => {
      const fp = `${prefix} · 字段 #${fieldIndex + 1}`
      const fid = field.logicalId.trim()
      if (!fid) errors.push(`${fp}：字段标识（logicalId）必填`)
      else if (!IDENT.test(fid)) errors.push(`${fp}：字段标识${IDENT_HINT}`)
      else if (fieldIds.has(fid)) errors.push(`${fp}：字段标识 ${fid} 重复`)
      else fieldIds.add(fid)
      if (!(field.name || field.logicalId).trim()) errors.push(`${fp}：字段名称（name）必填`)
      if (!field.label.trim()) errors.push(`${fp}：字段显示名（label）必填`)
      if (!FIELD_TYPES.some((t) => t.value === field.type)) {
        errors.push(`${fp}：字段类型 ${field.type} 不在允许取值内`)
      }
      if (!Number.isInteger(field.sortOrder) || field.sortOrder < 0) {
        errors.push(`${fp}：排序号必须是非负整数`)
      }
      if (field.type === 'formula' && !field.formula.trim()) {
        errors.push(`${fp}：公式字段必须填写公式`)
      }
      if (field.type === 'reference' && !field.referenceResourceId.trim()) {
        errors.push(`${fp}：引用字段必须填写被引用资源（本设计内资源标识或已发布资源 ID）`)
      }
    })
  })
  return errors
}

/** 校验流程设计；与后端工作流定义校验规则保持一致（空数组表示可发布）。 */
export function validateWorkflowDefinition(def: WorkflowDefinitionDraft): string[] {
  const errors: string[] = []
  if (!def.resourceId.trim()) errors.push('所属资源（resourceId）必填')
  else if (!UUID.test(def.resourceId.trim())) {
    errors.push('所属资源必须是已发布资源的 UUID（请从下拉列表选择）')
  }
  if (!def.logicalId.trim()) errors.push('流程标识（logicalId）必填')
  else if (!IDENT.test(def.logicalId.trim())) errors.push(`流程标识${IDENT_HINT}`)
  if (!def.name.trim()) errors.push('流程名称必填')
  if (def.states.length === 0) errors.push('至少需要一个状态')

  const codes = new Set<string>()
  const stateByCode = new Map<string, WorkflowStateDef>()
  def.states.forEach((state, index) => {
    const prefix = `状态 #${index + 1}`
    const code = state.code.trim()
    if (!code) errors.push(`${prefix}：状态编码必填`)
    else if (codes.has(code)) errors.push(`${prefix}：状态编码 ${code} 重复`)
    else {
      codes.add(code)
      stateByCode.set(code, state)
    }
    if (!state.name.trim()) errors.push(`${prefix}：状态名称必填`)
    if (
      !Number.isInteger(state.timeoutMinutes) ||
      state.timeoutMinutes < 0 ||
      state.timeoutMinutes > 525600
    ) {
      errors.push(`${prefix}：超时分钟数必须是 0–525600 的整数`)
    }
    if (
      state.escalatePermission.trim() &&
      (!state.assigneePermission.trim() || state.timeoutMinutes === 0)
    ) {
      errors.push(`${prefix}：配置升级权限需同时填写待办权限和大于 0 的超时分钟数`)
    }
    const signMode = state.signMode || 'single'
    const signers = state.signers ?? []
    if (signMode !== 'single' && signMode !== 'all') {
      errors.push(`${prefix}：签核模式只能是 single（单人）或 all（全员会签）`)
    } else if (signMode === 'all') {
      if (state.final) errors.push(`${prefix}：终态不能设置全员会签`)
      if (!state.assigneePermission.trim()) errors.push(`${prefix}：全员会签必须填写待办权限`)
      if (signers.length === 0) errors.push(`${prefix}：全员会签至少需要一名会签人`)
      const seenSigners = new Set<string>()
      for (const rawSigner of signers) {
        const signer = rawSigner.trim()
        if (!signer) errors.push(`${prefix}：会签人用户 ID 不能为空`)
        else if (seenSigners.has(signer)) errors.push(`${prefix}：会签人 ${signer} 重复`)
        else seenSigners.add(signer)
      }
    } else if (signers.length > 0) {
      errors.push(`${prefix}：会签人仅在签核模式为 all 时填写`)
    }
  })
  if (def.states.length > 0 && !codes.has(def.initialState.trim())) {
    errors.push('初始状态必须是已定义的状态编码之一')
  }

  const seen = new Set<string>()
  def.transitions.forEach((transition, index) => {
    const prefix = `流转 #${index + 1}`
    const action = transition.action.trim()
    if (!action) errors.push(`${prefix}：动作（action）必填`)
    const from = stateByCode.get(transition.from.trim())
    if (!from) errors.push(`${prefix}：起始状态未定义`)
    if (!stateByCode.has(transition.to.trim())) errors.push(`${prefix}：目标状态未定义`)
    if (from?.final) errors.push(`${prefix}：终态 ${from.code} 不能作为流转起点`)
    if (transition.veto && from && (from.signMode || 'single') !== 'all') {
      errors.push(`${prefix}：否决流转 veto 仅可用于全员会签的起始状态`)
    }
    const key = `${action}\u0000${transition.from.trim()}`
    if (action && from) {
      if (seen.has(key)) errors.push(`${prefix}：状态 ${from.code} 上的动作 ${action} 重复`)
      else seen.add(key)
    }
  })
  return errors
}

export function validateDefinition(kind: DesignDraftKind, def: DesignDefinition): string[] {
  return kind === 'workflow'
    ? validateWorkflowDefinition(def as WorkflowDefinitionDraft)
    : validateMetadataDefinition(def as MetadataDefinition)
}
