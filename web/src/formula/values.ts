// 公式值类型与精确有理数/时区算术。此文件是
// internal/domain/formula 与 internal/platform/decimal 的 TypeScript 端口。
// 目标：与后端在整数范围、有理数、空值与时间语义上逐位一致。

export interface Rat {
  n: bigint
  d: bigint
}

/** 带固定偏移的绝对时间点：ns 为 UTC 纪元以来的纳秒数。 */
export interface ZonedTime {
  ns: bigint
  offsetMin: number
}

export type Value =
  | { kind: 'null' }
  | { kind: 'bool'; value: boolean }
  | { kind: 'int'; value: bigint }
  | { kind: 'decimal'; value: Rat }
  | { kind: 'string'; value: string }
  | { kind: 'datetime'; value: ZonedTime }

export const NULL: Value = { kind: 'null' }

export function boolValue(value: boolean): Value {
  return { kind: 'bool', value }
}
export function intValue(value: bigint): Value {
  return { kind: 'int', value }
}
export function decimalValue(value: Rat): Value {
  return { kind: 'decimal', value }
}
export function stringValue(value: string): Value {
  return { kind: 'string', value }
}
export function datetimeValue(value: ZonedTime): Value {
  return { kind: 'datetime', value }
}

export const INT64_MIN = -(1n << 63n)
export const INT64_MAX = (1n << 63n) - 1n

function absBig(a: bigint): bigint {
  return a < 0n ? -a : a
}

function gcd(a: bigint, b: bigint): bigint {
  let x = absBig(a)
  let y = absBig(b)
  while (y !== 0n) {
    const t = x % y
    x = y
    y = t
  }
  return x
}

/** 构造规范化的有理数；分母为零抛出与 Go 分式相同的语义错误。 */
export function rat(n: bigint, d: bigint = 1n): Rat {
  if (d === 0n) throw new Error('division by zero')
  if (d < 0n) {
    n = -n
    d = -d
  }
  const g = gcd(n, d)
  if (g > 1n) {
    n /= g
    d /= g
  }
  return { n, d }
}

export function ratAdd(a: Rat, b: Rat): Rat {
  return rat(a.n * b.d + b.n * a.d, a.d * b.d)
}
export function ratSub(a: Rat, b: Rat): Rat {
  return rat(a.n * b.d - b.n * a.d, a.d * b.d)
}
export function ratMul(a: Rat, b: Rat): Rat {
  return rat(a.n * b.n, a.d * b.d)
}
export function ratDiv(a: Rat, b: Rat): Rat {
  if (b.n === 0n) throw new Error('value out of range')
  return rat(a.n * b.d, a.d * b.n)
}
export function ratNeg(a: Rat): Rat {
  return { n: -a.n, d: a.d }
}
export function ratCmp(a: Rat, b: Rat): number {
  const l = a.n * b.d
  const r = b.n * a.d
  return l < r ? -1 : l > r ? 1 : 0
}
export function ratSign(a: Rat): number {
  return a.n < 0n ? -1 : a.n > 0n ? 1 : 0
}
export function ratIsZero(a: Rat): boolean {
  return a.n === 0n
}
export function ratFromInt(i: bigint): Rat {
  return { n: i, d: 1n }
}

const FRACTION_RE = /^([+-]?)(\d+)\/(\d+)$/
const DECIMAL_RE = /^([+-]?)(?:(\d+)(?:\.(\d*))?|\.(\d+))(?:[eE]([+-]?\d+))?$/

/**
 * 解析 big.Rat 接受的十进制、分数与科学计数法文本。
 * 不支持 Go 的 0x 十六进制浮点与下划线写法（公式数据不会使用）。
 */
export function ratFromString(input: string): Rat | null {
  const s = input
  let m = FRACTION_RE.exec(s)
  if (m) {
    const d = BigInt(m[3])
    if (d === 0n) return null
    let n = BigInt(m[2])
    if (m[1] === '-') n = -n
    return rat(n, d)
  }
  m = DECIMAL_RE.exec(s)
  if (m) {
    const intPart = m[2] ?? ''
    const fracPart = m[3] ?? m[4] ?? ''
    const digits = (intPart + fracPart).replace(/^0+(?=\d)/, '')
    let n = BigInt(digits === '' ? '0' : digits)
    if (m[1] === '-') n = -n
    const exp = Number(m[5] ?? '0') - fracPart.length
    if (exp >= 0) return rat(n * 10n ** BigInt(exp), 1n)
    return rat(n, 10n ** BigInt(-exp))
  }
  return null
}

