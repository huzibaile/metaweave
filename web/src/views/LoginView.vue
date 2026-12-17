<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, friendlyError } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { useSchemaStore } from '@/stores/schema'
import { useDmsPermissionStore } from '@/stores/dmsPermissions'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const token = ref('')
const submitting = ref(false)
const error = ref('')

function redirectTarget(): string {
  const raw = route.query.redirect
  const target = typeof raw === 'string' ? raw : ''
  if (target.startsWith('/') && !target.startsWith('//')) return target
  return '/'
}

async function submit(): Promise<void> {
  error.value = ''
  if (!token.value.trim()) {
    error.value = '请输入访问令牌。'
    return
  }
  submitting.value = true
  try {
    await auth.login(token.value)
    useSchemaStore().reset()
    useDmsPermissionStore().reset()
    await router.replace(redirectTarget())
  } catch (caught) {
    // 登录页需要区分「凭据错了」与「已有会话过期」：401 时优先展示校验接口给出的提示。
    error.value = caught instanceof ApiError && caught.message ? caught.message : friendlyError(caught)
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="login-page">
    <div class="login-card">
      <div class="login-brand">
        <span class="brand-mark">MW</span>
        <div>
          <h1 class="login-title">MetaWeave 工作台</h1>
          <p class="login-subtitle">元数据驱动的业务界面</p>
        </div>
      </div>
      <p class="login-desc">
        使用管理员预签发的访问令牌进入。令牌由
        <code>metaweave token issue --subject &lt;用户ID&gt; --role &lt;角色&gt;</code>
        命令生成。
      </p>
      <el-input
        v-model="token"
        type="textarea"
        :rows="4"
        resize="none"
        spellcheck="false"
        autocomplete="off"
        placeholder="粘贴访问令牌"
        class="login-token"
        @keydown.ctrl.enter="submit"
      />
      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="login-alert" />
      <el-button type="primary" :loading="submitting" size="large" class="login-submit" @click="submit">
        进入工作台
      </el-button>
      <p class="login-footnote">
        令牌只保存在当前页面内存中，不写入 localStorage / sessionStorage；刷新或关闭页面后需要重新输入。
      </p>
    </div>
  </div>
</template>
