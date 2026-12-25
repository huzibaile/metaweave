// 字段级权限：按 UISchema 中声明的 readPermission / writePermission
// 逐项询问 GET /decisions（resourceId = schema.resourceId）。未确认前按拒绝处理。

import { ref, watch, type Ref } from 'vue'
import { api } from '@/api/api'
import type { UIField, UISchema } from '@/api/types'
import { useAuthStore } from '@/stores/auth'

export function useFieldPermissions(schema: Ref<UISchema | null | undefined>) {
  const auth = useAuthStore()
  const decisions = ref<Record<string, boolean>>({})
  const loading = ref(false)
  let epoch = 0

  watch(
    () => schema.value?.resourceId,
    async (resourceId) => {
      const mine = ++epoch
      decisions.value = {}
      loading.value = false
      if (!resourceId) return
      const permissions = new Set<string>()
      for (const field of schema.value?.fields ?? []) {
        if (field.readPermission) permissions.add(field.readPermission)
        if (field.writePermission) permissions.add(field.writePermission)
      }
      if (permissions.size === 0) return
      loading.value = true
      const results = await Promise.all(
        [...permissions].map(async (permission) => {
          try {
            const decision = await api.decide(auth.principalId ?? '', resourceId, permission)
            return [permission, decision.allowed === true] as const
          } catch {
            return [permission, false] as const
          }
        }),
      )
      if (mine !== epoch) return
      const next: Record<string, boolean> = {}
      for (const [permission, allowed] of results) next[permission] = allowed
      decisions.value = next
      loading.value = false
    },
    { immediate: true },
  )

  function can(permission?: string): boolean {
    if (!permission) return true
    return decisions.value[permission] === true
  }

  function canRead(field: UIField): boolean {
    return can(field.readPermission)
  }

  function canWrite(field: UIField): boolean {
    return canRead(field) && can(field.writePermission)
  }

  return { decisions, loading, can, canRead, canWrite }
}
