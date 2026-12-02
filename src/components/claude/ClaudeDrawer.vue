<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowUpRight,
  BookOpen,
  Compass,
  Globe,
  History,
  Layers,
  Lock,
  MessageSquarePlus,
  SendHorizontal,
  Server,
  ShieldBan,
  Sparkles,
  Trash2,
  X,
} from 'lucide-vue-next'
import { InkBadge, InkDivider } from '@/components/looseleaf'
import { Badge, Button, Sheet } from '@/components/ui'
import PluginDisabledNotice from '@/components/kernel/PluginDisabledNotice.vue'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import type { ChatScope, ChatScopeType } from '@/types/domain'

const route = useRoute()
const router = useRouter()
const claudeStore = useClaudeStore()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const { isLooseleaf } = useThemeStore()

const ARCH_NOTE_STORAGE_KEY = 'ohp_claude_arch_note_open_v1'
const isPluginEnabled = computed(() => pluginStore.isEnabled('claude'))
const showHistory = ref(false)
const showArchNote = ref(
  typeof window !== 'undefined'
    ? window.localStorage.getItem(ARCH_NOTE_STORAGE_KEY) !== '0'
    : true,
)
const draft = ref('')
const messagesEl = ref<HTMLElement | null>(null)

function toggleArchNote(next?: boolean) {
  showArchNote.value = typeof next === 'boolean' ? next : !showArchNote.value
  if (typeof window !== 'undefined') {
    window.localStorage.setItem(ARCH_NOTE_STORAGE_KEY, showArchNote.value ? '1' : '0')
  }
}

const SCOPE_TYPE_LABELS: Record<ChatScopeType, string> = {
  global: '全局',
  host: '主机',
  service: '服务',
  domain: '入口/域名',
}

/**
 * 推导当前浏览页面对应的上下文范围（仅用于“以当前页新建会话”与防串台比对，
 * 绝不被动改写任何已有会话的 scope）。
 */
const currentPageScope = computed<ChatScope>(() => {
  if (route.name === 'host-detail') {
    const hostId = String(route.params.hostId ?? '')
    const host = opsStore.serverById(hostId)
    return {
      type: 'host',
      targetId: hostId,
      label: host ? host.id : hostId,
      sublabel: host ? `${host.name} · ${host.region}` : '单机节点',
      routePath: route.fullPath,
    }
  }

  if (route.name === 'services') {
    const serviceId = typeof route.query.service === 'string' ? route.query.service : ''
    if (serviceId) {
      const svc = opsStore.serviceById(serviceId)
      if (svc) {
        const proj = opsStore.projectById(svc.projectId)
        return {
          type: 'service',
          targetId: svc.id,
          label: svc.name,
          sublabel: proj ? `${proj.name} · 业务服务` : '业务服务',
          routePath: route.fullPath,
        }
      }
    }
    return {
      type: 'global',
      label: '全局运维视角',
      sublabel: '全部服务器 · 服务 · 域名资产',
      routePath: route.fullPath,
    }
  }

  if (route.name === 'domains') {
    const endpointId = typeof route.query.endpoint === 'string' ? route.query.endpoint : ''
    if (endpointId) {
      const ep = opsStore.endpointById(endpointId)
      if (ep) {
        return {
          type: 'domain',
          targetId: ep.id,
          label: ep.fqdn,
          sublabel: '主机名入口',
          routePath: route.fullPath,
        }
      }
    }
    const domainId = typeof route.query.domain === 'string' ? route.query.domain : ''
    if (domainId) {
      const dom = opsStore.registeredDomainById(domainId)
      if (dom) {
        return {
          type: 'domain',
          targetId: dom.id,
          label: dom.domain,
          sublabel: '注册域',
          routePath: route.fullPath,
        }
      }
    }
    return {
      type: 'global',
      label: '全局运维视角',
      sublabel: '域名资产与全局视角',
      routePath: route.fullPath,
    }
  }

  return {
    type: 'global',
    label: '全局运维视角',
    sublabel: '全部服务器 · 服务 · 域名资产',
    routePath: '/',
  }
})

const activeSession = computed(() => claudeStore.activeSession.value)
const activeScope = computed(() => claudeStore.activeScope.value)

