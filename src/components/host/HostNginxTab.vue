<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  ChevronDown,
  ChevronRight,
  Code2,
  ExternalLink,
  Globe,
  RefreshCw,
  ShieldAlert,
} from 'lucide-vue-next'
import type { NginxSite, ServerNode } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import { focusCardWrapperClass } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  sites: NginxSite[]
  focusId: string | null
}>()

const router = useRouter()
const opsStore = useOpsStore()
const expandedIds = ref<Set<string>>(new Set())

watch(
  () => props.focusId,
  (id) => {
    if (!id) return
    if (props.sites.some((s) => s.id === id || s.name === id)) {
      const next = new Set(expandedIds.value)
      next.add(id)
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

function siteCardStatus(site: NginxSite) {
  if (site.status === 'error') return 'danger'
  if (site.status === 'warn') return 'warn'
  return 'ok'
}

function siteBadgeStatus(site: NginxSite) {
  if (site.status === 'error') return 'danger'
  if (site.status === 'warn') return 'warn'
  return 'ok'
}

function siteStatusLabel(site: NginxSite): string {
  if (site.status === 'error') return '站点异常'
  if (site.status === 'warn') return '需关注'
  return '运行正常'
}

function tlsVariant(daysLeft: number | null | undefined) {
  if (daysLeft === null || daysLeft === undefined) return 'muted'
  if (daysLeft <= 7) return 'danger'
  if (daysLeft <= 14) return 'warn'
  return 'ok'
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

function reloadSiteNginx(site: NginxSite) {
  opsStore.requestReloadNginx(props.host.id, site.id)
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
    <!-- 顶部栏 -->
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

    <InkCard v-if="sites.length === 0" :seed="`nginx-empty-${host.id}`" padding="md">
      <p class="font-hand text-sm font-semibold text-ink-2">
        当前主机未配置 Nginx 站点（非 Web 边缘接入节点）
      </p>
    </InkCard>

    <div v-else class="space-y-2.5">
      <div
        v-for="site in sites"
        :key="site.id"
        :data-focus-id="site.id"
        class="rounded-[var(--ll-radius)]"
        :class="focusCardWrapperClass(focusId === site.id || focusId === site.name)"
      >
        <InkCard
          :seed="`nginx-${host.id}-${site.id}`"
          :status="siteCardStatus(site)"
          :selected="focusId === site.id || focusId === site.name"
          status-position="left"
          padding="sm"
        >
          <div class="space-y-2.5">
            <!-- 站点主信息 -->
            <div class="flex flex-wrap items-start justify-between gap-2">
              <div class="flex min-w-0 flex-1 items-start gap-2">
                <button
                  type="button"
                  class="mt-0.5 inline-flex h-5 w-5 shrink-0 cursor-pointer items-center justify-center rounded-[4px] border border-[var(--ll-border-subtle)] bg-paper text-ink-muted transition-colors hover:bg-surface-hover hover:text-ink"
                  :aria-expanded="expandedIds.has(site.id)"
                  @click="toggleExpand(site.id)"
                >
                  <ChevronDown v-if="expandedIds.has(site.id)" class="h-3.5 w-3.5" />
                  <ChevronRight v-else class="h-3.5 w-3.5" />
                </button>

                <div class="min-w-0 flex-1 space-y-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="font-mono-num text-[13px] font-semibold text-ink">
                      {{ site.name }}
                    </span>
                    <InkBadge
                      :status="siteBadgeStatus(site)"
                      :label="siteStatusLabel(site)"
                      size="xs"
                    />
                    <Badge :variant="httpVariant(site.httpCheckCode)" size="xs" mono>
                      HTTP {{ site.httpCheckCode ?? '缺测/超时' }}
                    </Badge>
                    <Badge
                      v-if="site.tlsCertDomain"
                      :variant="tlsVariant(site.tlsDaysLeft)"
                      size="xs"
                      mono
                    >
                      <ShieldAlert
                        v-if="site.tlsDaysLeft !== null && site.tlsDaysLeft !== undefined && site.tlsDaysLeft <= 14"
                        class="h-3 w-3"
                      />
                      TLS {{ site.tlsDaysLeft !== null && site.tlsDaysLeft !== undefined ? `剩余 ${site.tlsDaysLeft} 天` : '缺测' }}
                    </Badge>
                  </div>

                  <!-- 绑定域名、端口、Upstream -->
                  <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-ink-2">
                    <span>
                      绑定域名：
                      <span class="font-mono-num text-ink">{{ site.serverNames.join(', ') }}</span>
                    </span>
                    <span>
                      监听：
                      <span class="font-mono-num text-ink">{{ site.listenPorts.join(' / ') }}</span>
                    </span>
                    <span v-if="site.tlsCertDomain">
                      证书主体：
                      <span class="font-mono-num text-ink-muted">{{ site.tlsCertDomain }}</span>
                    </span>
                  </div>

                  <div class="text-[11px] text-ink-muted">
                    上游 / Root：
                    <span class="break-all font-mono-num text-ink-2">{{ site.rootOrUpstream }}</span>
                  </div>
                </div>
              </div>

              <!-- 操作按钮 -->
              <div class="flex shrink-0 flex-wrap items-center gap-1.5">
                <Button
                  size="xs"
                  variant="outline"
                  @click="reloadSiteNginx(site)"
                >
                  <RefreshCw class="h-3 w-3" />
                  重载 Nginx
                </Button>
              </div>
            </div>

            <!-- 互跳与配置展开栏 -->
            <div class="flex flex-wrap items-center justify-between gap-2 pl-0 sm:pl-7">
              <div class="flex flex-wrap items-center gap-1.5">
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

              <button
                type="button"
                class="inline-flex cursor-pointer items-center gap-1 text-[11px] text-marker underline-offset-2 hover:underline"
                @click="toggleExpand(site.id)"
              >
                <Code2 class="h-3.5 w-3.5" />
                {{ expandedIds.has(site.id) ? '收起配置片段' : '查看 Nginx 配置片段' }}
              </button>
            </div>

            <!-- 配置片段预览 -->
            <div
              v-if="expandedIds.has(site.id)"
              class="ml-0 rounded-[var(--ll-radius)] border border-[var(--ll-border)] bg-paper-2 p-2.5 sm:ml-7"
            >
              <div class="mb-1 flex items-center justify-between text-[11px] text-ink-muted">
                <span>/etc/nginx/sites-enabled/{{ site.name }}.conf（只读片段）</span>
                <span class="font-mono-num">nginx -t 校验受内核保护</span>
              </div>
              <pre
                class="overflow-x-auto whitespace-pre font-mono-num text-[11px] leading-relaxed text-ink"
              >{{ site.configExcerpt }}</pre>
            </div>
          </div>
        </InkCard>
      </div>
    </div>
  </div>
</template>
