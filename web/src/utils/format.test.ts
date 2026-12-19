import { describe, expect, it } from 'vitest'
import { formatCost, formatPercent } from './format'

describe('AI 运维数值格式化', () => {
  it('通过率格式化为百分比，非有限值显示占位', () => {
    expect(formatPercent(0.75)).toBe('75.0%')
    expect(formatPercent(1)).toBe('100.0%')
    expect(formatPercent(0, 0)).toBe('0%')
    expect(formatPercent(Number.NaN)).toBe('—')
  })

  it('微美元按量级格式化为美元', () => {
    expect(formatCost(18)).toBe('$0.000018')
    expect(formatCost(12345)).toBe('$0.0123')
    expect(formatCost(2_500_000)).toBe('$2.50')
    expect(formatCost(0)).toBe('$0.000000')
    expect(formatCost(Number.POSITIVE_INFINITY)).toBe('—')
  })
})
