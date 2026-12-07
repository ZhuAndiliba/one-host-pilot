import {
  createRouter,
  createWebHashHistory,
  createWebHistory,
  type RouteRecordRaw,
} from 'vue-router'
import ServersOverviewView from '@/views/ServersOverviewView.vue'
import PluginsView from '@/views/PluginsView.vue'
import { useOnboardingStore } from '@/stores/onboarding'

const routes: RouteRecordRaw[] = [
  {
    path: '/',
    name: 'servers-overview',
    component: ServersOverviewView,
    meta: {
      title: '服务器总览',
      navKey: 'servers',
    },
  },
  {
    path: '/hosts/:hostId',
    name: 'host-detail',
    component: () => import('@/views/HostDetailView.vue'),
    meta: {
      title: '单机详情',
      navKey: 'servers',
    },
  },
  {
    path: '/services',
    name: 'services',
    component: () => import('@/views/ServicesView.vue'),
    meta: {
      title: '服务总览',
      navKey: 'services',
    },
  },
  {
    path: '/domains',
    name: 'domains',
    component: () => import('@/views/DomainsView.vue'),
    meta: {
      title: '域名资产',
      navKey: 'domains',
      pluginId: 'domains',
    },
  },
  {
    path: '/certificates',
    name: 'certificates',
    component: () => import('@/views/CertificatesView.vue'),
    meta: {
      title: '自动证书',
      navKey: 'certificates',
      pluginId: 'certificates',
    },
  },
  {
    path: '/onboarding',
    name: 'onboarding',
    component: () => import('@/views/OnboardingView.vue'),
    meta: {
      title: '初始化引导',
      navKey: 'onboarding',
      fullscreen: true,
    },
  },
  {
    path: '/plugins',
    name: 'plugins',
    component: PluginsView,
    meta: {
      title: '插件与设置',
      navKey: 'plugins',
    },
  },
  {
    path: '/:pathMatch(.*)*',
    redirect: '/',
  },
]

export const router = createRouter({
  history:
    import.meta.env.VITE_DEMO_MODE === 'true'
      ? createWebHashHistory()
      : createWebHistory(import.meta.env.BASE_URL),
  routes,
  scrollBehavior(to, from) {
    if (to.path !== from.path) {
      return { top: 0 }
    }
    return false
  },
})

router.beforeEach((to) => {
  const revisitRaw = to.query.revisit
  const isRevisit = (Array.isArray(revisitRaw) ? revisitRaw[0] : revisitRaw) === '1'

  if (import.meta.env.VITE_DEMO_MODE === 'true') {
    if (to.path === '/onboarding' && !isRevisit) {
      return { path: '/', replace: true }
    }
    return true
  }

  const onboardingStore = useOnboardingStore()
  if (!onboardingStore.loaded.value) {
    return true
  }

  if (!onboardingStore.completed.value) {
    if (to.path !== '/onboarding') {
      return { path: '/onboarding', replace: true }
    }
    return true
  }

  if (to.path === '/onboarding' && !isRevisit) {
    return { path: '/', replace: true }
  }
  return true
})

router.afterEach((to) => {
  const pageTitle = typeof to.meta.title === 'string' ? to.meta.title : '服务器总览'
  if (typeof document !== 'undefined') {
    document.title = `${pageTitle} · OH Pilot`
  }
})

export default router