/**
 * 严格比对当前激活会话的绑定范围与当前所处页面范围，
 * 若不同则明确提示防串台，并提供“跳转至原范围”与“以当前页新建会话”。
 */
const isScopeMismatched = computed(() => {
  if (!activeSession.value) return false
  const a = activeScope.value
  const cur = currentPageScope.value
  return a.type !== cur.type || (a.targetId ?? '') !== (cur.targetId ?? '')
})

const suggestedPrompts = computed(() => claudeStore.getSuggestedPrompts(activeScope.value))

function hasScopePrefix(label: string): boolean {
  return /^(主机|服务|域名入口|注册域|入口|全局)[：:\s]/.test(label)
}

function scopeBadgeText(scope: ChatScope): string {
  if (scope.type === 'global') return '范围：全局'
  if (hasScopePrefix(scope.label)) {
    return `范围：${scope.label}`
  }
  if (scope.type === 'domain') {
    const prefix = scope.sublabel?.includes('注册域') ? '注册域' : '入口'
    return `范围：${prefix} ${scope.label}`
  }
  return `范围：${SCOPE_TYPE_LABELS[scope.type]} ${scope.label}`
}

function shortScopeTag(scope: ChatScope): string {
  if (scope.type === 'global') return '全局'
  if (hasScopePrefix(scope.label)) return scope.label
  return `${SCOPE_TYPE_LABELS[scope.type]} · ${scope.label}`
}

function scopeIcon(type: ChatScopeType) {
  switch (type) {
    case 'host':
      return Server
    case 'service':
      return Layers
    case 'domain':
      return Globe
    default:
      return Compass
  }
}

function formatTimeShort(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso.slice(11, 16)
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const dd = String(d.getDate()).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const min = String(d.getMinutes()).padStart(2, '0')
  return `${mm}-${dd} ${hh}:${min}`
}

