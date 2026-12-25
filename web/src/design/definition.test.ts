import { describe, expect, it } from 'vitest'
import {
  defaultDefinition,
  definitionFromDraft,
  definitionToJson,
  newMetadataDefinition,
  newWorkflowDefinition,
  parseDefinitionJson,
  serializeDefinition,
  validateMetadataDefinition,
  validateWorkflowDefinition,
  type MetadataDefinition,
  type WorkflowDefinitionDraft,
} from './definition'

function validMetadata(): MetadataDefinition {
  return {
    namespace: 'inspection',
    name: '检验管理',
    kind: 'application',
    version: '1.0.0',
    resources: [
      {
        logicalId: 'inspection',
        name: 'inspection',
        kind: 'entity',
        label: '检验单',
        pluralLabel: '检验单',
        fields: [
          {
            logicalId: 'code',
            name: 'code',
            label: '检验编号',
            type: 'string',
            required: true,
            unique: true,
            indexed: true,
            defaultValue: '',
            formula: '',
            referenceResourceId: '',
            readPermission: '',
            writePermission: '',
            sortOrder: 1,
          },
          {
            logicalId: 'qty',
            name: 'qty',
            label: '数量',
            type: 'decimal',
            required: true,
            unique: false,
            indexed: false,
            defaultValue: '1',
            formula: '',
            referenceResourceId: '',
            readPermission: '',
            writePermission: '',
            sortOrder: 2,
          },
          {
            logicalId: 'amount',
            name: 'amount',
            label: '金额',
            type: 'formula',
            required: false,
            unique: false,
            indexed: false,
            defaultValue: '',
            formula: 'qty * 10',
            referenceResourceId: '',
            readPermission: '',
            writePermission: '',
            sortOrder: 3,
          },
        ],
      },
    ],
  }
}

function validWorkflow(): WorkflowDefinitionDraft {
  return {
    resourceId: '11111111-2222-3333-4444-555555555555',
    logicalId: 'inspection_flow',
    name: '检验单审批',
    initialState: 'draft',
    states: [
      {
        code: 'draft',
        name: '草稿',
        final: false,
        assigneePermission: 'document.update',
        timeoutMinutes: 60,
        escalatePermission: 'document.admin',
        signMode: 'single',
        signers: [],
      },
      {
        code: 'done',
        name: '完成',
        final: true,
        assigneePermission: '',
        timeoutMinutes: 0,
        escalatePermission: '',
        signMode: 'single',
        signers: [],
      },
    ],
    transitions: [{ action: 'complete', from: 'draft', to: 'done', permission: 'document.update', veto: false }],
  }
}

describe('元数据设计校验', () => {
  it('合法定义无校验问题', () => {
    expect(validateMetadataDefinition(validMetadata())).toEqual([])
  })

  it('空定义与重复标识被拒绝并给出可读问题', () => {
    const errors = validateMetadataDefinition(newMetadataDefinition())
    expect(errors.some((e) => e.includes('命名空间'))).toBe(true)
    expect(errors.some((e) => e.includes('包名称'))).toBe(true)
    const duplicate = validMetadata()
    duplicate.resources.push({ ...duplicate.resources[0] })
    const dupErrors = validateMetadataDefinition(duplicate)
    expect(dupErrors.some((e) => e.includes('资源标识 inspection 重复'))).toBe(true)
  })

  it('命名空间遵循 SQL 安全标识符规则', () => {
    const def = validMetadata()
    def.namespace = 'Bad-Name'
    expect(validateMetadataDefinition(def).some((e) => e.includes('包命名空间'))).toBe(true)
  })

  it('公式字段必须有公式，引用字段必须有被引用资源', () => {
    const def = validMetadata()
    def.resources[0].fields[2].formula = '  '
    def.resources[0].fields.push({
      ...def.resources[0].fields[0],
      logicalId: 'ref_code',
      name: 'ref_code',
      label: '引用',
      type: 'reference',
      unique: false,
      referenceResourceId: '',
    })
    const errors = validateMetadataDefinition(def)
    expect(errors.some((e) => e.includes('公式字段必须填写公式'))).toBe(true)
    expect(errors.some((e) => e.includes('引用字段必须填写被引用资源'))).toBe(true)
  })
})

