// 公式求值器：端口 of internal/domain/formula/eval.go。
// 语义与后端逐条对齐：空值传播、精确有理数、固定偏移时区、短路布尔、
// 聚合函数（由 CollectionContext 提供行）与执行预算。

import { parseFormula, type AstNode, type LiteralValue } from './parser'
import {
  addCalendarMonths,
  addDuration,
  datetimeValue,
  decimalString,
  formatDateTimeUTC,
  parseDateTimeString,
  rat,
  ratAdd,
  ratCmp,
  ratDiv,
  ratFromString,
  ratIsZero,
  ratMul,
  ratNeg,
  ratSign,
  ratSub,
  type Rat,
  type Value,
  type ZonedTime,
  INT64_MAX,
  INT64_MIN,
  NULL,
  boolValue,
  decimalValue,
  intValue,
  stringValue,
} from './values'

export interface FormulaContext {
  get(name: string): Value | undefined
}

export interface CollectionContext extends FormulaContext {
  getCollection(name: string): Record<string, Value>[] | undefined
}

export function isCollectionContext(ctx: FormulaContext): ctx is CollectionContext {
  return typeof (ctx as CollectionContext).getCollection === 'function'
}

/** 把普通键值映射包装成上下文（缺失字段求值为 null）。 */
export function mapContext(values: Record<string, Value>): FormulaContext {
  return { get: (name: string) => values[name] }
}

/** 带集合的上下文：getCollection 对未知集合返回 undefined。 */
export function collectionContext(
  values: Record<string, Value>,
  collections: Record<string, Record<string, Value>[]>,
): CollectionContext {
  return {
    get: (name: string) => values[name],
    getCollection: (name: string) => collections[name],
  }
}

export interface EvaluatorOptions {
  maxNodes?: number
  maxSteps?: number
  maxDurationMs?: number
  /** 业务“当前时间”；默认系统时钟（测试与 golden 固定注入）。 */
  now?: () => Date | number
}

const TYPE_NAMES: Record<Value['kind'], string> = {
  null: 'NullValue',
  bool: 'BoolValue',
  int: 'IntValue',
  decimal: 'DecimalValue',
  string: 'StringValue',
  datetime: 'DateTimeValue',
}

function typeName(v: Value): string {
  return TYPE_NAMES[v.kind]
}

function isNull(v: Value): boolean {
  return v.kind === 'null'
}

const SECOND_NS = 1_000_000_000n
const MINUTE_NS = 60n * SECOND_NS
const HOUR_NS = 60n * MINUTE_NS
const DAY_NS = 24n * HOUR_NS
const WEEK_NS = 7n * DAY_NS

const DATE_UNITS: Record<string, bigint> = {
  week: WEEK_NS,
  day: DAY_NS,
  hour: HOUR_NS,
  minute: MINUTE_NS,
  second: SECOND_NS,
}

function toDecimal(v: Value): Rat | undefined {
  switch (v.kind) {
    case 'int':
      return { n: v.value, d: 1n }
    case 'decimal':
      return v.value
    case 'string': {
      const d = ratFromString(v.value)
      return d ?? undefined
    }
    default:
      return undefined
  }
}

function toInteger(v: Value): bigint | undefined {
  if (v.kind === 'int') return v.value
  return undefined
}

function toDateTime(v: Value): ZonedTime | undefined {
  if (v.kind === 'datetime') return v.value
  if (v.kind === 'string') {
    const parsed = parseDateTimeString(v.value)
    return parsed ?? undefined
  }
  return undefined
}

function toUnitName(v: Value): string | undefined {
  if (v.kind !== 'string') return undefined
  const unit = v.value.trim().toLowerCase()
  return unit !== '' ? unit : undefined
}

function isTruthy(v: Value): boolean {
  switch (v.kind) {
    case 'bool':
      return v.value
    case 'int':
      return v.value !== 0n
    case 'decimal':
      return !ratIsZero(v.value)
    case 'string':
      return v.value !== ''
    case 'null':
      return false
    default:
      return true
  }
}

function negate(v: Value): Value {
  if (v.kind === 'int') {
    if (v.value === INT64_MIN) return intValue(-v.value) // 与 Go int64 溢出一致（不回绕实际值）
    return intValue(-v.value)
  }
  if (v.kind === 'decimal') return decimalValue(ratNeg(v.value))
  throw new Error(`cannot negate ${typeName(v)}`)
}

