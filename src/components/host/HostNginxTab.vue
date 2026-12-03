<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  ChevronDown,
  ChevronRight,
  Code2,
  ExternalLink,
  Globe,
  RefreshCw,
  ShieldAlert,
  Sparkles,
} from 'lucide-vue-next'
import type { CollectorState, NginxSite, ServerNode } from '@/types/domain'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import CollectorStatusNotice from './CollectorStatusNotice.vue'
import { focusFrameClass } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  sites: NginxSite[]
  collectorState?: CollectorState
  focusId: string | null
}>()

const isCollectorDegraded = computed(
  () => Boolean(props.collectorState && props.collectorState.status !== 'ok'),
)

const router = useRouter()
const opsStore = useOpsStore()
const claudeStore = useClaudeStore()
const expandedIds = ref<Set<string>>(new Set())

function diagnoseSite(site: NginxSite) {
  claudeStore.askWithScope(
    {
      type: 'host',
      targetId: props.host.id,
      label: props.host.name,
      sublabel: `Nginx · ${site.name}`,
      routePath: `/hosts/${props.host.id}?tab=nginx&focus=${encodeURIComponent(site.id)}`,
    },
    `请排查主机「${props.host.name}」(${props.host.id}) 上的 Nginx 站点 ${site.name}（状态：${site.status}，上游/根目录：${site.rootOrUpstream || '—'}，HTTP 检查：${site.httpCheckCode ?? '未探测'}，配置路径：${site.configPath || '—'}）。请检查 Nginx 配置测试结果与上游连通情况并给出建议。`,
  )
}

watch(
  () => props.focusId,
  (id) => {
    if (!id) return
    const target = props.sites.find((s) => s.id === id || s.name === id)
    if (target) {
      const next = new Set(expandedIds.value)
      next.add(target.id)
      expandedIds.value = next
    }
  },
  { immediate: true },
)

function toggleExpand(siteId: string) {
  const next = new Set(expandedIds.value)
  if (next.has(siteId)) next.delete(siteId)
  else next.add(siteId)
  expandedIds.value = next
}

function siteBadgeStatus(site: NginxSite) {
  if (site.status === 'stopped') return 'muted'
  if (site.status === 'error') return 'danger'
  if (site.status === 'warn') return 'warn'
  return 'ok'
}

function siteStatusLabel(site: NginxSite): string {
  if (site.status === 'stopped') return '已停用'
  if (site.status === 'error') return '站点异常'
  if (site.status === 'warn') return '需关注'
  return '运行中'
}

function tlsVariant(daysLeft: number | null | undefined) {
  if (daysLeft === null || daysLeft === undefined) return 'muted'
  if (daysLeft <= 7) return 'danger'
  if (daysLeft <= 14) return 'warn'
  return 'ok'
}

function formatTlsDays(daysLeft: number | null | undefined): string {
  if (daysLeft === null || daysLeft === undefined) return '未读取'
  if (daysLeft < 0) return `已过期 ${Math.abs(daysLeft)} 天`
  if (daysLeft >= 3650) return '>10年'
  if (daysLeft > 365) return `${(daysLeft / 365).toFixed(1)} 年`
  return `${daysLeft} 天`
}

function httpVariant(code: number | null | undefined) {
  if (code === null || code === undefined) return 'muted'
  if (code >= 500) return 'danger'
  if (code >= 400) return 'warn'
  return 'ok'
}

function reloadAllNginx() {
  opsStore.requestReloadNginx(props.host.id)
}

function goDomainEndpoint(endpointId: string) {
  router.push({ path: '/domains', query: { endpoint: endpointId } })
}

function goService(serviceId: string) {
  router.push({ path: '/services', query: { service: serviceId } })
}

function endpointLabel(endpointId: string): string {
  return opsStore.endpointById(endpointId)?.fqdn ?? endpointId
}

function serviceLabel(serviceId: string | undefined): string {
  if (!serviceId) return ''
  return opsStore.serviceById(serviceId)?.name ?? serviceId
}
</script>

