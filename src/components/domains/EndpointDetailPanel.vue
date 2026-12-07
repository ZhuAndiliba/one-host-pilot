<script setup lang="ts">
import { computed, ref, watch } from 'vue'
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
  ShieldCheck,
  XCircle,
} from 'lucide-vue-next'
import { InkBadge, InkCard, InkDivider, MetricReading } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import {
  evaluateCertificateObservationDrift,
  matchCertificatesForEndpoint,
} from '@/components/certificates/certificateObservation'
import { formatTimeShort } from '@/components/host/hostFormat'
import { getAcmeCaShortLabel, getCertStatusMeta, useCertificatesStore } from '@/stores/certificates'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type { HostnameEndpoint } from '@/types/domain'
import {
  cleanRegistrarDisplay,
  formatObservedTime,
  formatTlsDaysLeft,
  getEndpointDnsStatusMeta,
  getEndpointHealthMeta,
  getTlsStatusMeta,
  hasKnownDomainExpiry,
  isDnsOkButSiteError,
  isDomainExpiringSoon,
} from './domainFormat'

const props = defineProps<{
  endpoint: HostnameEndpoint
}>()

const emit = defineEmits<{
  'select-domain': [domainId: string]
}>()

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const claudeStore = useClaudeStore()
const pluginStore = usePluginStore()
const certStore = useCertificatesStore()

const isCertificatesEnabled = computed(() => pluginStore.isEnabled('certificates'))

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

watch(
  () => props.endpoint.linkedHostId,
  (hostId) => {
    if (hostId && !opsStore.hostDetailById(hostId)) {
      void opsStore.fetchHostDetail(hostId, { silent: true })
    }
  },
  { immediate: true },
)

const matchedManagedCerts = computed(() =>
  isCertificatesEnabled.value
    ? matchCertificatesForEndpoint(certStore.managedCertificates.value, props.endpoint)
    : [],
)
const primaryManagedCert = computed(() => matchedManagedCerts.value[0] ?? null)

const endpointDrift = computed(() => {
  const cert = primaryManagedCert.value
  if (!cert) return null
  return evaluateCertificateObservationDrift(cert, {
    daysLeft: props.endpoint.tlsDaysLeft,
    tlsStatus: props.endpoint.tlsStatus,
    expectedHostname: props.endpoint.fqdn,
  })
})

const nginxDrift = computed(() => {
  const cert = primaryManagedCert.value
  const site = nginxRef.value?.site
  if (!cert || !site) return null
  return evaluateCertificateObservationDrift(cert, {
    daysLeft: site.tlsDaysLeft,
    certDomain: site.tlsCertDomain,
    expectedHostname: props.endpoint.fqdn,
  })
})

const anyDrift = computed(() => Boolean(endpointDrift.value?.drifted || nginxDrift.value?.drifted))
const severeDrift = computed(
  () => endpointDrift.value?.severity === 'danger' || nginxDrift.value?.severity === 'danger',
)

function requestManagedCertificate() {
  const query: Record<string, string> = {
    action: 'create',
    domain: props.endpoint.fqdn,
    hostnameEndpointId: props.endpoint.id,
    source: 'domains',
  }
  if (props.endpoint.registeredDomainId) {
    query.registeredDomainId = props.endpoint.registeredDomainId
  }
  if (registeredDomain.value?.providerAccountId) {
    query.dnsAccountId = registeredDomain.value.providerAccountId
  }
  void router.push({ path: '/certificates', query })
}

function goToManagedCertificate(certId: string) {
  void router.push({ path: '/certificates', query: { cert: certId } })
}

const healthMeta = computed(() => getEndpointHealthMeta(props.endpoint.endpointHealth))
const tlsMeta = computed(() => getTlsStatusMeta(props.endpoint.tlsStatus))
const dnsMeta = computed(() => getEndpointDnsStatusMeta(props.endpoint))
const dnsOkServiceBroken = computed(() => isDnsOkButSiteError(props.endpoint))

const isRefreshing = ref(false)
const refreshedNotice = ref(false)
const probeError = ref<string | null>(null)
let refreshTimer: ReturnType<typeof setTimeout> | null = null

