// DMS 四个许可点（resourceId 固定为 "dms"）的判定结果，供各 DMS 视图共享。
// 后端仍是唯一权威；前端只用于禁用/隐藏入口与给出原因。

import { defineStore } from 'pinia'
import { reactive, ref } from 'vue'
import { api } from '@/api/api'
import { useAuthStore } from './auth'

export const DMS_ACTIONS = {
  read: 'dms.read',
  write: 'dms.write',
  finalize: 'dms.finalize',
  admin: 'dms.admin',
} as const

export type DmsCapability = keyof typeof DMS_ACTIONS

export const useDmsPermissionStore = defineStore('dmsPermissions', () => {
  const auth = useAuthStore()
  const permissions = reactive<Record<DmsCapability, boolean>>({
    read: false,
    write: false,
    finalize: false,
    admin: false,
  })
  const loaded = ref(false)
  const loading = ref(false)
  let epoch = 0

  async function load(force = false): Promise<void> {
    if (loaded.value && !force) return
    const mine = ++epoch
    loading.value = true
    const entries = Object.entries(DMS_ACTIONS) as [DmsCapability, string][]
    const results = await Promise.all(
      entries.map(async ([capability, action]) => {
        try {
          const decision = await api.decide(auth.principalId ?? '', 'dms', action)
          return [capability, decision.allowed === true] as const
        } catch {
          return [capability, false] as const
        }
      }),
    )
    if (mine !== epoch) return
    for (const [capability, allowed] of results) permissions[capability] = allowed
    loaded.value = true
    loading.value = false
  }

  function reset(): void {
    permissions.read = false
    permissions.write = false
    permissions.finalize = false
    permissions.admin = false
    loaded.value = false
    loading.value = false
    epoch += 1
  }

  return { permissions, loaded, loading, load, reset }
})
