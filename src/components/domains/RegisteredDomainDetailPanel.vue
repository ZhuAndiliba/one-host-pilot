<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  Cloud,
  CloudDownload,
  Globe,
  MessageSquareText,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Server,
  Settings2,
  ShieldCheck,
  Trash2,
  X,
} from 'lucide-vue-next'
import { InkBadge, InkCard, InkDivider } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'
import {
  evaluateCertificateObservationDrift,
  matchCertificatesForEndpoint,
  matchCertificatesForRegisteredDomain,
} from '@/components/certificates/certificateObservation'
import { getAcmeCaShortLabel, getCertStatusMeta, useCertificatesStore } from '@/stores/certificates'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type { DNSRecord, DNSRecordType, RegisteredDomain } from '@/types/domain'
import {
  cleanOwnerNote,
  cleanRegistrarDisplay,
  formatDnsTtl,
  formatHttpSummary,
  formatObservedTime,
  formatTlsDaysLeft,
  getDnsProviderBadgeClass,
  getDnsProviderLabel,
  getDnsRecordTypeClass,
  getDomainDnsStatus,
  getEndpointDnsStatusMeta,
  getEndpointHealthMeta,
  getRegisteredDomainMeta,
  hasKnownDomainExpiry,
  isAliyunRegistrar,
  isDomainExpiringSoon,
  isManagedDnsProvider,
  PENDING_REGISTRAR_HINT,
} from './domainFormat'

const props = defineProps<{
  domain: RegisteredDomain
}>()

const emit = defineEmits<{
  'select-endpoint': [endpointId: string]
  'open-provider-config': []
}>()

const route = useRoute()
const router = useRouter()
const opsStore = useOpsStore()
const claudeStore = useClaudeStore()
const pluginStore = usePluginStore()
const certStore = useCertificatesStore()

const isCertificatesEnabled = computed(() => pluginStore.isEnabled('certificates'))

const RECORD_TYPES: readonly DNSRecordType[] = [
  'A',
  'AAAA',
  'CNAME',
  'TXT',
  'MX',
  'CAA',
  'SRV',
  'NS',
]

const FILTER_TYPE_OPTIONS = [
  { value: 'all', label: '全部' },
  { value: 'A', label: 'A' },
  { value: 'AAAA', label: 'AAAA' },
  { value: 'CNAME', label: 'CNAME' },
  { value: 'TXT', label: 'TXT' },
  { value: 'MX', label: 'MX' },
  { value: 'other', label: '其他' },
] as const

type RecordFilterType = (typeof FILTER_TYPE_OPTIONS)[number]['value']

const childEndpoints = computed(() => opsStore.getEndpointsByDomain(props.domain.id))
const linkedManagedCerts = computed(() =>
  isCertificatesEnabled.value
    ? matchCertificatesForRegisteredDomain(certStore.managedCertificates.value, props.domain)
    : [],
)
const domainEndpointDriftAlerts = computed(() => {
  if (!isCertificatesEnabled.value) return []
  const certs = certStore.managedCertificates.value
  return childEndpoints.value
    .map((ep) => {
      const cert = matchCertificatesForEndpoint(certs, ep)[0]
      if (!cert) return null
      const drift = evaluateCertificateObservationDrift(cert, {
        daysLeft: ep.tlsDaysLeft,
        tlsStatus: ep.tlsStatus,
        expectedHostname: ep.fqdn,
      })
      return drift.drifted ? { ep, cert, drift } : null
    })
    .filter((x): x is NonNullable<typeof x> => x !== null)
})

function requestManagedCertificate() {
  const query: Record<string, string> = {
    action: 'create',
    domain: props.domain.domain,
    registeredDomainId: props.domain.id,
    wildcard: '1',
    source: 'domains',
  }
  if (props.domain.providerAccountId) {
    query.dnsAccountId = props.domain.providerAccountId
  }
  void router.push({ path: '/certificates', query })
}

function goToManagedCertificate(certId: string) {
  void router.push({ path: '/certificates', query: { cert: certId } })
}
const domainMeta = computed(() => getRegisteredDomainMeta(props.domain))
const dnsStatus = computed(() => getDomainDnsStatus(props.domain))
const hasExpiry = computed(() => hasKnownDomainExpiry(props.domain))
const isExpiringUrgent = computed(() => isDomainExpiringSoon(props.domain))
const providerLabel = computed(() => getDnsProviderLabel(props.domain.provider))
const hasProvider = computed(() => isManagedDnsProvider(props.domain.provider))
const displayRegistrar = computed(() => cleanRegistrarDisplay(props.domain.registrar))
const displayOwnerNote = computed(() => cleanOwnerNote(props.domain.ownerNote))

