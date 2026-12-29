// 把设计工作台的元数据/流程定义发布到既有注册端点（DEF-034）。
// 运行态只读取已发布版本：元数据发布走“注册包→资源→字段→发布包”；流程走 POST /workflows。

import { api } from '@/api/api'
import type { MetadataDefinition, WorkflowDefinitionDraft } from './definition'

export interface PublishResult {
  summary: string
  packageId?: string
  workflowId?: string
}

/**
 * 发布元数据设计。
 * 字段引用允许写“本设计内的资源标识（logicalId）”，发布时解析为新建资源的 UUID；
 * 其他值按已发布资源的 UUID 原样提交。
 */
export async function publishMetadataDesign(def: MetadataDefinition): Promise<PublishResult> {
  const namespace = def.namespace.trim()
  const packageName = def.name.trim()
  const version = def.version.trim()
  const pkg = await api.registerPackage({
    namespace,
    name: packageName,
    kind: def.kind,
  })

  const resourceIdByLogical = new Map<string, string>()
  const createdResources: Array<{ resource: MetadataDefinition['resources'][number]; id: string }> =
    []
  for (const resource of def.resources) {
    const logicalId = resource.logicalId.trim()
    const label = resource.label.trim()
    const created = await api.registerResource({
      packageId: pkg.id,
      logicalId,
      name: resource.name.trim(),
      kind: resource.kind,
      label,
      pluralLabel: (resource.pluralLabel || resource.label).trim(),
    })
    resourceIdByLogical.set(logicalId, created.id)
    createdResources.push({ resource, id: created.id })
  }

  let fieldCount = 0
  for (const { resource, id } of createdResources) {
    const ordered = [...resource.fields].sort((a, b) => a.sortOrder - b.sortOrder)
    for (const field of ordered) {
      const reference = field.referenceResourceId.trim()
      const referenceResourceId = reference
        ? (resourceIdByLogical.get(reference) ?? reference)
        : ''
      await api.registerField({
        resourceId: id,
        logicalId: field.logicalId.trim(),
        name: (field.name || field.logicalId).trim(),
        label: field.label.trim(),
        type: field.type,
        required: field.required,
        unique: field.unique,
        indexed: field.indexed,
        defaultValue: field.defaultValue,
        formula: field.formula,
        referenceResourceId,
        readPermission: field.readPermission,
        writePermission: field.writePermission,
        sortOrder: field.sortOrder,
      })
      fieldCount += 1
    }
  }

  const record = await api.publishPackage(pkg.id, version)
  return {
    summary: `已发布元数据包「${packageName}」版本 ${record.version || version}（${createdResources.length} 个资源、${fieldCount} 个字段）。`,
    packageId: pkg.id,
  }
}

/** 注册一个新的流程定义版本（绑定到已发布资源）。 */
export async function publishWorkflowDesign(def: WorkflowDefinitionDraft): Promise<PublishResult> {
  const created = await api.registerWorkflow({
    resourceId: def.resourceId.trim(),
    logicalId: def.logicalId.trim(),
    name: def.name.trim(),
    initialState: def.initialState.trim(),
    states: def.states.map((state) => ({
      code: state.code.trim(),
      name: state.name.trim(),
      final: state.final,
      assigneePermission: state.assigneePermission.trim() || undefined,
      timeoutMinutes: state.timeoutMinutes > 0 ? state.timeoutMinutes : undefined,
      escalatePermission: state.escalatePermission.trim() || undefined,
    })),
    transitions: def.transitions.map((transition) => ({
      action: transition.action.trim(),
      from: transition.from.trim(),
      to: transition.to.trim(),
      permission: transition.permission.trim() || undefined,
    })),
  })
  return {
    summary: `已注册流程「${created.name}」（版本 ${created.version}，${created.states?.length ?? def.states.length} 个状态、${created.transitions?.length ?? def.transitions.length} 条流转）。`,
    workflowId: created.id,
  }
}
