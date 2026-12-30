// 资源记录列表页四态测试（T-001）：加载中 / 200 空数据 / 403 forbidden / 500 报错互不串态。
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { api } from '@/api/api'
import { ApiError, FORBIDDEN_MESSAGE } from '@/api/client'
import type { UISchema } from '@/api/types'
import ResourceListView from './ResourceListView.vue'

vi.mock('@/api/api', () => ({
  api: {
    listSchemas: vi.fn(),
    getSchema: vi.fn(),
    listRecords: vi.fn(),
    deleteRecord: vi.fn(),
  },
  newIdempotencyKey: () => 'test-key',
}))

class ResizeObserverStub {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}
globalThis.ResizeObserver = ResizeObserverStub as unknown as typeof ResizeObserver

const schema: UISchema = {
  resourceId: 'res-1',
  namespace: 'inspection',
  resource: 'order',
  name: 'order',
  label: '检验单',
  fields: [{ id: 'f1', name: 'code', label: '编号', type: 'string', required: false, sortOrder: 1 }],
  list: { columns: ['code'], sort: '-created_at', pageSize: 20, filters: ['code'] },
  form: { fields: ['code'], formula: [] },
}

async function mountView() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'home', component: { template: '<div />' } },
      { path: '/resources/:namespace/:resource', name: 'resource-list', component: ResourceListView },
      {
        path: '/resources/:namespace/:resource/new',
        name: 'resource-create',
        component: { template: '<div />' },
      },
      {
        path: '/resources/:namespace/:resource/:id',
        name: 'resource-detail',
        component: { template: '<div />' },
      },
    ],
  })
  await router.push('/resources/inspection/order')
  await router.isReady()
  return mount(ResourceListView, {
    global: { plugins: [createPinia(), router, ElementPlus] },
  })
}

describe('ResourceListView 四态（T-001）', () => {
  beforeEach(() => {
    vi.mocked(api.listSchemas).mockResolvedValue({ schemas: [] })
    vi.mocked(api.getSchema).mockResolvedValue(schema)
  })

  it('加载中：首次进入请求未完成时只显示加载提示，不出现 403 或空态文案', async () => {
    vi.mocked(api.getSchema).mockReturnValue(new Promise(() => {}))

    const wrapper = await mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('正在加载资源定义…')
    expect(wrapper.text()).not.toContain(FORBIDDEN_MESSAGE)
    expect(wrapper.find('[data-testid="forbidden-state"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('暂无数据')
  })

  it('加载中：列表重新查询请求未完成时显示加载提示，空态与 403 均不出现', async () => {
    vi.mocked(api.listRecords).mockResolvedValue({ items: [], total: 0 })

    const wrapper = await mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('暂无数据')

    vi.mocked(api.listRecords).mockReturnValue(new Promise(() => {}))
    const searchButton = wrapper.findAll('button').find((button) => button.text() === '查询')
    expect(searchButton).toBeDefined()
    await searchButton!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('正在加载记录…')
    expect(wrapper.find('[data-testid="forbidden-state"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain(FORBIDDEN_MESSAGE)
    expect(wrapper.text()).not.toContain('暂无数据')
  })

  it('空数据：HTTP 200 且记录为空时显示空态，不出现 403 文案', async () => {
    vi.mocked(api.listRecords).mockResolvedValue({ items: [], total: 0 })

    const wrapper = await mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('暂无数据')
    expect(wrapper.text()).not.toContain(FORBIDDEN_MESSAGE)
    expect(wrapper.find('[data-testid="forbidden-state"]').exists()).toBe(false)
  })

  it('无权限：HTTP 403 且 code=forbidden 时显示精确裁决文案，不落入空态或通用报错', async () => {
    vi.mocked(api.listRecords).mockRejectedValue(
      new ApiError(403, 'forbidden', 'access denied by policy'),
    )

    const wrapper = await mountView()
    await flushPromises()

    const forbiddenEl = wrapper.find('[data-testid="forbidden-state"]')
    expect(forbiddenEl.exists()).toBe(true)
    const title = forbiddenEl.find('.el-result__title').text()
    expect(title).toBe('当前账号无权执行此操作，请联系管理员授权')
    expect(title.endsWith('。')).toBe(false)
    expect(wrapper.text()).not.toContain('暂无数据')
    expect(wrapper.text()).not.toContain('正在加载记录…')
  })

  it('报错：HTTP 500 显示通用错误提示，与 403 文案明显区分', async () => {
    vi.mocked(api.listRecords).mockRejectedValue(
      new ApiError(500, 'internal_error', '服务暂时异常'),
    )

    const wrapper = await mountView()
    await flushPromises()

    expect(wrapper.find('[data-testid="forbidden-state"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain(FORBIDDEN_MESSAGE)
    expect(wrapper.text()).toContain('服务暂时异常')
  })

  it('Schema 接口 403 时同样展示精确裁决文案而非通用报错', async () => {
    vi.mocked(api.listSchemas).mockResolvedValue({ schemas: [] })
    vi.mocked(api.getSchema).mockRejectedValue(new ApiError(403, 'forbidden', 'access denied'))

    const wrapper = await mountView()
    await flushPromises()

    const forbiddenEl = wrapper.find('[data-testid="forbidden-state"]')
    expect(forbiddenEl.exists()).toBe(true)
    expect(forbiddenEl.find('.el-result__title').text()).toBe(FORBIDDEN_MESSAGE)
    expect(wrapper.text()).not.toContain('无法打开资源')
  })
})
