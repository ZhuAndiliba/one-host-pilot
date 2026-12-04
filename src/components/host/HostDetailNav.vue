<script setup lang="ts">
import { computed, ref, type Component } from 'vue'
import { PanelLeftClose, PanelLeftOpen } from 'lucide-vue-next'
import { useThemeStore } from '@/stores/theme'
import {
  HOST_TAB_GROUPS,
  type HostDetailTabId,
  type HostTabDefinition,
  type HostTabGroupId,
} from './hostFormat'

export interface HostTabCounter {
  count: number
  alert: boolean
  missing?: boolean
}

const STORAGE_KEY = 'ohp_host_nav_collapsed'

const props = defineProps<{
  tabs: readonly HostTabDefinition[]
  activeTab: HostDetailTabId | ''
  icons: Record<string, Component>
  counters: Record<string, HostTabCounter>
}>()

const emit = defineEmits<{
  select: [tabId: HostDetailTabId]
}>()

const { isLooseleaf } = useThemeStore()

function readStoredCollapsed(): boolean {
  if (typeof window === 'undefined') return false
  try {
    return window.localStorage.getItem(STORAGE_KEY) === '1'
  } catch {
    return false
  }
}

const collapsed = ref<boolean>(readStoredCollapsed())

function toggleCollapsed() {
  collapsed.value = !collapsed.value
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(STORAGE_KEY, collapsed.value ? '1' : '0')
  } catch {
    // ignore storage restriction
  }
}

const groupedSections = computed<
  Array<{ id: HostTabGroupId; label: string; items: HostTabDefinition[] }>
>(() =>
  HOST_TAB_GROUPS.map((group) => ({
    id: group.id,
    label: group.label,
    items: props.tabs.filter((tab) => tab.group === group.id),
  })).filter((section) => section.items.length > 0),
)

function isActive(id: HostDetailTabId): boolean {
  return props.activeTab === id
}

function getCounter(id: HostDetailTabId): HostTabCounter {
  return props.counters[id] ?? { count: 0, alert: false }
}

function showMissing(id: HostDetailTabId): boolean {
  const c = getCounter(id)
  return Boolean(c.missing && c.count === 0)
}

function showCount(id: HostDetailTabId): boolean {
  const c = getCounter(id)
  return !showMissing(id) && (c.count > 0 || c.alert)
}

function collapsedTooltip(tab: HostTabDefinition): string {
  const c = getCounter(tab.id)
  if (c.missing && c.count === 0) return `${tab.label} (缺测)`
  if (c.count > 0) return `${tab.label} (${c.count})`
  return tab.label
}
</script>

