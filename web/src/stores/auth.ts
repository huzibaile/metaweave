// 会话：令牌只保存在内存（Pinia），不写 localStorage/sessionStorage。
// 刷新页面即回到登录页，重新登录。
// 支持两种入口（DEF-053）：用户名/口令登录（带服务端会话，可登出/吊销）与预签发访问令牌。

import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { logoutSession, passwordLogin, verifyToken } from '@/api/client'
import type { Principal } from '@/api/types'

export const useAuthStore = defineStore('auth', () => {
  const token = ref('')
  const principal = ref<Principal | null>(null)
  const username = ref('')

  const authenticated = computed(() => token.value !== '' && principal.value !== null)
  const principalId = computed(() => principal.value?.principalId ?? '')

  /** 校验候选令牌（GET /me 受保护端点），成功后建立会话。 */
  async function login(rawToken: string): Promise<Principal> {
    const candidate = rawToken.trim().replace(/^Bearer\s+/i, '')
    if (!candidate) throw new Error('请输入访问令牌。')
    const me = await verifyToken(candidate)
    token.value = candidate
    principal.value = me
    username.value = ''
    return me
  }

  /** 用户名/口令登录；成功后仍以 GET /me 作为会话有效性的确认。 */
  async function loginWithPassword(account: string, password: string): Promise<Principal> {
    const name = account.trim()
    if (!name || !password) throw new Error('请输入用户名和口令。')
    const result = await passwordLogin(name, password)
    const me = await verifyToken(result.token)
    token.value = result.token
    principal.value = me
    username.value = result.username
    return me
  }

  /** 退出：先请服务端吊销会话，再清空本地状态。 */
  async function logout(): Promise<void> {
    if (token.value) await logoutSession()
    clear()
  }

  function clear(): void {
    token.value = ''
    principal.value = null
    username.value = ''
  }

  return { token, principal, username, principalId, authenticated, login, loginWithPassword, logout, clear }
})
