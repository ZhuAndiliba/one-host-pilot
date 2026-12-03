import {
  createRouter,
  createWebHashHistory,
  createWebHistory,
  type RouteRecordRaw,
} from 'vue-router'
import ServersOverviewView from '@/views/ServersOverviewView.vue'
import PluginsView from '@/views/PluginsView.vue'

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

router.afterEach((to) => {
  const pageTitle = typeof to.meta.title === 'string' ? to.meta.title : '服务器总览'
  if (typeof document !== 'undefined') {
    document.title = `${pageTitle} · OH Pilot`
  }
})

export default router