/** big.Rat.FloatString(prec)：四舍五入，恰好一半时远离零。 */
export function ratFloatString(r: Rat, prec: number): string {
  const scale = 10n ** BigInt(prec)
  const num = r.n * scale
  const den = r.d
  let q = num / den
  const rem = num % den
  if (rem !== 0n) {
    const absRem = absBig(rem)
    if (absRem * 2n >= den) q += num < 0n ? -1n : 1n
  }
  const negative = q < 0n
  let digits = absBig(q).toString()
  if (prec > 0) {
    if (digits.length <= prec) digits = '0'.repeat(prec - digits.length + 1) + digits
    digits = digits.slice(0, digits.length - prec) + '.' + digits.slice(digits.length - prec)
  }
  return (negative ? '-' : '') + digits
}

/** decimal.Decimal.String()：总是 10 位小数。 */
export function decimalString(r: Rat): string {
  return ratFloatString(r, 10)
}

/** UI 展示/黄金文件使用的规范十进制：去掉多余的尾随零。 */
export function decimalPlainString(r: Rat): string {
  const s = ratFloatString(r, 10)
  if (s.includes('.')) {
    return s.replace(/0+$/, '').replace(/\.$/, '')
  }
  return s
}

function floorDiv(a: bigint, b: bigint): bigint {
  let q = a / b
  const rem = a % b
  if (rem !== 0n && (rem < 0n) !== (b < 0n)) q -= 1n
  return q
}

function isLeapYear(y: number): boolean {
  return (y % 4 === 0 && y % 100 !== 0) || y % 400 === 0
}

const MONTH_DAYS = [31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31]

export function daysInMonth(year: number, month: number): number {
  if (month === 2 && isLeapYear(year)) return 29
  return MONTH_DAYS[month - 1]
}

export function utcMsFromParts(
  year: number,
  month: number,
  day: number,
  hour: number,
  minute: number,
  second: number,
): number {
  const d = new Date(0)
  d.setUTCFullYear(year, month - 1, day)
  d.setUTCHours(hour, minute, second, 0)
  return d.getTime()
}

const DATE_ONLY_RE = /^(\d{4})-(\d{2})-(\d{2})$/
const RFC3339_RE =
  /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(Z|[+-]\d{2}:\d{2})$/

function validDate(y: number, m: number, d: number): boolean {
  if (m < 1 || m > 12) return false
  return d >= 1 && d <= daysInMonth(y, m)
}

/** 解析 RFC3339Nano 或仅日期（YYYY-MM-DD，UTC 零点）。 */
export function parseDateTimeString(value: string): ZonedTime | null {
  let m = DATE_ONLY_RE.exec(value)
  if (m) {
    const y = Number(m[1])
    const mo = Number(m[2])
    const d = Number(m[3])
    if (!validDate(y, mo, d)) return null
    return { ns: BigInt(utcMsFromParts(y, mo, d, 0, 0, 0)) * 1_000_000n, offsetMin: 0 }
  }
  m = RFC3339_RE.exec(value)
  if (!m) return null
  const y = Number(m[1])
  const mo = Number(m[2])
  const d = Number(m[3])
  const h = Number(m[4])
  const mi = Number(m[5])
  const s = Number(m[6])
  if (!validDate(y, mo, d) || h > 23 || mi > 59 || s > 59) return null
  let offsetMin = 0
  const zone = m[8]
  if (zone !== 'Z') {
    const oh = Number(zone.slice(1, 3))
    const om = Number(zone.slice(4, 6))
    if (oh > 23 || om > 59) return null
    offsetMin = (zone[0] === '-' ? -1 : 1) * (oh * 60 + om)
  }
  const frac = m[7] ?? ''
  const fracNs = BigInt((frac + '000000000').slice(0, 9))
  const ms = utcMsFromParts(y, mo, d, h, mi, s) - offsetMin * 60_000
  return { ns: BigInt(ms) * 1_000_000n + fracNs, offsetMin }
}