const externalDnsNotice = computed(() => {
  const vendor = dnsStatus.value.vendor
  if (vendor) {
    if (isAliyunRegistrar(props.domain.registrar) && vendor.key !== 'aliyun') {
      return `DNS 不在阿里云，当前权威 NS 指向 ${vendor.label}`
    }
    return `当前权威 NS 指向 ${vendor.label}，尚未接入该 DNS 服务商`
  }
  return '尚未接入 DNS 服务商，请先配置 Cloudflare、阿里云或腾讯云 / DNSPod 凭据'
})

const configButtonLabel = computed(() => {
  const vendor = dnsStatus.value.vendor
  if (vendor?.key === 'cloudflare') return '配置 Cloudflare'
  if (vendor?.key === 'aliyun') return '配置阿里云'
  if (vendor?.key === 'dnspod') return '配置腾讯云 / DNSPod'
  return '配置域名商'
})

// Authoritative DNS records state
const recordsResponse = computed(() => opsStore.getDomainRecordsResponse(props.domain.id))
const records = computed<DNSRecord[]>(() => recordsResponse.value?.records ?? [])
const recordsWarnings = computed<string[]>(() => recordsResponse.value?.warnings ?? [])
const isLoadingRecords = computed(() => opsStore.isLoadingDomainRecords(props.domain.id))
const recordsError = computed(() => opsStore.getDomainRecordsError(props.domain.id))

const recordSearch = ref('')
const recordTypeFilter = ref<RecordFilterType>('all')
const isLiveRefreshing = ref(false)
const isSyncingThisDomain = ref(false)

const filteredRecords = computed<DNSRecord[]>(() => {
  const kw = recordSearch.value.trim().toLowerCase()
  const mainTypes = new Set(['A', 'AAAA', 'CNAME', 'TXT', 'MX'])
  return records.value.filter((rec) => {
    const upperType = rec.type.toUpperCase()
    if (recordTypeFilter.value === 'other') {
      if (mainTypes.has(upperType)) return false
    } else if (recordTypeFilter.value !== 'all' && upperType !== recordTypeFilter.value) {
      return false
    }
    if (kw) {
      const hay = `${rec.rr} ${rec.fqdn} ${rec.type} ${rec.content} ${rec.remark ?? ''} ${rec.line ?? ''}`.toLowerCase()
      if (!hay.includes(kw)) return false
    }
    return true
  })
})

// Inline Add / Edit DNS Record Form
const editorMode = ref<'create' | 'edit' | null>(null)
const editingRecord = ref<DNSRecord | null>(null)
const formRR = ref('@')
const formType = ref<DNSRecordType>('A')
const formContent = ref('')
const formTtl = ref<number>(600)
const formProxied = ref<boolean>(false)
const formPriority = ref<string>('')
const formLine = ref<string>('default')
const formRemark = ref<string>('')
const formError = ref<string | null>(null)

const isCloudflare = computed(() => props.domain.provider === 'cloudflare')
const isAliyun = computed(() => props.domain.provider === 'aliyun')
const isDNSPodFamily = computed(
  () => props.domain.provider === 'tencentcloud' || props.domain.provider === 'dnspod',
)
const supportsLine = computed(() => isAliyun.value || isDNSPodFamily.value)
const defaultLine = computed(() => (isAliyun.value ? 'default' : '默认'))
const supportsProxy = computed(
  () => isCloudflare.value && (formType.value === 'A' || formType.value === 'AAAA' || formType.value === 'CNAME'),
)
const supportsPriority = computed(() => formType.value === 'MX' || formType.value === 'SRV')

const previewFqdn = computed(() => {
  const rr = formRR.value.trim().replace(/\.$/, '')
  if (!rr || rr === '@' || rr.toLowerCase() === props.domain.domain.toLowerCase()) {
    return props.domain.domain
  }
  if (rr.toLowerCase().endsWith(`.${props.domain.domain.toLowerCase()}`)) {
    return rr
  }
  return `${rr}.${props.domain.domain}`
})

function closeEditor() {
  editorMode.value = null
  editingRecord.value = null
  formError.value = null
}

function openCreateForm() {
  editorMode.value = 'create'
  editingRecord.value = null
  formRR.value = ''
  formType.value = 'A'
  formContent.value = ''
  formTtl.value = isCloudflare.value ? 1 : 600
  formProxied.value = false
  formPriority.value = ''
  formLine.value = defaultLine.value
  formRemark.value = ''
  formError.value = null
}

function openEditForm(rec: DNSRecord) {
  editorMode.value = 'edit'
  editingRecord.value = rec
  formRR.value = rec.rr || '@'
  const upper = rec.type.toUpperCase() as DNSRecordType
  formType.value = RECORD_TYPES.includes(upper) ? upper : 'A'
  formContent.value = rec.content
  formTtl.value = rec.ttl || (isCloudflare.value ? 1 : 600)
  formProxied.value = Boolean(rec.proxied)
  formPriority.value = rec.priority !== null && rec.priority !== undefined ? String(rec.priority) : ''
  formLine.value = rec.line || defaultLine.value
  formRemark.value = rec.remark || ''
  formError.value = null
}

