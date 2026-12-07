<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpCircle,
  BookOpen,
  CheckCircle2,
  ChevronRight,
  ExternalLink,
  Globe,
  Layers,
  LogOut,
  Menu,
  Monitor,
  Moon,
  Puzzle,
  RefreshCw,
  RotateCcw,
  Server,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Sun,
  X,
} from 'lucide-vue-next'
import { InkBadge, InkDivider } from '@/components/looseleaf'
import { Badge, Button, Sheet } from '@/components/ui'
import OhpLogo from '@/components/brand/OhpLogo.vue'
import KernelConfirmDialog from '@/components/kernel/KernelConfirmDialog.vue'
import SystemUpdateDialog from '@/components/system/SystemUpdateDialog.vue'
import ClaudeDrawer from '@/components/claude/ClaudeDrawer.vue'
import ClaudeLiveTerminalPip from '@/components/claude/ClaudeLiveTerminalPip.vue'
import ClaudeSettingsSheet from '@/components/claude/ClaudeSettingsSheet.vue'
import { useAuthStore } from '@/stores/auth'
import { useCertificatesStore } from '@/stores/certificates'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import { useUpdateStore } from '@/stores/update'
import { formatClockOnly, formatFullLocalTime } from '@/components/host/hostFormat'
import type { ProbeStatus, ThemeMode, ThemeSkin } from '@/types/domain'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const certStore = useCertificatesStore()
const themeStore = useThemeStore()
const pluginStore = usePluginStore()
const opsStore = useOpsStore()
const claudeStore = useClaudeStore()
const updateStore = useUpdateStore()

const isLooseleaf = themeStore.isLooseleaf
const activeThemeChoice = themeStore.activeThemeChoice
const mobileNavOpen = ref(false)
const isDemoMode = import.meta.env.VITE_DEMO_MODE === 'true'
const resettingDemo = ref(false)

interface NavItem {
  key: 'servers' | 'services' | 'domains' | 'certificates' | 'plugins'
  label: string
  to: string
  icon: typeof Server
  badge?: string
  badgeVariant?: 'secondary' | 'warn' | 'danger' | 'outline'
  badgeTo?: string
  badgeTitle?: string
}

const navItems = computed<NavItem[]>(() => {
  const stats = opsStore.summaryStats.value
  const hasServerAlerts =
    stats.criticalAnomalies > 0 || stats.staleServers > 0 || stats.disconnectedServers > 0
  const items: NavItem[] = [
    {
      key: 'servers',
      label: '服务器总览',
      to: '/',
      icon: Server,
      badge: `${stats.onlineServers}/${stats.totalServers}`,
      badgeVariant:
        stats.criticalAnomalies > 0
          ? 'danger'
          : stats.staleServers > 0 || stats.disconnectedServers > 0
            ? 'warn'
            : 'secondary',
      badgeTo: hasServerAlerts ? '/?filter=abnormal' : undefined,
      badgeTitle: hasServerAlerts ? '只看异常主机' : undefined,
    },
    {
      key: 'services',
      label: '服务总览',
      to: '/services',
      icon: Layers,
      badge: stats.degradedServices > 0 ? `${stats.degradedServices} 异常` : `${opsStore.services.value.length}`,
      badgeVariant: stats.degradedServices > 0 ? 'warn' : 'secondary',
      badgeTo: stats.degradedServices > 0 ? '/services?status=attention' : undefined,
      badgeTitle: stats.degradedServices > 0 ? '只看异常服务' : undefined,
    },
  ]

  if (pluginStore.isEnabled('domains')) {
    const domainAlerts = stats.failingEndpoints + stats.expiringDomains
    items.push({
      key: 'domains',
      label: '域名资产',
      to: '/domains',
      icon: Globe,
      badge: domainAlerts > 0 ? `${domainAlerts} 提醒` : undefined,
      badgeVariant: stats.failingEndpoints > 0 ? 'danger' : domainAlerts > 0 ? 'warn' : 'secondary',
      badgeTo:
        domainAlerts > 0
          ? stats.failingEndpoints > 0
            ? '/domains?tab=endpoints&filter=attention'
            : '/domains?tab=domains&filter=expiring'
          : undefined,
      badgeTitle:
        domainAlerts > 0
          ? stats.failingEndpoints > 0
            ? '只看异常 / 告警站点'
            : '只看临近到期域名'
          : undefined,
    })
  }

  if (pluginStore.isEnabled('certificates')) {
    const certSummary = certStore.certificatesSummary.value
    const certAlerts = certStore.totalAlertCount.value
    const hasHardCertFailure =
      certSummary.issueFailed > 0 || certSummary.failed > 0 || certSummary.deployFailed > 0
    const alertParts: string[] = []
    if (certSummary.expiringSoon > 0) alertParts.push(`即将到期 ${certSummary.expiringSoon}`)
    if (certSummary.issueFailed > 0) alertParts.push(`签发失败 ${certSummary.issueFailed}`)
    if (certSummary.pendingCatchup > 0) alertParts.push(`待补发 ${certSummary.pendingCatchup}`)
    if (certSummary.deployFailed > 0) alertParts.push(`下发失败 ${certSummary.deployFailed}`)
    items.push({
      key: 'certificates',
      label: '自动证书',
      to: '/certificates',
      icon: ShieldCheck,
      badge:
        certAlerts > 0
          ? `${certAlerts} 提醒`
          : certSummary.total > 0
            ? `${certSummary.total}`
            : undefined,
      badgeVariant: hasHardCertFailure ? 'danger' : certAlerts > 0 ? 'warn' : 'secondary',
      badgeTo: certAlerts > 0 ? '/certificates?tab=managed&filter=attention' : undefined,
      badgeTitle:
        alertParts.length > 0
          ? `证书告警：${alertParts.join(' · ')}`
          : certAlerts > 0
            ? '只看需关注证书'
            : undefined,
    })
  }

  items.push({
    key: 'plugins',
    label: '插件与设置',
    to: '/plugins',
    icon: Puzzle,
    badge: `${pluginStore.enabledCount.value}/${pluginStore.totalCount.value}`,
    badgeVariant: 'outline',
  })

  return items
})

const activeNavKey = computed(() => String(route.meta.navKey ?? 'servers'))
const sidebarServers = computed(() => opsStore.servers.value)
const currentHostId = computed(() =>
  route.name === 'host-detail' ? String(route.params.hostId ?? '') : '',
)
const serversExpanded = ref(activeNavKey.value === 'servers')

watch(activeNavKey, (nextKey) => {
  serversExpanded.value = nextKey === 'servers'
})

watch(
  () => pluginStore.hasHydrated.value && pluginStore.isEnabled('certificates'),
  (readyAndEnabled) => {
    if (readyAndEnabled && !certStore.isLoadingCertificates.value) {
      void certStore.refreshCertificates()
    }
  },
  { immediate: true },
)

watch(
  () =>
    pluginStore.hasHydrated.value &&
    (pluginStore.isEnabled('domains') || pluginStore.isEnabled('certificates')),
  (dnsPoolEnabled) => {
    if (dnsPoolEnabled) {
      void opsStore.refreshDnsAccounts({ force: true })
    }
  },
)

