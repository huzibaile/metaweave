// 表单内公式字段的即时预览：复用 WEB-006 的 TS 求值器（与 Go 引擎共享 golden）。
// 只计算可本地求值的公式；依赖关联集合聚合等需服务端计算的情形会显示原因，
// 最终值始终以服务端保存后的结果为准。

import { computed, type ComputedRef, type Ref } from 'vue'
import {
  evaluateFormula,
  formatFormulaValue,
  fromNative,
  mapContext,
  parseFormula,
  NULL,
  type AstNode,
  type Value,
} from '@/formula'
import type { UIField, UISchema } from '@/api/types'

export interface FormulaPreview {
  text: string
  error: string
}

function collectFields(node: AstNode, into: Set<string>): void {
  switch (node.kind) {
    case 'field':
      into.add(node.name)
      return
    case 'unary':
      collectFields(node.expr, into)
      return
    case 'binary':
      collectFields(node.left, into)
      collectFields(node.right, into)
      return
    case 'call':
      for (const arg of node.args) collectFields(arg, into)
      return
    case 'conditional':
      collectFields(node.cond, into)
      collectFields(node.then, into)
      collectFields(node.else, into)
      return
    case 'literal':
      return
  }
}

export function useFormulaPreview(
  schema: Ref<UISchema | null | undefined>,
  values: Record<string, unknown>,
): ComputedRef<Record<string, FormulaPreview>> {
  return computed(() => {
    const previews: Record<string, FormulaPreview> = {}
    const s = schema.value
    if (!s) return previews
    const formulaFields: UIField[] = s.fields.filter((f) => f.formula !== undefined && f.formula !== '')
    if (formulaFields.length === 0) return previews

    const formulaNames = new Set(formulaFields.map((f) => f.name))
    const dependencies = new Map<string, Set<string>>()
    const broken = new Set<string>()
    for (const field of formulaFields) {
      try {
        const ast = parseFormula(field.formula ?? '')
        const refs = new Set<string>()
        collectFields(ast, refs)
        dependencies.set(
          field.name,
          new Set([...refs].filter((name) => formulaNames.has(name))),
        )
      } catch (caught) {
        dependencies.set(field.name, new Set())
        broken.add(field.name)
        previews[field.name] = {
          text: '',
          error: caught instanceof Error ? caught.message : '公式解析失败',
        }
      }
    }

    const context: Record<string, Value> = {}
    for (const field of s.fields) {
      if (!formulaNames.has(field.name)) {
        context[field.name] = fromNative(values[field.name], field.type)
      }
    }

    const done = new Set<string>(broken)
    let pending = formulaFields.filter((f) => !broken.has(f.name))
    // 按依赖分层求值（拓扑顺序）；无法推进即视为循环依赖。
    while (pending.length > 0) {
      const next: UIField[] = []
      let progressed = false
      for (const field of pending) {
        const deps = dependencies.get(field.name) ?? new Set<string>()
        let ready = true
        for (const dep of deps) {
          if (!done.has(dep)) {
            ready = false
            break
          }
        }
        if (!ready) {
          next.push(field)
          continue
        }
        try {
          const value = evaluateFormula(field.formula ?? '', mapContext(context))
          context[field.name] = value
          previews[field.name] = { text: formatFormulaValue(value), error: '' }
        } catch (caught) {
          context[field.name] = NULL
          previews[field.name] = {
            text: '',
            error: caught instanceof Error ? caught.message : '无法预览，以服务端计算为准',
          }
        }
        done.add(field.name)
        progressed = true
      }
      if (!progressed) {
        for (const field of next) {
          previews[field.name] = { text: '', error: '公式存在循环依赖，无法预览。' }
        }
        break
      }
      pending = next
    }
    return previews
  })
}
