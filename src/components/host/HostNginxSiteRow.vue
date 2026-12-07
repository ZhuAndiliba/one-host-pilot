<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ChevronRight, Code2, ExternalLink, ShieldAlert, ShieldCheck, Sparkles } from 'lucide-vue-next'
import { InkBadge } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type { NginxSite, ServerNode } from '@/types/domain'
import { focusFrameClass } from './hostFormat'

const props = defineProps<{ host: ServerNode; site: NginxSite; focusId: string | null }>()
const router = useRouter()
const opsStore = useOpsStore()
const claudeStore = useClaudeStore()
const pluginStore = usePluginStore()
const isCertificatesEnabled = computed(() => pluginStore.isEnabled('certificates'))
const infoId = useId()
const expanded = ref(false)

function bindManagedCertificate() {
  const query: Record<string, string> = {
    action: 'bind_target',
    targetType: 'managed_host_file',
    hostId: props.host.id,
    hostName: props.host.name,
    siteName: props.site.name,
    domain: props.site.serverNames[0] || props.site.name,
  }
  if (props.site.sslCertificatePath) {
    query.sslCertificatePath = props.site.sslCertificatePath
  }
  if (props.site.sslCertificateKeyPath) {
    query.sslCertificateKeyPath = props.site.sslCertificateKeyPath
  }
  void router.push({ path: '/certificates', query })
}

watch(() => props.focusId, (id) => {
  if (id && (id === props.site.id || id === props.site.name)) expanded.value = true
}, { immediate: true })

