<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { friendlyError } from '@/api/client'
import { useSchemaStore } from '@/stores/schema'

const schemaStore = useSchemaStore()
const loadError = ref('')

async function reload(): Promise<void> {
  loadError.value = ''
  try {
    await schemaStore.load(true)
  } catch (caught) {
    loadError.value = friendlyError(caught)
  }
}

onMounted(() => {
  void reload()
})
</script>

<template>
  <div class="page">
    <div class="page-header">
      <div>
        <h1 class="page-title">数据空间</h1>
        <p class="page-subtitle">选择一个已发布资源，按其 UI Schema 查询与维护记录。</p>
      </div>
      <div class="page-actions">
        <router-link to="/tasks">
          <el-button>我的待办</el-button>
        </router-link>
        <router-link to="/dms">
          <el-button type="primary">DMS 项目文档</el-button>
        </router-link>
      </div>
    </div>

    <el-alert v-if="loadError" :title="loadError" type="error" show-icon :closable="false">
      <template #default>
        <el-button size="small" @click="reload">重试</el-button>
      </template>
    </el-alert>

    <div v-if="schemaStore.loading && !schemaStore.loaded" class="card muted">正在加载资源…</div>

    <div v-else-if="schemaStore.loaded && schemaStore.schemas.length === 0" class="card">
      <el-empty description="暂无已发布资源" />
    </div>

    <div v-else class="schema-grid">
      <router-link
        v-for="schema in schemaStore.schemas"
        :key="schema.resourceId"
        class="schema-card"
        :to="{
          name: 'resource-list',
          params: { namespace: schema.namespace ?? '', resource: schema.resource ?? '' },
        }"
      >
        <div class="schema-card-head">
          <span class="schema-card-title">{{ schema.label || schema.name }}</span>
          <el-tag size="small" type="info" effect="plain">
            {{ schema.namespace ?? '—' }}/{{ schema.resource ?? '—' }}
          </el-tag>
        </div>
        <p class="schema-card-desc">{{ schema.description || '（无描述）' }}</p>
        <div class="schema-card-meta">{{ schema.fields.length }} 个字段</div>
      </router-link>
    </div>
  </div>
</template>
