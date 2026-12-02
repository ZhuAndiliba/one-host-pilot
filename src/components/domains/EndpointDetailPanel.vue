<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  Activity,
  AlertTriangle,
  ArrowUpRight,
  CheckCircle2,
  Globe,
  Info,
  Layers,
  Lock,
  MessageSquareText,
  RefreshCw,
  Server,
  ShieldAlert,
  XCircle,
} from 'lucide-vue-next'
import { InkBadge, InkCard, InkDivider, MetricReading } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type { HostnameEndpoint } from '@/types/domain'
import {
  formatObservedTime,
  formatTlsDaysLeft,
  getEndpointHealthMeta,
  getTlsStatusMeta,
  hasKnownDomainExpiry,
  isCutoverPropagationWatch,
  isDnsOkButSiteError,
  isDomainExpiringSoon,
} from './domainFormat'

const props = defineProps<{
  endpoint: HostnameEndpoint
  outsideFilter?: boolean
}>()

const emit = defineEmits<{
  'select-domain': [domainId: string]
}>()

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const claudeStore = useClaudeStore()

const registeredDomain = computed(() =>
  opsStore.registeredDomainById(props.endpoint.registeredDomainId),
)
const linkedService = computed(() =>
  props.endpoint.linkedServiceId ? opsStore.serviceById(props.endpoint.linkedServiceId) : undefined,
)
const nginxRef = computed(() =>
  props.endpoint.linkedHostId && props.endpoint.linkedNginxSiteId
    ? opsStore.getNginxSiteRef(props.endpoint.linkedHostId, props.endpoint.linkedNginxSiteId)
    : undefined,
)
const linkedHost = computed(() =>
  props.endpoint.linkedHostId ? opsStore.serverById(props.endpoint.linkedHostId) : undefined,
)

const claudeEnabled = computed(() => pluginStore.isEnabled('claude'))
const healthMeta = computed(() => getEndpointHealthMeta(props.endpoint.endpointHealth))
const tlsMeta = computed(() => getTlsStatusMeta(props.endpoint.tlsStatus))

const dnsOkServiceBroken = computed(() => isDnsOkButSiteError(props.endpoint))
const propagationWatch = computed(() => isCutoverPropagationWatch(props.endpoint))

const isRefreshing = ref(false)
const refreshedNotice = ref(false)
let refreshTimer: ReturnType<typeof setTimeout> | null = null

function handleRefreshObservation() {
  if (isRefreshing.value) return
  isRefreshing.value = true
  refreshedNotice.value = false
  setTimeout(() => {
    opsStore.refreshEndpointObservation(props.endpoint.id)
    isRefreshing.value = false
    refreshedNotice.value = true
    if (refreshTimer) clearTimeout(refreshTimer)
    refreshTimer = setTimeout(() => {
      refreshedNotice.value = false
    }, 2600)
  }, 180)
}

function openClaudeForEndpoint() {
  claudeStore.openWithScope({
    type: 'domain',
    targetId: props.endpoint.id,
    label: `域名入口：${props.endpoint.fqdn}`,
    sublabel: `${props.endpoint.recordType} ${props.endpoint.observedValue ?? '缺测'} · ${
      props.endpoint.httpStatus !== null ? `HTTP ${props.endpoint.httpStatus}` : '未探测'
    }`,
    routePath: route.fullPath,
  })
}

function goToService() {
  if (!props.endpoint.linkedServiceId) return
  router.push({
    path: '/services',
    query: { service: props.endpoint.linkedServiceId },
  })
}