function submitRecordForm() {
  formError.value = null
  const rr = formRR.value.trim() || '@'
  const content = formContent.value.trim()
  const ttlNum = Number(formTtl.value)

  if (!content) {
    formError.value = '请填写解析记录值。'
    return
  }
  if (!Number.isFinite(ttlNum) || ttlNum < 1) {
    formError.value = 'TTL 必须为大于等于 1 的整数。'
    return
  }

  let priorityVal: number | null | undefined
  if (supportsPriority.value) {
    if (formPriority.value.trim() !== '') {
      const parsedPrio = Number(formPriority.value)
      if (!Number.isFinite(parsedPrio) || parsedPrio < 0) {
        formError.value = '优先级必须为非负整数。'
        return
      }
      priorityVal = Math.round(parsedPrio)
    } else if (formType.value === 'MX') {
      priorityVal = 10
    }
  }

  const payload = {
    rr,
    type: formType.value,
    content,
    ttl: Math.round(ttlNum),
    proxied: supportsProxy.value ? formProxied.value : undefined,
    priority: priorityVal,
    line: supportsLine.value ? formLine.value.trim() || defaultLine.value : undefined,
    remark: formRemark.value.trim() || undefined,
  }

  if (editorMode.value === 'edit' && editingRecord.value) {
    opsStore.requestUpdateDnsRecord(props.domain, editingRecord.value, payload, () => {
      closeEditor()
    })
  } else {
    opsStore.requestCreateDnsRecord(props.domain, payload, () => {
      closeEditor()
    })
  }
}

function handleDeleteRecord(rec: DNSRecord) {
  opsStore.requestDeleteDnsRecord(props.domain, rec, () => {
    if (editingRecord.value?.id === rec.id) {
      closeEditor()
    }
  })
}

async function handleSyncThisDomain() {
  if (isSyncingThisDomain.value) return
  isSyncingThisDomain.value = true
  try {
    await opsStore.syncDomainsFromProviders({
      domainId: props.domain.id,
      accountId: props.domain.providerAccountId || undefined,
      provider: isManagedDnsProvider(props.domain.provider) ? props.domain.provider : undefined,
    })
  } finally {
    isSyncingThisDomain.value = false
  }
}

async function handleLiveRefreshRecords() {
  if (isLiveRefreshing.value) return
  isLiveRefreshing.value = true
  try {
    await opsStore.fetchDomainRecords(props.domain.id, { live: true })
  } finally {
    isLiveRefreshing.value = false
  }
}

function formatDnsLine(line?: string): string {
  if (!line || line === 'default') return '默认'
  return line
}

watch(
  () => [props.domain.id, props.domain.provider] as const,
  ([newId, prov]) => {
    recordSearch.value = ''
    recordTypeFilter.value = 'all'
    closeEditor()
    if (newId && isManagedDnsProvider(prov)) {
      void opsStore.fetchDomainRecords(newId)
    }
  },
  { immediate: true },
)

function openClaudeForDomain() {
  claudeStore.openWithScope({
    type: 'domain',
    targetId: props.domain.id,
    label: `域名：${props.domain.domain}`,
    sublabel: hasExpiry.value
      ? `${displayRegistrar.value || providerLabel.value || '域名'} · 剩 ${props.domain.daysUntilExpiry} 天`
      : dnsStatus.value.badge,
    routePath: route.fullPath,
  })
}
</script>

