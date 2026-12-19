<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useSchemaStore } from '@/stores/schema'
import { useDmsPermissionStore } from '@/stores/dmsPermissions'
import { releaseActivePresence } from '@/design/activePresence'

const auth = useAuthStore()
const schemaStore = useSchemaStore()
const dmsPermissions = useDmsPermissionStore()
const route = useRoute()
const router = useRouter()

const active = computed(() => {
  if (route.path.startsWith('/dms')) return '/dms'
  if (route.path.startsWith('/tasks')) return '/tasks'
  if (route.path.startsWith('/design')) return '/design'
  if (route.path.startsWith('/ai-ops')) return '/ai-ops'
  return '/'
})
const principalId = computed(() => auth.principal?.principalId ?? '')
const displayName = computed(() => auth.username || principalId.value)

onMounted(() => {
  void dmsPermissions.load()
})

async function logout(): Promise<void> {
  // 先移除设计草稿的「正在编辑」在线状态，再清理令牌（释放请求需要当前令牌）。
  await releaseActivePresence()
  await auth.logout()
  schemaStore.reset()
  dmsPermissions.reset()
  void router.replace({ name: 'login' })
}
</script>

<template>
  <div class="shell">
    <header class="shell-header">
      <router-link class="brand" to="/">
        <span class="brand-mark">MW</span>
        <span>MetaWeave 工作台</span>
      </router-link>
      <nav class="shell-nav">
        <router-link to="/" :class="{ active: active === '/' }">数据空间</router-link>
        <router-link to="/dms" :class="{ active: active === '/dms' }">DMS 文档</router-link>
        <router-link to="/tasks" :class="{ active: active === '/tasks' }">任务箱</router-link>
        <router-link to="/design" :class="{ active: active === '/design' }">设计工作台</router-link>
        <router-link to="/ai-ops" :class="{ active: active === '/ai-ops' }">AI 运维</router-link>
      </nav>
      <div class="shell-user">
        <span class="principal" :title="principalId">{{ displayName }}</span>
        <el-button size="small" @click="logout">退出</el-button>
      </div>
    </header>
    <main class="shell-main">
      <router-view />
    </main>
  </div>
</template>
