import {
  formatDateTimeUTC,
  parseDateTimeString,
  ratFromString,
  type Rat,
  type Value,
} from './values'

export * from './values'
export * from './lexer'
export * from './parser'
export * from './eval'

/** 仅含 2 和 5 质因子时返回精确有限小数，否则返回 "a/b"。 */
export function canonicalDecimal(r: Rat): string {
  let den = r.d
  let twos = 0
  let fives = 0
  while (den % 2n === 0n) {
    den /= 2n
    twos++
  }
  while (den % 5n === 0n) {
    den /= 5n
    fives++
  }
  if (den !== 1n) return `${r.n}/${r.d}`
  const scale = Math.max(twos, fives)
  let digits = (r.n * 10n ** BigInt(scale)) / r.d
  const negative = digits < 0n
  if (negative) digits = -digits
  let text = digits.toString()
  if (scale > 0) {
    if (text.length <= scale) text = '0'.repeat(scale - text.length + 1) + text
    text = text.slice(0, text.length - scale) + '.' + text.slice(text.length - scale)
    text = text.replace(/0+$/, '').replace(/\.$/, '')
  }
  return (negative ? '-' : '') + text
}

export interface CanonicalValue {
  type: 'null' | 'bool' | 'int' | 'decimal' | 'string' | 'datetime'
  value: string | null
}

/** golden 与测试使用的规范表示：类型显式、值时区无关。 */
export function describeValue(v: Value): CanonicalValue {
  switch (v.kind) {
    case 'null':
      return { type: 'null', value: null }
    case 'bool':
      return { type: 'bool', value: v.value ? 'true' : 'false' }
    case 'int':
      return { type: 'int', value: v.value.toString() }
    case 'decimal':
      return { type: 'decimal', value: canonicalDecimal(v.value) }
    case 'string':
      return { type: 'string', value: v.value }
    case 'datetime':
      return { type: 'datetime', value: formatDateTimeUTC(v.value) }
  }
}

/** 把 golden 的 typed value 还原为公式值；非法输入返回 undefined。 */
export function valueFromCanonical(spec: CanonicalValue): Value | undefined {
  switch (spec.type) {
    case 'null':
      return { kind: 'null' }
    case 'bool':
      return { kind: 'bool', value: spec.value === 'true' }
    case 'int':
      if (spec.value === null || !/^-?\d+$/.test(spec.value)) return undefined
      return { kind: 'int', value: BigInt(spec.value) }
    case 'decimal': {
      if (spec.value === null) return undefined
      const r = ratFromString(spec.value)
      if (!r) return undefined
      return { kind: 'decimal', value: r }
    }
    case 'string':
      return { kind: 'string', value: spec.value ?? '' }
    case 'datetime': {
      if (spec.value === null) return undefined
      const parsed = parseDateTimeString(spec.value)
      if (!parsed) return undefined
      return { kind: 'datetime', value: parsed }
    }
  }
}

/** 表单只读展示用文本（与服务端 decimal.String 的 10 位小数不同，这里去尾零）。 */
export function formatFormulaValue(v: Value): string {
  switch (v.kind) {
    case 'null':
      return ''
    case 'bool':
      return v.value ? 'true' : 'false'
    case 'int':
      return v.value.toString()
    case 'decimal':
      return canonicalDecimal(v.value).includes('/') ? v.value.n + '/' + v.value.d : canonicalDecimal(v.value)
    case 'string':
      return v.value
    case 'datetime':
      return formatDateTimeUTC(v.value)
  }
}