<template>
  <div class="flex flex-col gap-3.5">
    <!-- 顶栏 -->
    <div class="flex flex-wrap items-start justify-between gap-2">
      <div class="min-w-0 flex-1">
        <div class="flex flex-wrap items-center gap-1.5">
          <Globe class="h-4 w-4 shrink-0 text-marker" />
          <h2 class="font-mono-num truncate text-[15px] font-semibold text-ink">
            {{ domain.domain }}
          </h2>
          <InkBadge :status="domainMeta.badgeStatus" :label="domainMeta.label" size="xs" />
        </div>
        <p class="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-ink-muted">
          <span
            v-if="hasProvider && domain.providerAccountName"
            class="rounded bg-muted/75 px-1.5 py-0.5 text-[11px] font-medium text-ink-2"
          >
            {{ domain.providerAccountName }}
          </span>
          <span v-if="displayRegistrar">{{ displayRegistrar }}</span>
          <span v-if="displayRegistrar && domain.lastSyncedAt">·</span>
          <span v-if="domain.lastSyncedAt" class="font-mono-num text-[11px]">
            同步于 {{ formatObservedTime(domain.lastSyncedAt) }}
          </span>
        </p>
      </div>

      <div class="flex shrink-0 flex-wrap items-center gap-1.5">
        <Button
          v-if="isCertificatesEnabled"
          variant="outline"
          size="xs"
          @click="requestManagedCertificate"
        >
          <ShieldCheck class="h-3 w-3 text-marker" />
          <span>申请托管证书</span>
        </Button>

        <Button
          variant="outline"
          size="xs"
          :disabled="isSyncingThisDomain || opsStore.isSyncingDomains.value"
          @click="handleSyncThisDomain"
        >
          <RefreshCw
            v-if="isSyncingThisDomain || opsStore.isSyncingDomains.value"
            class="h-3 w-3 animate-spin"
          />
          <CloudDownload v-else class="h-3 w-3" />
          <span>{{ isSyncingThisDomain ? '同步中…' : '同步' }}</span>
        </Button>

        <Button variant="outline" size="xs" @click="openClaudeForDomain">
          <MessageSquareText class="h-3.5 w-3.5 text-marker" />
          <span>排查</span>
        </Button>
      </div>
    </div>

    <!-- 同步告警 -->
    <div
      v-if="domain.syncError"
      class="flex items-start gap-2 rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg px-2.5 py-2 text-xs text-ink"
    >
      <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-warn" />
      <span class="break-words text-ink-2">{{ domain.syncError }}</span>
    </div>

    <!-- 临期提醒 -->
    <div
      v-if="isExpiringUrgent"
      class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-2 text-xs text-status-danger"
    >
      <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
      <span>
        将于 <strong class="font-mono-num">{{ domain.expiresAt }}</strong> 到期（剩
        <strong class="font-mono-num">{{ domain.daysUntilExpiry }}</strong> 天）{{
          domain.autoRenew ? '，已开启自动续费' : '，当前为手动续费'
        }}
      </span>
    </div>

    <!-- 基础信息 -->
    <InkCard :seed="`dom-meta-card-${domain.id}`" density="crisp" padding="sm">
      <div class="flex flex-col gap-2.5">
        <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
          <div class="rounded bg-paper-2/60 px-2.5 py-1.5">
            <div class="text-[10px] text-ink-muted">注册商</div>
            <div class="mt-0.5 truncate text-xs font-medium text-ink" :title="displayRegistrar">
              {{ displayRegistrar || '—' }}
            </div>
          </div>

          <div class="rounded bg-paper-2/60 px-2.5 py-1.5">
            <div class="text-[10px] text-ink-muted">到期时间</div>
            <div v-if="hasExpiry" class="mt-0.5 flex flex-wrap items-baseline gap-1">
              <span
                class="font-mono-num text-xs font-semibold"
                :class="isExpiringUrgent ? 'text-status-danger' : 'text-ink'"
              >
                {{ domain.expiresAt }}
              </span>
              <span class="font-mono-num text-[10.5px] text-ink-muted">
                ({{ domain.daysUntilExpiry }}天)
              </span>
            </div>
            <div v-else class="mt-0.5 text-[11px] text-ink-muted">{{ PENDING_REGISTRAR_HINT }}</div>
          </div>

          <div class="rounded bg-paper-2/60 px-2.5 py-1.5">
            <div class="text-[10px] text-ink-muted">注册日期</div>
            <div class="font-mono-num mt-0.5 text-xs font-medium text-ink">
              {{ domain.registeredAt || '—' }}
            </div>
          </div>

          <div class="rounded bg-paper-2/60 px-2.5 py-1.5">
            <div class="text-[10px] text-ink-muted">续费 / DNSSEC</div>
            <div class="mt-0.5 flex flex-wrap items-center gap-1">
              <Badge v-if="hasExpiry" :variant="domain.autoRenew ? 'ok' : 'danger'" size="xs">
                {{ domain.autoRenew ? '自动' : '手动' }}
              </Badge>
              <Badge
                v-if="domain.dnssec || domain.provider === 'cloudflare' || hasExpiry"
                :variant="domain.dnssec ? 'outline' : 'secondary'"
                size="xs"
              >
                <ShieldCheck v-if="domain.dnssec" class="h-3 w-3 text-status-ok" />
                DNSSEC {{ domain.dnssec ? '开' : '关' }}
              </Badge>
              <span v-else class="text-[11px] text-ink-muted">—</span>
            </div>
          </div>
        </div>

        <!-- 真实权威 NS -->
        <div v-if="domain.nameservers.length > 0" class="flex flex-wrap items-center gap-1.5 border-t border-ink-border-subtle pt-2">
          <span class="text-[11px] text-ink-muted">NS</span>
          <span
            v-for="ns in domain.nameservers"
            :key="ns"
            class="font-mono-num inline-flex items-center gap-1 rounded border border-ink-border-subtle bg-paper/80 px-2 py-0.5 text-[11px] text-ink-2"
          >
            <Server class="h-3 w-3 text-ink-faint" />
            {{ ns }}
          </span>
        </div>

        <p v-if="displayOwnerNote" class="border-t border-ink-border-subtle pt-2 text-xs text-ink-2">
          {{ displayOwnerNote }}
        </p>
      </div>
    </InkCard>

    <!-- 关联托管证书摘要与只读观测漂移提示（仅 certificates 插件启用时展示） -->
    <template v-if="isCertificatesEnabled">
      <InkDivider
        :seed="`dom-div-certs-${domain.id}`"
        :label="`托管证书（${linkedManagedCerts.length}）`"
      />

      <InkCard :seed="`dom-certs-card-${domain.id}`" density="crisp" padding="sm">
        <div class="space-y-2.5 text-xs">
          <div
            v-if="domainEndpointDriftAlerts.length > 0"
            class="flex items-start gap-2 rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg px-2.5 py-2 text-[11.5px] text-status-warn"
          >
            <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <div class="min-w-0 space-y-1">
              <div class="font-semibold">
                该域名下有 {{ domainEndpointDriftAlerts.length }} 个主机名入口存在「控制面证书 vs 线上只读 TLS 观测」漂移
              </div>
              <div
                v-for="item in domainEndpointDriftAlerts"
                :key="item.ep.id"
                class="flex flex-wrap items-center gap-1.5 text-[11px] text-ink-2"
              >
                <button
                  type="button"
                  class="font-mono-num cursor-pointer font-semibold text-ink underline decoration-dotted underline-offset-2 hover:text-marker"
                  @click="emit('select-endpoint', item.ep.id)"
                >
                  {{ item.ep.fqdn }}
                </button>
                <span class="font-mono-num">
                  {{
                    item.cert.daysLeft === null
                      ? '控制面未签发'
                      : item.cert.daysLeft < 0
                        ? `控制面已过期 ${Math.abs(item.cert.daysLeft)} 天`
                        : `控制面剩 ${item.cert.daysLeft} 天`
                  }}
                  /
                  {{
                    item.ep.tlsDaysLeft === null
                      ? '线上观测缺测'
                      : item.ep.tlsDaysLeft < 0
                        ? `线上观测已过期 ${Math.abs(item.ep.tlsDaysLeft)} 天`
                        : `线上观测剩 ${item.ep.tlsDaysLeft} 天`
                  }}
                </span>
              </div>
            </div>
          </div>

          <div
            v-if="linkedManagedCerts.length === 0"
            class="flex flex-wrap items-center justify-between gap-2 rounded border border-dashed border-border bg-muted/15 px-3 py-2.5"
          >
            <span class="text-ink-muted">
              当前尚未为 <strong class="font-mono-num text-ink">{{ domain.domain }}</strong> 配置自动托管证书。
            </span>
            <Button size="xs" variant="default" @click="requestManagedCertificate">
              <ShieldCheck class="h-3 w-3" />
              <span>申请托管证书</span>
            </Button>
          </div>

          <div v-else class="space-y-2">
            <div
              v-for="cert in linkedManagedCerts"
              :key="cert.id"
              class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/80 bg-muted/15 px-2.5 py-2"
            >
              <div class="min-w-0 flex-1 space-y-1">
                <div class="flex flex-wrap items-center gap-1.5">
                  <ShieldCheck class="h-3.5 w-3.5 shrink-0 text-marker" />
                  <span class="truncate font-semibold text-ink">{{ cert.name }}</span>
                  <Badge :variant="getCertStatusMeta(cert.status).variant" size="xs">
                    {{ getCertStatusMeta(cert.status).label }}
                  </Badge>
                  <Badge variant="outline" size="xs">
                    {{ getAcmeCaShortLabel(cert.acmeCaProvider) }}
                  </Badge>
                </div>
                <div class="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[11px] text-ink-muted">
                  <span class="font-mono-num text-ink-2">
                    {{
                      cert.daysLeft === null
                        ? '尚未签发'
                        : cert.daysLeft < 0
                          ? `控制面已过期 ${Math.abs(cert.daysLeft)} 天`
                          : `控制面剩余 ${cert.daysLeft} 天`
                    }}
                  </span>
                  <span class="font-mono-num">
                    {{ cert.targetSummary.total > 0 ? `${cert.targetSummary.synced}/${cert.targetSummary.total} 目标已同步` : '仅托管模式' }}
                  </span>
                  <span v-if="cert.targetSummary.pendingCatchup > 0" class="text-status-warn">
                    · 待补发 {{ cert.targetSummary.pendingCatchup }}
                  </span>
                </div>
              </div>
              <Button size="xs" variant="outline" class="shrink-0" @click="goToManagedCertificate(cert.id)">
                <span>查看证书</span>
                <ArrowUpRight class="h-3 w-3" />
              </Button>
            </div>
          </div>
        </div>
      </InkCard>
    </template>

    <!-- 情况 A：DNS 在外部 / 未接入当前服务商（简洁一行提示 + 配置入口，不显示死解析表） -->
    <div
      v-if="!hasProvider"
      class="flex flex-wrap items-center justify-between gap-2.5 rounded-md border border-border bg-muted/35 px-3 py-2.5 text-xs"
    >
      <span class="font-medium text-ink-2">{{ externalDnsNotice }}</span>
      <Button size="xs" variant="outline" @click="emit('open-provider-config')">
        <Settings2 class="h-3 w-3" />
        <span>{{ configButtonLabel }}</span>
      </Button>
    </div>

    <!-- 情况 B：已托管权威 DNS 解析记录表 -->
    <template v-else>
      <InkDivider :seed="`dom-div-dns-${domain.id}`" :label="`权威 DNS 解析记录（${records.length}）`" />

      <InkCard :seed="`dom-dns-card-${domain.id}`" density="crisp" padding="sm">
        <div class="flex flex-col gap-2.5">
          <!-- 工具栏 -->
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
              <span
                class="inline-flex items-center rounded border px-1.5 py-0.5 text-[10.5px] font-medium leading-none"
                :class="getDnsProviderBadgeClass(domain)"
              >
                {{ dnsStatus.badge }}
              </span>
              <span class="font-mono-num">{{ records.length }} 条</span>
              <span v-if="recordsResponse?.lastSyncedAt" class="font-mono-num text-ink-faint">
                · {{ formatObservedTime(recordsResponse.lastSyncedAt) }}
              </span>
            </div>

            <div class="flex items-center gap-1.5">
              <Button
                size="xs"
                variant="ghost"
                :disabled="isLiveRefreshing || isLoadingRecords"
                @click="handleLiveRefreshRecords"
              >
                <RefreshCw
                  class="h-3 w-3"
                  :class="isLiveRefreshing || isLoadingRecords ? 'animate-spin' : ''"
                />
                <span>{{ isLiveRefreshing ? '拉取中…' : '刷新' }}</span>
              </Button>

              <Button
                size="xs"
                variant="default"
                @click="editorMode === 'create' ? closeEditor() : openCreateForm()"
              >
                <X v-if="editorMode === 'create'" class="h-3 w-3" />
                <Plus v-else class="h-3 w-3" />
                <span>{{ editorMode === 'create' ? '收起' : '新增记录' }}</span>
              </Button>
            </div>
          </div>

          <div
            v-if="recordsError"
            class="flex items-start gap-1.5 rounded border border-[var(--ll-danger-border)] bg-status-danger-bg px-2.5 py-1.5 text-[11px] text-status-danger"
          >
            <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span>{{ recordsError }}</span>
          </div>

          <div
            v-if="recordsWarnings.length > 0"
            class="flex items-start gap-1.5 rounded border border-[var(--ll-warn-border)] bg-status-warn-bg px-2.5 py-1.5 text-[11px] text-ink-2"
          >
            <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-warn" />
            <div class="space-y-0.5">
              <p v-for="(w, idx) in recordsWarnings" :key="idx">{{ w }}</p>
            </div>
          </div>

          <!-- 内联 新增/编辑 表单（严格走 KernelConfirmDialog） -->
          <form
            v-if="editorMode !== null"
            class="space-y-2.5 rounded-md border border-border bg-muted/30 p-3 text-xs"
            @submit.prevent="submitRecordForm"
          >
            <div class="flex items-center justify-between gap-2">
              <span class="font-medium text-ink">
                {{ editorMode === 'edit' ? '编辑解析记录' : '新增解析记录' }}
              </span>
              <button
                type="button"
                class="inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded text-ink-muted hover:bg-muted hover:text-ink"
                aria-label="关闭表单"
                @click="closeEditor"
              >
                <X class="h-3.5 w-3.5" />
              </button>
            </div>

            <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
              <label class="block space-y-1 sm:col-span-2">
                <span class="text-[11px] font-medium text-ink-muted">主机记录 (RR)</span>
                <Input v-model="formRR" size="sm" mono placeholder="@、www 或 api" />
                <span class="font-mono-num block truncate text-[10.5px] text-ink-faint">
                  {{ previewFqdn }}
                </span>
              </label>

              <label class="block space-y-1">
                <span class="text-[11px] font-medium text-ink-muted">类型</span>
                <select
                  v-model="formType"
                  aria-label="记录类型"
                  class="h-8 w-full rounded-md border border-border bg-card px-2 text-xs font-medium text-foreground focus:border-ring focus:outline-none"
                >
                  <option v-for="rt in RECORD_TYPES" :key="rt" :value="rt">{{ rt }}</option>
                </select>
              </label>
            </div>

            <label class="block space-y-1">
              <span class="text-[11px] font-medium text-ink-muted">记录值</span>
              <Input v-model="formContent" size="sm" mono placeholder="IP 地址或目标域名" />
            </label>

            <div class="grid grid-cols-2 gap-2 sm:grid-cols-3">
              <label class="block space-y-1">
                <span class="text-[11px] font-medium text-ink-muted">TTL (秒)</span>
                <Input v-model.number="formTtl" type="number" size="sm" mono :min="1" />
                <span class="block text-[10px] text-ink-faint">
                  {{ isCloudflare ? '1 = 自动' : '免费版 ≥ 600' }}
                </span>
              </label>

              <label v-if="supportsPriority" class="block space-y-1">
                <span class="text-[11px] font-medium text-ink-muted">优先级</span>
                <Input v-model="formPriority" type="number" size="sm" mono placeholder="10" />
              </label>

              <label v-if="supportsLine" class="block space-y-1">
                <span class="text-[11px] font-medium text-ink-muted">线路</span>
                <Input v-model="formLine" size="sm" mono :placeholder="defaultLine" />
              </label>

              <div
                v-if="supportsProxy"
                class="flex flex-col justify-center gap-1 rounded-md border border-border/80 bg-card px-2.5 py-1.5"
              >
                <label class="flex cursor-pointer items-center gap-1.5 text-[11px] font-medium text-ink">
                  <input
                    v-model="formProxied"
                    type="checkbox"
                    class="h-3.5 w-3.5 rounded border-border accent-primary"
                  />
                  <span>Cloudflare 代理</span>
                </label>
                <span class="text-[10px] text-ink-faint">
                  {{ formProxied ? '已代理' : '仅 DNS' }}
                </span>
              </div>
            </div>

            <label class="block space-y-1">
              <span class="text-[11px] font-medium text-ink-muted">备注（可选）</span>
              <Input v-model="formRemark" size="sm" placeholder="记录用途" />
            </label>

            <p v-if="formError" class="text-[11px] text-status-danger">{{ formError }}</p>

            <div class="flex items-center justify-end gap-1.5 border-t border-border/80 pt-2">
              <Button type="button" size="xs" variant="ghost" @click="closeEditor">取消</Button>
              <Button type="submit" size="xs" variant="default">
                {{ editorMode === 'edit' ? '保存修改' : '提交新增' }}
              </Button>
            </div>
          </form>

          <!-- 筛选（records > 5 时展示） -->
          <div v-if="records.length > 5" class="flex flex-wrap items-center gap-2">
            <div class="relative min-w-[160px] flex-1">
              <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
              <Input
                v-model="recordSearch"
                size="sm"
                placeholder="搜索主机记录或值…"
                class="pl-8"
              />
            </div>
            <div class="flex flex-wrap items-center gap-1">
              <button
                v-for="opt in FILTER_TYPE_OPTIONS"
                :key="opt.value"
                type="button"
                class="cursor-pointer rounded border px-1.5 py-0.5 text-[10.5px] font-medium transition-colors"
                :class="
                  recordTypeFilter === opt.value
                    ? 'border-primary bg-primary text-primary-foreground'
                    : 'border-border/70 bg-muted/35 text-ink-muted hover:text-ink'
                "
                @click="recordTypeFilter = opt.value"
              >
                {{ opt.label }}
              </button>
            </div>
          </div>

          <!-- 列表/表格 -->
          <div
            v-if="isLoadingRecords && records.length === 0"
            class="flex items-center gap-2 py-4 text-xs text-ink-muted"
          >
            <RefreshCw class="h-3.5 w-3.5 animate-spin" />
            <span>加载解析记录中…</span>
          </div>

          <div
            v-else-if="records.length === 0"
            class="rounded-md border border-dashed border-border py-4 text-center text-xs text-ink-muted"
          >
            暂无解析记录。
          </div>

          <div
            v-else-if="filteredRecords.length === 0"
            class="rounded-md border border-dashed border-border py-3 text-center text-xs text-ink-muted"
          >
            没有匹配的解析记录。
          </div>

          <div v-else class="overflow-x-auto rounded-md border border-border/80 bg-card">
            <table class="w-full min-w-[540px] border-collapse text-left text-xs">
              <thead>
                <tr class="border-b border-border bg-muted/45 text-[11px] text-muted-foreground">
                  <th class="px-2.5 py-1.5 font-medium">主机记录</th>
                  <th class="px-2 py-1.5 font-medium">类型</th>
                  <th class="px-2 py-1.5 font-medium">记录值</th>
                  <th class="px-2 py-1.5 font-medium">TTL</th>
                  <th class="px-2 py-1.5 font-medium">{{ isCloudflare ? '代理' : '线路' }}</th>
                  <th class="px-2.5 py-1.5 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-border/70">
                <tr
                  v-for="rec in filteredRecords"
                  :key="rec.id"
                  class="transition-colors hover:bg-muted/25"
                >
                  <td
                    class="font-mono-num max-w-[140px] truncate px-2.5 py-1.5 font-semibold text-ink"
                    :title="rec.fqdn"
                  >
                    {{ rec.rr || '@' }}
                  </td>
                  <td class="whitespace-nowrap px-2 py-1.5">
                    <span
                      class="font-mono-num inline-flex items-center rounded border px-1.5 py-0.5 text-[10.5px] font-semibold leading-none"
                      :class="getDnsRecordTypeClass(rec.type)"
                    >
                      {{ rec.type }}
                    </span>
                  </td>
                  <td class="max-w-[200px] px-2 py-1.5">
                    <div
                      class="font-mono-num truncate text-[11.5px] text-ink-2"
                      :title="rec.content"
                    >
                      {{ rec.content }}
                    </div>
                    <div
                      v-if="rec.remark"
                      class="truncate text-[10px] text-ink-faint"
                      :title="rec.remark"
                    >
                      {{ rec.remark }}
                    </div>
                  </td>
                  <td class="font-mono-num whitespace-nowrap px-2 py-1.5 text-[11px] text-ink-muted">
                    {{ formatDnsTtl(rec.ttl, domain.provider) }}
                  </td>
                  <td class="whitespace-nowrap px-2 py-1.5">
                    <Badge
                      v-if="isCloudflare && rec.proxied !== null && rec.proxied !== undefined"
                      :variant="rec.proxied ? 'warn' : 'secondary'"
                      size="xs"
                    >
                      <Cloud v-if="rec.proxied" class="h-2.5 w-2.5" />
                      <span>{{ rec.proxied ? '代理' : '仅 DNS' }}</span>
                    </Badge>
                    <span
                      v-else-if="supportsLine"
                      class="text-[11px] text-ink-muted"
                    >
                      {{ formatDnsLine(rec.line) }}
                    </span>
                    <span v-else class="text-[11px] text-ink-faint">—</span>
                  </td>
                  <td class="whitespace-nowrap px-2.5 py-1.5 text-right">
                    <div class="inline-flex items-center gap-0.5">
                      <button
                        type="button"
                        class="inline-flex h-6 cursor-pointer items-center gap-0.5 rounded px-1.5 text-[11px] text-ink-muted hover:bg-muted hover:text-ink"
                        @click="openEditForm(rec)"
                      >
                        <Pencil class="h-3 w-3" />
                        <span>编辑</span>
                      </button>
                      <button
                        type="button"
                        class="inline-flex h-6 cursor-pointer items-center gap-0.5 rounded px-1.5 text-[11px] text-ink-muted hover:bg-status-danger-bg hover:text-status-danger"
                        @click="handleDeleteRecord(rec)"
                      >
                        <Trash2 class="h-3 w-3" />
                        <span>删除</span>
                      </button>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </InkCard>
    </template>

    <!-- 关联站点 -->
    <template v-if="childEndpoints.length > 0">
      <InkDivider :seed="`dom-div-eps-${domain.id}`" :label="`关联站点（${childEndpoints.length}）`" />

      <div class="flex flex-col gap-1.5">
        <InkCard
          v-for="ep in childEndpoints"
          :key="ep.id"
          :seed="`dom-child-ep-${ep.id}`"
          :status="getEndpointHealthMeta(ep.endpointHealth).cardStatus"
          interactive
          padding="xs"
          role="button"
          tabindex="0"
          @click="emit('select-endpoint', ep.id)"
          @keydown.enter.prevent="emit('select-endpoint', ep.id)"
          @keydown.space.prevent="emit('select-endpoint', ep.id)"
        >
          <div class="flex items-center justify-between gap-2">
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-1.5">
                <span class="font-mono-num truncate text-xs font-semibold text-ink">{{ ep.fqdn }}</span>
                <Badge variant="outline" size="xs" mono>{{ ep.recordType }}</Badge>
                <InkBadge
                  :status="getEndpointHealthMeta(ep.endpointHealth).badgeStatus"
                  :label="getEndpointHealthMeta(ep.endpointHealth).label"
                  size="xs"
                />
              </div>
              <div class="font-mono-num mt-0.5 flex flex-wrap items-center gap-x-2 text-[11px] text-ink-muted">
                <span>{{ getEndpointDnsStatusMeta(ep).inlineLabel }}</span>
                <span>·</span>
                <span>TLS {{ formatTlsDaysLeft(ep.tlsDaysLeft) }}</span>
                <span>·</span>
                <span>{{ formatHttpSummary(ep) }}</span>
              </div>
            </div>
            <ArrowUpRight class="h-3.5 w-3.5 shrink-0 text-ink-faint" />
          </div>
        </InkCard>
      </div>
    </template>
  </div>
</template>