function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function formatInlineMarkdown(escaped: string): string {
  return escaped
    .replace(
      /`([^`]+)`/g,
      '<code class="font-mono-num rounded border border-border bg-secondary px-1 py-[1px] text-[11px] text-ink">$1</code>',
    )
    .replace(/\*\*([^*]+)\*\*/g, '<strong class="font-semibold text-ink">$1</strong>')
}

interface RenderBlock {
  type: 'paragraph' | 'list' | 'quote'
  lines: string[]
}

function parseMessageBlocks(content: string): RenderBlock[] {
  const rawLines = content.split('\n')
  const blocks: RenderBlock[] = []

  for (const rawLine of rawLines) {
    const trimmed = rawLine.trim()
    if (!trimmed) continue

    if (trimmed.startsWith('- ')) {
      const htmlLine = formatInlineMarkdown(escapeHtml(trimmed.slice(2)))
      const prev = blocks[blocks.length - 1]
      if (prev && prev.type === 'list') {
        prev.lines.push(htmlLine)
      } else {
        blocks.push({ type: 'list', lines: [htmlLine] })
      }
      continue
    }

    if (trimmed.startsWith('> ')) {
      const htmlLine = formatInlineMarkdown(escapeHtml(trimmed.slice(2)))
      const prev = blocks[blocks.length - 1]
      if (prev && prev.type === 'quote') {
        prev.lines.push(htmlLine)
      } else {
        blocks.push({ type: 'quote', lines: [htmlLine] })
      }
      continue
    }

    blocks.push({
      type: 'paragraph',
      lines: [formatInlineMarkdown(escapeHtml(trimmed))],
    })
  }

  return blocks
}

async function scrollToBottom() {
  await nextTick()
  if (messagesEl.value) {
    messagesEl.value.scrollTop = messagesEl.value.scrollHeight
  }
}

watch(
  () => [
    claudeStore.isOpen.value,
    claudeStore.activeSessionId.value,
    activeSession.value?.messages.length ?? 0,
    claudeStore.isResponding.value,
  ],
  () => {
    if (claudeStore.isOpen.value) {
      void scrollToBottom()
    }
  },
)

function handleCreateForCurrentPage() {
  claudeStore.createSession(currentPageScope.value)
  showHistory.value = false
}

function handleSelectSession(sessionId: string) {
  claudeStore.selectSession(sessionId)
  showHistory.value = false
}

function handleJumpToOriginalScope() {
  const targetRoute = activeScope.value.routePath
  if (!targetRoute) return
  router.push(targetRoute)
}

function handleCitationClick(targetRoute: string) {
  router.push(targetRoute)
  claudeStore.closeDrawer()
}

async function handleSend(preset?: string) {
  const text = (preset ?? draft.value).trim()
  if (!text || claudeStore.isResponding.value) return
  if (!preset) {
    draft.value = ''
  }
  await claudeStore.sendMessage(text)
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault()
    void handleSend()
  }
}
</script>

<template>
  <Sheet
    :open="claudeStore.isOpen.value"
    side="right"
    size="xl"
    body-class="flex flex-col p-0 overflow-hidden"
    @update:open="(val) => (val ? claudeStore.openDrawer() : claudeStore.closeDrawer())"
  >
    <template #header>
      <div class="space-y-1.5 pr-1">
        <div class="flex flex-wrap items-center gap-2">
          <span
            :class="
              isLooseleaf
                ? 'll-ink-shadow-sm inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-[4px] border-[1.5px] border-[var(--ll-border-strong)] bg-[var(--ll-marker-soft)] text-[var(--ll-marker)]'
                : 'inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-md border border-border bg-secondary text-foreground'
            "
            aria-hidden="true"
          >
            <Sparkles class="h-3 w-3" />
          </span>
          <h2 class="font-hand text-[16px] font-semibold leading-none text-ink">
            Claude 排查
          </h2>
          <InkBadge status="accent" label="只读" size="xs" />
        </div>
        <p class="flex items-center gap-1 text-[11px] text-ink-muted">
          <Lock class="h-3 w-3 shrink-0" aria-hidden="true" />
          <span>当前上下文：{{ shortScopeTag(activeScope) }}</span>
        </p>
      </div>
    </template>

    <template #headerExtra>
      <div v-if="isPluginEnabled" class="flex items-center gap-1.5">
        <Button
          variant="outline"
          size="xs"
          :class="showArchNote ? 'border-[var(--ll-marker)] text-[var(--ll-marker)]' : ''"
          @click="toggleArchNote()"
        >
          <BookOpen class="h-3 w-3" />
          <span>笔记</span>
        </Button>
        <Button
          variant="outline"
          size="xs"
          :class="showHistory ? 'border-[var(--ll-marker)] text-[var(--ll-marker)]' : ''"
          @click="showHistory = !showHistory"
        >
          <History class="h-3 w-3" />
          <span>历史</span>
          <span class="font-mono-num text-[10px]">({{ claudeStore.sortedSessions.value.length }})</span>
        </Button>
      </div>
    </template>

    <!-- Plugin disabled fallback -->
    <div v-if="!isPluginEnabled" class="flex-1 overflow-y-auto p-4">
      <PluginDisabledNotice
        plugin-id="claude"
        context-note="你可以随时重新启用插件继续查看保存在本地浏览器中的历史排查会话。"
      />
    </div>

    <!-- Main read-only chat workspace -->
    <template v-else>
      <!-- Bound Scope Header Strip -->
      <div
        :class="
          isLooseleaf
            ? 'shrink-0 border-b-[1.5px] border-[var(--ll-border)] bg-paper-2/65 px-4 py-2.5'
            : 'shrink-0 border-b border-border bg-muted/40 px-4 py-2.5'
        "
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex min-w-0 flex-wrap items-center gap-1.5">
            <span
              :class="
                isLooseleaf
                  ? 'll-marker-highlight ll-ink-shadow-sm inline-flex max-w-full items-center gap-1.5 rounded-[5px] border-[1.5px] border-[var(--ll-border-strong)] px-2 py-0.5 text-xs font-semibold text-ink'
                  : 'inline-flex max-w-full items-center gap-1.5 rounded-md border border-border bg-card px-2 py-0.5 text-xs font-medium text-foreground shadow-xs'
              "
            >
              <component
                :is="scopeIcon(activeScope.type)"
                class="h-3.5 w-3.5 shrink-0 text-ink"
                aria-hidden="true"
              />
              <span class="truncate">{{ scopeBadgeText(activeScope) }}</span>
            </span>
            <span
              v-if="activeScope.sublabel"
              class="truncate text-[11px] text-ink-muted"
            >
              {{ activeScope.sublabel }}
            </span>
          </div>

          <Button
            variant="outline"
            size="xs"
            @click="handleCreateForCurrentPage"
          >
            <MessageSquarePlus class="h-3 w-3" />
            以当前页新建会话
          </Button>
        </div>

        <div
          v-if="isScopeMismatched"
          class="mt-2 flex flex-col gap-2 rounded-md border border-dashed border-[var(--ll-warn-border)] bg-status-warn-bg px-2.5 py-2 text-[11px] text-status-warn sm:flex-row sm:items-center sm:justify-between"
        >
          <span class="min-w-0">
            会话上下文为 <code class="font-mono-num rounded border border-border bg-card/85 px-1 text-ink">{{ shortScopeTag(activeScope) }}</code>，当前页为「{{ shortScopeTag(currentPageScope) }}」
          </span>
          <div class="flex shrink-0 items-center gap-1.5">
            <Button
              v-if="activeScope.routePath"
              variant="outline"
              size="xs"
              class="bg-surface"
              @click="handleJumpToOriginalScope"
            >
              <ArrowUpRight class="h-3 w-3" />
              回到原页
            </Button>
            <Button
              variant="default"
              size="xs"
              @click="handleCreateForCurrentPage"
            >
              新建当前页会话
            </Button>
          </div>
        </div>
      </div>

      <!-- Collapsible Architecture Note -->
      <div
        v-if="showArchNote"
        :class="
          isLooseleaf
            ? 'shrink-0 border-b-[1.5px] border-[var(--ll-border)] bg-paper/95 px-4 py-2.5'
            : 'shrink-0 border-b border-border bg-muted/25 px-4 py-2.5'
        "
      >
        <div class="mb-1.5 flex items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <BookOpen class="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden="true" />
            <span class="font-hand text-xs font-semibold text-ink">
              接入笔记 · 最佳组合建议
            </span>
          </div>
          <button
            type="button"
            class="inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded text-ink-muted transition-colors hover:bg-accent hover:text-ink"
            title="收起笔记"
            aria-label="收起笔记"
            @click="toggleArchNote(false)"
          >
            <X class="h-3 w-3" />
          </button>
        </div>

        <div
          :class="
            isLooseleaf
              ? 'space-y-1.5 rounded-[5px] border border-dashed border-[var(--ll-border)] bg-surface px-2.5 py-2 text-[11px] leading-relaxed text-ink-2'
              : 'space-y-1.5 rounded-md border border-border bg-card px-2.5 py-2 text-[11px] leading-relaxed text-ink-2'
          "
        >
          <p class="font-medium text-ink">
            方案 1 为主 + 方案 2 做按需开关（都跑在 Docker Compose 控制面里）：
          </p>
          <ul class="list-disc space-y-1 pl-4">
            <li>
              日常 90% 的调试和修复（查日志、查状态、重启/更新 Docker、改 systemd/Nginx/Compose）全部走
              <code class="font-mono-num rounded border border-border bg-secondary px-1 py-[1px] text-[10px] text-ink">ohpd MCP</code>
              工具层——既给足权限自动跑，又有自动备份、回滚和完整审计；
            </li>
            <li>
              遇到特别刁钻的问题，再由你在面板里临时给某台机器开启受控调试命令权限（记入审计），查完随时关闸。
            </li>
          </ul>
          <p class="text-ink-muted">
            这样既实现了「高集成 + 真权限调试」，又不会因为给 AI 开权限就把服务器交出去裸奔。
          </p>
        </div>
      </div>

      <!-- Collapsible Session History Drawer -->
      <div
        v-if="showHistory"
        :class="
          isLooseleaf
            ? 'shrink-0 border-b-[1.5px] border-[var(--ll-border)] bg-paper/92 px-4 py-2.5'
            : 'shrink-0 border-b border-border bg-muted/25 px-4 py-2.5'
        "
      >
        <div class="mb-2 flex items-center justify-between gap-2">
          <span class="font-hand text-xs font-semibold text-ink">
            历史会话
          </span>
          <span class="font-mono-num text-[10px] text-ink-muted">
            {{ claudeStore.sortedSessions.value.length }} 条
          </span>
        </div>

        <div class="max-h-48 space-y-1.5 overflow-y-auto pr-0.5">
          <div
            v-for="sess in claudeStore.sortedSessions.value"
            :key="sess.id"
            role="button"
            tabindex="0"
            class="group flex cursor-pointer items-center justify-between gap-2 border px-2.5 py-1.5 text-left transition-all"
            :class="
              isLooseleaf
                ? [
                    'rounded-[5px]',
                    sess.id === claudeStore.activeSessionId.value
                      ? 'll-marker-highlight ll-ink-shadow-sm border-[1.5px] border-[var(--ll-border-strong)] text-ink'
                      : 'border-ink-border-subtle bg-surface hover:border-[var(--ll-border)] hover:bg-surface-hover',
                  ]
                : [
                    'rounded-md',
                    sess.id === claudeStore.activeSessionId.value
                      ? 'border-ring/50 bg-accent text-accent-foreground shadow-xs'
                      : 'border-border bg-card hover:bg-accent/50',
                  ]
            "
            @click="handleSelectSession(sess.id)"
            @keydown.enter="handleSelectSession(sess.id)"
          >
            <div class="min-w-0 flex-1 space-y-0.5">
              <div class="flex items-center gap-1.5">
                <component
                  :is="scopeIcon(sess.scope.type)"
                  class="h-3 w-3 shrink-0 text-ink-muted"
                  aria-hidden="true"
                />
                <span class="truncate text-xs font-medium text-ink">
                  {{ sess.title }}
                </span>
              </div>
              <div class="flex flex-wrap items-center gap-1.5 text-[10px] text-ink-muted">
                <Badge variant="outline" size="xs" mono class="h-4 px-1 text-[10px]">
                  {{ shortScopeTag(sess.scope) }}
                </Badge>
                <span class="font-mono-num">{{ sess.messages.length }} 条消息</span>
                <span>·</span>
                <span class="font-mono-num">{{ formatTimeShort(sess.updatedAt) }}</span>
              </div>
            </div>

            <button
              type="button"
              class="inline-flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded text-ink-faint opacity-70 transition-colors hover:bg-status-danger-bg hover:text-status-danger group-hover:opacity-100"
              title="删除该会话"
              aria-label="删除该会话"
              @click.stop="claudeStore.deleteSession(sess.id)"
            >
              <Trash2 class="h-3 w-3" />
            </button>
          </div>
        </div>
      </div>

      <!-- Message Thread -->
      <div
        ref="messagesEl"
        class="ll-paper-canvas min-h-0 flex-1 space-y-3 overflow-y-auto px-4 py-3"
      >
        <!-- Empty state -->
        <div
          v-if="!activeSession || activeSession.messages.length === 0"
          :class="
            isLooseleaf
              ? 'll-ink-shadow space-y-3 rounded-[var(--ll-radius)] border-[1.5px] border-dashed border-[var(--ll-border)] bg-surface p-3.5'
              : 'space-y-3 rounded-lg border border-dashed border-border bg-card p-3.5 shadow-xs'
          "
        >
          <div class="space-y-1">
            <p class="font-hand text-[14px] font-semibold text-ink">
              已就绪：针对「{{ shortScopeTag(activeScope) }}」进行只读上下文排查
            </p>
            <p class="text-[11px] leading-relaxed text-ink-muted">
              我可读取当前范围关联的探针指标、去重磁盘挂载、容器/systemd 日志与域名链路并给出直达定位链接；如要求执行重启、删文件或改防火墙，将自动触发只读拦截。
            </p>
          </div>
          <InkDivider seed="claude-empty-div" label="推荐排查提问" />
          <div class="flex flex-col gap-1.5">
            <button
              v-for="prompt in suggestedPrompts"
              :key="prompt"
              type="button"
              :class="
                isLooseleaf
                  ? 'll-ink-shadow-sm ll-ink-press flex cursor-pointer items-center justify-between gap-2 rounded-[5px] border border-[var(--ll-border)] bg-paper/80 px-2.5 py-2 text-left text-xs text-ink-2 hover:border-[var(--ll-marker-border)] hover:bg-surface-hover hover:text-ink'
                  : 'flex cursor-pointer items-center justify-between gap-2 rounded-md border border-border bg-muted/40 px-2.5 py-2 text-left text-xs text-ink-2 transition-colors hover:bg-accent hover:text-foreground'
              "
              @click="handleSend(prompt)"
            >
              <span>{{ prompt }}</span>
              <ArrowUpRight class="h-3.5 w-3.5 shrink-0 text-ink-muted" />
            </button>
          </div>
        </div>

        <!-- Messages -->
        <template v-else>
          <article
            v-for="msg in activeSession.messages"
            :key="msg.id"
            class="flex flex-col gap-1"
            :class="msg.role === 'user' ? 'items-end' : 'items-start'"
          >
            <div class="flex items-center gap-1.5 px-0.5 text-[10px] text-ink-muted">
              <span class="font-hand text-[11px] font-semibold text-ink-2">
                {{ msg.role === 'user' ? '我' : 'Claude 只读助手' }}
              </span>
              <span class="font-mono-num">{{ formatTimeShort(msg.createdAt) }}</span>
            </div>

            <!-- User bubble -->
            <div
              v-if="msg.role === 'user'"
              :class="
                isLooseleaf
                  ? 'll-ink-shadow-sm max-w-[88%] rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2 px-3 py-2 text-xs leading-relaxed text-ink'
                  : 'max-w-[88%] rounded-lg bg-primary px-3 py-2 text-xs leading-relaxed text-primary-foreground shadow-xs'
              "
            >
              {{ msg.content }}
            </div>

            <!-- Assistant note -->
            <div
              v-else
              :class="[
                isLooseleaf
                  ? 'll-surface-paper ll-ink-shadow w-full rounded-[var(--ll-radius)] border-[1.5px] px-3 py-2.5 text-xs leading-relaxed text-ink-2'
                  : 'w-full rounded-lg border bg-card px-3 py-2.5 text-xs leading-relaxed text-ink-2 shadow-xs',
                msg.readOnlyGuardTriggered
                  ? isLooseleaf
                    ? 'border-[var(--ll-danger-border)] border-l-[4px] border-l-[var(--ll-danger-bar)]'
                    : 'border-[var(--ll-danger-border)] border-l-[3px] border-l-[var(--ll-danger-bar)]'
                  : isLooseleaf
                    ? 'border-[var(--ll-border)] border-l-[3.5px] border-l-[var(--ll-marker)]'
                    : 'border-border',
              ]"
            >
              <!-- Read-only guard alert box -->
              <div
                v-if="msg.readOnlyGuardTriggered"
                :class="
                  isLooseleaf
                    ? 'll-ink-shadow-sm mb-2.5 flex items-center gap-1.5 rounded-[5px] border-[1.5px] border-dashed border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-1.5 text-[11px] font-semibold text-status-danger'
                    : 'mb-2.5 flex items-center gap-1.5 rounded-md border border-dashed border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-1.5 text-[11px] font-medium text-status-danger'
                "
              >
                <ShieldBan class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                <span>只读安全护栏已拦截 · 未执行任何写操作或命令（已记入审计日志）</span>
              </div>

              <!-- Structured body -->
              <div class="space-y-1.5">
                <template
                  v-for="(block, idx) in parseMessageBlocks(msg.content)"
                  :key="idx"
                >
                  <ul
                    v-if="block.type === 'list'"
                    class="list-disc space-y-1 pl-4"
                  >
                    <li
                      v-for="(line, lIdx) in block.lines"
                      :key="lIdx"
                      v-html="line"
                    />
                  </ul>

                  <blockquote
                    v-else-if="block.type === 'quote'"
                    class="font-mono-num space-y-0.5 rounded-md border border-border border-l-2 border-l-[var(--ll-border-strong)] bg-muted/60 px-2.5 py-1.5 text-[11px] text-ink-2"
                  >
                    <div
                      v-for="(line, lIdx) in block.lines"
                      :key="lIdx"
                      class="break-all"
                      v-html="line"
                    />
                  </blockquote>

                  <p
                    v-else
                    v-for="(line, lIdx) in block.lines"
                    :key="lIdx"
                    v-html="line"
                  />
                </template>
              </div>

              <!-- Clickable Citations -->
              <div
                v-if="msg.citations && msg.citations.length > 0"
                class="mt-2.5 flex flex-wrap items-center gap-1.5 border-t border-border pt-2"
              >
                <span class="font-hand text-[11px] text-ink-muted">直达引用：</span>
                <button
                  v-for="cite in msg.citations"
                  :key="cite.route"
                  type="button"
                  :class="
                    isLooseleaf
                      ? 'll-ink-shadow-sm ll-ink-press inline-flex cursor-pointer items-center gap-1 rounded-[4px] border border-[var(--ll-marker-border)] bg-[var(--ll-marker-soft)] px-2 py-0.5 text-[11px] font-medium text-[var(--ll-marker)] hover:bg-[var(--ll-marker)] hover:text-[var(--ll-marker-fg)]'
                      : 'inline-flex cursor-pointer items-center gap-1 rounded-md border border-border bg-secondary px-2 py-0.5 text-[11px] font-medium text-secondary-foreground transition-colors hover:bg-primary hover:text-primary-foreground'
                  "
                  @click="handleCitationClick(cite.route)"
                >
                  <span>{{ cite.label }}</span>
                  <ArrowUpRight class="h-3 w-3 shrink-0" />
                </button>
              </div>
            </div>
          </article>

          <!-- Responding indicator -->
          <div
            v-if="claudeStore.isResponding.value"
            :class="
              isLooseleaf
                ? 'll-ink-shadow-sm flex items-center gap-2 rounded-[var(--ll-radius)] border-[1.5px] border-dashed border-[var(--ll-border)] bg-surface px-3 py-2 text-xs text-ink-muted'
                : 'flex items-center gap-2 rounded-lg border border-dashed border-border bg-card px-3 py-2 text-xs text-muted-foreground'
            "
          >
            <span class="inline-block h-1.5 w-1.5 animate-pulse rounded-full bg-[var(--ll-marker)]" />
            <span>正在主控 ohpd 侧汇总只读探针与链路上下文…</span>
          </div>
        </template>
      </div>

      <!-- Quick Suggestions + Composer Footer -->
      <div
        :class="
          isLooseleaf
            ? 'shrink-0 space-y-2 border-t-[1.5px] border-[var(--ll-border)] bg-paper-2/80 px-4 py-2.5'
            : 'shrink-0 space-y-2 border-t border-border bg-muted/35 px-4 py-2.5'
        "
      >
        <!-- Quick prompt pills when session already has messages -->
        <div
          v-if="activeSession && activeSession.messages.length > 0"
          class="flex flex-wrap items-center gap-1.5"
        >
          <button
            v-for="prompt in suggestedPrompts"
            :key="prompt"
            type="button"
            :class="
              isLooseleaf
                ? 'll-ink-shadow-sm ll-ink-press cursor-pointer rounded-[4px] border border-[var(--ll-border)] bg-surface px-2 py-1 text-left text-[11px] leading-snug text-ink-2 hover:border-[var(--ll-marker-border)] hover:text-ink'
                : 'cursor-pointer rounded-md border border-border bg-card px-2 py-1 text-left text-[11px] leading-snug text-muted-foreground transition-colors hover:bg-accent hover:text-foreground'
            "
            :disabled="claudeStore.isResponding.value"
            @click="handleSend(prompt)"
          >
            {{ prompt }}
          </button>
        </div>

        <form class="flex items-end gap-2" @submit.prevent="handleSend()">
          <textarea
            v-model="draft"
            rows="2"
            placeholder="基于当前绑定范围输入只读排查问题（Enter 发送，Shift+Enter 换行）…"
            :class="
              isLooseleaf
                ? 'll-ink-shadow-sm min-h-[52px] max-h-28 flex-1 resize-none rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-surface px-2.5 py-2 text-xs leading-relaxed text-ink placeholder:text-ink-faint focus:border-[var(--ll-marker)] focus:outline-none focus:ring-2 focus:ring-[var(--ll-marker-soft)]'
                : 'min-h-[52px] max-h-28 flex-1 resize-none rounded-md border border-input bg-card px-2.5 py-2 text-xs leading-relaxed text-foreground placeholder:text-muted-foreground shadow-xs focus:border-ring focus:outline-none focus:ring-2 focus:ring-ring/20'
            "
            @keydown="handleKeydown"
          />
          <Button
            type="submit"
            variant="default"
            size="default"
            class="h-[52px] px-3"
            :disabled="!draft.trim() || claudeStore.isResponding.value"
            :loading="claudeStore.isResponding.value"
          >
            <SendHorizontal v-if="!claudeStore.isResponding.value" class="h-3.5 w-3.5" />
            <span>发送</span>
          </Button>
        </form>
      </div>
    </template>
  </Sheet>
</template>
