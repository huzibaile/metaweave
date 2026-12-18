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

const account = ref('')
const password = ref('')
const token = ref('')
const submitting = ref(false)
const error = ref('')

function redirectTarget(): string {
  const raw = route.query.redirect
  const target = typeof raw === 'string' ? raw : ''
  if (target.startsWith('/') && !target.startsWith('//')) return target
  return '/'
}

async function enter(): Promise<void> {
  useSchemaStore().reset()
  useDmsPermissionStore().reset()
  await router.replace(redirectTarget())
}

async function submitPassword(): Promise<void> {
  error.value = ''
  if (!account.value.trim() || !password.value) {
    error.value = '请输入用户名和口令。'
    return
  }
  submitting.value = true
  try {
    await auth.loginWithPassword(account.value, password.value)
    await enter()
  } catch (caught) {
    error.value = caught instanceof ApiError && caught.message ? caught.message : friendlyError(caught)
  } finally {
    submitting.value = false
  }
}

async function submitToken(): Promise<void> {
  error.value = ''
  if (!token.value.trim()) {
    error.value = '请输入访问令牌。'
    return
  }
  submitting.value = true
  try {
    await auth.login(token.value)
    await enter()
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
        使用管理员分配的账号和口令登录。
      </p>
      <el-form class="login-account" label-position="top" @submit.prevent="submitPassword">
        <el-form-item label="用户名">
          <el-input v-model="account" autocomplete="username" placeholder="用户名" name="username" />
        </el-form-item>
        <el-form-item label="口令">
          <el-input
            v-model="password"
            type="password"
            show-password
            autocomplete="current-password"
            placeholder="口令"
            name="password"
            @keyup.enter="submitPassword"
          />
        </el-form-item>
      </el-form>
      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon class="login-alert" />
      <el-button type="primary" :loading="submitting" size="large" class="login-submit" @click="submitPassword">
        登录
      </el-button>
      <el-divider class="login-divider">或使用访问令牌</el-divider>
      <p class="login-desc">
        也可粘贴管理员预签发的访问令牌（
        <code>metaweave token issue --subject &lt;用户ID&gt; --kind user --ttl 12h</code>
        ）进入。
      </p>
      <el-input
        v-model="token"
        type="textarea"
        :rows="3"
        resize="none"
        spellcheck="false"
        autocomplete="off"
        placeholder="粘贴访问令牌"
        class="login-token"
        @keydown.ctrl.enter="submitToken"
      />
      <el-button type="primary" plain :loading="submitting" size="large" class="login-submit" @click="submitToken">
        进入工作台
      </el-button>
      <p class="login-footnote">
        令牌只保存在当前页面内存中，不写入 localStorage / sessionStorage；刷新或关闭页面后需要重新登录。
      </p>
    </div>
  </div>
</template>