function add(left: Value, right: Value): Value {
  if (left.kind === 'string' && right.kind === 'string') {
    return stringValue(left.value + right.value)
  }
  const l = toDecimal(left)
  const r = toDecimal(right)
  if (l && r) return decimalValue(ratAdd(l, r))
  throw new Error(`cannot add ${typeName(left)} and ${typeName(right)}`)
}

function sub(left: Value, right: Value): Value {
  const l = toDecimal(left)
  const r = toDecimal(right)
  if (l && r) return decimalValue(ratSub(l, r))
  throw new Error(`cannot subtract ${typeName(left)} and ${typeName(right)}`)
}

function mul(left: Value, right: Value): Value {
  const l = toDecimal(left)
  const r = toDecimal(right)
  if (l && r) return decimalValue(ratMul(l, r))
  throw new Error(`cannot multiply ${typeName(left)} and ${typeName(right)}`)
}

function div(left: Value, right: Value): Value {
  const l = toDecimal(left)
  const r = toDecimal(right)
  if (l && r) {
    if (r.n === 0n) throw new Error('value out of range')
    return decimalValue(ratDiv(l, r))
  }
  throw new Error(`cannot divide ${typeName(left)} by ${typeName(right)}`)
}

function mod(left: Value, right: Value): Value {
  if (left.kind === 'int' && right.kind === 'int') {
    if (right.value === 0n) throw new Error('division by zero')
    return intValue(left.value % right.value)
  }
  throw new Error(`cannot modulo ${typeName(left)} by ${typeName(right)}`)
}

function equals(left: Value, right: Value): boolean {
  if (isNull(left)) return isNull(right)
  if (isNull(right)) return false
  const l = toDecimal(left)
  const r = toDecimal(right)
  if (l && r) return ratCmp(l, r) === 0
  const ld = toDateTime(left)
  const rd = toDateTime(right)
  if (ld && rd) return ld.ns === rd.ns
  if (left.kind === 'bool' && right.kind === 'bool') return left.value === right.value
  if (left.kind === 'int' && right.kind === 'int') return left.value === right.value
  if (left.kind === 'string' && right.kind === 'string') return left.value === right.value
  return false
}

/** 按 UTF-8 字节序比较字符串（与 Go 的字符串比较一致）。 */
function compareUtf8(a: string, b: string): number {
  if (a === b) return 0
  const enc = new TextEncoder()
  const ab = enc.encode(a)
  const bb = enc.encode(b)
  const n = Math.min(ab.length, bb.length)
  for (let i = 0; i < n; i++) {
    if (ab[i] !== bb[i]) return ab[i] < bb[i] ? -1 : 1
  }
  return ab.length < bb.length ? -1 : ab.length > bb.length ? 1 : 0
}

function compare(left: Value, right: Value, op: string): Value {
  let cmp = 0
  const ldec = toDecimal(left)
  if (ldec) {
    const rdec = toDecimal(right)
    if (!rdec) throw new Error(`cannot compare ${typeName(left)} with ${typeName(right)}`)
    cmp = ratCmp(ldec, rdec)
  } else {
    const ld = toDateTime(left)
    if (ld) {
      const rd = toDateTime(right)
      if (!rd) throw new Error(`cannot compare ${typeName(left)} with ${typeName(right)}`)
      cmp = ld.ns < rd.ns ? -1 : ld.ns > rd.ns ? 1 : 0
    } else if (left.kind === 'int') {
      if (right.kind !== 'int') {
        throw new Error(`cannot compare ${typeName(left)} with ${typeName(right)}`)
      }
      cmp = left.value < right.value ? -1 : left.value > right.value ? 1 : 0
    } else if (left.kind === 'string') {
      if (right.kind !== 'string') {
        throw new Error(`cannot compare ${typeName(left)} with ${typeName(right)}`)
      }
      cmp = compareUtf8(left.value, right.value)
    } else {
      throw new Error(`cannot compare ${typeName(left)}`)
    }
  }
  switch (op) {
    case '<':
      return boolValue(cmp < 0)
    case '<=':
      return boolValue(cmp <= 0)
    case '>':
      return boolValue(cmp > 0)
    default:
      return boolValue(cmp >= 0)
  }
}

export function countNodes(node: AstNode): number {
  switch (node.kind) {
    case 'literal':
    case 'field':
      return 1
    case 'unary':
      return 1 + countNodes(node.expr)
    case 'binary':
      return 1 + countNodes(node.left) + countNodes(node.right)
    case 'call': {
      let total = 1
      for (const arg of node.args) total += countNodes(arg)
      return total
    }
    case 'conditional':
      return 1 + countNodes(node.cond) + countNodes(node.then) + countNodes(node.else)
  }
}