<template>
  <!-- Mobile / Narrow (< lg): single-row horizontally scrollable compact pill bar -->
  <nav
    aria-label="主机功能导航"
    role="tablist"
    aria-orientation="horizontal"
    class="flex w-full items-center gap-1 overflow-x-auto overflow-y-hidden border-b border-border pb-2 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden lg:hidden"
  >
    <button
      v-for="tab in tabs"
      :key="tab.id"
      type="button"
      role="tab"
      :aria-selected="isActive(tab.id)"
      class="inline-flex shrink-0 cursor-pointer items-center gap-1.5 whitespace-nowrap rounded-[6px] px-2.5 py-1.5 text-xs transition-colors duration-150 select-none focus-visible:outline-none focus-visible:shadow-[var(--ds-focus-ring)]"
      :class="
        isLooseleaf
          ? isActive(tab.id)
            ? 'bg-marker/10 font-medium text-marker'
            : 'text-ink-2 hover:bg-muted/70 hover:text-ink'
          : isActive(tab.id)
            ? 'bg-[var(--ds-gray-100)] font-medium text-foreground'
            : 'text-muted-foreground hover:bg-[var(--ds-gray-alpha-100)] hover:text-foreground'
      "
      @click="emit('select', tab.id)"
    >
      <component :is="icons[tab.id]" v-if="icons[tab.id]" class="h-3.5 w-3.5 shrink-0" />
      <span class="font-hand">{{ tab.label }}</span>
      <span
        v-if="showMissing(tab.id)"
        :class="
          isLooseleaf
            ? 'rounded bg-status-warn-bg px-1 py-0.5 text-[10px] font-medium leading-none text-status-warn'
            : 'rounded-full bg-status-warn-bg px-1.5 py-0.5 text-[10px] font-medium leading-none text-status-warn'
        "
      >
        缺测
      </span>
      <span
        v-else-if="showCount(tab.id)"
        class="font-mono-num rounded-full px-1.5 py-0.5 text-[10px] leading-none"
        :class="
          getCounter(tab.id).alert
            ? 'bg-status-danger-bg font-semibold text-status-danger'
            : isLooseleaf
              ? isActive(tab.id)
                ? 'bg-marker/15 text-marker'
                : 'bg-muted/80 text-ink-muted'
              : isActive(tab.id)
                ? 'border border-border bg-card text-foreground'
                : 'bg-[var(--ds-gray-100)] text-muted-foreground'
        "
      >
        {{ getCounter(tab.id).count }}
      </span>
    </button>
  </nav>

  <!-- Desktop (>= lg): lightweight collapsible grouped left rail -->
  <aside
    aria-label="主机功能导航"
    class="hidden shrink-0 transition-[width] duration-200 ease-out [scrollbar-width:none] [&::-webkit-scrollbar]:hidden lg:sticky lg:top-[84px] lg:flex lg:max-h-[calc(100vh-104px)] lg:flex-col lg:self-start lg:overflow-y-auto lg:border-r lg:border-border lg:pr-3"
    :class="collapsed ? 'lg:w-[48px]' : 'lg:w-[188px]'"
  >
    <!-- Compact header + collapse toggle -->
    <div
      class="flex items-center pb-1.5"
      :class="collapsed ? 'justify-center' : 'justify-between px-2'"
    >
      <span
        v-if="!collapsed"
        class="truncate text-[11px] font-medium tracking-wide text-muted-foreground select-none"
      >
        主机导航
      </span>
      <button
        type="button"
        :class="
          isLooseleaf
            ? 'inline-flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-ink-muted transition-colors hover:bg-muted/80 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40'
            : 'inline-flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded-[6px] text-muted-foreground transition-colors hover:bg-[var(--ds-gray-alpha-100)] hover:text-foreground focus-visible:outline-none focus-visible:shadow-[var(--ds-focus-ring)]'
        "
        :title="collapsed ? '展开菜单' : '收起菜单'"
        :aria-label="collapsed ? '展开菜单' : '收起菜单'"
        :aria-expanded="!collapsed"
        @click="toggleCollapsed"
      >
        <PanelLeftOpen v-if="collapsed" class="h-3.5 w-3.5" />
        <PanelLeftClose v-else class="h-3.5 w-3.5" />
      </button>
    </div>

    <!-- Grouped nav items -->
    <div role="tablist" aria-orientation="vertical" class="flex flex-col">
      <template v-for="(section, gIdx) in groupedSections" :key="section.id">
        <div
          v-if="!collapsed"
          class="px-2 pb-1 text-[11px] font-medium text-muted-foreground select-none"
          :class="gIdx === 0 ? 'pt-0.5' : 'pt-3'"
        >
          {{ section.label }}
        </div>
        <div
          v-else-if="gIdx > 0"
          class="my-1.5 border-t border-border"
          aria-hidden="true"
        />

        <div class="flex flex-col gap-0.5">
          <button
            v-for="tab in section.items"
            :key="tab.id"
            type="button"
            role="tab"
            :aria-selected="isActive(tab.id)"
            :title="collapsed ? collapsedTooltip(tab) : undefined"
            class="relative flex cursor-pointer items-center rounded-[6px] transition-colors duration-150 select-none focus-visible:outline-none focus-visible:shadow-[var(--ds-focus-ring)]"
            :class="[
              collapsed
                ? 'mx-auto h-8 w-8 justify-center'
                : 'w-full gap-2 px-2.5 py-1.5 text-[13px]',
              isLooseleaf
                ? isActive(tab.id)
                  ? 'bg-marker/10 font-medium text-marker before:pointer-events-none before:absolute before:inset-y-1.5 before:left-0 before:w-[2.5px] before:rounded-full before:bg-marker'
                  : 'text-ink-2 hover:bg-muted/70 hover:text-ink'
                : isActive(tab.id)
                  ? 'bg-[var(--ds-gray-100)] font-medium text-foreground'
                  : 'text-muted-foreground hover:bg-[var(--ds-gray-alpha-100)] hover:text-foreground',
            ]"
            @click="emit('select', tab.id)"
          >
            <component :is="icons[tab.id]" v-if="icons[tab.id]" class="h-3.5 w-3.5 shrink-0" />

            <template v-if="!collapsed">
              <span class="font-hand min-w-0 flex-1 truncate text-left">
                {{ tab.label }}
              </span>

              <span
                v-if="showMissing(tab.id)"
                :class="
                  isLooseleaf
                    ? 'shrink-0 rounded bg-status-warn-bg px-1 py-0.5 text-[10px] font-medium leading-none text-status-warn'
                    : 'shrink-0 rounded-full bg-status-warn-bg px-1.5 py-0.5 text-[10px] font-medium leading-none text-status-warn'
                "
              >
                缺测
              </span>
              <span
                v-else-if="showCount(tab.id)"
                class="font-mono-num shrink-0 rounded-full px-1.5 py-0.5 text-[10.5px] leading-none"
                :class="
                  getCounter(tab.id).alert
                    ? 'bg-status-danger-bg font-semibold text-status-danger'
                    : isLooseleaf
                      ? isActive(tab.id)
                        ? 'bg-marker/15 text-marker'
                        : 'bg-muted/80 text-ink-muted'
                      : isActive(tab.id)
                        ? 'border border-border bg-card text-foreground'
                        : 'bg-[var(--ds-gray-100)] text-muted-foreground'
                "
              >
                {{ getCounter(tab.id).count }}
              </span>
            </template>

            <!-- Tiny status dot in collapsed rail mode -->
            <span
              v-else-if="getCounter(tab.id).alert"
              class="pointer-events-none absolute right-1 top-1 h-1.5 w-1.5 rounded-full bg-status-danger"
              aria-hidden="true"
            />
            <span
              v-else-if="showMissing(tab.id)"
              class="pointer-events-none absolute right-1 top-1 h-1.5 w-1.5 rounded-full bg-status-warn"
              aria-hidden="true"
            />
          </button>
        </div>
      </template>
    </div>
  </aside>
</template>
