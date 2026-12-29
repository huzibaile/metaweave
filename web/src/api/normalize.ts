// 元数据注册接口的响应归一化。
// 元数据域的 Go 结构体未声明 json tag，实际响应为 PascalCase（ID/Name/Version...），
// 而流程定义等接口为 camelCase。这里统一收敛为前端使用的 camelCase 类型，避免发布链读取 undefined。
import type { PublishRecord, RegisteredField, RegisteredPackage, RegisteredResource } from './types'

function text(raw: Record<string, unknown>, ...keys: string[]): string {
  for (const key of keys) {
    const value = raw[key]
    if (typeof value === 'string' && value !== '') return value
  }
  return ''
}

export function normalizeRegisteredPackage(raw: unknown): RegisteredPackage {
  const r = (raw ?? {}) as Record<string, unknown>
  return {
    id: text(r, 'id', 'ID'),
    namespace: text(r, 'namespace', 'Namespace'),
    name: text(r, 'name', 'Name'),
    kind: text(r, 'kind', 'Kind'),
  }
}

export function normalizeRegisteredResource(raw: unknown): RegisteredResource {
  const r = (raw ?? {}) as Record<string, unknown>
  return {
    id: text(r, 'id', 'ID'),
    packageId: text(r, 'packageId', 'PackageID'),
    logicalId: text(r, 'logicalId', 'LogicalID'),
    name: text(r, 'name', 'Name'),
    kind: text(r, 'kind', 'Kind'),
    label: text(r, 'label', 'Label'),
    pluralLabel: text(r, 'pluralLabel', 'PluralLabel') || undefined,
  }
}

export function normalizeRegisteredField(raw: unknown): RegisteredField {
  const r = (raw ?? {}) as Record<string, unknown>
  return {
    id: text(r, 'id', 'ID'),
    resourceId: text(r, 'resourceId', 'ResourceID'),
    logicalId: text(r, 'logicalId', 'LogicalID'),
    name: text(r, 'name', 'Name'),
    type: text(r, 'type', 'Type'),
  }
}

export function normalizePublishRecord(raw: unknown): PublishRecord {
  const r = (raw ?? {}) as Record<string, unknown>
  return {
    id: text(r, 'id', 'ID'),
    packageId: text(r, 'packageId', 'PackageID'),
    revisionId: text(r, 'revisionId', 'RevisionID'),
    version: text(r, 'version', 'Version'),
    publishedAt: text(r, 'publishedAt', 'PublishedAt'),
    publishedBy: text(r, 'publishedBy', 'PublishedBy'),
  }
}
