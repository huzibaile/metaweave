<script setup lang="ts">
// 403 无权限统一占位（T-001）：标题固定为 R2 裁决文案 FORBIDDEN_MESSAGE，
// 各工作台页面收到 HTTP 403（code=forbidden）时一律渲染本组件，不得自行改写文案。
import { FORBIDDEN_MESSAGE } from '@/api/client'
</script>

<template>
  <el-result icon="warning" :title="FORBIDDEN_MESSAGE" data-testid="forbidden-state">
    <template v-if="$slots.extra" #extra>
      <slot name="extra" />
    </template>
  </el-result>
</template>
