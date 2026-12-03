<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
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
  Sparkles,
  Sun,
  X,
} from 'lucide-vue-next'
import { InkBadge, InkDivider } from '@/components/looseleaf'
import { Badge, Button, Sheet } from '@/components/ui'
import KernelConfirmDialog from '@/components/kernel/KernelConfirmDialog.vue'
import ClaudeDrawer from '@/components/claude/ClaudeDrawer.vue'
import ClaudeLiveTerminalPip from '@/components/claude/ClaudeLiveTerminalPip.vue'
import ClaudeSettingsSheet from '@/components/claude/ClaudeSettingsSheet.vue'
import { useAuthStore } from '@/stores/auth'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import { formatClockOnly, formatFullLocalTime } from '@/components/host/hostFormat'
import type { ThemeMode, ThemePreset } from '@/types/domain'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const themeStore = useThemeStore()
const pluginStore = usePluginStore()
const opsStore = useOpsStore()
const claudeStore = useClaudeStore()

const isLooseleaf = themeStore.isLooseleaf
const activeThemeChoice = themeStore.activeThemeChoice
const mobileNavOpen = ref(false)
const isDemoMode = import.meta.env.VITE_DEMO_MODE === 'true'
const resettingDemo = ref(false)

interface NavItem {
  key: 'servers' | 'services' | 'domains' | 'plugins'
  label: string
  to: string
  icon: typeof Server
  badge?: string
  badgeVariant?: 'secondary' | 'warn' | 'danger' | 'outline'
}

const navItems = computed<NavItem[]>(() => {
  const stats = opsStore.summaryStats.value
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
    },
    {
      key: 'services',
      label: '服务总览',
      to: '/services',
      icon: Layers,
      badge: stats.degradedServices > 0 ? `${stats.degradedServices} 异常` : `${opsStore.services.value.length}`,
      badgeVariant: stats.degradedServices > 0 ? 'warn' : 'secondary',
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

const presetOptions: {
  id: ThemePreset | 'looseleaf'
  label: string
  shortLabel: string
  swatch: string
}[] = [
  { id: 'console', label: '深岩侧栏', shortLabel: '深岩', swatch: '#2563eb' },
  { id: 'teal', label: '青绿科技', shortLabel: '青绿', swatch: '#0d9488' },
  { id: 'looseleaf', label: '纸墨手绘', shortLabel: '纸墨', swatch: '#c4622d' },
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
  if (import.meta.env.VITE_DEMO_MODE === 'true') {
    void import('@/lib/demoMock').then((demo) => {
      opsStore.unmappedHostProcesses.value = demo.getDemoUnmappedProcesses()
    })
  }
})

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
}

