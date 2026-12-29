// @vitest-environment node
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import {
  collectionContext,
  describeValue,
  evaluateFormula,
  mapContext,
  valueFromCanonical,
  type CanonicalValue,
  type FormulaContext,
  type Value,
} from './index'

interface GoldenCase {
  name: string
  expr: string
  env?: Record<string, CanonicalValue>
  collections?: Record<string, Record<string, CanonicalValue>[]>
  expect?: CanonicalValue
  errorContains?: string
}

interface GoldenFile {
  version: number
  now: string
  cases: GoldenCase[]
}

// 与 Go 端 internal/domain/formula/golden_test.go 读取同一个文件。
const golden = JSON.parse(
  readFileSync(fileURLToPath(new URL('../../../tests/golden/formula-golden.json', import.meta.url)), 'utf8'),
) as GoldenFile

function toValueMap(spec: Record<string, CanonicalValue> | undefined): Record<string, Value> {
  const out: Record<string, Value> = {}
  for (const [name, canonical] of Object.entries(spec ?? {})) {
    const value = valueFromCanonical(canonical)
    if (!value) throw new Error(`golden 中 ${name} 的值不合法`)
    out[name] = value
  }
  return out
}

function contextFor(c: GoldenCase): FormulaContext {
  const env = toValueMap(c.env)
  if (!c.collections) return mapContext(env)
  const rows: Record<string, Record<string, Value>[]> = {}
  for (const [collection, list] of Object.entries(c.collections)) {
    rows[collection] = list.map((row) => toValueMap(row))
  }
  return collectionContext(env, rows)
}

const now = new Date(golden.now)

describe('公式双端 golden（共享 tests/golden/formula-golden.json）', () => {
  it('golden 版本为 1 且包含确定性用例', () => {
    expect(golden.version).toBe(1)
    expect(golden.cases.length).toBeGreaterThan(50)
  })

  for (const c of golden.cases) {
    it(c.name, () => {
      const context = contextFor(c)
      if (c.expect !== undefined) {
        const actual = evaluateFormula(c.expr, context, { now: () => now })
        expect(describeValue(actual)).toEqual(c.expect)
      } else {
        const substring = c.errorContains ?? ''
        expect(substring).not.toBe('')
        let threw = false
        try {
          evaluateFormula(c.expr, context, { now: () => now })
        } catch (error) {
          threw = true
          expect(String((error as Error).message)).toContain(substring)
        }
        expect(threw, `公式 ${c.expr} 应失败`).toBe(true)
      }
    })
  }
})
