import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { MetadataDefinition, WorkflowDefinitionDraft } from './definition'

const mocks = vi.hoisted(() => ({
  registerPackage: vi.fn(),
  registerResource: vi.fn(),
  registerField: vi.fn(),
  publishPackage: vi.fn(),
  registerWorkflow: vi.fn(),
}))

vi.mock('@/api/api', () => ({ api: mocks }))

import { publishMetadataDesign, publishWorkflowDesign } from './publish'

beforeEach(() => {
  vi.clearAllMocks()
  mocks.registerPackage.mockResolvedValue({ id: 'pkg-1' })
  mocks.registerResource.mockImplementation(async (input: { logicalId: string }) => ({
    id: `res-${input.logicalId}`,
  }))
  mocks.registerField.mockResolvedValue({ id: 'field-1' })
  mocks.publishPackage.mockResolvedValue({ id: 'pub-1', version: '2.1.0' })
  mocks.registerWorkflow.mockResolvedValue({
    id: 'wf-1',
    name: '检验单审批',
    version: 1,
    states: [{}, {}],
    transitions: [{}],
  })
})

function metadataDefinition(): MetadataDefinition {
  return {
    namespace: 'demo',
    name: '演示包',
    kind: 'application',
    version: '2.1.0',
    resources: [
      {
        logicalId: 'order',
        name: 'order',
        kind: 'document',
        label: '订单',
        pluralLabel: '订单',
        fields: [
          {
            logicalId: 'second',
            name: 'second',
            label: '第二字段',
            type: 'string',
            required: false,
            unique: false,
            indexed: false,
            defaultValue: '',
            formula: '',
            referenceResourceId: '',
            readPermission: '',
            writePermission: '',
            sortOrder: 20,
          },
          {
            logicalId: 'detail',
            name: 'detail',
            label: '明细引用',
            type: 'reference',
            required: true,
            unique: false,
            indexed: true,
            defaultValue: '',
            formula: '',
            referenceResourceId: 'detail_row',
            readPermission: 'document.read',
            writePermission: 'document.update',
            sortOrder: 10,
          },
        ],
      },
      {
        logicalId: 'detail_row',
        name: 'detail_row',
        kind: 'entity',
        label: '订单明细',
        pluralLabel: '订单明细',
        fields: [
          {
            logicalId: 'qty',
            name: 'qty',
            label: '数量',
            type: 'integer',
            required: true,
            unique: false,
            indexed: false,
            defaultValue: '1',
            formula: '',
            referenceResourceId: '',
            readPermission: '',
            writePermission: '',
            sortOrder: 1,
          },
        ],
      },
    ],
  }
}

describe('publishMetadataDesign', () => {
  it('按注册包→资源→字段（按 sortOrder）→发布包的顺序发布', async () => {
    const result = await publishMetadataDesign(metadataDefinition())

    expect(mocks.registerPackage).toHaveBeenCalledWith({
      namespace: 'demo',
      name: '演示包',
      kind: 'application',
    })
    expect(mocks.registerResource).toHaveBeenNthCalledWith(1, {
      packageId: 'pkg-1',
      logicalId: 'order',
      name: 'order',
      kind: 'document',
      label: '订单',
      pluralLabel: '订单',
    })
    expect(mocks.registerResource).toHaveBeenNthCalledWith(2, {
      packageId: 'pkg-1',
      logicalId: 'detail_row',
      name: 'detail_row',
      kind: 'entity',
      label: '订单明细',
      pluralLabel: '订单明细',
    })
    expect(mocks.publishPackage).toHaveBeenCalledWith('pkg-1', '2.1.0')

    const fieldCalls = mocks.registerField.mock.calls.map((c) => c[0])
    expect(fieldCalls.map((f) => `${f.resourceId}:${f.logicalId}`)).toEqual([
      'res-order:detail',
      'res-order:second',
      'res-detail_row:qty',
    ])
    // 本设计内的资源标识（logicalId）解析为新建资源的 UUID
    expect(fieldCalls[0]).toMatchObject({
      referenceResourceId: 'res-detail_row',
      readPermission: 'document.read',
      writePermission: 'document.update',
      sortOrder: 10,
    })
    expect(result.summary).toContain('2.1.0')
    expect(result.summary).toContain('2 个资源、3 个字段')
    expect(result.packageId).toBe('pkg-1')
  })
})

describe('publishWorkflowDesign', () => {
  it('映射状态/流转并省略空的可选权限', async () => {
    const def: WorkflowDefinitionDraft = {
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
        },
        { code: 'done', name: '完成', final: true, assigneePermission: '', timeoutMinutes: 0, escalatePermission: '' },
      ],
      transitions: [{ action: 'complete', from: 'draft', to: 'done', permission: '' }],
    }
    const result = await publishWorkflowDesign(def)
    expect(mocks.registerWorkflow).toHaveBeenCalledWith({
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
        },
        {
          code: 'done',
          name: '完成',
          final: true,
          assigneePermission: undefined,
          timeoutMinutes: undefined,
          escalatePermission: undefined,
        },
      ],
      transitions: [{ action: 'complete', from: 'draft', to: 'done', permission: undefined }],
    })
    expect(result.workflowId).toBe('wf-1')
    expect(result.summary).toContain('版本 1')
  })
})