async function handleResetDemo() {
  if (import.meta.env.VITE_DEMO_MODE !== 'true' || resettingDemo.value) return
  resettingDemo.value = true
  try {
    const demo = await import('@/lib/demoMock')
    demo.resetDemoState()
    opsStore.unmappedHostProcesses.value = demo.getDemoUnmappedProcesses()
    claudeStore.clearPipLogs()
    claudeStore.closePip()
    await Promise.allSettled([
      pluginStore.hydratePlugins(),
      opsStore.refreshAll(),
      claudeStore.loadConfig(true),
      claudeStore.loadPolicies(),
      claudeStore.refreshSessions(),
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
      backgroundColor: 'rgba(239, 68, 68, 0.2)',
      color: '#fca5a5',
    }
  }
  if (item.badgeVariant === 'warn') {
    return {
      backgroundColor: 'rgba(245, 158, 11, 0.2)',
      color: '#fcd34d',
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
          <span
            :class="
              isLooseleaf
                ? 'font-mono-num ll-ink-shadow-sm flex h-6 w-6 shrink-0 items-center justify-center rounded-[5px] border-[1.5px] border-[var(--ll-border-strong)] bg-[var(--ll-marker)] text-[11px] font-semibold tracking-tight text-[var(--ll-marker-fg)] transition-transform group-hover:-translate-y-0.5'
                : 'font-mono-num flex h-7 w-7 shrink-0 items-center justify-center rounded-md bg-[var(--ll-marker)] text-[11px] font-bold tracking-tight text-white shadow-sm'
            "
          >
            OH
          </span>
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
        <RouterLink
          v-for="item in navItems"
          :key="item.key"
          :to="item.to"
          :data-active="activeNavKey === item.key"
          class="group relative flex items-center justify-between gap-2 px-2.5 py-2 text-[13.5px] transition-all"
          :class="
            isLooseleaf
              ? [
                  'rounded-[var(--ll-radius)]',
                  activeNavKey === item.key
                    ? 'll-marker-highlight ll-ink-shadow-sm border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                    : 'border border-transparent text-ink-2 hover:border-[var(--ll-border-subtle)] hover:bg-surface-hover/85 hover:text-ink',
                ]
              : 'ohp-sidebar-nav-item rounded-md'
          "
        >
          <!-- Active Accent Bar -->
          <span
            v-if="!isLooseleaf && activeNavKey === item.key"
            aria-hidden="true"
            class="absolute bottom-1.5 left-0 top-1.5 w-[3px] rounded-r-full"
            :style="{ backgroundColor: 'var(--sb-active-bar)' }"
          />

          <span class="flex min-w-0 items-center gap-2.5">
            <component
              :is="item.icon"
              class="h-4 w-4 shrink-0 transition-colors"
              :class="
                isLooseleaf
                  ? activeNavKey === item.key
                    ? 'text-ink'
                    : 'text-ink-muted group-hover:text-ink'
                  : ''
              "
              :style="
                !isLooseleaf && activeNavKey === item.key
                  ? { color: 'var(--sb-active-bar)' }
                  : undefined
              "
              aria-hidden="true"
            />
            <span class="font-hand truncate">{{ item.label }}</span>
          </span>

          <Badge
            v-if="item.badge && isLooseleaf"
            :variant="item.badgeVariant ?? 'secondary'"
            size="xs"
            mono
          >
            {{ item.badge }}
          </Badge>
          <span
            v-else-if="item.badge"
            class="font-mono-num shrink-0 rounded px-1.5 py-0.5 text-[10.5px] font-medium leading-none"
            :style="sidebarBadgeStyle(item)"
          >
            {{ item.badge }}
          </span>
        </RouterLink>
      </nav>

      <div v-if="isLooseleaf" class="px-2.5">
        <InkDivider seed="sidebar-footer-div" tone="subtle" />
      </div>
      <div v-else class="mx-3 h-px" :style="{ backgroundColor: 'var(--sb-border)' }" />

      <!-- Sidebar Footer: Probe Status, Light/Dark Switch & Logout -->
      <div class="shrink-0 space-y-2 p-2.5">
        <!-- Master ohpd status summary -->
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
                :class="opsStore.dataMode.value === 'live' ? 'bg-emerald-500' : 'bg-red-500'"
              />
              主控 ohpd
            </span>
            <div class="flex items-center gap-1">
              <span
                class="text-[10.5px] font-medium"
                :class="opsStore.dataMode.value === 'live' ? 'text-emerald-500' : 'text-red-400'"
              >
                {{ opsStore.dataMode.value === 'live' ? '在线' : '异常' }}
              </span>
              <button
                type="button"
                class="inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded transition-colors"
                :class="isLooseleaf ? 'text-ink-muted hover:bg-surface-hover hover:text-ink' : ''"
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
            <span :class="opsStore.summaryStats.value.staleServers > 0 ? 'font-semibold text-amber-400' : ''">
              旧样本 {{ opsStore.summaryStats.value.staleServers }}
            </span>
            <span :class="opsStore.summaryStats.value.disconnectedServers > 0 ? 'font-semibold text-red-400' : ''">
              断联 {{ opsStore.summaryStats.value.disconnectedServers }}
            </span>
          </div>
          <p
            v-if="opsStore.dataMode.value === 'error' && opsStore.apiError.value"
            class="mt-1 truncate text-[10px] text-red-400"
            :title="opsStore.apiError.value"
          >
            {{ opsStore.apiError.value }}
          </p>
        </div>

        <!-- Theme 3-state switch (Light / Dark / System) -->
        <div
          role="group"
          aria-label="明暗模式切换"
          :class="
            isLooseleaf
              ? 'grid grid-cols-3 gap-0.5 rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2/85 p-0.5'
              : 'grid grid-cols-3 gap-0.5 rounded-lg border p-0.5'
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
          <button
            v-for="opt in themeOptions"
            :key="opt.mode"
            type="button"
            class="inline-flex h-7 cursor-pointer items-center justify-center gap-1 rounded-md text-[11px] font-medium transition-all"
            :class="
              isLooseleaf
                ? themeStore.mode.value === opt.mode
                  ? 'll-ink-shadow-sm border border-[var(--ll-border)] bg-surface text-ink'
                  : 'border border-transparent text-ink-muted hover:text-ink'
                : ''
            "
            :style="
              isLooseleaf
                ? undefined
                : themeStore.mode.value === opt.mode
                  ? {
                      backgroundColor: 'var(--sb-active-bg)',
                      color: 'var(--sb-active-fg)',
                    }
                  : {
                      color: 'var(--sb-muted)',
                    }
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
          class="flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-md border px-2 py-1.5 text-[11px] font-medium transition-colors"
          :class="
            isLooseleaf
              ? 'border-border bg-card text-muted-foreground hover:bg-accent hover:text-foreground'
              : 'hover:opacity-90'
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
        <RouterLink
          v-for="item in navItems"
          :key="item.key"
          :to="item.to"
          :data-active="activeNavKey === item.key"
          class="relative flex items-center justify-between gap-2 px-2.5 py-2.5 text-[13.5px] transition-all"
          :class="
            isLooseleaf
              ? [
                  'rounded-[var(--ll-radius)]',
                  activeNavKey === item.key
                    ? 'll-marker-highlight ll-ink-shadow-sm border-[1.5px] border-[var(--ll-border-strong)] font-semibold text-ink'
                    : 'border border-transparent text-ink-2 hover:border-[var(--ll-border-subtle)] hover:bg-surface-hover hover:text-ink',
                ]
              : 'ohp-sidebar-nav-item rounded-md'
          "
        >
          <span
            v-if="!isLooseleaf && activeNavKey === item.key"
            aria-hidden="true"
            class="absolute bottom-2 left-0 top-2 w-[3px] rounded-r-full"
            :style="{ backgroundColor: 'var(--sb-active-bar)' }"
          />
          <span class="flex min-w-0 items-center gap-2.5">
            <component
              :is="item.icon"
              class="h-4 w-4 shrink-0"
              :style="!isLooseleaf && activeNavKey === item.key ? { color: 'var(--sb-active-bar)' } : undefined"
              aria-hidden="true"
            />
            <span class="font-hand truncate">{{ item.label }}</span>
          </span>
          <Badge
            v-if="item.badge && isLooseleaf"
            :variant="item.badgeVariant ?? 'secondary'"
            size="xs"
            mono
          >
            {{ item.badge }}
          </Badge>
          <span
            v-else-if="item.badge"
            class="font-mono-num shrink-0 rounded px-1.5 py-0.5 text-[10.5px] font-medium leading-none"
            :style="sidebarBadgeStyle(item)"
          >
            {{ item.badge }}
          </span>
        </RouterLink>
      </nav>

      <div class="mt-6 space-y-2 pt-2">
        <!-- Mobile Theme Preset Switcher -->
        <div
          role="group"
          aria-label="移动端主题风格切换"
          class="grid grid-cols-3 gap-1 rounded-lg border p-0.5"
          :style="
            isLooseleaf
              ? undefined
              : {
                  backgroundColor: 'var(--sb-card-bg)',
                  borderColor: 'var(--sb-card-border)',
                }
          "
        >
          <button
            v-for="p in presetOptions"
            :key="p.id"
            type="button"
            class="inline-flex h-7 cursor-pointer items-center justify-center gap-1 rounded-md text-[11px] font-medium transition-all"
            :style="
              activeThemeChoice === p.id
                ? isLooseleaf
                  ? undefined
                  : { backgroundColor: 'var(--sb-active-bg)', color: 'var(--sb-active-fg)' }
                : isLooseleaf
                  ? undefined
                  : { color: 'var(--sb-muted)' }
            "
            :class="
              isLooseleaf
                ? activeThemeChoice === p.id
                  ? 'bg-surface text-ink font-semibold'
                  : 'text-ink-muted'
                : ''
            "
            @click="themeStore.selectTheme(p.id)"
          >
            <span class="h-2 w-2 rounded-full" :style="{ backgroundColor: p.swatch }" />
            <span>{{ p.shortLabel }}</span>
          </button>
        </div>

        <!-- Mobile Light / Dark / System -->
        <div
          role="group"
          aria-label="移动端明暗模式切换"
          class="grid grid-cols-3 gap-0.5 rounded-lg border p-0.5"
          :style="
            isLooseleaf
              ? undefined
              : {
                  backgroundColor: 'var(--sb-card-bg)',
                  borderColor: 'var(--sb-card-border)',
                }
          "
        >
          <button
            v-for="opt in themeOptions"
            :key="opt.mode"
            type="button"
            class="inline-flex h-7 cursor-pointer items-center justify-center gap-1 rounded-md text-[11px] font-medium transition-all"
            :style="
              isLooseleaf
                ? undefined
                : themeStore.mode.value === opt.mode
                  ? { backgroundColor: 'var(--sb-active-bg)', color: 'var(--sb-active-fg)' }
                  : { color: 'var(--sb-muted)' }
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
          class="flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-md border px-2 py-1.5 text-[11px] font-medium"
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
        class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-[var(--ll-marker-border)] bg-[var(--ll-marker-soft)]/70 px-3 py-1.5 text-[11.5px] text-ink sm:px-4"
      >
        <div class="flex min-w-0 items-center gap-1.5">
          <Sparkles class="h-3.5 w-3.5 shrink-0 text-[var(--ll-marker)]" aria-hidden="true" />
          <span class="truncate font-medium">
            在线互动演示模式 · 全部数据为模拟演示，可自由体验面板、Web SSH 与 Claude AI
          </span>
        </div>

        <div class="flex shrink-0 items-center gap-2">
          <button
            type="button"
            :disabled="resettingDemo"
            class="inline-flex cursor-pointer items-center gap-1 rounded border border-[var(--ll-marker-border)] bg-card px-2 py-0.5 text-[11px] font-medium text-ink transition-colors hover:border-[var(--ll-marker)] hover:text-[var(--ll-marker)] disabled:opacity-50"
            @click="handleResetDemo"
          >
            <RotateCcw class="h-3 w-3" :class="resettingDemo ? 'animate-spin' : ''" />
            <span>重置演示</span>
          </button>
          <a
            href="../"
            class="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium text-ink-2 transition-colors hover:bg-card/80 hover:text-ink"
          >
            <BookOpen class="h-3 w-3" />
            <span>返回文档</span>
          </a>
          <a
            href="https://github.com/zhuandiliba/one-host-pilot"
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium text-ink-2 transition-colors hover:bg-card/80 hover:text-ink"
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
            : 'sticky top-0 z-30 flex h-12 shrink-0 items-center justify-between gap-2 border-b border-border bg-card/90 px-3 shadow-[var(--ll-shadow-sm)] backdrop-blur-sm sm:px-4'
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

        <!-- Right: 1-click theme preset switcher + anomaly chip + Claude trigger -->
        <div class="flex shrink-0 items-center gap-2">
          <RouterLink
            v-if="opsStore.summaryStats.value.totalAnomalies > 0 && route.path !== '/'"
            to="/"
            :class="
              isLooseleaf
                ? 'll-ink-shadow-sm ll-ink-press hidden items-center gap-1 rounded-[5px] border-[1.5px] border-[var(--ll-danger-border)] bg-status-danger-bg px-2 py-1 text-[11px] font-semibold text-status-danger sm:inline-flex'
                : 'hidden items-center gap-1 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-2 py-1 text-[11px] font-semibold text-status-danger transition-colors hover:opacity-90 sm:inline-flex'
            "
          >
            <AlertTriangle class="h-3 w-3" aria-hidden="true" />
            <span class="font-mono-num">{{ opsStore.summaryStats.value.totalAnomalies }}</span>
            <span>项异常</span>
          </RouterLink>

          <!-- Compact 1-click Theme Preset Switcher -->
          <div
            role="group"
            aria-label="切换主题风格"
            class="hidden h-7 items-center rounded-md border border-border bg-muted/60 p-0.5 sm:inline-flex"
          >
            <button
              v-for="p in presetOptions"
              :key="p.id"
              type="button"
              :aria-pressed="activeThemeChoice === p.id"
              :title="`切换至「${p.label}」主题`"
              class="inline-flex h-5.5 cursor-pointer items-center gap-1 rounded px-2 text-[11px] font-medium transition-all"
              :class="
                activeThemeChoice === p.id
                  ? 'bg-card text-ink shadow-xs'
                  : 'text-ink-muted hover:text-ink'
              "
              @click="themeStore.selectTheme(p.id)"
            >
              <span
                class="h-2 w-2 shrink-0 rounded-full"
                :style="{ backgroundColor: p.swatch }"
              />
              <span>{{ p.shortLabel }}</span>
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
              claudeStore.isOpen.value ? 'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)]/45' : '',
            ]"
            @click="openClaudeQuick"
          >
            <span class="relative inline-flex items-center">
              <Sparkles class="h-3.5 w-3.5 text-[var(--ll-marker)]" />
              <span
                v-if="claudeStore.isResponding.value"
                class="absolute -right-0.5 -top-0.5 h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-500"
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
            ? 'll-ink-shadow-sheet fixed bottom-4 right-4 z-40 flex max-w-[420px] items-start gap-2.5 rounded-[var(--ll-radius)] border-[1.5px] bg-surface px-3 py-2.5 text-xs text-ink'
            : 'fixed bottom-4 right-4 z-40 flex max-w-[420px] items-start gap-2.5 rounded-lg border bg-card px-3.5 py-2.5 text-xs text-card-foreground shadow-lg',
          {
            'border-[var(--ll-ok-border)] border-l-[3.5px] border-l-[var(--ll-ok-bar)]':
              opsStore.lastActionFeedback.value.tone === 'success',
            'border-[var(--ll-warn-border)] border-l-[3.5px] border-l-[var(--ll-warn-bar)]':
              opsStore.lastActionFeedback.value.tone === 'warn',
            'border-[var(--ll-danger-border)] border-l-[3.5px] border-l-[var(--ll-danger-bar)]':
              opsStore.lastActionFeedback.value.tone === 'error',
          },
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

    <!-- Global Kernel Confirmation Dialog, Native Claude AI Drawer, Settings Sheet & Live Terminal PiP -->
    <KernelConfirmDialog />
    <ClaudeDrawer />
    <ClaudeSettingsSheet />
    <ClaudeLiveTerminalPip />
  </div>
</template>
