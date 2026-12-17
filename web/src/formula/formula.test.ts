import { describe, expect, it } from 'vitest'
import {
  Evaluator,
  collectionContext,
  describeValue,
  evaluateFormula,
  formatFormulaValue,
  mapContext,
  parseDateTimeString,
  parseFormula,
  valueFromCanonical,
} from './index'

describe('公式求值器：预算与上下文', () => {
  it('没有集合上下文时聚合函数报错', () => {
    expect(() => evaluateFormula('count(items)', mapContext({}))).toThrow(
      'formula context does not provide collections',
    )
  })

  it('节点预算超限时报错', () => {
    const ast = parseFormula('1 + 1 + 1 + 1 + 1')
    const ev = new Evaluator({ maxNodes: 3 })
    expect(() => ev.eval(ast, mapContext({}))).toThrow('formula exceeds maximum node count')
  })

  it('步骤预算超限时报错', () => {
    const ast = parseFormula('1 + 2 * 3 - 4')
    const ev = new Evaluator({ maxSteps: 2 })
    expect(() => ev.eval(ast, mapContext({}))).toThrow('formula exceeded maximum execution steps')
  })

  it('可注入固定时钟', () => {
    const v = evaluateFormula('now()', mapContext({}), {
      now: () => new Date('2026-12-13T08:00:00Z'),
    })
    expect(describeValue(v)).toEqual({ type: 'datetime', value: '2026-12-13T08:00:00Z' })
  })

  it('集合上下文区分未知集合', () => {
    expect(() => evaluateFormula('count(items)', collectionContext({}, {}))).toThrow(
      'unknown collection "items"',
    )
    const v = evaluateFormula('count(items)', collectionContext({}, { items: [{}, {}] }))
    expect(describeValue(v)).toEqual({ type: 'int', value: '2' })
  })

  it('带时区偏移的时间解析为同一瞬间', () => {
    const a = parseDateTimeString('2026-12-13T16:00:00+08:00')
    const b = parseDateTimeString('2026-12-13T08:00:00Z')
    expect(a?.ns).toBe(b?.ns)
    expect(parseDateTimeString('not-a-date')).toBeNull()
  })

  it('golden 值规范表示可往返', () => {
    for (const spec of [
      { type: 'int' as const, value: '42' },
      { type: 'decimal' as const, value: '12.5' },
      { type: 'bool' as const, value: 'true' },
      { type: 'string' as const, value: '你好' },
      { type: 'datetime' as const, value: '2026-12-13T08:00:00Z' },
      { type: 'null' as const, value: null },
    ]) {
      const value = valueFromCanonical(spec)
      expect(value).toBeDefined()
      expect(describeValue(value!)).toEqual(spec)
    }
  })

  it('表单预览文本去掉多余尾零', () => {
    expect(formatFormulaValue(evaluateFormula('1 / 8'))).toBe('0.125')
    expect(formatFormulaValue(evaluateFormula('null'))).toBe('')
  })

  it('解析器处理点号字段与函数调用', () => {
    const ast = parseFormula('doc.price + sum(items, amount)')
    expect(ast.kind).toBe('binary')
  })
})