async function handleRefreshObservation() {
  if (isRefreshing.value) return
  isRefreshing.value = true
  refreshedNotice.value = false
  probeError.value = null
  try {
    const resp = await opsStore.refreshEndpointObservation(props.endpoint.id)
    if (resp) {
      refreshedNotice.value = true
      if (refreshTimer) clearTimeout(refreshTimer)
      refreshTimer = setTimeout(() => {
        refreshedNotice.value = false
      }, 3000)
    } else {
      probeError.value = '探测失败，请检查控制端网络。'
    }
  } finally {
    isRefreshing.value = false
  }
}

function openClaudeForEndpoint() {
  claudeStore.openWithScope({
    type: 'domain',
    targetId: props.endpoint.id,
    label: `站点：${props.endpoint.fqdn}`,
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
    <!-- 顶栏 -->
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
          <span>所属域名：</span>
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
            （{{ registeredDomain.daysUntilExpiry }} 天后到期）
          </span>
        </div>
      </div>

      <div class="flex shrink-0 items-center gap-1.5">
        <Button
          v-if="isCertificatesEnabled"
          variant="outline"
          size="xs"
          @click="requestManagedCertificate"
        >
          <ShieldCheck class="h-3.5 w-3.5 text-marker" />
          <span>申请托管证书</span>
        </Button>

        <Button
          variant="outline"
          size="xs"
          @click="openClaudeForEndpoint"
        >
          <MessageSquareText class="h-3.5 w-3.5 text-marker" />
          <span>排查</span>
        </Button>
      </div>
    </div>

    <!-- 简洁故障提示 -->
    <div
      v-if="dnsOkServiceBroken"
      class="flex items-center gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-2 text-xs text-status-danger"
    >
      <AlertTriangle class="h-3.5 w-3.5 shrink-0" />
      <span>
        {{
          endpoint.httpStatus !== null
            ? `DNS 正常，但源站返回 HTTP ${endpoint.httpStatus}`
            : 'DNS 正常，但 HTTP 探测超时'
        }}
      </span>
    </div>

    <div
      v-else-if="dnsMeta.alertBanner"
      class="flex items-center gap-2 rounded-md border px-2.5 py-2 text-xs"
      :class="
        dnsMeta.alertBanner.tone === 'danger'
          ? 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
          : 'border-[var(--ll-warn-border)] bg-status-warn-bg text-ink'
      "
    >
      <AlertTriangle
        class="h-3.5 w-3.5 shrink-0"
        :class="dnsMeta.alertBanner.tone === 'danger' ? 'text-status-danger' : 'text-status-warn'"
      />
      <span>{{ dnsMeta.alertBanner.text }}</span>
    </div>

    <!-- DNS 解析 -->
    <InkDivider :seed="`ep-div-dns-${endpoint.id}`" label="DNS 解析" />

    <InkCard
      :seed="`ep-dns-card-${endpoint.id}`"
      :status="dnsMeta.cardStatus"
      padding="sm"
    >
      <div class="flex flex-col gap-2.5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Badge variant="outline" size="xs" mono>{{ endpoint.recordType }}</Badge>
            <span
              class="inline-flex items-center gap-1 text-xs font-medium"
              :class="dnsMeta.toneClass"
            >
              <ShieldCheck v-if="dnsMeta.status === 'proxied'" class="h-3.5 w-3.5" />
              <CheckCircle2 v-else-if="dnsMeta.status === 'matched'" class="h-3.5 w-3.5" />
              <AlertTriangle v-else-if="dnsMeta.status === 'origin_exposed'" class="h-3.5 w-3.5" />
              <Info v-else-if="dnsMeta.status === 'unverified' || dnsMeta.status === 'unknown'" class="h-3.5 w-3.5" />
              <XCircle v-else class="h-3.5 w-3.5" />
              {{ dnsMeta.detailLabel }}
            </span>
          </div>

          <Button
            variant="outline"
            size="xs"
            :disabled="isRefreshing"
            @click="handleRefreshObservation"
          >
            <RefreshCw class="h-3 w-3" :class="isRefreshing ? 'animate-spin' : ''" />
            <span>{{ isRefreshing ? '探测中…' : '立即探测' }}</span>
          </Button>
        </div>

        <div
          v-if="probeError"
          class="flex items-center gap-1.5 rounded border border-[var(--ll-danger-border)] bg-status-danger-bg px-2 py-1 text-[11px] text-status-danger"
        >
          <XCircle class="h-3.5 w-3.5 shrink-0" />
          <span>{{ probeError }}</span>
        </div>

        <div class="grid grid-cols-1 gap-1.5 rounded bg-paper-2/60 p-2 sm:grid-cols-2">
          <div class="min-w-0">
            <div class="text-[10px] text-ink-muted">{{ dnsMeta.expectedLabel }}</div>
            <div class="font-mono-num mt-0.5 break-all text-xs font-medium text-ink">
              {{ endpoint.expectedValue || '—' }}
            </div>
            <div v-if="dnsMeta.expectedHint" class="mt-0.5 text-[10px] text-ink-muted">
              {{ dnsMeta.expectedHint }}
            </div>
          </div>
          <div class="min-w-0">
            <div class="text-[10px] text-ink-muted">{{ dnsMeta.observedLabel }}</div>
            <div
              class="font-mono-num mt-0.5 break-all text-xs font-medium"
              :class="endpoint.observedValue ? dnsMeta.valueClass : 'text-ink-faint'"
            >
              {{ endpoint.observedValue ?? '缺测' }}
            </div>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-1 text-[11px] text-ink-muted">
          <span>{{ endpoint.observedFrom || '控制端探测' }}</span>
          <span class="font-mono-num">
            {{ formatObservedTime(endpoint.observedAt) }}
            <span v-if="refreshedNotice" class="ml-1 text-status-ok">· 已更新</span>
          </span>
        </div>
      </div>
    </InkCard>

    <!-- TLS + HTTP -->
    <InkDivider :seed="`ep-div-svc-${endpoint.id}`" label="TLS 与 HTTP" />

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
      padding="sm"
    >
      <div class="flex flex-col gap-2.5">
        <div class="grid grid-cols-2 gap-2">
          <div class="rounded border border-ink-border-subtle bg-paper-2/55 p-2">
            <div class="flex items-center justify-between gap-1">
              <span class="inline-flex items-center gap-1 text-[11px] font-medium text-ink-muted">
                <Lock class="h-3 w-3" />
                TLS 证书
              </span>
              <InkBadge :status="tlsMeta.badgeStatus" :label="tlsMeta.label" size="xs" />
            </div>
            <div class="mt-1.5">
              <span
                class="font-mono-num text-[13px] font-semibold"
                :class="
                  endpoint.tlsDaysLeft === null
                    ? 'text-ink-faint'
                    : endpoint.tlsDaysLeft <= 14
                      ? 'text-status-warn'
                      : 'text-ink'
                "
              >
                {{ endpoint.tlsDaysLeft !== null ? `剩余 ${formatTlsDaysLeft(endpoint.tlsDaysLeft)}` : '缺测' }}
              </span>
            </div>
            <div class="mt-1 truncate text-[10px] text-ink-muted" :title="endpoint.tlsIssuer">
              {{ endpoint.tlsIssuer || '—' }}
            </div>
            <div class="font-mono-num text-[10px] text-ink-faint">
              到期：{{ endpoint.tlsExpiresAt ?? '缺测' }}
            </div>
          </div>

          <div class="rounded border border-ink-border-subtle bg-paper-2/55 p-2">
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
                      ? '5xx'
                      : '正常'
                "
                size="xs"
              />
            </div>

            <div class="mt-1.5">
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
          class="rounded bg-paper-2/50 px-2.5 py-1.5 text-xs leading-relaxed text-ink-2"
        >
          {{ endpoint.diagnosticNote }}
        </p>
      </div>
    </InkCard>

    <!-- 托管证书 vs 独立只读 TLS 观测并排对照（仅 certificates 插件启用时显示） -->
    <template v-if="isCertificatesEnabled">
      <InkDivider :seed="`ep-div-cert-${endpoint.id}`" label="托管证书与观测对照" />

      <InkCard
        :seed="`ep-cert-card-${endpoint.id}`"
        :status="anyDrift ? (severeDrift ? 'danger' : 'warn') : primaryManagedCert?.hasCertificate ? 'ok' : 'none'"
        padding="sm"
      >
        <div v-if="!primaryManagedCert" class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="space-y-0.5">
            <div class="font-medium text-ink">尚未关联控制面托管证书</div>
            <p class="text-[11px] text-ink-muted">
              可一键为 <code class="font-mono-num text-ink">{{ endpoint.fqdn }}</code> 申请自动续期证书；签发绝不覆写上方只读观测。
            </p>
          </div>
          <Button size="xs" variant="default" @click="requestManagedCertificate">
            <ShieldCheck class="h-3 w-3" />
            <span>申请托管证书</span>
          </Button>
        </div>

        <div v-else class="space-y-2.5 text-xs">
          <!-- 漂移告警横幅 -->
          <div
            v-if="anyDrift"
            class="flex items-start gap-2 rounded-md border px-2.5 py-2 text-[11.5px]"
            :class="
              severeDrift
                ? 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                : 'border-[var(--ll-warn-border)] bg-status-warn-bg text-status-warn'
            "
          >
            <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <div class="min-w-0 space-y-0.5">
              <div class="font-semibold">
                {{ endpointDrift?.drifted ? endpointDrift.label : nginxDrift?.label }}
              </div>
              <p v-if="endpointDrift?.drifted" class="text-[11px] opacity-95">
                {{ endpointDrift.detail }}
              </p>
              <p v-if="nginxDrift?.drifted" class="text-[11px] opacity-95">
                探针 Nginx：{{ nginxDrift.detail }}
              </p>
            </div>
          </div>

          <!-- 并排对照：左控制面已签发 vs 右独立只读观测 -->
          <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
            <div class="rounded border border-ink-border-subtle bg-paper-2/55 p-2">
              <div class="flex items-center justify-between gap-1">
                <span class="inline-flex items-center gap-1 text-[10.5px] font-medium text-ink-muted">
                  <ShieldCheck class="h-3 w-3 text-marker" />
                  <span>控制面已签发证书</span>
                </span>
                <Badge :variant="getCertStatusMeta(primaryManagedCert.status).variant" size="xs">
                  {{ getCertStatusMeta(primaryManagedCert.status).label }}
                </Badge>
              </div>
              <div class="font-mono-num mt-1.5 text-[13px] font-semibold text-ink">
                <template v-if="primaryManagedCert.hasCertificate && primaryManagedCert.daysLeft !== null">
                  {{
                    primaryManagedCert.daysLeft < 0
                      ? `已过期 ${Math.abs(primaryManagedCert.daysLeft)} 天`
                      : `剩余 ${primaryManagedCert.daysLeft} 天`
                  }}
                </template>
                <template v-else>尚未签发</template>
              </div>
              <div class="mt-0.5 truncate text-[10.5px] text-ink-muted" :title="primaryManagedCert.name">
                {{ primaryManagedCert.name }} · {{ getAcmeCaShortLabel(primaryManagedCert.acmeCaProvider) }}
              </div>
              <div class="font-mono-num text-[10px] text-ink-faint">
                到期：{{ primaryManagedCert.certNotAfter ? formatTimeShort(primaryManagedCert.certNotAfter) : '—' }}
              </div>
            </div>

            <div class="rounded border border-ink-border-subtle bg-paper-2/55 p-2">
              <div class="flex items-center justify-between gap-1">
                <span class="inline-flex items-center gap-1 text-[10.5px] font-medium text-ink-muted">
                  <Lock class="h-3 w-3" />
                  <span>独立只读 TLS 观测</span>
                </span>
                <Badge
                  :variant="
                    anyDrift
                      ? severeDrift
                        ? 'danger'
                        : 'warn'
                      : endpointDrift?.kind === 'aligned'
                        ? 'ok'
                        : 'secondary'
                  "
                  size="xs"
                >
                  {{ anyDrift ? '存在漂移' : endpointDrift?.label ?? '未比对' }}
                </Badge>
              </div>
              <div class="mt-1.5 space-y-0.5 text-[11px]">
                <div class="font-mono-num flex items-center justify-between gap-2">
                  <span class="text-ink-muted">公网 HTTPS：</span>
                  <span
                    class="font-semibold"
                    :class="endpointDrift?.drifted ? 'text-status-danger' : 'text-ink'"
                  >
                    {{
                      endpoint.tlsDaysLeft !== null
                        ? endpoint.tlsDaysLeft < 0
                          ? formatTlsDaysLeft(endpoint.tlsDaysLeft)
                          : `剩余 ${formatTlsDaysLeft(endpoint.tlsDaysLeft)}`
                        : '缺测'
                    }}
                  </span>
                </div>
                <div v-if="nginxRef" class="font-mono-num flex items-center justify-between gap-2">
                  <span class="text-ink-muted">探针 Nginx：</span>
                  <span
                    class="font-semibold"
                    :class="nginxDrift?.drifted ? 'text-status-danger' : 'text-ink'"
                  >
                    {{
                      nginxRef.site.tlsDaysLeft !== null && nginxRef.site.tlsDaysLeft !== undefined
                        ? nginxRef.site.tlsDaysLeft < 0
                          ? formatTlsDaysLeft(nginxRef.site.tlsDaysLeft)
                          : `剩余 ${formatTlsDaysLeft(nginxRef.site.tlsDaysLeft)}`
                        : '缺测'
                    }}
                  </span>
                </div>
                <div v-if="nginxRef?.site.tlsCertDomain" class="font-mono-num truncate text-[10px] text-ink-faint">
                  探针主体：{{ nginxRef.site.tlsCertDomain }}
                </div>
              </div>
            </div>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2 pt-0.5 text-[10.5px] text-ink-muted">
            <span>只读观测独立采集，托管证书签发或下发绝不覆写观测值。</span>
            <Button size="xs" variant="outline" @click="goToManagedCertificate(primaryManagedCert.id)">
              <span>查看托管证书</span>
              <ArrowUpRight class="h-3 w-3" />
            </Button>
          </div>
        </div>
      </InkCard>
    </template>

    <!-- 关联资产 -->
    <InkDivider :seed="`ep-div-links-${endpoint.id}`" label="关联资产" />

    <div class="flex flex-col gap-2">
      <div
        v-if="registeredDomain"
        class="flex items-center justify-between gap-2 rounded-md border border-border bg-card px-2.5 py-2"
      >
        <div class="flex min-w-0 items-center gap-2">
          <Globe class="h-3.5 w-3.5 shrink-0 text-marker" />
          <div class="min-w-0">
            <div class="flex items-center gap-1.5">
              <span class="text-[11px] text-ink-muted">域名</span>
              <span class="font-mono-num truncate text-xs font-semibold text-ink">
                {{ registeredDomain.domain }}
              </span>
            </div>
            <div v-if="cleanRegistrarDisplay(registeredDomain.registrar) || hasKnownDomainExpiry(registeredDomain)" class="text-[10px] text-ink-muted">
              {{ cleanRegistrarDisplay(registeredDomain.registrar) || '—' }}
              <template v-if="hasKnownDomainExpiry(registeredDomain)">
                · 剩 {{ registeredDomain.daysUntilExpiry }} 天
              </template>
            </div>
          </div>
        </div>
        <Button variant="outline" size="xs" class="shrink-0" @click="emit('select-domain', registeredDomain.id)">
          <span>查看域名</span>
          <ArrowUpRight class="h-3 w-3" />
        </Button>
      </div>

      <div
        v-if="linkedService"
        class="flex items-center justify-between gap-2 rounded-md border border-border bg-card px-2.5 py-2"
      >
        <div class="flex min-w-0 items-center gap-2">
          <Layers class="h-3.5 w-3.5 shrink-0 text-marker" />
          <div class="min-w-0">
            <div class="flex items-center gap-1.5">
              <span class="text-[11px] text-ink-muted">服务</span>
              <span class="truncate text-xs font-semibold text-ink">{{ linkedService.name }}</span>
            </div>
            <div class="text-[10px] text-ink-muted">
              {{ linkedService.instances.length }} 个实例
            </div>
          </div>
        </div>
        <Button variant="outline" size="xs" class="shrink-0" @click="goToService">
          <span>服务总览</span>
          <ArrowUpRight class="h-3 w-3" />
        </Button>
      </div>

      <div
        v-if="endpoint.linkedHostId"
        class="flex items-center justify-between gap-2 rounded-md border border-border bg-card px-2.5 py-2"
      >
        <div class="flex min-w-0 items-center gap-2">
          <Server class="h-3.5 w-3.5 shrink-0 text-marker" />
          <div class="min-w-0">
            <div class="flex items-center gap-1.5">
              <span class="text-[11px] text-ink-muted">Nginx</span>
              <span class="truncate text-xs font-semibold text-ink">
                {{ linkedHost?.name ?? endpoint.linkedHostId }}
              </span>
            </div>
            <div v-if="nginxRef" class="font-mono-num truncate text-[10px] text-ink-muted">
              {{ nginxRef.site.rootOrUpstream }}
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