<template>
  <div class="space-y-3">
    <!-- 顶部栏（保留单一全局重载按钮，移除重复的每行重载按钮） -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex items-center gap-1.5 text-xs">
        <Globe class="h-4 w-4 text-marker" />
        <span class="font-hand text-[14.5px] font-semibold text-ink">网站与 Nginx 反向代理站点</span>
        <Badge variant="secondary" size="xs" mono>
          {{ sites.length }} 站点
        </Badge>
      </div>

      <Button
        v-if="sites.length > 0"
        size="xs"
        variant="outline"
        @click="reloadAllNginx"
      >
        <RefreshCw class="h-3 w-3" />
        校验并重载本机 Nginx
      </Button>
    </div>

    <CollectorStatusNotice
      v-if="isCollectorDegraded"
      :state="collectorState"
      label="Nginx 站点"
    />

    <InkCard
      v-if="sites.length === 0 && !isCollectorDegraded"
      :seed="`nginx-empty-${host.id}`"
      padding="md"
    >
      <p class="font-hand text-sm font-semibold text-ink-2">
        当前主机未配置 Nginx 站点（非 Web 边缘接入节点）
      </p>
    </InkCard>

    <!-- 高密度紧凑站点表（点击行展开完整配置路径与配置片段） -->
    <InkCard
      v-else-if="sites.length > 0"
      :seed="`nginx-table-${host.id}`"
      density="crisp"
      padding="none"
    >
      <div class="overflow-x-auto">
        <table class="w-full min-w-[720px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
              <th class="py-2 pl-3 pr-2 font-medium">站点 / 域名</th>
              <th class="py-2 px-2 font-medium">状态</th>
              <th class="py-2 px-2 font-medium">监听端口</th>
              <th class="py-2 px-2 font-medium">上游 / 根目录</th>
              <th class="py-2 px-2 font-medium">TLS 证书</th>
              <th class="py-2 pl-2 pr-3 text-right font-medium">HTTP 检查</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
            <template v-for="site in sites" :key="site.id">
              <tr
                :data-focus-id="site.id"
                class="cursor-pointer transition-colors hover:bg-surface-hover"
                :class="[
                  site.status === 'stopped' ? 'opacity-70' : '',
                  focusFrameClass(focusId === site.id || focusId === site.name),
                ]"
                @click="toggleExpand(site.id)"
              >
                <td class="py-2 pl-3 pr-2">
                  <div class="flex items-start gap-1.5">
                    <span class="mt-0.5 text-ink-faint">
                      <ChevronDown v-if="expandedIds.has(site.id)" class="h-3.5 w-3.5" />
                      <ChevronRight v-else class="h-3.5 w-3.5" />
                    </span>
                    <div class="min-w-0">
                      <div class="font-mono-num font-semibold text-ink">
                        {{ site.name }}
                      </div>
                      <div
                        v-if="site.serverNames.length > 0 && site.serverNames.join(', ') !== site.name"
                        class="max-w-[240px] truncate font-mono-num text-[11px] text-ink-muted"
                        :title="site.serverNames.join(', ')"
                      >
                        {{ site.serverNames.join(', ') }}
                      </div>
                    </div>
                  </div>
                </td>

                <td class="whitespace-nowrap py-2 px-2">
                  <InkBadge
                    :status="siteBadgeStatus(site)"
                    :label="siteStatusLabel(site)"
                    size="xs"
                  />
                </td>

                <td class="whitespace-nowrap py-2 px-2 font-mono-num text-[11px] text-ink-2">
                  {{ site.listenPorts.length > 0 ? site.listenPorts.join(' / ') : '—' }}
                </td>

                <td class="py-2 px-2">
                  <span
                    class="block max-w-[240px] truncate font-mono-num text-[11px] text-ink-2"
                    :title="site.rootOrUpstream"
                  >
                    {{ site.rootOrUpstream || '—' }}
                  </span>
                </td>

                <td class="whitespace-nowrap py-2 px-2">
                  <Badge
                    v-if="site.tlsCertDomain || (site.tlsDaysLeft !== null && site.tlsDaysLeft !== undefined)"
                    :variant="tlsVariant(site.tlsDaysLeft)"
                    size="xs"
                    mono
                    :title="
                      site.tlsDaysLeft !== null && site.tlsDaysLeft !== undefined
                        ? `${site.tlsCertDomain ? `${site.tlsCertDomain} · ` : ''}剩余 ${site.tlsDaysLeft} 天`
                        : site.tlsCertDomain
                    "
                  >
                    <ShieldAlert
                      v-if="site.tlsDaysLeft !== null && site.tlsDaysLeft !== undefined && site.tlsDaysLeft <= 14"
                      class="h-3 w-3"
                    />
                    {{ formatTlsDays(site.tlsDaysLeft) }}
                  </Badge>
                  <span v-else class="text-[11px] text-ink-faint">无 TLS</span>
                </td>

                <td class="whitespace-nowrap py-2 pl-2 pr-3 text-right">
                  <div class="inline-flex items-center justify-end gap-1.5">
                    <Badge
                      v-if="site.httpCheckCode !== null && site.httpCheckCode !== undefined"
                      :variant="httpVariant(site.httpCheckCode)"
                      size="xs"
                      mono
                    >
                      HTTP {{ site.httpCheckCode }}
                    </Badge>
                    <span v-else class="text-[11px] text-ink-faint">未探测</span>
                    <Button
                      v-if="site.status === 'error' || site.status === 'warn'"
                      size="xs"
                      variant="ghost"
                      class="h-6 px-1.5 text-[11px] text-marker hover:bg-marker/10 hover:text-marker"
                      :title="`让 Claude AI 排查站点 ${site.name}`"
                      aria-label="AI 诊断站点"
                      @click.stop="diagnoseSite(site)"
                    >
                      <Sparkles class="h-3 w-3" />
                    </Button>
                  </div>
                </td>
              </tr>

              <!-- 展开的配置详情行 -->
              <tr v-if="expandedIds.has(site.id)" class="bg-muted/20">
                <td colspan="6" class="px-4 py-2.5">
                  <div class="space-y-2 text-[11px]">
                    <div class="flex flex-wrap items-center justify-between gap-2">
                      <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-ink-2">
                        <span v-if="site.configPath" class="inline-flex items-center gap-1">
                          <Code2 class="h-3.5 w-3.5 text-ink-muted" />
                          配置文件：<code class="font-mono-num text-ink">{{ site.configPath }}</code>
                        </span>
                        <span v-if="site.tlsCertDomain">
                          证书主体：<code class="font-mono-num text-ink">{{ site.tlsCertDomain }}</code>
                        </span>
                        <span v-if="site.serverNames.length > 0">
                          全部域名：<code class="font-mono-num text-ink">{{ site.serverNames.join(', ') }}</code>
                        </span>
                      </div>

                      <div class="flex flex-wrap items-center gap-1.5">
                        <Button
                          size="xs"
                          variant="outline"
                          class="h-6 px-2 text-[11px]"
                          @click="diagnoseSite(site)"
                        >
                          <Sparkles class="h-3 w-3 text-marker" />
                          <span>AI 诊断</span>
                        </Button>
                        <Button
                          v-for="epId in site.linkedEndpointIds"
                          :key="epId"
                          size="xs"
                          variant="secondary"
                          class="h-6 px-2 text-[11px]"
                          @click="goDomainEndpoint(epId)"
                        >
                          域名资产 · {{ endpointLabel(epId) }}
                          <ExternalLink class="h-3 w-3" />
                        </Button>
                        <Button
                          v-if="site.linkedServiceId"
                          size="xs"
                          variant="ghost"
                          class="h-6 px-2 text-[11px] text-marker"
                          @click="goService(site.linkedServiceId)"
                        >
                          服务总览 · {{ serviceLabel(site.linkedServiceId) }}
                          <ExternalLink class="h-3 w-3" />
                        </Button>
                      </div>
                    </div>

                    <div class="rounded-md border border-border bg-paper p-2.5">
                      <div class="mb-1 flex items-center justify-between text-[10.5px] text-ink-muted">
                        <span class="font-mono-num">
                          {{ site.configPath || site.name }}
                        </span>
                        <span>只读配置片段</span>
                      </div>
                      <pre
                        v-if="site.configExcerpt"
                        class="max-h-64 overflow-auto whitespace-pre-wrap break-all font-mono-num text-[11px] leading-relaxed text-ink"
                      >{{ site.configExcerpt }}</pre>
                      <p v-else class="text-xs text-ink-muted">暂无配置片段。</p>
                    </div>
                  </div>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
    </InkCard>
  </div>
</template>
