import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '@/stores/auth'

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: () => import('@/views/LoginView.vue'),
    },
    {
      path: '/',
      component: () => import('@/layouts/AppShell.vue'),
      children: [
        {
          path: '',
          name: 'home',
          component: () => import('@/views/HomeView.vue'),
        },
        {
          path: 'resources/:namespace/:resource',
          name: 'resource-list',
          component: () => import('@/views/ResourceListView.vue'),
        },
        {
          path: 'resources/:namespace/:resource/new',
          name: 'resource-create',
          component: () => import('@/views/ResourceFormView.vue'),
        },
        {
          path: 'resources/:namespace/:resource/:id',
          name: 'resource-detail',
          component: () => import('@/views/ResourceFormView.vue'),
        },
        {
          path: 'dms',
          name: 'dms',
          component: () => import('@/views/DmsView.vue'),
        },
        {
          path: 'dms/documents/:id',
          name: 'dms-document',
          component: () => import('@/views/DmsDocumentView.vue'),
        },
        {
          path: 'dms/templates',
          name: 'dms-templates',
          component: () => import('@/views/TemplateCenterView.vue'),
        },
        {
          path: 'tasks',
          name: 'tasks',
          component: () => import('@/views/TaskInboxView.vue'),
        },
        {
          path: 'ai-ops',
          name: 'ai-ops',
          component: () => import('@/views/AiOpsView.vue'),
        },
        {
          path: 'design',
          name: 'design',
          component: () => import('@/views/DesignListView.vue'),
        },
        {
          path: 'design/:id',
          name: 'design-editor',
          component: () => import('@/views/DesignEditorView.vue'),
        },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

router.beforeEach((to) => {
  const auth = useAuthStore()
  if (to.name !== 'login' && !auth.authenticated) {
    return { name: 'login', query: { redirect: to.fullPath } }
  }
  if (to.name === 'login' && auth.authenticated) {
    return { name: 'home' }
  }
  return true
})

export default router
