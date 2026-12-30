import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { FORBIDDEN_MESSAGE } from '@/api/client'
import ForbiddenState from './ForbiddenState.vue'

describe('ForbiddenState（T-001：403 无权限统一占位）', () => {
  it('标题渲染 R2 裁决的精确文案，无句末句号、不含英文 code', () => {
    const wrapper = mount(ForbiddenState, { global: { plugins: [ElementPlus] } })

    const title = wrapper.find('[data-testid="forbidden-state"] .el-result__title')
    expect(title.exists()).toBe(true)
    expect(title.text()).toBe('当前账号无权执行此操作，请联系管理员授权')
    expect(title.text()).toBe(FORBIDDEN_MESSAGE)
    expect(title.text().endsWith('。')).toBe(false)
    expect(title.text().endsWith('！')).toBe(false)
    expect(wrapper.text()).not.toContain('forbidden')
  })

  it('extra 插槽渲染操作按钮，且不影响精确文案', () => {
    const wrapper = mount(ForbiddenState, {
      global: { plugins: [ElementPlus] },
      slots: { extra: '<button class="retry-btn">重试</button>' },
    })

    expect(wrapper.find('.retry-btn').exists()).toBe(true)
    expect(wrapper.find('.el-result__title').text()).toBe(FORBIDDEN_MESSAGE)
  })
})
