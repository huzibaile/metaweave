import { createApp } from 'vue'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import 'element-plus/dist/index.css'
import './styles/main.css'
import App from './App.vue'
import router from './router'
import { setApiAuth } from './api/client'
import { useAuthStore } from './stores/auth'
import { useSchemaStore } from './stores/schema'
import { useDmsPermissionStore } from './stores/dmsPermissions'

const app = createApp(App)
const pinia = createPinia()
app.use(pinia)
app.use(router)
app.use(ElementPlus, { locale: zhCn })

const auth = useAuthStore(pinia)
setApiAuth({
  getToken: () => auth.token,
  onUnauthorized: () => {
    if (!auth.authenticated) return
    auth.clear()
    useSchemaStore(pinia).reset()
    useDmsPermissionStore(pinia).reset()
    const current = router.currentRoute.value
    if (current.name !== 'login') {
      void router.replace({ name: 'login', query: { redirect: current.fullPath } })
    }
  },
})

app.mount('#app')