watch(
  () => opsStore.lastSyncedAt.value,
  (syncedAt, prevSyncedAt) => {
    if (
      syncedAt &&
      syncedAt !== prevSyncedAt &&
      pluginStore.hasHydrated.value &&
      pluginStore.isEnabled('certificates') &&
      !certStore.isLoadingCertificates.value
    ) {
      void certStore.refreshCertificates()
    }
  },
)

function isNavItemActive(item: NavItem): boolean {
  if (item.key === 'servers') {
    return route.name === 'servers-overview'
  }
  return activeNavKey.value === item.key
}

function isServersParentHighlighted(item: NavItem): boolean {
  return item.key === 'servers' && route.name === 'host-detail'
}

function toggleServersExpanded() {
  serversExpanded.value = !serversExpanded.value
}

function serverRouteTarget(serverId: string) {
  if (route.name === 'host-detail' && typeof route.query.tab === 'string' && route.query.tab) {
    return { path: `/hosts/${serverId}`, query: { tab: route.query.tab } }
  }
  return { path: `/hosts/${serverId}` }
}

function serverStatusDotClass(status: ProbeStatus): string {
  if (status === 'online') return 'bg-[var(--ll-ok-bar)]'
  if (status === 'stale') return 'bg-[var(--ll-warn-bar)]'
  return 'bg-[var(--ll-danger-bar)]'
}

function serverStatusLabel(status: ProbeStatus): string {
  if (status === 'online') return '在线'
  if (status === 'stale') return '旧样本'
  return '断联'
}

const currentHost = computed(() => {
  if (route.name !== 'host-detail') return undefined
  const hostId = String(route.params.hostId ?? '')
  return opsStore.serverById(hostId)
})

const pageTitle = computed(() => {
  if (route.name === 'host-detail') {
    return currentHost.value?.name ?? String(route.params.hostId ?? '单机详情')
  }
  return typeof route.meta.title === 'string' ? route.meta.title : '服务器总览'
})

const isClaudeDocked = computed(
  () => claudeStore.isOpen.value && claudeStore.dockMode.value === 'docked',
)

const themeOptions: { mode: ThemeMode; label: string; icon: typeof Sun }[] = [
  { mode: 'light', label: '日间', icon: Sun },
  { mode: 'dark', label: '夜间', icon: Moon },
  { mode: 'system', label: '跟随', icon: Monitor },
]

const skinOptions: {
  id: ThemeSkin
  label: string
  shortLabel: string
}[] = [
  { id: 'geist', label: 'Geist 默认', shortLabel: 'Geist' },
  { id: 'looseleaf', label: '纸墨手绘', shortLabel: '纸墨' },
]

// Close mobile drawer when route changes
watch(
  () => route.fullPath,
  () => {
    mobileNavOpen.value = false
  },
)

// Auto-dismiss feedback toast after 6s
let feedbackTimer: ReturnType<typeof setTimeout> | null = null
watch(
  () => opsStore.lastActionFeedback.value?.id,
  (id) => {
    if (feedbackTimer) {
      clearTimeout(feedbackTimer)
      feedbackTimer = null
    }
    if (id) {
      feedbackTimer = setTimeout(() => {
        opsStore.clearFeedback()
      }, 6000)
    }
  },
  { immediate: true },
)

function handleGlobalKeydown(event: KeyboardEvent) {
  if ((event.ctrlKey || event.metaKey) && !event.altKey && event.key.toLowerCase() === 'j') {
    event.preventDefault()
    claudeStore.toggleDrawer()
  }
}

onMounted(() => {
  if (typeof window !== 'undefined') {
    window.addEventListener('keydown', handleGlobalKeydown)
  }
  if (!authStore.authEnabled.value || authStore.authenticated.value || isDemoMode) {
    void updateStore.checkUpdates(false)
  }
})

watch(
  () => authStore.authenticated.value,
  (authed) => {
    if (authed && !updateStore.hasCheckedOnce.value) {
      void updateStore.checkUpdates(false)
    }
  },
)

function handleSidebarUpdateClick() {
  mobileNavOpen.value = false
  if (updateStore.hasMasterUpdate.value) {
    updateStore.openMasterUpdateDialog()
  } else {
    void router.push({ path: '/plugins', query: { tab: 'settings', section: 'updates' } })
  }
}

onBeforeUnmount(() => {
  if (feedbackTimer) clearTimeout(feedbackTimer)
  if (typeof window !== 'undefined') {
    window.removeEventListener('keydown', handleGlobalKeydown)
  }
})

function openClaudeQuick() {
  claudeStore.toggleDrawer()
}

function goHome() {
  router.push('/')
}

function formatSyncClock(iso: string | null): string {
  if (!iso) return ''
  return formatClockOnly(iso)
}

function handleManualSync() {
  void pluginStore.hydratePlugins()
  void opsStore.refreshAll()
  if (pluginStore.isEnabled('certificates')) {
    void certStore.refreshCertificates()
  }
}

async function handleResetDemo() {
  if (import.meta.env.VITE_DEMO_MODE !== 'true' || resettingDemo.value) return
  resettingDemo.value = true
  try {
    const demo = await import('@/lib/demoMock')
    demo.resetDemoState()
    claudeStore.clearPipLogs()
    claudeStore.closePip()
    await Promise.allSettled([
      pluginStore.hydratePlugins(),
      opsStore.refreshAll(),
      certStore.refreshAcmeAccounts(),
      certStore.refreshCertificates(),
      claudeStore.loadConfig(true),
      claudeStore.loadPolicies(),
      claudeStore.refreshSessions(),
      updateStore.checkUpdates(true),
    ])
    const firstSession = claudeStore.sortedSessions.value[0]
    if (firstSession) {
      await claudeStore.selectSession(firstSession.id)
    }
    opsStore.setFeedback('success', '演示状态已重置为初始快照。')
  } finally {
    resettingDemo.value = false
  }
}

function handleLogout() {
  mobileNavOpen.value = false
  void authStore.logout()
}

function sidebarBadgeStyle(item: NavItem) {
  if (item.badgeVariant === 'danger') {
    return {
      backgroundColor: 'var(--ll-danger-bg)',
      color: 'var(--ll-danger)',
    }
  }
  if (item.badgeVariant === 'warn') {
    return {
      backgroundColor: 'var(--ll-warn-bg)',
      color: 'var(--ll-warn)',
    }
  }
  return {
    backgroundColor: 'var(--sb-badge-bg)',
    color: 'var(--sb-badge-fg)',
  }
}
</script>