class EvalState {
  steps = 0
  readonly nowAt: ZonedTime

  constructor(
    private readonly ctx: FormulaContext,
    private readonly maxSteps: number,
    private readonly maxDurationMs: number,
    private readonly startedAt: number,
    now: () => Date | number,
  ) {
    const current = now()
    const ms = typeof current === 'number' ? current : current.getTime()
    this.nowAt = { ns: BigInt(Math.trunc(ms)) * 1_000_000n, offsetMin: 0 }
  }

  private elapsed(): number {
    const perf = typeof performance !== 'undefined' && typeof performance.now === 'function'
    return perf ? performance.now() : Date.now()
  }

  eval(node: AstNode): Value {
    this.steps++
    if (this.maxSteps > 0 && this.steps > this.maxSteps) {
      throw new Error('formula exceeded maximum execution steps')
    }
    if (this.maxDurationMs > 0 && this.elapsed() - this.startedAt > this.maxDurationMs) {
      throw new Error('formula execution timed out')
    }

    switch (node.kind) {
      case 'literal':
        return this.literal(node.value)
      case 'field': {
        const v = this.ctx.get(node.name)
        return v === undefined ? NULL : v
      }
      case 'unary':
        return this.evalUnary(node)
      case 'binary':
        return this.evalBinary(node)
      case 'call':
        return this.evalCall(node)
      case 'conditional': {
        const cond = this.eval(node.cond)
        return isTruthy(cond) ? this.eval(node.then) : this.eval(node.else)
      }
    }
  }

  private literal(value: LiteralValue): Value {
    switch (value.kind) {
      case 'null':
        return NULL
      case 'bool':
        return boolValue(value.value)
      case 'int':
        return intValue(value.value)
      case 'decimal':
        return decimalValue(value.value)
      case 'string':
        return stringValue(value.value)
    }
  }

  private evalUnary(node: Extract<AstNode, { kind: 'unary' }>): Value {
    const val = this.eval(node.expr)
    switch (node.op) {
      case '!':
        return boolValue(!isTruthy(val))
      case '-':
        return negate(val)
      default:
        throw new Error(`unknown unary operator "${node.op}"`)
    }
  }

  private evalBinary(node: Extract<AstNode, { kind: 'binary' }>): Value {
    const left = this.eval(node.left)
    if (node.op === '&&') {
      if (!isTruthy(left)) return boolValue(false)
      return boolValue(isTruthy(this.eval(node.right)))
    }
    if (node.op === '||') {
      if (isTruthy(left)) return boolValue(true)
      return boolValue(isTruthy(this.eval(node.right)))
    }
    const right = this.eval(node.right)
    switch (node.op) {
      case '+':
        return add(left, right)
      case '-':
        return sub(left, right)
      case '*':
        return mul(left, right)
      case '/':
        return div(left, right)
      case '%':
        return mod(left, right)
      case '==':
        return boolValue(equals(left, right))
      case '!=':
        return boolValue(!equals(left, right))
      case '<':
      case '<=':
      case '>':
      case '>=':
        return compare(left, right, node.op)
      default:
        throw new Error(`unknown binary operator "${node.op}"`)
    }
  }

  private evalCall(node: Extract<AstNode, { kind: 'call' }>): Value {
    if (['count', 'sum', 'min', 'max', 'avg'].includes(node.name)) {
      return this.evalAggregate(node)
    }
    const args = node.args.map((arg) => this.eval(arg))
    switch (node.name) {
      case 'now':
        if (args.length !== 0) {
          throw new Error(`now requires no arguments, got ${args.length}`)
        }
        return datetimeValue(this.nowAt)
      case 'date_add':
        return dateAdd(args)
      case 'date_diff':
        return dateDiff(args)
      case 'coalesce': {
        for (const a of args) {
          if (!isNull(a)) return a
        }
        return NULL
      }
      case 'if':
        if (args.length !== 3) throw new Error(`if requires 3 arguments, got ${args.length}`)
        return isTruthy(args[0]) ? args[1] : args[2]
      case 'upper':
      case 'lower':
      case 'trim':
        return stringUnary(node.name, args)
      case 'length':
        return stringLength(args)
      case 'concat':
        return concat(args)
      case 'abs':
      case 'floor':
      case 'ceil':
        return numericUnary(node.name, args)
      case 'round':
        return roundValue(args)
      default:
        throw new Error(`unknown function "${node.name}"`)
    }
  }

