export function formatDateTime(value: unknown): string {
  if (value === null || value === undefined || value === '') return '—'
  const date = new Date(String(value))
  if (Number.isNaN(date.getTime())) return String(value)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

export function formatValue(value: unknown, fieldType?: string): string {
  if (value === null || value === undefined || value === '') return '—'
  if (typeof value === 'boolean') return value ? '是' : '否'
  if (Array.isArray(value)) {
    return value.length === 0 ? '—' : value.map((item) => formatValue(item, fieldType)).join('，')
  }
  if (typeof value === 'object') return JSON.stringify(value)
  if (fieldType === 'date' || fieldType === 'datetime') return formatDateTime(value)
  return String(value)
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '—'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(1)} GB`
}

export const NODE_TYPE_LABELS: Record<string, string> = {
  space: '空间',
  project: '项目',
  module: '模块',
  phase: '阶段',
}

export function nodeTypeLabel(type: string): string {
  return NODE_TYPE_LABELS[type] ?? type
}

export function docStateLabel(state: string): string {
  if (state === 'editing') return '编辑中'
  if (state === 'finalized') return '已定稿'
  return state
}

export function docStateTagType(state: string): 'info' | 'success' | 'warning' {
  if (state === 'finalized') return 'success'
  if (state === 'editing') return 'warning'
  return 'info'
}

export function isLockActive(doc: { lockedBy?: string; lockExpiresAt?: string | null }): boolean {
  if (!doc.lockedBy) return false
  if (!doc.lockExpiresAt) return true
  const expires = new Date(doc.lockExpiresAt).getTime()
  if (Number.isNaN(expires)) return true
  return expires > Date.now()
}

/** 比例（0..1）格式化为百分比；非有限值显示占位。 */
export function formatPercent(rate: number, digits = 1): string {
  if (!Number.isFinite(rate)) return '—'
  return `${(rate * 100).toFixed(digits)}%`
}

/** 微美元（USD × 1_000_000）格式化为美元文本；成本可小到 0.000001 美元。 */
export function formatCost(microUsd: number): string {
  if (!Number.isFinite(microUsd)) return '—'
  const usd = microUsd / 1_000_000
  if (usd >= 1) return `$${usd.toFixed(2)}`
  if (usd >= 0.01) return `$${usd.toFixed(4)}`
  return `$${usd.toFixed(6)}`
}