<template>
  <div
    class="flex min-h-dvh bg-transparent text-ink"
    :style="{ '--sc-topbar-h': isLooseleaf ? '2.75rem' : '3rem' }"
  >
    <!-- Desktop Fixed Sidebar -->
    <aside
      :class="
        isLooseleaf
          ? 'll-notebook-edge hidden lg:sticky lg:top-0 lg:z-20 lg:flex lg:h-dvh lg:w-[238px] lg:shrink-0 lg:self-start lg:flex-col lg:overflow-y-auto lg:border-r-[1.5px] lg:border-[var(--ll-border)] lg:bg-surface/92 lg:pl-[22px] lg:shadow-[2px_0_0_rgba(28,25,21,0.12)] dark:lg:shadow-[2px_0_0_rgba(0,0,0,0.45)]'
          : 'ohp-sidebar hidden lg:sticky lg:top-0 lg:z-20 lg:flex lg:h-dvh lg:w-[228px] lg:shrink-0 lg:self-start lg:flex-col lg:overflow-y-auto lg:border-r'
      "
    >
      <!-- Brand mark -->
      <div class="flex h-12 shrink-0 items-center justify-between px-3.5">
        <button
          type="button"
          class="group flex cursor-pointer items-center gap-2.5 text-left"
          @click="goHome"
        >
          <OhpLogo size="sm" interactive />
          <div class="leading-tight">
            <div
              class="font-hand text-[15px] font-semibold tracking-tight"
              :style="isLooseleaf ? undefined : { color: 'var(--sb-fg)' }"
            >
              OH Pilot
            </div>
            <div
              class="text-[10px]"
              :style="isLooseleaf ? undefined : { color: 'var(--sb-muted)' }"
            >
              One-Host Pilot
            </div>
          </div>
        </button>
      </div>

      <div v-if="isLooseleaf" class="px-2.5">
        <InkDivider seed="sidebar-brand-div" tone="default" />
      </div>
      <div v-else class="mx-3 h-px" :style="{ backgroundColor: 'var(--sb-border)' }" />

      <!-- Primary Navigation -->
      <nav aria-label="主导航" class="min-h-0 flex-1 space-y-1 overflow-y-auto px-2.5 py-3">
        <div
          v-for="item in navItems"
          :key="item.key"
          class="space-y-0.5"
        >
          <div
            :data-active="isNavItemActive(item)"
            class="group relative flex items-center gap-1 text-[13.5px] transition-all"
            :class="[
              (item.badge && item.badgeTo) || (item.key === 'servers' && sidebarServers.length > 0) ? 'pr-2' : '',
              isLooseleaf
                ? [
                    'rounded-[var(--ll-radius)]',
                    isNavItemActive(item)
                      ? 'll-marker-highlight ll-ink-shadow-sm border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                      : isServersParentHighlighted(item)
                        ? 'border border-transparent font-semibold text-ink hover:border-[var(--ll-border-subtle)] hover:bg-surface-hover/85'
                        : 'border border-transparent text-ink-2 hover:border-[var(--ll-border-subtle)] hover:bg-surface-hover/85 hover:text-ink',
                  ]
                : [
                    'ohp-sidebar-nav-item rounded-[6px]',
                    isServersParentHighlighted(item) ? 'font-medium' : '',
                  ],
            ]"
            :style="!isLooseleaf && isServersParentHighlighted(item) ? { color: 'var(--sb-fg)' } : undefined"
          >
            <RouterLink
              :to="item.to"
              class="flex min-w-0 flex-1 items-center rounded-[inherit] py-2 text-inherit focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              :class="
                (item.badge && item.badgeTo) || (item.key === 'servers' && sidebarServers.length > 0)
                  ? 'gap-2.5 pl-2.5 pr-1'
                  : 'justify-between gap-2 px-2.5'
              "
            >
              <span class="flex min-w-0 items-center gap-2.5">
                <component
                  :is="item.icon"
                  class="h-4 w-4 shrink-0 transition-colors"
                  :class="
                    isLooseleaf
                      ? isNavItemActive(item) || isServersParentHighlighted(item)
                        ? 'text-ink'
                        : 'text-ink-muted group-hover:text-ink'
                      : ''
                  "
                  :style="
                    !isLooseleaf && (isNavItemActive(item) || isServersParentHighlighted(item))
                      ? { color: 'var(--sb-active-fg)' }
                      : undefined
                  "
                  aria-hidden="true"
                />
                <span class="font-hand truncate">{{ item.label }}</span>
              </span>

              <template v-if="item.badge && !item.badgeTo && !(item.key === 'servers' && sidebarServers.length > 0)">
                <Badge
                  v-if="isLooseleaf"
                  :variant="item.badgeVariant ?? 'secondary'"
                  size="xs"
                  mono
                >
                  {{ item.badge }}
                </Badge>
                <span
                  v-else
                  class="font-mono-num shrink-0 rounded-full px-1.5 py-0.5 text-[10.5px] font-medium leading-none"
                  :style="sidebarBadgeStyle(item)"
                >
                  {{ item.badge }}
                </span>
              </template>
            </RouterLink>

            <button
              v-if="item.key === 'servers' && sidebarServers.length > 0"
              type="button"
              class="inline-flex h-5 w-5 shrink-0 cursor-pointer items-center justify-center rounded transition-colors"
              :class="
                isLooseleaf
                  ? 'text-ink-muted hover:bg-surface-hover hover:text-ink'
                  : 'hover:bg-[var(--sb-hover)] hover:text-[var(--sb-fg)]'
              "
              :style="isLooseleaf ? undefined : { color: 'var(--sb-muted)' }"
              :aria-expanded="serversExpanded"
              :title="serversExpanded ? '收起服务器列表' : '展开服务器列表'"
              :aria-label="serversExpanded ? '收起服务器列表' : '展开服务器列表'"
              @click.stop="toggleServersExpanded"
            >
              <ChevronRight
                class="h-3.5 w-3.5 transition-transform duration-150"
                :class="serversExpanded ? 'rotate-90' : ''"
                aria-hidden="true"
              />
            </button>

            <template v-if="item.badge && !item.badgeTo && item.key === 'servers' && sidebarServers.length > 0">
              <Badge
                v-if="isLooseleaf"
                :variant="item.badgeVariant ?? 'secondary'"
                size="xs"
                mono
              >
                {{ item.badge }}
              </Badge>
              <span
                v-else
                class="font-mono-num shrink-0 rounded-full px-1.5 py-0.5 text-[10.5px] font-medium leading-none"
                :style="sidebarBadgeStyle(item)"
              >
                {{ item.badge }}
              </span>
            </template>

            <RouterLink
              v-if="item.badge && item.badgeTo"
              :to="item.badgeTo"
              :title="item.badgeTitle"
              :aria-label="`${item.label}：${item.badgeTitle ?? item.badge}`"
              class="inline-flex shrink-0 cursor-pointer items-center rounded-full transition-all hover:brightness-95 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:hover:brightness-110"
            >
              <Badge
                v-if="isLooseleaf"
                :variant="item.badgeVariant ?? 'secondary'"
                size="xs"
                mono
                class="hover:ring-1 hover:ring-current/35"
              >
                {{ item.badge }}
              </Badge>
              <span
                v-else
                class="font-mono-num rounded-full px-1.5 py-0.5 text-[10.5px] font-medium leading-none ring-1 ring-transparent transition-all hover:ring-current/40"
                :style="sidebarBadgeStyle(item)"
              >
                {{ item.badge }}
              </span>
            </RouterLink>
          </div>

          <!-- Nested quick-jump server list under 服务器总览 -->
          <div
            v-if="item.key === 'servers' && serversExpanded && sidebarServers.length > 0"
            role="list"
            aria-label="服务器快捷跳转列表"
            class="ml-[18px] max-h-[260px] space-y-0.5 overflow-y-auto border-l py-0.5 pl-2.5 pr-0.5"
            :class="isLooseleaf ? 'border-[var(--ll-border-subtle)]' : ''"
            :style="isLooseleaf ? undefined : { borderColor: 'var(--sb-border)' }"
          >
            <RouterLink
              v-for="srv in sidebarServers"
              :key="srv.id"
              role="listitem"
              :to="serverRouteTarget(srv.id)"
              :data-active="currentHostId === srv.id"
              :title="`${srv.name}${srv.ip ? ` (${srv.ip})` : ''} · ${serverStatusLabel(srv.probeStatus)}${srv.anomalies.length > 0 ? ` · ${srv.anomalies.length} 项异常` : ''}`"
              class="flex min-w-0 items-center justify-between gap-1.5 px-2 py-1.5 text-[12.5px] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              :class="
                isLooseleaf
                  ? [
                      'rounded-[var(--ll-radius)]',
                      currentHostId === srv.id
                        ? 'll-marker-highlight border border-[var(--ll-border-strong)] font-semibold text-ink'
                        : 'border border-transparent text-ink-2 hover:bg-surface-hover/85 hover:text-ink',
                    ]
                  : 'ohp-sidebar-nav-item rounded-[5px]'
              "
            >
              <span class="flex min-w-0 items-center gap-2">
                <span
                  class="h-1.5 w-1.5 shrink-0 rounded-full"
                  :class="serverStatusDotClass(srv.probeStatus)"
                  aria-hidden="true"
                />
                <span class="truncate">{{ srv.name }}</span>
              </span>
              <span
                v-if="srv.anomalies.length > 0"
                class="font-mono-num shrink-0 rounded-full px-1.5 py-[1px] text-[10px] font-medium leading-none"
                :style="{
                  backgroundColor: srv.probeStatus === 'disconnected' ? 'var(--ll-warn-bg)' : 'var(--ll-danger-bg)',
                  color: srv.probeStatus === 'disconnected' ? 'var(--ll-warn)' : 'var(--ll-danger)',
                }"
              >
                {{ srv.anomalies.length }}
              </span>
            </RouterLink>
          </div>
        </div>
      </nav>

      <div v-if="isLooseleaf" class="px-2.5">
        <InkDivider seed="sidebar-footer-div" tone="subtle" />
      </div>
      <div v-else class="mx-3 h-px" :style="{ backgroundColor: 'var(--sb-border)' }" />

      <!-- Sidebar Footer: Probe Status, Light/Dark Switch & Logout -->
      <div class="shrink-0 space-y-2 p-2.5">
        <!-- Control plane status summary -->
        <div
          :class="
            isLooseleaf
              ? 'll-ink-shadow-sm rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper/75 px-2.5 py-2 text-[11px]'
              : 'rounded-lg border px-2.5 py-2 text-[11px]'
          "
          :style="
            isLooseleaf
              ? undefined
              : {
                  backgroundColor: 'var(--sb-card-bg)',
                  borderColor: 'var(--sb-card-border)',
                }
          "
        >
          <div class="flex items-center justify-between gap-1.5">
            <span
              class="font-hand flex items-center gap-1.5 text-[12px] font-semibold"
              :style="isLooseleaf ? undefined : { color: 'var(--sb-fg)' }"
            >
              <span
                class="h-2 w-2 rounded-full"
                :class="opsStore.dataMode.value === 'live' ? 'bg-[var(--ll-ok-bar)]' : 'bg-[var(--ll-danger-bar)]'"
              />
              控制端
            </span>
            <div class="flex items-center gap-1">
              <span
                class="text-[10.5px] font-medium"
                :class="opsStore.dataMode.value === 'live' ? 'text-status-ok' : 'text-status-danger'"
              >
                {{ opsStore.dataMode.value === 'live' ? '在线' : '异常' }}
              </span>
              <button
                type="button"
                class="inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded transition-colors"
                :class="
                  isLooseleaf
                    ? 'text-ink-muted hover:bg-surface-hover hover:text-ink'
                    : 'hover:bg-[var(--sb-hover)] hover:text-[var(--sb-fg)]'
                "
                :style="isLooseleaf ? undefined : { color: 'var(--sb-muted)' }"
                :title="
                  opsStore.lastSyncedAt.value
                    ? `刷新（上次同步 ${formatSyncClock(opsStore.lastSyncedAt.value)}）`
                    : '刷新数据'
                "
                aria-label="刷新数据"
                @click="handleManualSync"
              >
                <RefreshCw
                  class="h-3 w-3"
                  :class="opsStore.isRefreshing.value ? 'animate-spin' : ''"
                />
              </button>
            </div>
          </div>
          <div
            class="font-mono-num mt-1.5 flex items-center justify-between text-[10.5px]"
            :class="isLooseleaf ? 'text-ink-muted' : ''"
            :style="isLooseleaf ? undefined : { color: 'var(--sb-muted)' }"
          >
            <span>在线 {{ opsStore.summaryStats.value.onlineServers }}</span>
            <span :class="opsStore.summaryStats.value.staleServers > 0 ? 'font-semibold text-status-warn' : ''">
              旧样本 {{ opsStore.summaryStats.value.staleServers }}
            </span>
            <span :class="opsStore.summaryStats.value.disconnectedServers > 0 ? 'font-semibold text-status-danger' : ''">
              断联 {{ opsStore.summaryStats.value.disconnectedServers }}
            </span>
          </div>
          <p
            v-if="opsStore.dataMode.value === 'error' && opsStore.apiError.value"
            class="mt-1 truncate text-[10px] text-status-danger"
            :title="opsStore.apiError.value"
          >
            {{ opsStore.apiError.value }}
          </p>
          <div
            v-if="updateStore.currentVersion.value || updateStore.hasAnyUpdate.value"
            class="mt-1.5 flex items-center justify-between gap-1 border-t pt-1.5 text-[10.5px]"
            :class="isLooseleaf ? 'border-[var(--ll-border)]/50' : 'border-border/70'"
          >
            <RouterLink
              :to="{ path: '/plugins', query: { tab: 'settings', section: 'updates' } }"
              class="font-mono-num truncate transition-colors hover:underline"
              :class="isLooseleaf ? 'text-ink-muted hover:text-ink' : ''"
              :style="isLooseleaf ? undefined : { color: 'var(--sb-muted)' }"
              title="查看系统版本与更新设置"
            >
              v{{ updateStore.currentVersion.value || '—' }}
            </RouterLink>
            <button
              v-if="updateStore.hasMasterUpdate.value"
              type="button"
              class="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-full border border-[var(--ll-warn-border)] bg-status-warn-bg px-1.5 py-[1px] text-[10px] font-semibold text-status-warn transition-opacity hover:opacity-85"
              :title="`发现新版本 v${updateStore.latestVersion.value}，点击选择一键更新或手动更新`"
              @click="handleSidebarUpdateClick"
            >
              <ArrowUpCircle class="h-2.5 w-2.5" aria-hidden="true" />
              <span class="font-mono-num">v{{ updateStore.latestVersion.value }}</span>
            </button>
            <button
              v-else-if="updateStore.outdatedProbeCount.value > 0"
              type="button"
              class="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-full border border-[var(--ll-warn-border)] bg-status-warn-bg px-1.5 py-[1px] text-[10px] font-medium text-status-warn transition-opacity hover:opacity-85"
              title="有受管主机探针可升级，点击前往系统设置"
              @click="handleSidebarUpdateClick"
            >
              <ArrowUpCircle class="h-2.5 w-2.5" aria-hidden="true" />
              <span>{{ updateStore.outdatedProbeCount.value }} 探针可更</span>
            </button>
            <span
              v-else-if="updateStore.hasCheckedOnce.value && !updateStore.updateInfo.value?.checkError"
              class="text-[10px] opacity-70"
              :class="isLooseleaf ? 'text-ink-faint' : ''"
              :style="isLooseleaf ? undefined : { color: 'var(--sb-muted)' }"
            >
              已最新
            </span>
          </div>
        </div>

        <!-- Theme 3-state switch (Light / Dark / System) -->
        <div
          role="group"
          aria-label="明暗模式切换"
          :class="
            isLooseleaf
              ? 'grid grid-cols-3 gap-0.5 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2/85 p-0.5'
              : 'grid grid-cols-3 gap-0.5 rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-0.5'
          "
        >
          <button
            v-for="opt in themeOptions"
            :key="opt.mode"
            type="button"
            class="inline-flex h-7 cursor-pointer items-center justify-center gap-1 text-[11px] font-medium transition-colors duration-150"
            :class="
              isLooseleaf
                ? [
                    'rounded-md',
                    themeStore.mode.value === opt.mode
                      ? 'll-ink-shadow-sm border border-[var(--ll-border)] bg-surface text-ink'
                      : 'border border-transparent text-ink-muted hover:text-ink',
                  ]
                : [
                    'rounded-[4px]',
                    themeStore.mode.value === opt.mode
                      ? 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                      : 'text-muted-foreground hover:text-foreground',
                  ]
            "
            @click="themeStore.setMode(opt.mode)"
          >
            <component :is="opt.icon" class="h-3 w-3 shrink-0" aria-hidden="true" />
            <span>{{ opt.label }}</span>
          </button>
        </div>

        <!-- Single-Key Session Logout Button -->
        <button
          v-if="authStore.authEnabled.value && authStore.authenticated.value"
          type="button"
          class="flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-[6px] border px-2 py-1.5 text-[11px] font-medium transition-colors duration-150"
          :class="
            isLooseleaf
              ? 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground'
              : 'hover:bg-[var(--sb-hover)] hover:text-[var(--sb-fg)]'
          "
          :style="
            isLooseleaf
              ? undefined
              : {
                  backgroundColor: 'var(--sb-card-bg)',
                  borderColor: 'var(--sb-card-border)',
                  color: 'var(--sb-muted)',
                }
          "
          @click="handleLogout"
        >
          <LogOut class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          <span>退出登录</span>
        </button>
      </div>
    </aside>

    <!-- Mobile Navigation Sheet -->
    <Sheet
      :open="mobileNavOpen"
      side="left"
      size="sm"
      title="OH Pilot"
      description="One-Host Pilot"
      :class="!isLooseleaf ? 'ohp-sidebar' : ''"
      body-class="flex flex-col justify-between p-3"
      @update:open="mobileNavOpen = $event"
    >
      <nav aria-label="移动端主导航" class="space-y-1">
        <div
          v-for="item in navItems"
          :key="item.key"
          class="space-y-0.5"
        >
          <div
            :data-active="isNavItemActive(item)"
            class="relative flex items-center gap-1 text-[13.5px] transition-all"
            :class="[
              (item.badge && item.badgeTo) || (item.key === 'servers' && sidebarServers.length > 0) ? 'pr-2' : '',
              isLooseleaf
                ? [
                    'rounded-[var(--ll-radius)]',
                    isNavItemActive(item)
                      ? 'll-marker-highlight ll-ink-shadow-sm border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                      : isServersParentHighlighted(item)
                        ? 'border border-transparent font-semibold text-ink hover:border-[var(--ll-border-subtle)] hover:bg-surface-hover'
                        : 'border border-transparent text-ink-2 hover:border-[var(--ll-border-subtle)] hover:bg-surface-hover hover:text-ink',
                  ]
                : [
                    'ohp-sidebar-nav-item rounded-[6px]',
                    isServersParentHighlighted(item) ? 'font-medium' : '',
                  ],
            ]"
            :style="!isLooseleaf && isServersParentHighlighted(item) ? { color: 'var(--sb-fg)' } : undefined"
          >
            <RouterLink
              :to="item.to"
              class="flex min-w-0 flex-1 items-center rounded-[inherit] py-2.5 text-inherit focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              :class="
                (item.badge && item.badgeTo) || (item.key === 'servers' && sidebarServers.length > 0)
                  ? 'gap-2.5 pl-2.5 pr-1'
                  : 'justify-between gap-2 px-2.5'
              "
              @click="mobileNavOpen = false"
            >
              <span class="flex min-w-0 items-center gap-2.5">
                <component
                  :is="item.icon"
                  class="h-4 w-4 shrink-0"
                  :style="!isLooseleaf && (isNavItemActive(item) || isServersParentHighlighted(item)) ? { color: 'var(--sb-active-fg)' } : undefined"
                  aria-hidden="true"
                />
                <span class="font-hand truncate">{{ item.label }}</span>
              </span>

              <template v-if="item.badge && !item.badgeTo && !(item.key === 'servers' && sidebarServers.length > 0)">
                <Badge
                  v-if="isLooseleaf"
                  :variant="item.badgeVariant ?? 'secondary'"
                  size="xs"
                  mono
                >
                  {{ item.badge }}
                </Badge>
                <span
                  v-else
                  class="font-mono-num shrink-0 rounded-full px-1.5 py-0.5 text-[10.5px] font-medium leading-none"
                  :style="sidebarBadgeStyle(item)"
                >
                  {{ item.badge }}
                </span>
              </template>
            </RouterLink>

            <button
              v-if="item.key === 'servers' && sidebarServers.length > 0"
              type="button"
              class="inline-flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded transition-colors"
              :class="
                isLooseleaf
                  ? 'text-ink-muted hover:bg-surface-hover hover:text-ink'
                  : 'hover:bg-[var(--sb-hover)] hover:text-[var(--sb-fg)]'
              "
              :style="isLooseleaf ? undefined : { color: 'var(--sb-muted)' }"
              :aria-expanded="serversExpanded"
              :title="serversExpanded ? '收起服务器列表' : '展开服务器列表'"
              :aria-label="serversExpanded ? '收起服务器列表' : '展开服务器列表'"
              @click.stop="toggleServersExpanded"
            >
              <ChevronRight
                class="h-3.5 w-3.5 transition-transform duration-150"
                :class="serversExpanded ? 'rotate-90' : ''"
                aria-hidden="true"
              />
            </button>

            <template v-if="item.badge && !item.badgeTo && item.key === 'servers' && sidebarServers.length > 0">
              <Badge
                v-if="isLooseleaf"
                :variant="item.badgeVariant ?? 'secondary'"
                size="xs"
                mono
              >
                {{ item.badge }}
              </Badge>
              <span
                v-else
                class="font-mono-num shrink-0 rounded-full px-1.5 py-0.5 text-[10.5px] font-medium leading-none"
                :style="sidebarBadgeStyle(item)"
              >
                {{ item.badge }}
              </span>
            </template>

            <RouterLink
              v-if="item.badge && item.badgeTo"
              :to="item.badgeTo"
              :title="item.badgeTitle"
              :aria-label="`${item.label}：${item.badgeTitle ?? item.badge}`"
              class="inline-flex shrink-0 cursor-pointer items-center rounded-full transition-all hover:brightness-95 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring dark:hover:brightness-110"
              @click="mobileNavOpen = false"
            >
              <Badge
                v-if="isLooseleaf"
                :variant="item.badgeVariant ?? 'secondary'"
                size="xs"
                mono
                class="hover:ring-1 hover:ring-current/35"
              >
                {{ item.badge }}
              </Badge>
              <span
                v-else
                class="font-mono-num rounded-full px-1.5 py-0.5 text-[10.5px] font-medium leading-none ring-1 ring-transparent transition-all hover:ring-current/40"
                :style="sidebarBadgeStyle(item)"
              >
                {{ item.badge }}
              </span>
            </RouterLink>
          </div>

          <div
            v-if="item.key === 'servers' && serversExpanded && sidebarServers.length > 0"
            role="list"
            aria-label="移动端服务器快捷跳转列表"
            class="ml-[18px] max-h-[240px] space-y-0.5 overflow-y-auto border-l py-0.5 pl-2.5 pr-0.5"
            :class="isLooseleaf ? 'border-[var(--ll-border-subtle)]' : ''"
            :style="isLooseleaf ? undefined : { borderColor: 'var(--sb-border)' }"
          >
            <RouterLink
              v-for="srv in sidebarServers"
              :key="srv.id"
              role="listitem"
              :to="serverRouteTarget(srv.id)"
              :data-active="currentHostId === srv.id"
              class="flex min-w-0 items-center justify-between gap-1.5 px-2 py-2 text-[13px] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              :class="
                isLooseleaf
                  ? [
                      'rounded-[var(--ll-radius)]',
                      currentHostId === srv.id
                        ? 'll-marker-highlight border border-[var(--ll-border-strong)] font-semibold text-ink'
                        : 'border border-transparent text-ink-2 hover:bg-surface-hover hover:text-ink',
                    ]
                  : 'ohp-sidebar-nav-item rounded-[5px]'
              "
              @click="mobileNavOpen = false"
            >
              <span class="flex min-w-0 items-center gap-2">
                <span
                  class="h-1.5 w-1.5 shrink-0 rounded-full"
                  :class="serverStatusDotClass(srv.probeStatus)"
                  aria-hidden="true"
                />
                <span class="truncate">{{ srv.name }}</span>
              </span>
              <span
                v-if="srv.anomalies.length > 0"
                class="font-mono-num shrink-0 rounded-full px-1.5 py-[1px] text-[10px] font-medium leading-none"
                :style="{
                  backgroundColor: srv.probeStatus === 'disconnected' ? 'var(--ll-warn-bg)' : 'var(--ll-danger-bg)',
                  color: srv.probeStatus === 'disconnected' ? 'var(--ll-warn)' : 'var(--ll-danger)',
                }"
              >
                {{ srv.anomalies.length }}
              </span>
            </RouterLink>
          </div>
        </div>
      </nav>

      <div class="mt-6 space-y-2 pt-2">
        <!-- Mobile Theme Skin Switcher (Geist / Looseleaf) -->
        <div
          role="group"
          aria-label="移动端界面风格切换"
          :class="
            isLooseleaf
              ? 'grid grid-cols-2 gap-0.5 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2/85 p-0.5'
              : 'grid grid-cols-2 gap-0.5 rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-0.5'
          "
        >
          <button
            v-for="s in skinOptions"
            :key="s.id"
            type="button"
            :aria-pressed="activeThemeChoice === s.id"
            class="inline-flex h-7 cursor-pointer items-center justify-center rounded-[4px] text-[11px] font-medium transition-colors duration-150"
            :class="
              activeThemeChoice === s.id
                ? isLooseleaf
                  ? 'bg-surface font-semibold text-ink shadow-[var(--ll-shadow-sm)]'
                  : 'bg-card font-medium text-foreground shadow-[var(--ds-shadow-small)]'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="themeStore.selectTheme(s.id)"
          >
            <span>{{ s.shortLabel }}</span>
          </button>
        </div>

        <!-- Mobile Light / Dark / System -->
        <div
          role="group"
          aria-label="移动端明暗模式切换"
          :class="
            isLooseleaf
              ? 'grid grid-cols-3 gap-0.5 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2/85 p-0.5'
              : 'grid grid-cols-3 gap-0.5 rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-0.5'
          "
        >
          <button
            v-for="opt in themeOptions"
            :key="opt.mode"
            type="button"
            class="inline-flex h-7 cursor-pointer items-center justify-center gap-1 rounded-[4px] text-[11px] font-medium transition-colors duration-150"
            :class="
              themeStore.mode.value === opt.mode
                ? isLooseleaf
                  ? 'bg-surface font-semibold text-ink shadow-[var(--ll-shadow-sm)]'
                  : 'bg-card font-medium text-foreground shadow-[var(--ds-shadow-small)]'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="themeStore.setMode(opt.mode)"
          >
            <component :is="opt.icon" class="h-3 w-3 shrink-0" aria-hidden="true" />
            <span>{{ opt.label }}</span>
          </button>
        </div>

        <button
          v-if="authStore.authEnabled.value && authStore.authenticated.value"
          type="button"
          class="flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-[6px] border px-2 py-1.5 text-[11px] font-medium transition-colors duration-150"
          :class="
            isLooseleaf
              ? 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground'
              : 'hover:bg-[var(--sb-hover)] hover:text-[var(--sb-fg)]'
          "
          :style="
            isLooseleaf
              ? undefined
              : {
                  backgroundColor: 'var(--sb-card-bg)',
                  borderColor: 'var(--sb-card-border)',
                  color: 'var(--sb-muted)',
                }
          "
          @click="handleLogout"
        >
          <LogOut class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          <span>退出登录</span>
        </button>

        <button
          v-if="updateStore.hasAnyUpdate.value"
          type="button"
          class="flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-[6px] border border-[var(--ll-warn-border)] bg-status-warn-bg px-2 py-1.5 text-[11px] font-semibold text-status-warn transition-opacity hover:opacity-90"
          @click="handleSidebarUpdateClick"
        >
          <ArrowUpCircle class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
          <span>
            {{
              updateStore.hasMasterUpdate.value
                ? `发现新版本 v${updateStore.latestVersion.value} · 点击更新`
                : `${updateStore.outdatedProbeCount.value} 台主机探针可更新`
            }}
          </span>
        </button>
      </div>
    </Sheet>

    <!-- Main Content Column (reserves 440px right split room when Claude is docked on xl+) -->
    <div
      class="flex min-h-dvh min-w-0 flex-1 flex-col bg-transparent transition-[padding] duration-200"
      :class="isClaudeDocked ? 'xl:pr-[440px]' : ''"
    >
      <!-- Slim Interactive Demo Mode Banner (compiled ONLY when VITE_DEMO_MODE=true) -->
      <div
        v-if="isDemoMode"
        role="region"
        aria-label="在线互动演示提示"
        :class="
          isLooseleaf
            ? 'flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-[var(--ll-marker-border)] bg-[var(--ll-marker-soft)]/70 px-3 py-1.5 text-[11.5px] text-ink sm:px-4'
            : 'flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border bg-background px-3 py-1.5 text-[11.5px] text-ink sm:px-4'
        "
      >
        <div class="flex min-w-0 items-center gap-2">
          <span
            v-if="!isLooseleaf"
            class="font-mono-num inline-flex h-[18px] shrink-0 items-center gap-1 rounded-full bg-primary px-2 text-[10px] font-semibold tracking-wide text-primary-foreground"
          >
            <Sparkles class="h-2.5 w-2.5" aria-hidden="true" />
            <span>DEMO</span>
          </span>
          <Sparkles
            v-else
            class="h-3.5 w-3.5 shrink-0 text-[var(--ll-marker)]"
            aria-hidden="true"
          />
          <span class="truncate text-ink-2">
            在线互动演示模式 · 全部数据为模拟演示，可自由体验面板、Web SSH 与 Claude AI
          </span>
        </div>

        <div class="flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            :disabled="resettingDemo"
            :class="
              isLooseleaf
                ? 'inline-flex cursor-pointer items-center gap-1 rounded border border-[var(--ll-marker-border)] bg-card px-2 py-0.5 text-[11px] font-medium text-ink transition-colors hover:border-[var(--ll-marker)] hover:text-[var(--ll-marker)] disabled:opacity-50'
                : 'inline-flex h-6 cursor-pointer items-center gap-1 rounded-[6px] border border-border bg-card px-2 text-[11px] font-medium text-foreground shadow-[var(--ds-shadow-small)] transition-colors hover:border-[var(--ds-gray-alpha-600)] hover:bg-[var(--ds-gray-100)] disabled:opacity-50'
            "
            @click="handleResetDemo"
          >
            <RotateCcw class="h-3 w-3" :class="resettingDemo ? 'animate-spin' : ''" />
            <span>重置演示</span>
          </button>
          <a
            href="../"
            class="inline-flex h-6 items-center gap-1 rounded-[6px] px-2 text-[11px] font-medium text-ink-muted transition-colors hover:bg-[var(--ds-gray-alpha-100)] hover:text-ink"
          >
            <BookOpen class="h-3 w-3" />
            <span>返回文档</span>
          </a>
          <a
            href="https://github.com/zhuandiliba/one-host-pilot"
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex h-6 items-center gap-1 rounded-[6px] px-2 text-[11px] font-medium text-ink-muted transition-colors hover:bg-[var(--ds-gray-alpha-100)] hover:text-ink"
          >
            <span>GitHub</span>
            <ExternalLink class="h-3 w-3" />
          </a>
        </div>
      </div>

      <!-- Compact Sticky Top Bar -->
      <header
        :class="
          isLooseleaf
            ? 'sticky top-0 z-30 flex h-11 shrink-0 items-center justify-between gap-2 border-b-[1.5px] border-[var(--ll-border)] bg-paper/82 px-3 backdrop-blur-[3px] sm:px-4'
            : 'sticky top-0 z-30 flex h-12 shrink-0 items-center justify-between gap-2 border-b border-border bg-card/85 px-3 backdrop-blur-md sm:px-4'
        "
      >
        <!-- Left: mobile menu + breadcrumb/title -->
        <div class="flex min-w-0 items-center gap-2">
          <Button
            variant="ghost"
            size="icon-sm"
            class="lg:hidden"
            aria-label="打开导航菜单"
            @click="mobileNavOpen = true"
          >
            <Menu class="h-4 w-4" />
          </Button>

          <nav aria-label="当前位置" class="flex min-w-0 items-center gap-1.5 text-[14px]">
            <template v-if="route.name === 'host-detail'">
              <RouterLink
                to="/"
                class="font-hand shrink-0 text-ink-muted transition-colors hover:text-ink"
              >
                服务器总览
              </RouterLink>
              <ChevronRight class="h-3.5 w-3.5 shrink-0 text-ink-faint" aria-hidden="true" />
              <span class="font-hand truncate text-[15px] font-semibold text-ink">{{ pageTitle }}</span>
              <span
                v-if="currentHost"
                class="font-mono-num hidden text-xs text-ink-muted sm:inline"
              >
                ({{ currentHost.id }})
              </span>
              <InkBadge
                v-if="currentHost"
                :status="
                  currentHost.probeStatus === 'online'
                    ? 'online'
                    : currentHost.probeStatus === 'stale'
                      ? 'stale'
                      : 'offline'
                "
                :label="
                  currentHost.probeStatus === 'online'
                    ? '在线'
                    : currentHost.probeStatus === 'stale'
                      ? '旧样本'
                      : '断联'
                "
                class="hidden sm:inline-flex"
              />
            </template>

            <template v-else>
              <h1 class="font-hand truncate text-[15.5px] font-semibold text-ink">{{ pageTitle }}</h1>
            </template>
          </nav>
        </div>

        <!-- Right: 2-way Geist / Looseleaf skin switcher + anomaly chip + Claude trigger -->
        <div class="flex shrink-0 items-center gap-2">
          <RouterLink
            v-if="opsStore.summaryStats.value.totalAnomalies > 0 && route.path !== '/'"
            to="/"
            :class="
              isLooseleaf
                ? 'll-ink-shadow-sm ll-ink-press hidden items-center gap-1 rounded-[5px] border-[1.5px] border-[var(--ll-danger-border)] bg-status-danger-bg px-2 py-1 text-[11px] font-semibold text-status-danger sm:inline-flex'
                : 'hidden items-center gap-1 rounded-full border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-1 text-[11px] font-medium text-status-danger transition-colors hover:opacity-90 sm:inline-flex'
            "
          >
            <AlertTriangle class="h-3 w-3" aria-hidden="true" />
            <span class="font-mono-num">{{ opsStore.summaryStats.value.totalAnomalies }}</span>
            <span>项异常</span>
          </RouterLink>

          <!-- Compact 2-way Theme Skin Switcher (Geist / Looseleaf) -->
          <div
            role="group"
            aria-label="切换界面风格"
            :class="
              isLooseleaf
                ? 'hidden h-7 items-center rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-paper-2/85 p-0.5 sm:inline-flex'
                : 'hidden h-7 items-center rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-0.5 sm:inline-flex'
            "
          >
            <button
              v-for="s in skinOptions"
              :key="s.id"
              type="button"
              :aria-pressed="activeThemeChoice === s.id"
              :title="`切换至「${s.label}」主题`"
              class="inline-flex h-5.5 cursor-pointer items-center justify-center rounded-[4px] px-2 text-[11px] font-medium transition-colors duration-150"
              :class="
                activeThemeChoice === s.id
                  ? isLooseleaf
                    ? 'bg-surface text-ink shadow-[var(--ll-shadow-sm)]'
                    : 'bg-card text-foreground shadow-[var(--ds-shadow-small)]'
                  : 'text-muted-foreground hover:text-foreground'
              "
              @click="themeStore.selectTheme(s.id)"
            >
              <span>{{ s.shortLabel }}</span>
            </button>
          </div>

          <Button
            variant="outline"
            size="sm"
            title="打开 / 收起 Claude AI 运维助手 (Ctrl+J / Cmd+J)"
            :class="[
              isLooseleaf
                ? 'border-[var(--ll-marker-border)] bg-surface text-ink hover:border-[var(--ll-marker)]'
                : '',
              claudeStore.isOpen.value
                ? isLooseleaf
                  ? 'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)]/45'
                  : 'border-[var(--ds-gray-alpha-600)] bg-[var(--ds-gray-100)]'
                : '',
            ]"
            @click="openClaudeQuick"
          >
            <span class="relative inline-flex items-center">
              <Sparkles class="h-3.5 w-3.5 text-[var(--ll-marker)]" />
              <span
                v-if="claudeStore.isResponding.value"
                class="absolute -right-0.5 -top-0.5 h-1.5 w-1.5 animate-pulse rounded-full bg-[var(--ll-ok-bar)]"
                aria-hidden="true"
              />
            </span>
            <span class="font-hand">Claude AI</span>
            <span
              v-if="claudeStore.pendingApprovalsCount.value > 0"
              class="font-mono-num rounded-full border border-[var(--ll-warn-border)] bg-status-warn-bg px-1.5 py-[1px] text-[10px] font-semibold leading-none text-status-warn"
            >
              {{ claudeStore.pendingApprovalsCount.value }} 待批
            </span>
            <span
              v-else-if="claudeStore.activeSession.value"
              class="font-mono-num hidden max-w-[110px] truncate rounded border border-border bg-secondary px-1 py-[1px] text-[10px] text-ink-muted md:inline"
            >
              {{ claudeStore.activeScope.value.label }}
            </span>
          </Button>
        </div>
      </header>

      <!-- Page Workspace -->
      <main class="min-w-0 flex-1 bg-transparent px-3 py-3 sm:px-5 sm:py-4">
        <div class="mx-auto w-full min-w-0 max-w-[1440px]">
          <slot />
        </div>
      </main>
    </div>

    <!-- Lightweight Feedback Toast -->
    <Transition
      enter-active-class="transition duration-200 ease-out"
      enter-from-class="translate-y-2 opacity-0"
      enter-to-class="translate-y-0 opacity-100"
      leave-active-class="transition duration-150 ease-in"
      leave-from-class="translate-y-0 opacity-100"
      leave-to-class="translate-y-1 opacity-0"
    >
      <div
        v-if="opsStore.lastActionFeedback.value"
        role="status"
        aria-live="polite"
        :class="[
          isLooseleaf
            ? [
                'll-ink-shadow-sheet fixed bottom-4 right-4 z-40 flex max-w-[420px] items-start gap-2.5 rounded-[var(--ll-radius)] border-[1.5px] bg-surface px-3 py-2.5 text-xs text-ink transition-[right] duration-200',
                isClaudeDocked ? 'xl:right-[456px]' : '',
                {
                  'border-[var(--ll-ok-border)] border-l-[3.5px] border-l-[var(--ll-ok-bar)]':
                    opsStore.lastActionFeedback.value.tone === 'success',
                  'border-[var(--ll-warn-border)] border-l-[3.5px] border-l-[var(--ll-warn-bar)]':
                    opsStore.lastActionFeedback.value.tone === 'warn',
                  'border-[var(--ll-danger-border)] border-l-[3.5px] border-l-[var(--ll-danger-bar)]':
                    opsStore.lastActionFeedback.value.tone === 'error',
                },
              ]
            : [
                'fixed bottom-4 right-4 z-40 flex max-w-[420px] items-start gap-2.5 rounded-xl border bg-card px-3.5 py-3 text-xs text-card-foreground shadow-[var(--ds-shadow-menu)] transition-[right] duration-200',
                isClaudeDocked ? 'xl:right-[456px]' : '',
                {
                  'border-border': opsStore.lastActionFeedback.value.tone === 'success',
                  'border-[var(--ll-warn-border)]': opsStore.lastActionFeedback.value.tone === 'warn',
                  'border-[var(--ll-danger-border)]': opsStore.lastActionFeedback.value.tone === 'error',
                },
              ],
        ]"
      >
        <CheckCircle2
          v-if="opsStore.lastActionFeedback.value.tone === 'success'"
          class="mt-0.5 h-4 w-4 shrink-0 text-status-ok"
          aria-hidden="true"
        />
        <AlertTriangle
          v-else-if="opsStore.lastActionFeedback.value.tone === 'warn'"
          class="mt-0.5 h-4 w-4 shrink-0 text-status-warn"
          aria-hidden="true"
        />
        <ShieldAlert
          v-else
          class="mt-0.5 h-4 w-4 shrink-0 text-status-danger"
          aria-hidden="true"
        />

        <div class="min-w-0 flex-1 space-y-1">
          <p class="leading-relaxed text-ink">
            {{ opsStore.lastActionFeedback.value.message }}
          </p>
          <pre
            v-if="opsStore.lastActionFeedback.value.detail"
            class="max-h-24 overflow-auto whitespace-pre-wrap break-all rounded border border-border bg-muted/50 px-2 py-1 font-mono-num text-[10.5px] leading-snug text-ink-2"
          >{{ opsStore.lastActionFeedback.value.detail }}</pre>
          <p
            class="font-mono-num text-[10px] text-ink-muted"
            :title="formatFullLocalTime(opsStore.lastActionFeedback.value.timestamp)"
          >
            操作反馈 · {{ formatClockOnly(opsStore.lastActionFeedback.value.timestamp) }}
          </p>
        </div>

        <button
          type="button"
          class="inline-flex h-5 w-5 shrink-0 cursor-pointer items-center justify-center rounded text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink"
          aria-label="关闭提示"
          @click="opsStore.clearFeedback()"
        >
          <X class="h-3.5 w-3.5" />
        </button>
      </div>
    </Transition>

    <!-- Global Kernel Confirmation Dialog, System Update Dialog, Native Claude AI Drawer, Settings Sheet & Live Terminal PiP -->
    <KernelConfirmDialog />
    <SystemUpdateDialog />
    <ClaudeDrawer />
    <ClaudeSettingsSheet />
    <ClaudeLiveTerminalPip />
  </div>
</template>