  private evalAggregate(node: Extract<AstNode, { kind: 'call' }>): Value {
    const name = node.name
    if (node.args.length < 1 || node.args.length > 2) {
      throw new Error(`${name} requires 1 or 2 arguments, got ${node.args.length}`)
    }
    const refNode = node.args[0]
    if (refNode.kind !== 'field') {
      throw new Error(`${name}: first argument must be a collection reference`)
    }
    if (!isCollectionContext(this.ctx)) {
      throw new Error(`${name}: formula context does not provide collections`)
    }
    const rows = this.ctx.getCollection(refNode.name)
    if (rows === undefined) {
      throw new Error(`${name}: unknown collection "${refNode.name}"`)
    }
    if (name === 'count') {
      if (node.args.length !== 1) throw new Error('count takes only the collection reference')
      return intValue(BigInt(rows.length))
    }
    if (node.args.length !== 2) {
      throw new Error(`${name} requires a collection and a field name`)
    }
    const field = fieldNameOf(node.args[1])
    if (field === undefined) throw new Error('aggregate field must be a literal string or identifier')

    let total: Rat = { n: 0n, d: 1n }
    let found = 0
    let extremum: Rat | undefined
    for (const row of rows) {
      const raw = row[field]
      if (raw === undefined || raw.kind === 'null') continue
      found++
      const value = toDecimal(raw)
      if (!value) throw new Error(`${name}: field "${field}" is not numeric`)
      switch (name) {
        case 'sum':
        case 'avg':
          total = ratAdd(total, value)
          break
        case 'min':
          if (found === 1 || !extremum || ratCmp(value, extremum) < 0) extremum = value
          break
        case 'max':
          if (found === 1 || !extremum || ratCmp(value, extremum) > 0) extremum = value
          break
      }
    }
    switch (name) {
      case 'sum':
        return decimalValue(total)
      case 'avg':
        if (found === 0) return NULL
        return decimalValue(ratDiv(total, { n: BigInt(found), d: 1n }))
      case 'min':
      case 'max':
        if (found === 0) return NULL
        return decimalValue(extremum as Rat)
      default:
        throw new Error(`unknown aggregate "${name}"`)
    }
  }
}

function fieldNameOf(node: AstNode): string | undefined {
  if (node.kind === 'literal' && node.value.kind === 'string' && node.value.value !== '') {
    return node.value.value
  }
  if (node.kind === 'field' && node.name !== '') return node.name
  return undefined
}

function dateAdd(args: Value[]): Value {
  if (args.length !== 3) throw new Error(`date_add requires 3 arguments, got ${args.length}`)
  const base = toDateTime(args[0])
  if (!base) throw new Error('date_add: first argument must be a datetime or RFC3339 string')
  const amount = toInteger(args[1])
  if (amount === undefined) throw new Error('date_add: second argument must be an integer')
  const unit = toUnitName(args[2])
  if (!unit) throw new Error('date_add: third argument must be a unit string')
  if (unit === 'year') {
    const shifted = addCalendarMonths(base, Number(amount) * 12)
    return datetimeValue({ ns: shifted.ns, offsetMin: 0 })
  }
  if (unit === 'month') {
    const shifted = addCalendarMonths(base, Number(amount))
    return datetimeValue({ ns: shifted.ns, offsetMin: 0 })
  }
  const duration = DATE_UNITS[unit]
  if (!duration) throw new Error(`date_add: unsupported unit "${unit}"`)
  return datetimeValue(addDuration(base, amount * duration))
}

function dateDiff(args: Value[]): Value {
  if (args.length !== 3) throw new Error(`date_diff requires 3 arguments, got ${args.length}`)
  const unit = toUnitName(args[0])
  if (!unit) throw new Error('date_diff: first argument must be a unit string')
  const duration = DATE_UNITS[unit]
  if (!duration) {
    throw new Error(`date_diff: unsupported unit "${unit}" (use week/day/hour/minute/second)`)
  }
  const start = toDateTime(args[1])
  if (!start) throw new Error('date_diff: second argument must be a datetime or RFC3339 string')
  const end = toDateTime(args[2])
  if (!end) throw new Error('date_diff: third argument must be a datetime or RFC3339 string')
  return intValue((end.ns - start.ns) / duration)
}

