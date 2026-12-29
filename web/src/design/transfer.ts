import type { DesignDraftExport, DesignKind } from '@/api/types'

/** 导出文件格式版本；导入时精确匹配，未知版本拒绝。 */
export const DESIGN_EXPORT_FORMAT = 'metaweave.design-draft.v1' as const

const DESIGN_KINDS: DesignKind[] = ['metadata', 'workflow']

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/**
 * 解析并校验用户选择的草稿导出文件；只保留可移植字段，绝不信任其中的 id、revision 或归属字段。
 * 服务端仍会按同一契约再次校验并创建新草稿。
 */
export function parseDesignExport(text: string): DesignDraftExport {
  let raw: unknown
  try {
    raw = JSON.parse(text)
  } catch {
    throw new Error('文件不是合法的 JSON，无法导入。')
  }
  if (!isPlainObject(raw)) {
    throw new Error('导入文件必须是 JSON 对象。')
  }
  if (raw.format !== DESIGN_EXPORT_FORMAT) {
    throw new Error(`不支持的导入文件格式，需要 ${DESIGN_EXPORT_FORMAT}。`)
  }
  if (typeof raw.kind !== 'string' || !DESIGN_KINDS.includes(raw.kind as DesignKind)) {
    throw new Error('导入文件的 kind 必须是 metadata 或 workflow。')
  }
  const name = typeof raw.name === 'string' ? raw.name.trim() : ''
  if (!name || [...name].length > 120) {
    throw new Error('导入文件的名称需为 1–120 个字符。')
  }
  if (!isPlainObject(raw.definition)) {
    throw new Error('导入文件的 definition 必须是 JSON 对象。')
  }
  return {
    format: DESIGN_EXPORT_FORMAT,
    kind: raw.kind as DesignKind,
    name,
    definition: raw.definition,
  }
}

/** 导出文件名：去掉路径/平台非法字符，空名回退为 design-draft。 */
export function designExportFilename(name: string): string {
  const base = [...name.trim()]
    .map((ch) => (ch.charCodeAt(0) < 32 ? '_' : ch))
    .join('')
    .replace(/[\\/:*?"<>|]/g, '_')
    .replace(/^\.+/, '')
    .slice(0, 120)
  return `${base || 'design-draft'}.design.json`
}

/** 稳定的 2 空格缩进 JSON 文本，供下载或复制。 */
export function serializeDesignExport(payload: DesignDraftExport): string {
  const normalized: DesignDraftExport = {
    format: DESIGN_EXPORT_FORMAT,
    kind: payload.kind,
    name: payload.name.trim(),
    definition: payload.definition,
  }
  return `${JSON.stringify(normalized, null, 2)}\n`
}
