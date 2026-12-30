// 任务箱四态测试（T-001）：加载中 / 200 空数据 / 403 forbidden / 500 报错互不串态。
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { api } from '@/api/api'
import { ApiError, FORBIDDEN_MESSAGE } from '@/api/client'
import TaskInboxView from './TaskInboxView.vue'

vi.mock('@/api/api', () => ({
  api: {
    listSchemas: vi.fn(),
    listWorkflowTasks: vi.fn(),
    listWorkflows: vi.fn(),
    decide: vi.fn(),
    transition: vi.fn(),
    getWorkflowInstance: vi.fn(),
    getWorkflowHistory: vi.fn(),
  },
  newIdempotencyKey: () => 'test-key',
}))

class ResizeObserverStub {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}
globalThis.ResizeObserver = ResizeObserverStub as unknown as typeof ResizeObserver

async function mountView() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'home', component: { template: '<div />' } },
      { path: '/tasks', name: 'tasks', component: TaskInboxView },
      {
        path: '/resources/:namespace/:resource/:id',
        name: 'resource-detail',
        component: { template: '<div />' },
      },
    ],
  })
  await router.push('/tasks')
  await router.isReady()
  return mount(TaskInboxView, {
    global: { plugins: [createPinia(), router, ElementPlus] },
  })
}

describe('TaskInboxView 四态（T-001）', () => {
  beforeEach(() => {
    vi.mocked(api.listSchemas).mockResolvedValue({ schemas: [] })
    vi.mocked(api.listWorkflows).mockResolvedValue({ workflows: [] })
  })

  it('加载中：请求未完成时显示加载提示，不出现 403 或空态文案', async () => {
    vi.mocked(api.listWorkflowTasks).mockReturnValue(new Promise(() => {}))

    const wrapper = await mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('正在加载待办任务…')
    expect(wrapper.text()).not.toContain(FORBIDDEN_MESSAGE)
    expect(wrapper.find('[data-testid="forbidden-state"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('当前没有待你处理的审批任务')
  })

  it('空数据：HTTP 200 且没有待办时显示空态，不出现 403 文案', async () => {
    vi.mocked(api.listWorkflowTasks).mockResolvedValue({ items: [] })

    const wrapper = await mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('当前没有待你处理的审批任务')
    expect(wrapper.text()).not.toContain(FORBIDDEN_MESSAGE)
    expect(wrapper.find('[data-testid="forbidden-state"]').exists()).toBe(false)
  })

  it('无权限：HTTP 403 且 code=forbidden 时显示精确裁决文案，不落入空态或通用报错', async () => {
    vi.mocked(api.listWorkflowTasks).mockRejectedValue(
      new ApiError(403, 'forbidden', 'access denied by policy'),
    )

    const wrapper = await mountView()
    await flushPromises()

    const forbiddenEl = wrapper.find('[data-testid="forbidden-state"]')
    expect(forbiddenEl.exists()).toBe(true)
    const title = forbiddenEl.find('.el-result__title').text()
    expect(title).toBe('当前账号无权执行此操作，请联系管理员授权')
    expect(title.endsWith('。')).toBe(false)
    expect(wrapper.text()).not.toContain('当前没有待你处理的审批任务')
    expect(wrapper.text()).not.toContain('无法加载任务箱')
  })

  it('报错：HTTP 500 显示通用错误提示，与 403 文案明显区分', async () => {
    vi.mocked(api.listWorkflowTasks).mockRejectedValue(
      new ApiError(500, 'internal_error', '服务暂时异常'),
    )

    const wrapper = await mountView()
    await flushPromises()

    expect(wrapper.find('[data-testid="forbidden-state"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain(FORBIDDEN_MESSAGE)
    expect(wrapper.text()).toContain('无法加载任务箱')
    expect(wrapper.text()).toContain('服务暂时异常')
  })
})
