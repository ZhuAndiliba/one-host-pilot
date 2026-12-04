import { defineAsyncComponent } from 'vue'
import { Box, Container } from 'lucide-vue-next'
import { definePlugin } from '../types'

export default definePlugin({
  id: 'docker',
  name: 'Docker 容器',
  shortDesc: '容器状态、日志、Compose 与重启管理',
  longDesc:
    '统一纳管主机 Docker 容器与 Compose 编排项目，提供容器健康状态、日志检视、配置详情与 Compose 文件编辑更新能力。',
  category: 'runtime',
  categoryLabel: '运行时',
  scope: 'none',
  author: 'OH Pilot Core',
  version: '1.0.0',
  builtin: true,
  toggleable: true,
  order: 30,
  icon: Container,
  iconTileClass:
    'bg-sky-50 text-sky-600 border-sky-200/80 dark:bg-sky-950/60 dark:text-sky-400 dark:border-sky-800/60',
  tags: ['Docker', '容器', 'Compose', '运行时'],
  contributes: {
    cardSummaries: ['容器异常直达'],
    hostTabs: ['Docker'],
  },
  defaultEnabled: true,
  disableImpactNote: '停用后仅隐藏 Docker 页签，不影响宿主机容器。',
  hostTab: {
    id: 'docker',
    label: 'Docker',
    shortLabel: 'Docker',
    description: '容器健康度、日志预览与经确认重启',
    group: 'runtime',
    order: 10,
    icon: Box,
    component: defineAsyncComponent(() => import('@/components/host/HostDockerTab.vue')),
    getProps: ({ host, detail, focusId }) => ({
      host,
      containers: detail.dockerContainers,
      collectorState: detail.collectorStatus?.docker,
      focusId,
    }),
    countFromDetail: (detail) => {
      const badCtrs = detail.dockerContainers.filter(
        (c) => c.state !== 'running' || c.health === 'unhealthy',
      ).length
      const cs = detail.collectorStatus?.docker
      return {
        count: detail.dockerContainers.length,
        alert: badCtrs > 0,
        missing: Boolean(cs && cs.status !== 'ok'),
      }
    },
  },
  runtimeProviders: [
    {
      runtimeType: 'docker',
      label: 'Docker',
      shortLabel: 'Docker',
      hostTabId: 'docker',
      targetObjectLabel: '容器',
      badgeVariant: 'default',
      icon: Container,
      supportsActions: true,
      supportsLogs: true,
    },
  ],
})
