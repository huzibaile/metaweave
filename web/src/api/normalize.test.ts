import { describe, expect, it } from 'vitest'
import {
  normalizePublishRecord,
  normalizeRegisteredField,
  normalizeRegisteredPackage,
  normalizeRegisteredResource,
} from './normalize'

describe('元数据注册响应归一化', () => {
  it('Go 元数据域结构体未带 json tag 时的 PascalCase 响应被转成 camelCase', () => {
    expect(
      normalizeRegisteredPackage({
        ID: '9cbf1c39-0e5c-4fb8-9e6e-0123456789ab',
        Namespace: 'inspection',
        Name: '检验管理',
        Kind: 'application',
      }),
    ).toEqual({ id: '9cbf1c39-0e5c-4fb8-9e6e-0123456789ab', namespace: 'inspection', name: '检验管理', kind: 'application' })
    expect(
      normalizeRegisteredResource({
        ID: 'r-1',
        PackageID: 'p-1',
        LogicalID: 'order',
        Name: 'order',
        Kind: 'document',
        Label: '订单',
        PluralLabel: '订单',
      }),
    ).toEqual({ id: 'r-1', packageId: 'p-1', logicalId: 'order', name: 'order', kind: 'document', label: '订单', pluralLabel: '订单' })
    expect(
      normalizeRegisteredField({ ID: 'f-1', ResourceID: 'r-1', LogicalID: 'code', Name: 'code', Type: 'string' }),
    ).toEqual({ id: 'f-1', resourceId: 'r-1', logicalId: 'code', name: 'code', type: 'string' })
    expect(
      normalizePublishRecord({
        ID: 'pub-1',
        PackageID: 'p-1',
        RevisionID: 'rev-1',
        Version: '1.0.0',
        PublishedAt: '2026-12-18T09:00:00Z',
        PublishedBy: 'user-1',
      }),
    ).toEqual({
      id: 'pub-1',
      packageId: 'p-1',
      revisionId: 'rev-1',
      version: '1.0.0',
      publishedAt: '2026-12-18T09:00:00Z',
      publishedBy: 'user-1',
    })
  })

  it('camelCase 响应与缺省字段同样兼容', () => {
    expect(normalizeRegisteredPackage({ id: 'p-1', name: '演示', kind: 'industry' })).toEqual({
      id: 'p-1',
      namespace: '',
      name: '演示',
      kind: 'industry',
    })
    expect(normalizeRegisteredResource({ ID: 'r-1' })).toMatchObject({ id: 'r-1', pluralLabel: undefined })
    expect(normalizeRegisteredField(null)).toEqual({ id: '', resourceId: '', logicalId: '', name: '', type: '' })
  })
})
