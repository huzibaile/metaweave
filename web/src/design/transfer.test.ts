import { describe, expect, it } from 'vitest'
import {
  DESIGN_EXPORT_FORMAT,
  designExportFilename,
  parseDesignExport,
  serializeDesignExport,
} from './transfer'

const valid = {
  format: DESIGN_EXPORT_FORMAT,
  kind: 'metadata',
  name: '  采购申请设计  ',
  definition: { namespace: 'demo', resources: [] },
}

describe('设计草稿导入导出文件', () => {
  it('解析合法导出文档并裁剪名称空白', () => {
    const parsed = parseDesignExport(JSON.stringify(valid))
    expect(parsed).toEqual({
      format: DESIGN_EXPORT_FORMAT,
      kind: 'metadata',
      name: '采购申请设计',
      definition: { namespace: 'demo', resources: [] },
    })
  })

  it('只保留可移植字段，忽略请求中的 id/revision/createdBy 等服务器字段', () => {
    const parsed = parseDesignExport(
      JSON.stringify({ ...valid, id: 'evil', revision: 99, createdBy: 'someone', updatedAt: 'x' }),
    )
    expect(Object.keys(parsed).sort()).toEqual(['definition', 'format', 'kind', 'name'])
    expect(parsed).not.toHaveProperty('id')
    expect(parsed).not.toHaveProperty('revision')
  })

  it('拒绝非法 JSON、非对象、错误格式、未知类型、空名称与非对象定义', () => {
    expect(() => parseDesignExport('{')).toThrow('不是合法的 JSON')
    expect(() => parseDesignExport('[]')).toThrow('JSON 对象')
    expect(() => parseDesignExport(JSON.stringify({ ...valid, format: 'other.v2' }))).toThrow('不支持的导入文件格式')
    expect(() => parseDesignExport(JSON.stringify({ ...valid, kind: 'bogus' }))).toThrow('kind 必须是 metadata 或 workflow')
    expect(() => parseDesignExport(JSON.stringify({ ...valid, name: '   ' }))).toThrow('名称需为 1–120 个字符')
    expect(() => parseDesignExport(JSON.stringify({ ...valid, name: 'x'.repeat(121) }))).toThrow('名称需为 1–120 个字符')
    expect(() => parseDesignExport(JSON.stringify({ ...valid, definition: [] }))).toThrow('definition 必须是 JSON 对象')
    expect(() => parseDesignExport(JSON.stringify({ ...valid, definition: null }))).toThrow('definition 必须是 JSON 对象')
  })

  it('生成安全的下载文件名', () => {
    expect(designExportFilename('采购申请设计')).toBe('采购申请设计.design.json')
    expect(designExportFilename('a/b:c*?"<>|')).toBe('a_b_c______.design.json')
    expect(designExportFilename('  ..hidden  ')).toBe('hidden.design.json')
    expect(designExportFilename('   ')).toBe('design-draft.design.json')
  })

  it('序列化稳定输出：2 空格缩进、尾换行且不夹带服务器字段', () => {
    const text = serializeDesignExport({ ...valid, id: 'x', revision: 3 } as never)
    expect(text).toBe(JSON.stringify({
      format: DESIGN_EXPORT_FORMAT,
      kind: 'metadata',
      name: '采购申请设计',
      definition: { namespace: 'demo', resources: [] },
    }, null, 2) + '\n')
    expect(text).not.toContain('revision')
    expect(parseDesignExport(text)).toEqual(parseDesignExport(JSON.stringify(valid)))
  })
})