function diagnoseSite() {
  const { site, host } = props
  claudeStore.askWithScope(
    {
      type: 'host',
      targetId: host.id,
      label: host.name,
      sublabel: `Nginx · ${site.name}`,
      routePath: `/hosts/${host.id}?tab=nginx&focus=${encodeURIComponent(site.id)}`,
    },
    `请排查主机「${host.name}」(${host.id}) 上的 Nginx 站点 ${site.name}（状态：${site.status}，上游/根目录：${site.rootOrUpstream || '—'}，HTTP 检查：${site.httpCheckCode ?? '未探测'}，配置路径：${site.configPath || '—'}）。请检查 Nginx 配置测试结果与上游连通情况并给出建议。`,
  )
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
</script>

<template>
  <tr
    :data-focus-id="site.id"
    class="cursor-pointer hover:bg-surface-hover"
    :class="[site.status === 'stopped' ? 'opacity-70' : '', focusFrameClass(focusId === site.id || focusId === site.name)]"
    @click="expanded = !expanded"
  >
    <th scope="row" class="py-1 pl-3 pr-2 font-normal">
      <Button
        size="xs"
        variant="ghost"
        class="-ml-2 h-auto min-h-7 max-w-full justify-start py-0.5 text-left whitespace-normal"
        :aria-expanded="expanded"
        :aria-controls="expanded ? infoId : undefined"
        @click.stop="expanded = !expanded"
      >
        <ChevronRight class="size-3.5 shrink-0" :class="{ 'rotate-90': expanded }" aria-hidden="true" />
        <span class="min-w-0 wrap-anywhere">
          <span class="block font-mono-num text-xs font-semibold text-ink">{{ site.name }}</span>
          <span
            v-if="site.serverNames.length > 0 && site.serverNames.join(', ') !== site.name"
            class="block max-w-[200px] truncate font-mono-num text-ink-muted"
            :title="site.serverNames.join(', ')"
          >{{ site.serverNames.join(', ') }}</span>
        </span>
        <span class="sr-only">Nginx 站点详情</span>
      </Button>
    </th>
    <td class="px-2 py-1.5 whitespace-nowrap"><Badge size="xs" variant="outline">Nginx</Badge></td>
    <td class="px-2 py-1.5 whitespace-nowrap">
      <InkBadge :status="siteBadgeStatus(site)" :label="siteStatusLabel(site)" size="xs" />
    </td>
    <td class="px-2 py-1.5 font-mono-num text-[11px] text-ink-2 whitespace-nowrap">
      {{ site.listenPorts.length > 0 ? site.listenPorts.join(' / ') : '—' }}
    </td>
    <td class="px-2 py-1.5">
      <span class="block max-w-[240px] truncate font-mono-num text-[11px] text-ink-2" :title="site.rootOrUpstream">
        {{ site.rootOrUpstream || '—' }}
      </span>
    </td>
    <td class="px-2 py-1.5 whitespace-nowrap">
      <div class="inline-flex items-center gap-1.5">
        <Badge
          v-if="site.tlsCertDomain || (site.tlsDaysLeft !== null && site.tlsDaysLeft !== undefined)"
          :variant="tlsVariant(site.tlsDaysLeft)"
          size="xs"
          mono
          :title="site.tlsCertDomain || undefined"
        >
          <ShieldAlert v-if="site.tlsDaysLeft != null && site.tlsDaysLeft <= 14" class="size-3" aria-hidden="true" />
          {{ formatTlsDays(site.tlsDaysLeft) }}
        </Badge>
        <span v-else class="text-[11px] text-ink-faint">无 TLS</span>
        <Button
          v-if="isCertificatesEnabled"
          size="xs"
          variant="ghost"
          class="h-6 px-1.5 text-[11px] text-ink-muted hover:text-ink"
          :title="`为 Nginx 站点 ${site.name} 绑定托管证书`"
          @click.stop="bindManagedCertificate"
        >
          <ShieldCheck class="size-3 text-marker" aria-hidden="true" />
          <span class="hidden xl:inline">绑定证书</span>
        </Button>
      </div>
    </td>
    <td class="py-1.5 pl-2 pr-3 text-right whitespace-nowrap">
      <div class="inline-flex items-center justify-end gap-1.5">
        <Badge v-if="site.httpCheckCode != null" :variant="httpVariant(site.httpCheckCode)" size="xs" mono>HTTP {{ site.httpCheckCode }}</Badge>
        <span v-else class="text-[11px] text-ink-faint">未探测</span>
        <Button
          v-if="site.status === 'error' || site.status === 'warn'"
          size="xs"
          variant="ghost"
          :title="`让 Claude AI 排查站点 ${site.name}`"
          aria-label="AI 诊断站点"
          @click.stop="diagnoseSite"
        >
          <Sparkles class="size-3 text-marker" aria-hidden="true" />
        </Button>
      </div>
    </td>
  </tr>
  <tr v-if="expanded" :id="infoId" class="bg-muted/20">
    <td colspan="7" class="px-4 py-2.5">
      <div class="flex flex-col gap-2 text-[11px]">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-ink-2">
            <span v-if="site.configPath" class="inline-flex items-center gap-1">
              <Code2 class="size-3.5 text-ink-muted" aria-hidden="true" />
              配置文件：<code class="font-mono-num text-ink">{{ site.configPath }}</code>
            </span>
            <span v-if="site.tlsCertDomain">证书主体：<code class="font-mono-num text-ink">{{ site.tlsCertDomain }}</code></span>
            <span v-if="site.serverNames.length">全部域名：<code class="font-mono-num text-ink">{{ site.serverNames.join(', ') }}</code></span>
          </div>
          <div class="flex flex-wrap items-center gap-1.5">
            <Button
              v-if="isCertificatesEnabled"
              size="xs"
              variant="outline"
              @click="bindManagedCertificate"
            >
              <ShieldCheck class="size-3 text-marker" aria-hidden="true" />
              绑定托管证书
            </Button>
            <Button size="xs" @click="diagnoseSite"><Sparkles class="size-3 text-marker" aria-hidden="true" />AI 诊断</Button>
            <Button
              v-for="endpointId in site.linkedEndpointIds"
              :key="endpointId"
              size="xs"
              variant="secondary"
              @click="router.push({ path: '/domains', query: { endpoint: endpointId } })"
            >
              域名资产 · {{ opsStore.endpointById(endpointId)?.fqdn ?? endpointId }}
              <ExternalLink class="size-3" aria-hidden="true" />
            </Button>
            <Button
              v-if="site.linkedServiceId"
              size="xs"
              variant="ghost"
              @click="router.push({ path: '/services', query: { service: site.linkedServiceId } })"
            >
              服务总览 · {{ opsStore.serviceById(site.linkedServiceId)?.name ?? site.linkedServiceId }}
              <ExternalLink class="size-3" aria-hidden="true" />
            </Button>
          </div>
        </div>
        <div class="rounded-md border border-border bg-paper p-2.5">
          <div class="mb-1 flex items-center justify-between text-[10.5px] text-ink-muted">
            <span class="font-mono-num">{{ site.configPath || site.name }}</span>
            <span>只读配置片段</span>
          </div>
          <pre v-if="site.configExcerpt" class="max-h-64 overflow-auto whitespace-pre-wrap break-all font-mono-num text-[11px] leading-relaxed text-ink">{{ site.configExcerpt }}</pre>
          <p v-else class="text-xs text-ink-muted">暂无配置片段。</p>
        </div>
      </div>
    </td>
  </tr>
</template>
