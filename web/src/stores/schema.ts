// 已发布资源的 UISchema 缓存。前端只消费 /schemas 与 /schema/{ns}/{resource}，
// 不内置任何特定资源的字段定义。

import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '@/api/api'
import type { UISchema } from '@/api/types'

export const useSchemaStore = defineStore('schemas', () => {
  const schemas = ref<UISchema[]>([])
  const loaded = ref(false)
  const loading = ref(false)
  const error = ref('')
  let inflight: Promise<void> | null = null

  async function load(force = false): Promise<void> {
    if (loaded.value && !force) return
    if (inflight) return inflight
    loading.value = true
    error.value = ''
    inflight = (async () => {
      try {
        const result = await api.listSchemas()
        schemas.value = result.schemas ?? []
        loaded.value = true
      } catch (caught) {
        error.value = caught instanceof Error ? caught.message : '加载资源列表失败'
        throw caught
      } finally {
        loading.value = false
        inflight = null
      }
    })()
    return inflight
  }

  function find(namespace: string, resource: string): UISchema | undefined {
    return schemas.value.find((s) => s.namespace === namespace && s.resource === resource)
  }

  function byResourceId(resourceId: string): UISchema | undefined {
    return schemas.value.find((s) => s.resourceId === resourceId)
  }

  /**
   * 找到一个资源的 schema：
   *  - `/schemas` 全量清单中命中则直接返回；
   *  - 否则尝试单资源端点 `/schema/{ns}/{resource}`（例如尚未列出的资源）；
   *  - 失败时抛出，由视图展示稳定错误。
   */
  async function ensure(namespace: string, resource: string): Promise<UISchema> {
    await load().catch(() => {
      // 全量清单失败不阻断单资源查询
    })
    const hit = find(namespace, resource)
    if (hit) return hit
    const one = await api.getSchema(namespace, resource)
    const existing = schemas.value.findIndex(
      (s) => s.namespace === one.namespace && s.resource === one.resource,
    )
    if (existing >= 0) schemas.value[existing] = one
    else schemas.value.push(one)
    return one
  }

  function reset(): void {
    schemas.value = []
    loaded.value = false
    loading.value = false
    error.value = ''
    inflight = null
  }

  const count = computed(() => schemas.value.length)

  return { schemas, loaded, loading, error, count, load, find, byResourceId, ensure, reset }
})
