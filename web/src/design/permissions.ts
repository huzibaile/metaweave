// 设计工作台权限（ADR-058）：向 GET /decisions 逐项询问 design.read / write / publish / manage。
// design.manage 是拆权前的兼容别名，服务端放行全部动作；这里同步把它折算为三项能力。
// 查询失败或未确认时一律按拒绝处理（fail-closed）。
import { api } from '@/api/api'
import { useAuthStore } from '@/stores/auth'

export interface DesignPermissions {
  read: boolean
  write: boolean
  publish: boolean
  manage: boolean
}

export function emptyDesignPermissions(): DesignPermissions {
  return { read: false, write: false, publish: false, manage: false }
}

export async function loadDesignPermissions(): Promise<DesignPermissions> {
  const auth = useAuthStore()
  const principalId = auth.principalId
  if (!principalId) return emptyDesignPermissions()
  const probe = async (action: string): Promise<boolean> => {
    try {
      const decision = await api.decide(principalId, 'design', action)
      return decision.allowed === true
    } catch {
      return false
    }
  }
  const [read, write, publish, manage] = await Promise.all([
    probe('design.read'),
    probe('design.write'),
    probe('design.publish'),
    probe('design.manage'),
  ])
  return {
    read: read || manage,
    write: write || manage,
    publish: publish || manage,
    manage,
  }
}