describe('流程设计校验', () => {
  it('合法流程定义无校验问题', () => {
    expect(validateWorkflowDefinition(validWorkflow())).toEqual([])
  })

  it('拒绝未定义初始状态、重复状态与终态出边', () => {
    const def = validWorkflow()
    def.initialState = 'missing'
    def.states.push({ ...def.states[1], name: '重复' })
    def.transitions.push({ action: 'reopen', from: 'done', to: 'draft', permission: '' })
    const errors = validateWorkflowDefinition(def)
    expect(errors.some((e) => e.includes('状态编码 done 重复'))).toBe(true)
    expect(errors.some((e) => e.includes('初始状态必须'))).toBe(true)
    expect(errors.some((e) => e.includes('终态 done 不能作为流转起点'))).toBe(true)
  })

  it('升级权限需要待办权限与超时分钟数', () => {
    const def = validWorkflow()
    def.states[0].assigneePermission = ''
    const errors = validateWorkflowDefinition(def)
    expect(errors.some((e) => e.includes('配置升级权限需同时填写待办权限'))).toBe(true)
  })

  it('同一状态上的重复动作被拒绝', () => {
    const def = validWorkflow()
    def.transitions.push({ action: 'complete', from: 'draft', to: 'done', permission: '' })
    expect(validateWorkflowDefinition(def).some((e) => e.includes('动作 complete 重复'))).toBe(true)
  })

  it('全员会签需待办权限与去重会签人，否决仅限会签起始状态', () => {
    const def = validWorkflow()
    def.states[0].signMode = 'all'
    def.states[0].signers = ['alice', 'alice', '']
    def.transitions[0].veto = true
    const errors = validateWorkflowDefinition(def)
    expect(errors.some((e) => e.includes('会签人 alice 重复'))).toBe(true)
    expect(errors.some((e) => e.includes('会签人用户 ID 不能为空'))).toBe(true)
    def.states[0].assigneePermission = ''
    expect(validateWorkflowDefinition(def).some((e) => e.includes('必须填写待办权限'))).toBe(true)
    // 会签两要素齐全且起始状态为 all 时合法。
    const okDef = validWorkflow()
    okDef.states[0].signMode = 'all'
    okDef.states[0].signers = ['alice', 'bob']
    okDef.transitions[0].veto = true
    expect(validateWorkflowDefinition(okDef)).toEqual([])
    // 单人状态上的否决流转被拒绝。
    const badVeto = validWorkflow()
    badVeto.transitions[0].veto = true
    expect(validateWorkflowDefinition(badVeto).some((e) => e.includes('否决流转 veto'))).toBe(true)
  })
})

describe('定义 JSON 互转', () => {
  it('默认定义可往返 JSON', () => {
    const meta = defaultDefinition('metadata') as MetadataDefinition
    const parsed = parseDefinitionJson('metadata', definitionToJson(meta))
    expect(parsed.ok).toBe(true)
    expect(serializeDefinition(parsed.definition!)).toEqual(serializeDefinition(meta))
    const wf = newWorkflowDefinition()
    const wfParsed = parseDefinitionJson('workflow', definitionToJson(wf))
    expect(wfParsed.ok).toBe(true)
    expect(wfParsed.definition).toEqual(wf)
  })

  it('非法 JSON 与非对象 JSON 返回错误而不是抛异常', () => {
    expect(parseDefinitionJson('metadata', '{not json').ok).toBe(false)
    const array = parseDefinitionJson('metadata', '[]')
    expect(array.ok).toBe(false)
    expect(array.error).toContain('JSON 对象')
  })

  it('缺省字段收敛为可编辑结构', () => {
    const def = definitionFromDraft('workflow', { name: '最小流程' })
    expect(def).toMatchObject({ name: '最小流程', resourceId: '' })
    expect((def as WorkflowDefinitionDraft).states.length).toBeGreaterThan(0)
    const meta = definitionFromDraft('metadata', { namespace: 'a' }) as MetadataDefinition
    expect(meta.namespace).toBe('a')
    expect(meta.resources.length).toBeGreaterThan(0)
    expect(meta.resources[0].fields.length).toBeGreaterThan(0)
  })
})
