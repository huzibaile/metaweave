// 会话：预签发令牌只保存在内存（Pinia），不写 localStorage/sessionStorage。
// 刷新页面即回到登录页，重新粘贴令牌。

import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { verifyToken } from '@/api/client'
import type { Principal } from '@/api/types'

export const useAuthStore = defineStore('auth', () => {
  const token = ref('')
  const principal = ref<Principal | null>(null)

  const authenticated = computed(() => token.value !== '' && principal.value !== null)
  const principalId = computed(() => principal.value?.principalId ?? '')

  /** 校验候选令牌（GET /me 受保护端点），成功后建立会话。 */
  async function login(rawToken: string): Promise<Principal> {
    const candidate = rawToken.trim().replace(/^Bearer\s+/i, '')
    if (!candidate) throw new Error('请输入访问令牌。')
    const me = await verifyToken(candidate)
    token.value = candidate
    principal.value = me
    return me
  }

  function clear(): void {
    token.value = ''
    principal.value = null
  }

  return { token, principal, principalId, authenticated, login, clear }
})