function goToHostNginx() {
  if (!props.endpoint.linkedHostId) return
  router.push({
    path: `/hosts/${props.endpoint.linkedHostId}`,
    query: {
      tab: 'nginx',
      ...(props.endpoint.linkedNginxSiteId ? { focus: props.endpoint.linkedNginxSiteId } : {}),
    },
  })
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <!-- 不在左侧当前筛选结果内的克制提示 -->
    <div
      v-if="outsideFilter"
      class="flex items-center gap-1.5 rounded-[5px] border border-dashed border-[var(--ll-border-strong)] bg-paper-2/70 px-2.5 py-1.5 text-[11px] text-ink-muted"
    >
      <ShieldAlert class="h-3.5 w-3.5 shrink-0 text-status-warn" />
      <span>当前入口不在左侧筛选结果中（已保留你的筛选条件未重置）。</span>
    </div>

    <!-- 顶栏：FQDN + 所属注册域 + 健康度 + Claude -->
    <div class="flex items-start justify-between gap-2">
      <div class="min-w-0">
        <div class="flex flex-wrap items-center gap-1.5">
          <Globe class="h-4 w-4 shrink-0 text-marker" />
          <h2 class="font-mono-num truncate text-[15px] font-semibold text-ink">
            {{ endpoint.fqdn }}
          </h2>
          <InkBadge :status="healthMeta.badgeStatus" :label="healthMeta.label" size="xs" />
        </div>

        <div class="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
          <span>所属注册域：</span>
          <button
            v-if="registeredDomain"
            type="button"
            class="font-mono-num inline-flex cursor-pointer items-center gap-0.5 font-medium text-marker underline decoration-dotted underline-offset-2 hover:text-ink"
            @click="emit('select-domain', registeredDomain.id)"
          >
            {{ registeredDomain.domain }}
          </button>
          <span v-else class="font-mono-num text-ink-2">{{ endpoint.registeredDomainId }}</span>
          <span
            v-if="registeredDomain && isDomainExpiringSoon(registeredDomain)"
            class="text-status-danger"
          >
            （注册域 {{ registeredDomain.daysUntilExpiry }} 天后到期）
          </span>
        </div>
      </div>

      <Button
        v-if="claudeEnabled"
        variant="outline"
        size="xs"
        class="shrink-0"
        @click="openClaudeForEndpoint"
      >
        <MessageSquareText class="h-3.5 w-3.5 text-marker" />
        <span>Claude 排查</span>
      </Button>
    </div>

    <!-- 典型错层警示：DNS 匹配但站点异常 -->
    <div
      v-if="dnsOkServiceBroken"
      class="ll-ink-shadow-sm flex items-start gap-2 rounded-[5px] border-[1.5px] border-l-[3.5px] border-[var(--ll-danger-border)] border-l-[var(--ll-danger-bar)] bg-status-danger-bg px-2.5 py-2 text-xs leading-relaxed text-ink"
    >
      <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-danger" />
      <div>
        <span class="font-hand text-[13px] font-semibold text-status-danger">解析层正常 ≠ 服务层正常：</span>
        <span v-if="endpoint.httpStatus !== null">
          DNS 解析已准确指向目标记录，但源站返回
          <strong class="font-mono-num text-status-danger">HTTP {{ endpoint.httpStatus }}</strong>，请优先排查目标主机 Nginx 与上游进程。
        </span>
        <span v-else>
          DNS 解析记录匹配，但 HTTP 探测超时（缺测），请优先检查宿主机探针连通性与防火墙/Nginx 状态。
        </span>
      </div>
    </div>

    <!-- 切流观察期提示 -->
    <div
      v-else-if="propagationWatch"
      class="ll-ink-shadow-sm flex items-start gap-2 rounded-[5px] border-[1.5px] border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg/80 px-2.5 py-2 text-xs leading-relaxed text-ink-2"
    >
      <Info class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-stale" />
      <div>
        <span class="font-hand text-[13px] font-semibold text-status-stale">切流观察中：</span>
        主控单点观测已命中新记录且 HTTP 200，但不代表全球递归 DNS 缓存已完成同步。
      </div>
    </div>

    <!-- 区块 1：解析层（DNS 记录与单点观测） -->
    <InkDivider :seed="`ep-div-dns-${endpoint.id}`" label="解析层 · DNS 单点观测" />

    <InkCard
      :seed="`ep-dns-card-${endpoint.id}`"
      :status="endpoint.dnsMatch ? 'ok' : 'danger'"
      padding="sm"
    >
      <div class="flex flex-col gap-2.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Badge variant="outline" size="xs" mono>{{ endpoint.recordType }} 记录</Badge>
            <span
              class="inline-flex items-center gap-1 text-xs font-medium"
              :class="endpoint.dnsMatch ? 'text-status-ok' : 'text-status-danger'"
            >
              <CheckCircle2 v-if="endpoint.dnsMatch" class="h-3.5 w-3.5" />
              <XCircle v-else class="h-3.5 w-3.5" />
              {{ endpoint.dnsMatch ? '预期与观测一致' : '观测值与预期不符' }}
            </span>
          </div>

          <Button
            variant="outline"
            size="xs"
            :disabled="isRefreshing"
            @click="handleRefreshObservation"
          >
            <RefreshCw class="h-3 w-3" :class="isRefreshing ? 'animate-spin' : ''" />
            <span>{{ isRefreshing ? '观测中…' : '刷新单点观测' }}</span>
          </Button>
        </div>

        <!-- 预期值 vs 观测值 -->
        <div class="grid grid-cols-1 gap-1.5 rounded-[4px] bg-paper-2/60 p-2 sm:grid-cols-2">
          <div class="min-w-0">
            <div class="text-[10px] text-ink-muted">预期解析值</div>
            <div class="font-mono-num mt-0.5 break-all text-xs font-medium text-ink">
              {{ endpoint.expectedValue }}
            </div>
          </div>
          <div class="min-w-0">
            <div class="text-[10px] text-ink-muted">主控单点观测值</div>
            <div
              class="font-mono-num mt-0.5 break-all text-xs font-medium"
              :class="endpoint.observedValue ? (endpoint.dnsMatch ? 'text-status-ok' : 'text-status-danger') : 'text-ink-faint'"
            >
              {{ endpoint.observedValue ?? '缺测' }}
            </div>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-1 text-[11px] text-ink-muted">
          <span>探针位置：{{ endpoint.observedFrom }}</span>
          <span class="font-mono-num">
            观测于 {{ formatObservedTime(endpoint.observedAt) }}
            <span v-if="refreshedNotice" class="ml-1 text-status-ok">· 已刷新</span>
          </span>
        </div>

        <!-- 醒目但克制的单点观测声明 -->
        <div
          class="rounded-[4px] border border-dashed border-[var(--ll-stale-border)] bg-status-stale-bg/60 px-2.5 py-1.5 text-[11px] leading-relaxed text-ink-2"
        >
          <span class="font-semibold text-status-stale">单点观测声明（一次单点观测不代表全网生效）：</span>
          {{ endpoint.singlePointDisclaimer }}
        </div>
      </div>
    </InkCard>

    <!-- 区块 2：服务层（TLS 证书 + HTTP 探活） -->
    <InkDivider :seed="`ep-div-svc-${endpoint.id}`" label="服务层 · TLS 证书与 HTTP 探活" />

    <InkCard
      :seed="`ep-http-card-${endpoint.id}`"
      :status="
        endpoint.endpointHealth === 'error'
          ? 'danger'
          : endpoint.endpointHealth === 'degraded'
            ? 'warn'
            : endpoint.endpointHealth === 'unknown'
              ? 'none'
              : 'ok'
      "
      :stale="endpoint.httpStatus === null && endpoint.endpointHealth === 'error'"
      padding="sm"
    >
      <div class="flex flex-col gap-2.5">
        <!-- 分层状态对照条 -->
        <div class="grid grid-cols-2 gap-2">
          <!-- TLS 模块 -->
          <div class="rounded-[4px] border border-ink-border-subtle bg-paper-2/55 p-2">
            <div class="flex items-center justify-between gap-1">
              <span class="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted">
                <Lock class="h-3 w-3" />
                TLS 证书
              </span>
              <InkBadge :status="tlsMeta.badgeStatus" :label="tlsMeta.label" size="xs" />
            </div>
            <div class="mt-1.5 flex items-baseline justify-between gap-1">
              <span
                class="font-mono-num text-[13px] font-semibold"
                :class="
                  endpoint.tlsDaysLeft === null
                    ? 'text-ink-faint'
                    : endpoint.tlsDaysLeft <= 14
                      ? 'text-status-warn'
                      : 'text-ink'
                "
                :title="endpoint.tlsDaysLeft !== null ? `剩余 ${endpoint.tlsDaysLeft} 天` : undefined"
              >
                {{
                  endpoint.tlsDaysLeft !== null
                    ? `剩余 ${formatTlsDaysLeft(endpoint.tlsDaysLeft)}`
                    : '缺测'
                }}
              </span>
            </div>
            <div class="mt-1 truncate text-[10px] text-ink-muted" :title="endpoint.tlsIssuer">
              {{ endpoint.tlsIssuer || '—' }}
            </div>
            <div class="font-mono-num text-[10px] text-ink-faint">
              到期：{{ endpoint.tlsExpiresAt ?? '缺测' }}
            </div>
          </div>

          <!-- HTTP 模块 -->
          <div class="rounded-[4px] border border-ink-border-subtle bg-paper-2/55 p-2">
            <div class="flex items-center justify-between gap-1">
              <span class="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted">
                <Activity class="h-3 w-3" />
                HTTP 探活
              </span>
              <InkBadge
                :status="
                  endpoint.httpStatus === null
                    ? endpoint.endpointHealth === 'error'
                      ? 'unknown'
                      : 'muted'
                    : endpoint.httpStatus >= 500
                      ? 'danger'
                      : endpoint.httpStatus >= 400
                        ? 'warn'
                        : 'ok'
                "
                :label="
                  endpoint.httpStatus === null
                    ? endpoint.endpointHealth === 'error'
                      ? '超时'
                      : '未探测'
                    : endpoint.httpStatus >= 500
                      ? '5xx 异常'
                      : '响应正常'
                "
                size="xs"
              />
            </div>

            <div class="mt-1.5 flex items-baseline gap-2">
              <span
                class="font-mono-num text-[13px] font-semibold"
                :class="
                  endpoint.httpStatus === null
                    ? 'text-ink-faint'
                    : endpoint.httpStatus >= 500
                      ? 'text-status-danger'
                      : 'text-status-ok'
                "
              >
                {{
                  endpoint.httpStatus !== null
                    ? `HTTP ${endpoint.httpStatus}`
                    : endpoint.endpointHealth === 'error'
                      ? '超时 / 缺测'
                      : '未探测'
                }}
              </span>
            </div>

            <div class="mt-1">
              <MetricReading
                layout="inline"
                label="延迟"
                :value="endpoint.httpLatencyMs"
                unit="ms"
                :missing-text="endpoint.httpStatus === null && endpoint.endpointHealth !== 'error' ? '—' : '缺测'"
                :tone="endpoint.httpLatencyMs !== null && endpoint.httpLatencyMs > 150 ? 'warn' : 'muted'"
              />
            </div>
          </div>
        </div>

        <p
          v-if="endpoint.diagnosticNote"
          class="rounded-[4px] bg-paper-2/50 px-2.5 py-1.5 text-xs leading-relaxed text-ink-2"
        >
          <span class="font-medium text-ink">诊断说明：</span>{{ endpoint.diagnosticNote }}
        </p>
      </div>
    </InkCard>

    <!-- 区块 3：三方互跳区（所属注册域 / 关联业务服务 / 目标主机 Nginx） -->
    <InkDivider :seed="`ep-div-links-${endpoint.id}`" label="关联资产互跳" />

    <div class="flex flex-col gap-2">
      <!-- 1. 所属注册域 -->
      <div
        v-if="registeredDomain"
        class="ll-ink-shadow-sm flex items-center justify-between gap-2 rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-surface px-2.5 py-2"
      >
        <div class="flex min-w-0 items-center gap-2">
          <Globe class="h-3.5 w-3.5 shrink-0 text-marker" />
          <div class="min-w-0">
            <div class="flex items-center gap-1.5">
              <span class="text-[11px] text-ink-muted">所属注册域</span>
              <span class="font-mono-num truncate text-xs font-semibold text-ink">
                {{ registeredDomain.domain }}
              </span>
            </div>
            <div class="text-[10px] text-ink-muted">
              {{ registeredDomain.registrar || '待接入域名商插件' }}
              <template v-if="hasKnownDomainExpiry(registeredDomain)">
                ·
                <span
                  class="font-mono-num"
                  :class="isDomainExpiringSoon(registeredDomain) ? 'font-semibold text-status-danger' : ''"
                >
                  剩余 {{ registeredDomain.daysUntilExpiry }} 天
                </span>
                · {{ registeredDomain.autoRenew ? '自动续费' : '手动续费' }}
              </template>
            </div>
          </div>
        </div>
        <Button
          variant="outline"
          size="xs"
          class="shrink-0"
          @click="emit('select-domain', registeredDomain.id)"
        >
          <span>查看注册域</span>
          <ArrowUpRight class="h-3 w-3" />
        </Button>
      </div>

      <!-- 2. 关联业务服务 -->
      <div
        v-if="linkedService"
        class="ll-ink-shadow-sm flex items-center justify-between gap-2 rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-surface px-2.5 py-2"
      >
        <div class="flex min-w-0 items-center gap-2">
          <Layers class="h-3.5 w-3.5 shrink-0 text-marker" />
          <div class="min-w-0">
            <div class="flex items-center gap-1.5">
              <span class="text-[11px] text-ink-muted">关联服务</span>
              <span class="font-hand truncate text-[13px] font-semibold text-ink">{{ linkedService.name }}</span>
            </div>
            <div class="text-[10px] text-ink-muted">
              {{ opsStore.projectById(linkedService.projectId)?.name ?? linkedService.projectId }} ·
              <span class="font-mono-num">{{ linkedService.instances.length }}</span> 个部署实例
            </div>
          </div>
        </div>
        <Button variant="outline" size="xs" class="shrink-0" @click="goToService">
          <span>服务总览</span>
          <ArrowUpRight class="h-3 w-3" />
        </Button>
      </div>

      <!-- 3. 目标主机 Nginx 站点 -->
      <div
        v-if="endpoint.linkedHostId"
        class="ll-ink-shadow-sm flex items-center justify-between gap-2 rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-surface px-2.5 py-2"
      >
        <div class="flex min-w-0 items-center gap-2">
          <Server class="h-3.5 w-3.5 shrink-0 text-marker" />
          <div class="min-w-0">
            <div class="flex items-center gap-1.5">
              <span class="text-[11px] text-ink-muted">目标主机 Nginx</span>
              <span class="font-hand truncate text-[13px] font-semibold text-ink">
                {{ linkedHost?.name ?? endpoint.linkedHostId }}
              </span>
            </div>
            <div class="font-mono-num truncate text-[10px] text-ink-muted">
              {{ endpoint.linkedHostId }} ·
              {{ nginxRef ? `${nginxRef.site.name} → ${nginxRef.site.rootOrUpstream}` : endpoint.linkedNginxSiteId ?? 'Nginx 站点' }}
            </div>
          </div>
        </div>
        <Button variant="outline" size="xs" class="shrink-0" @click="goToHostNginx">
          <span>主机 Nginx</span>
          <ArrowUpRight class="h-3 w-3" />
        </Button>
      </div>
    </div>
  </div>
</template>