export function utcValue(ns: bigint): ZonedTime {
  return { ns, offsetMin: 0 }
}

function pad(num: number, width: number): string {
  return String(Math.abs(num)).padStart(width, '0')
}

interface LocalParts {
  year: number
  month: number
  day: number
  hour: number
  minute: number
  second: number
  subNs: bigint
}

function localParts(t: ZonedTime): LocalParts {
  const localNs = t.ns + BigInt(t.offsetMin) * 60_000_000_000n
  const totalMs = floorDiv(localNs, 1_000_000n)
  const subNs = localNs - totalMs * 1_000_000n
  const d = new Date(Number(totalMs))
  return {
    year: d.getUTCFullYear(),
    month: d.getUTCMonth() + 1,
    day: d.getUTCDate(),
    hour: d.getUTCHours(),
    minute: d.getUTCMinutes(),
    second: d.getUTCSeconds(),
    subNs,
  }
}

/** Go time.RFC3339Nano 在 UTC 下的输出：小数秒去尾零，UTC 用 Z。 */
export function formatDateTimeUTC(t: ZonedTime): string {
  const totalMs = floorDiv(t.ns, 1_000_000n)
  const subNs = t.ns - totalMs * 1_000_000n
  const d = new Date(Number(totalMs))
  const year = d.getUTCFullYear()
  let out = ''
  if (year < 0) out += '-'
  out += pad(year, 4)
  out += `-${pad(d.getUTCMonth() + 1, 2)}-${pad(d.getUTCDate(), 2)}`
  out += `T${pad(d.getUTCHours(), 2)}:${pad(d.getUTCMinutes(), 2)}:${pad(d.getUTCSeconds(), 2)}`
  if (subNs !== 0n) {
    out += '.' + subNs.toString().padStart(9, '0').replace(/0+$/, '')
  }
  return out + 'Z'
}

/** date_add(year|month) 的日历推进：日夹取到目标月最后一天，保留偏移。 */
export function addCalendarMonths(t: ZonedTime, months: number): ZonedTime {
  const p = localParts(t)
  const total = p.year * 12 + (p.month - 1) + months
  const targetYear = Math.floor(total / 12)
  const targetMonth = total - targetYear * 12 + 1
  let day = p.day
  const last = daysInMonth(targetYear, targetMonth)
  if (day > last) day = last
  const ms = utcMsFromParts(targetYear, targetMonth, day, p.hour, p.minute, p.second)
  const localNs = BigInt(ms) * 1_000_000n + p.subNs
  return { ns: localNs - BigInt(t.offsetMin) * 60_000_000_000n, offsetMin: t.offsetMin }
}

export function addDuration(t: ZonedTime, ns: bigint): ZonedTime {
  return { ns: t.ns + ns, offsetMin: t.offsetMin }
}

/** 当前时刻转成 UTC ZonedTime（对应 Date 精度）。 */
export function nowZoned(): ZonedTime {
  return { ns: BigInt(Date.now()) * 1_000_000n, offsetMin: 0 }
}

/** 把表单/记录中的原生 JSON 值按字段类型转成公式值。 */
export function fromNative(value: unknown, fieldType?: string): Value {
  if (value === null || value === undefined) return NULL
  if (fieldType === 'date' || fieldType === 'datetime') {
    if (typeof value === 'string') {
      const parsed = parseDateTimeString(value)
      if (parsed) return datetimeValue(parsed)
      return stringValue(value)
    }
  }
  if (typeof value === 'boolean') return boolValue(value)
  if (typeof value === 'bigint') return intValue(value)
  if (typeof value === 'number') {
    if (fieldType === 'integer' && Number.isInteger(value)) return intValue(BigInt(value))
    if (Number.isInteger(value)) return intValue(BigInt(value))
    const r = ratFromString(String(value))
    if (r) return decimalValue(r)
    return intValue(BigInt(value))
  }
  if (typeof value === 'string') {
    if (fieldType === 'integer' && /^[+-]?\d+$/.test(value.trim())) {
      try {
        return intValue(BigInt(value.trim()))
      } catch {
        return stringValue(value)
      }
    }
    return stringValue(value)
  }
  return stringValue(String(value))
}