function stringUnary(name: string, args: Value[]): Value {
  if (args.length !== 1) throw new Error(`${name} requires 1 argument, got ${args.length}`)
  const arg = args[0]
  if (isNull(arg)) return NULL
  if (arg.kind !== 'string') throw new Error(`${name} requires a string argument`)
  switch (name) {
    case 'upper':
      return stringValue(arg.value.toUpperCase())
    case 'lower':
      return stringValue(arg.value.toLowerCase())
    default:
      return stringValue(arg.value.trim())
  }
}

function stringLength(args: Value[]): Value {
  if (args.length !== 1) throw new Error(`length requires 1 argument, got ${args.length}`)
  const arg = args[0]
  if (isNull(arg)) return NULL
  if (arg.kind !== 'string') throw new Error('length requires a string argument')
  return intValue(BigInt([...arg.value].length))
}

function concat(args: Value[]): Value {
  if (args.length === 0) throw new Error('concat requires at least 1 argument')
  let out = ''
  for (const arg of args) {
    switch (arg.kind) {
      case 'null':
        continue
      case 'string':
        out += arg.value
        break
      case 'int':
        out += arg.value.toString()
        break
      case 'decimal':
        out += decimalString(arg.value)
        break
      case 'bool':
        out += arg.value ? 'true' : 'false'
        break
      case 'datetime':
        out += formatDateTimeUTC(arg.value)
        break
      default:
        throw new Error(`concat does not support ${typeName(arg)}`)
    }
  }
  return stringValue(out)
}

function numericUnary(name: string, args: Value[]): Value {
  if (args.length !== 1) throw new Error(`${name} requires 1 argument, got ${args.length}`)
  const arg = args[0]
  if (isNull(arg)) return NULL
  const value = toDecimal(arg)
  if (!value) throw new Error(`${name} requires a numeric argument`)
  if (name === 'abs') return decimalValue(ratSign(value) < 0 ? ratNeg(value) : value)
  let q = value.n / value.d // 向零截断
  const rem = value.n % value.d
  if (rem !== 0n) {
    if (name === 'floor' && ratSign(value) < 0) q -= 1n
    if (name === 'ceil' && ratSign(value) > 0) q += 1n
  }
  if (q < INT64_MIN || q > INT64_MAX) throw new Error(`${name} result out of integer range`)
  return intValue(q)
}

function roundValue(args: Value[]): Value {
  if (args.length !== 1 && args.length !== 2) {
    throw new Error(`round requires 1 or 2 arguments, got ${args.length}`)
  }
  const first = args[0]
  if (isNull(first)) return NULL
  const value = toDecimal(first)
  if (!value) throw new Error('round requires a numeric argument')
  let digits = 0n
  if (args.length === 2) {
    const parsed = toInteger(args[1])
    if (parsed === undefined || parsed < 0n || parsed > 10n) {
      throw new Error('round digits must be an integer between 0 and 10')
    }
    digits = parsed
  }
  const scale = 10n ** digits
  const scaledNum = value.n * scale
  let q = scaledNum / value.d
  const rem = scaledNum % value.d
  const twice = (rem < 0n ? -rem : rem) * 2n
  if (twice >= value.d) {
    if (scaledNum < 0n) q -= 1n
    else q += 1n
  }
  return decimalValue(rat(q, scale))
}

export class Evaluator {
  maxNodes: number
  maxSteps: number
  maxDurationMs: number
  now: () => Date | number

  constructor(options: EvaluatorOptions = {}) {
    this.maxNodes = options.maxNodes ?? 256
    this.maxSteps = options.maxSteps ?? 1024
    this.maxDurationMs = options.maxDurationMs ?? 100
    this.now = options.now ?? (() => new Date())
  }

  eval(node: AstNode, ctx: FormulaContext): Value {
    const count = countNodes(node)
    if (this.maxNodes > 0 && count > this.maxNodes) {
      throw new Error(`formula exceeds maximum node count: ${count} > ${this.maxNodes}`)
    }
    const startedAt =
      typeof performance !== 'undefined' && typeof performance.now === 'function'
        ? performance.now()
        : Date.now()
    const state = new EvalState(ctx, this.maxSteps, this.maxDurationMs, startedAt, this.now)
    return state.eval(node)
  }
}

export interface FormulaEvaluation {
  ok: boolean
  value?: Value
  error?: string
}

/** 解析并求值；失败时返回稳定错误文本（供表单预览与校验提示）。 */
export function evaluateFormula(
  source: string,
  context: FormulaContext = mapContext({}),
  options: EvaluatorOptions = {},
): Value {
  const ast = parseFormula(source)
  return new Evaluator(options).eval(ast, context)
}

