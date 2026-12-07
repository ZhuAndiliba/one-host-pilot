<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  Copy,
  Globe,
  Link2,
  RefreshCw,
  Save,
  ShieldCheck,
  Sparkles,
  XCircle,
} from 'lucide-vue-next'
import { Badge, Button, Input, Select, Sheet, Switch } from '@/components/ui'
import type { SelectOption } from '@/components/ui/types'
import type { ManagedCertificateFormPrefill } from './certificateObservation'
import {
  CERT_KEY_ALGO_META,
  computeAcmeChallengeFqdn,
  getAcmeCaShortLabel,
  useCertificatesStore,
} from '@/stores/certificates'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type {
  ACMEAccountDTO,
  CertificateDomainValidationRule,
  CertKeyAlgorithm,
  CertValidationMode,
  DNSProviderAccountDTO,
  ManagedCertificateDTO,
  VerifyCNAMEDelegationItemInput,
  VerifyCNAMEDelegationResultItem,
} from '@/types/domain'

const props = defineProps<{
  open: boolean
  editingCert: ManagedCertificateDTO | null
  prefill?: ManagedCertificateFormPrefill | null
  acmeAccounts: ACMEAccountDTO[]
  dnsAccounts: DNSProviderAccountDTO[]
}>()

const emit = defineEmits<{
  'update:open': [open: boolean]
  saved: [cert: ManagedCertificateDTO]
}>()

const certStore = useCertificatesStore()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()

const isEdit = computed(() => props.editingCert !== null)
const isDomainsEnabled = computed(() => pluginStore.isEnabled('domains'))
const registeredDomains = computed(() => opsStore.registeredDomains.value)
const hostnameEndpoints = computed(() => opsStore.hostnameEndpoints.value)

// Form state
const inputMode = ref<'manual' | 'import_domain' | 'import_endpoint'>('manual')
const selectedImportDomainId = ref('')
const includeWildcardOnImport = ref(true)
const selectedImportEndpointId = ref('')

const name = ref('')
const acmeAccountId = ref('')
const domainsText = ref('')
const registeredDomainId = ref('')
const hostnameEndpointId = ref('')
const keyAlgorithm = ref<CertKeyAlgorithm>('ec256')
const validationMode = ref<CertValidationMode>('direct')
const defaultDnsAccountId = ref('')
const delegationTargetFqdn = ref('')
const autoRenew = ref(true)
const renewBeforeDays = ref('30')

interface DomainOverrideDraft {
  enabled: boolean
  mode: CertValidationMode
  dnsAccountId: string
  delegationTargetFqdn: string
}

const perDomainOverrides = ref<Record<string, DomainOverrideDraft>>({})
const saving = ref(false)
const formError = ref<string | null>(null)

// One-click CNAME check state
const verifyingCname = ref(false)
const cnameResults = ref<VerifyCNAMEDelegationResultItem[]>([])
const cnameSummaryMsg = ref<string | null>(null)
const cnameVerifyError = ref<string | null>(null)
const copiedGuidance = ref<string | null>(null)

const KEY_ALGO_LIST: CertKeyAlgorithm[] = ['ec256', 'rsa2048', 'rsa4096']

function normalizeDomainToken(raw: string): string {
  return raw.trim().toLowerCase().replace(/\.+$/, '')
}

const parsedDomains = computed<string[]>(() => {
  const parts = domainsText.value
    .split(/[\n,;\s]+/)
    .map(normalizeDomainToken)
    .filter(Boolean)
  const seen = new Set<string>()
  const out: string[] = []
  for (const p of parts) {
    if (!seen.has(p)) {
      seen.add(p)
      out.push(p)
    }
  }
  return out
})

const acmeOptions = computed<SelectOption[]>(() =>
  props.acmeAccounts.map((a) => ({
    value: a.id,
    label: `${a.name} · ${getAcmeCaShortLabel(a.caProvider)}${a.isDefault ? '（默认）' : ''}`,
  })),
)

const dnsAccountOptions = computed<SelectOption[]>(() => [
  { value: '', label: '未选择（由单域规则指定）' },
  ...props.dnsAccounts.map((a) => ({
    value: a.id,
    label: `${a.name} (${a.provider})${a.enabled ? '' : ' [已禁用]'}`,
  })),
])

const importDomainOptions = computed<SelectOption[]>(() => [
  { value: '', label: '选择已有注册域…' },
  ...registeredDomains.value.map((d) => ({
    value: d.id,
    label: `${d.domain}${d.providerAccountName ? ` · ${d.providerAccountName}` : ''}`,
  })),
])

const importEndpointOptions = computed<SelectOption[]>(() => [
  { value: '', label: '选择已有主机名入口…' },
  ...hostnameEndpoints.value.map((ep) => {
    const linkedServiceName = ep.linkedServiceId ? opsStore.serviceById(ep.linkedServiceId)?.name : undefined
    return {
      value: ep.id,
      label: `${ep.fqdn}${linkedServiceName ? ` · ${linkedServiceName}` : ''}`,
    }
  }),
])

const effectiveCnameItems = computed<VerifyCNAMEDelegationItemInput[]>(() => {
  const items: VerifyCNAMEDelegationItemInput[] = []
  for (const dom of parsedDomains.value) {
    const ov = perDomainOverrides.value[dom]
    const mode = ov?.enabled ? ov.mode : validationMode.value
    if (mode !== 'cname_delegation') continue
    const target = (ov?.enabled && ov.delegationTargetFqdn.trim()) || delegationTargetFqdn.value.trim()
    items.push({
      domain: dom,
      delegationTargetFqdn: target,
    })
  }
  return items
})

function resetFromProps() {
  formError.value = null
  cnameResults.value = []
  cnameSummaryMsg.value = null
  cnameVerifyError.value = null
  selectedImportDomainId.value = ''
  selectedImportEndpointId.value = ''

  const c = props.editingCert
  if (c) {
    inputMode.value = 'manual'
    name.value = c.name
    acmeAccountId.value = c.acmeAccountId
    domainsText.value = c.domains.join('\n')
    registeredDomainId.value = c.registeredDomainId ?? ''
    hostnameEndpointId.value = c.hostnameEndpointId ?? ''
    keyAlgorithm.value = c.keyAlgorithm || 'ec256'
    validationMode.value = c.validationMode || 'direct'
    defaultDnsAccountId.value = c.defaultDnsAccountId ?? ''
    delegationTargetFqdn.value = c.delegationTargetFqdn ?? ''
    autoRenew.value = c.autoRenew
    renewBeforeDays.value = String(c.renewBeforeDays || 30)

    const overrides: Record<string, DomainOverrideDraft> = {}
    for (const r of c.validationRules) {
      overrides[r.domain] = {
        enabled: true,
        mode: r.mode,
        dnsAccountId: r.dnsAccountId ?? '',
        delegationTargetFqdn: r.delegationTargetFqdn ?? '',
      }
    }
    perDomainOverrides.value = overrides
    return
  }

  inputMode.value = 'manual'
  const pf = props.prefill
  const prefillDomains = (pf?.domains ?? []).map(normalizeDomainToken).filter(Boolean)
  name.value = pf?.name?.trim() || (prefillDomains.length > 0 ? prefillDomains[0]! : '')
  const defaultAcme = props.acmeAccounts.find((a) => a.isDefault) ?? props.acmeAccounts[0]
  acmeAccountId.value = defaultAcme?.id ?? ''
  domainsText.value = prefillDomains.join('\n')
  registeredDomainId.value = pf?.registeredDomainId ?? ''
  hostnameEndpointId.value = pf?.hostnameEndpointId ?? ''
  keyAlgorithm.value = 'ec256'
  validationMode.value = 'direct'

  const preferredDnsId =
    pf?.defaultDnsAccountId ||
    (pf?.registeredDomainId
      ? registeredDomains.value.find((d) => d.id === pf.registeredDomainId)?.providerAccountId
      : '') ||
    ''
  const matchedPreferredDns = preferredDnsId
    ? props.dnsAccounts.find((d) => d.id === preferredDnsId)
    : undefined
  const firstEnabledDns = props.dnsAccounts.find((d) => d.enabled) ?? props.dnsAccounts[0]
  defaultDnsAccountId.value = matchedPreferredDns?.id ?? firstEnabledDns?.id ?? ''

  delegationTargetFqdn.value = ''
  autoRenew.value = true
  renewBeforeDays.value = '30'
  perDomainOverrides.value = {}
}

watch(
  [() => props.open, () => props.editingCert?.id ?? null, () => props.prefill],
  ([openNow]) => {
    if (openNow) {
      resetFromProps()
    }
  },
  { immediate: true },
)

// Cold-navigation resilience: hydrate default ACME/DNS selection if accounts arrive after sheet opens.
watch(
  [() => props.acmeAccounts, () => props.dnsAccounts],
  ([acmes, dnss]) => {
    if (!props.open || isEdit.value) return
    if (!acmeAccountId.value && acmes.length > 0) {
      const def = acmes.find((a) => a.isDefault) ?? acmes[0]
      acmeAccountId.value = def?.id ?? ''
    }
    if (dnss.length > 0) {
      const preferredId =
        props.prefill?.defaultDnsAccountId ||
        (registeredDomainId.value
          ? registeredDomains.value.find((d) => d.id === registeredDomainId.value)?.providerAccountId
          : '') ||
        ''
      if (preferredId && dnss.some((d) => d.id === preferredId) && defaultDnsAccountId.value !== preferredId) {
        defaultDnsAccountId.value = preferredId
      } else if (!defaultDnsAccountId.value) {
        const firstEnabled = dnss.find((d) => d.enabled) ?? dnss[0]
        defaultDnsAccountId.value = firstEnabled?.id ?? ''
      }
    }
  },
)

function applyImportRegisteredDomain(domainId: string) {
  selectedImportDomainId.value = domainId
  const dom = registeredDomains.value.find((d) => d.id === domainId)
  if (!dom) return
  registeredDomainId.value = dom.id
  hostnameEndpointId.value = ''
  const list = includeWildcardOnImport.value ? [dom.domain, `*.${dom.domain}`] : [dom.domain]
  domainsText.value = list.join('\n')
  if (!name.value.trim()) {
    name.value = includeWildcardOnImport.value ? `${dom.domain} 通配符证书` : dom.domain
  }
  if (dom.providerAccountId) {
    defaultDnsAccountId.value = dom.providerAccountId
  }
}

watch(includeWildcardOnImport, () => {
  if (inputMode.value === 'import_domain' && selectedImportDomainId.value) {
    applyImportRegisteredDomain(selectedImportDomainId.value)
  }
})

function applyImportHostnameEndpoint(endpointId: string) {
  selectedImportEndpointId.value = endpointId
  const ep = hostnameEndpoints.value.find((e) => e.id === endpointId)
  if (!ep) return
  hostnameEndpointId.value = ep.id
  registeredDomainId.value = ep.registeredDomainId ?? ''
  domainsText.value = ep.fqdn
  if (!name.value.trim()) {
    name.value = ep.fqdn
  }
  const parentDomain = registeredDomains.value.find((d) => d.id === ep.registeredDomainId)
  if (parentDomain?.providerAccountId) {
    defaultDnsAccountId.value = parentDomain.providerAccountId
  }
}

function getDomainOverride(domain: string): DomainOverrideDraft {
  return (
    perDomainOverrides.value[domain] ?? {
      enabled: false,
      mode: validationMode.value,
      dnsAccountId: defaultDnsAccountId.value,
      delegationTargetFqdn: delegationTargetFqdn.value,
    }
  )
}

function toggleDomainOverride(domain: string, enabled: boolean) {
  const prev = getDomainOverride(domain)
  perDomainOverrides.value = {
    ...perDomainOverrides.value,
    [domain]: {
      ...prev,
      enabled,
      mode: enabled ? prev.mode : validationMode.value,
    },
  }
}

function updateDomainOverrideField<K extends keyof DomainOverrideDraft>(
  domain: string,
  field: K,
  value: DomainOverrideDraft[K],
) {
  const prev = getDomainOverride(domain)
  perDomainOverrides.value = {
    ...perDomainOverrides.value,
    [domain]: {
      ...prev,
      enabled: true,
      [field]: value,
    },
  }
}

async function copyGuidance(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copiedGuidance.value = text
    setTimeout(() => {
      if (copiedGuidance.value === text) copiedGuidance.value = null
    }, 1800)
  } catch {
    // ignore clipboard restrictions
  }
}

async function handleVerifyCname() {
  cnameVerifyError.value = null
  cnameSummaryMsg.value = null
  cnameResults.value = []

  const validItems = effectiveCnameItems.value.filter((it) => it.delegationTargetFqdn.trim() !== '')
  if (validItems.length === 0) {
    cnameVerifyError.value = '请先为需要 CNAME 验证委派的域名填写委派目标 FQDN。'
    return
  }

  verifyingCname.value = true
  try {
    const resp = await certStore.verifyCnameDelegation({ items: validItems })
    cnameResults.value = resp.results
    cnameSummaryMsg.value = resp.message
  } catch (err) {
    cnameVerifyError.value = err instanceof Error ? err.message : 'CNAME 委派检测失败'
  } finally {
    verifyingCname.value = false
  }
}

async function handleSubmit() {
  formError.value = null
  const domains = parsedDomains.value
  if (domains.length === 0) {
    formError.value = '请至少填写一个有效域名（支持单域、多域 SAN 或通配符 *.example.com）。'
    return
  }
  if (!acmeAccountId.value) {
    formError.value = '请先选择签发所用的 ACME 账户。'
    return
  }
  const daysNum = Number(renewBeforeDays.value)
  if (!Number.isInteger(daysNum) || daysNum < 1 || daysNum > 90) {
    formError.value = '提前续期天数必须为 1 至 90 之间的整数。'
    return
  }

  const rules: CertificateDomainValidationRule[] = []
  for (const dom of domains) {
    const ov = perDomainOverrides.value[dom]
    if (ov?.enabled) {
      rules.push({
        domain: dom,
        mode: ov.mode,
        dnsAccountId: ov.dnsAccountId || undefined,
        delegationTargetFqdn:
          ov.mode === 'cname_delegation' ? ov.delegationTargetFqdn.trim() || undefined : undefined,
      })
    }
  }

  saving.value = true
  try {
    const payload = {
      name: name.value.trim() || domains[0],
      acmeAccountId: acmeAccountId.value,
      domains,
      registeredDomainId: registeredDomainId.value || undefined,
      hostnameEndpointId: hostnameEndpointId.value || undefined,
      keyAlgorithm: keyAlgorithm.value,
      validationMode: validationMode.value,
      defaultDnsAccountId: defaultDnsAccountId.value || undefined,
      delegationTargetFqdn:
        validationMode.value === 'cname_delegation'
          ? delegationTargetFqdn.value.trim() || undefined
          : undefined,
      validationRules: rules,
      autoRenew: autoRenew.value,
      renewBeforeDays: daysNum,
    }
    const resp = isEdit.value
      ? await certStore.updateCertificate(props.editingCert!.id, payload)
      : await certStore.createCertificate(payload)
    if (resp.certificate) {
      emit('saved', resp.certificate)
    }
    emit('update:open', false)
  } catch (err) {
    formError.value = err instanceof Error ? err.message : '保存托管证书失败'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <Sheet
    :open="open"
    size="lg"
    :title="isEdit ? `编辑托管证书 · ${editingCert?.name}` : '新建托管证书'"
    description="支持从已有注册域 / 主机名入口快捷带入，或手工录入单域、多域 SAN 与通配符域名；统一采用 DNS-01 与可选 CNAME 验证委派。"
    @update:open="emit('update:open', $event)"
  >
    <form id="managed-cert-form" class="space-y-4 text-xs" @submit.prevent="handleSubmit">
      <div
        v-if="!isEdit && prefill && (prefill.domains?.length || prefill.registeredDomainId || prefill.hostnameEndpointId)"
        class="flex items-start gap-2 rounded-md border border-[var(--ll-marker-border)] bg-muted/30 px-3 py-2 text-[11.5px] text-ink-2"
      >
        <Sparkles class="mt-0.5 h-3.5 w-3.5 shrink-0 text-marker" />
        <div class="min-w-0">
          <span class="font-medium text-ink">已从{{ prefill.sourceLabel || '跨页快捷入口' }}自动带入域名与关联上下文。</span>
          <span> 请核对覆盖域名、ACME 账户与共享 DNS 账号后保存。</span>
        </div>
      </div>

      <!-- 双轨域名接入 -->
      <section class="space-y-2.5 rounded-lg border border-border bg-muted/15 p-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="inline-flex items-center gap-1.5 text-xs font-semibold text-ink">
            <Globe class="h-3.5 w-3.5 text-ink-muted" />
            <span>覆盖域名（双轨接入）</span>
          </span>
          <div
            v-if="isDomainsEnabled && (registeredDomains.length > 0 || hostnameEndpoints.length > 0)"
            role="group"
            aria-label="域名来源"
            class="inline-flex rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-0.5 text-[11px]"
          >
            <button
              type="button"
              class="cursor-pointer rounded-[4px] px-2 py-0.5 font-medium transition-all"
              :class="inputMode === 'manual' ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]' : 'text-ink-muted hover:text-ink'"
              @click="inputMode = 'manual'"
            >
              手工录入
            </button>
            <button
              v-if="registeredDomains.length > 0"
              type="button"
              class="cursor-pointer rounded-[4px] px-2 py-0.5 font-medium transition-all"
              :class="inputMode === 'import_domain' ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]' : 'text-ink-muted hover:text-ink'"
              @click="inputMode = 'import_domain'"
            >
              从注册域带入
            </button>
            <button
              v-if="hostnameEndpoints.length > 0"
              type="button"
              class="cursor-pointer rounded-[4px] px-2 py-0.5 font-medium transition-all"
              :class="inputMode === 'import_endpoint' ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]' : 'text-ink-muted hover:text-ink'"
              @click="inputMode = 'import_endpoint'"
            >
              从主机名入口带入
            </button>
          </div>
        </div>

        <!-- 从注册域快捷带入 -->
        <div v-if="inputMode === 'import_domain'" class="space-y-2 rounded-md border border-border/80 bg-card p-2.5">
          <div class="flex flex-wrap items-center gap-2">
            <Select
              :model-value="selectedImportDomainId"
              :options="importDomainOptions"
              placeholder="选择注册域"
              aria-label="选择注册域"
              class="min-w-[220px] flex-1"
              @update:model-value="applyImportRegisteredDomain"
            />
            <label class="inline-flex cursor-pointer items-center gap-1.5 text-[11px] text-ink-2">
              <Switch
                :model-value="includeWildcardOnImport"
                aria-label="同时覆盖泛域名"
                @update:model-value="includeWildcardOnImport = $event"
              />
              <span>含泛域名 (*.domain)</span>
            </label>
          </div>
          <p class="text-[11px] text-ink-muted">
            将自动带入该注册域及已绑定的共享 DNS 账号，你仍可在下方增删多域 SAN。
          </p>
        </div>

        <!-- 从主机名入口快捷带入 -->
        <div v-if="inputMode === 'import_endpoint'" class="space-y-2 rounded-md border border-border/80 bg-card p-2.5">
          <Select
            :model-value="selectedImportEndpointId"
            :options="importEndpointOptions"
            placeholder="选择主机名入口"
            aria-label="选择主机名入口"
            class="w-full"
            @update:model-value="applyImportHostnameEndpoint"
          />
          <p class="text-[11px] text-ink-muted">
            将带入入口 FQDN 并自动关联所属注册域的共享 DNS 账号；签发不会覆写该入口的只读 HTTPS 观测。
          </p>
        </div>

        <label class="block space-y-1">
          <span class="text-[11px] font-medium text-ink-muted">
            域名列表（每行一个或逗号分隔，支持单域、多域 SAN 与通配符 *.example.com）
          </span>
          <textarea
            v-model="domainsText"
            rows="3"
            class="font-mono-num w-full rounded-[6px] border border-border bg-card px-2.5 py-2 text-xs text-ink outline-none transition-colors placeholder:text-ink-faint focus:border-[var(--ds-gray-alpha-600)]"
            placeholder="example.com&#10;*.example.com"
          />
        </label>

        <div v-if="parsedDomains.length > 0" class="flex flex-wrap items-center gap-1.5">
          <Badge
            v-for="dom in parsedDomains"
            :key="dom"
            :variant="dom.startsWith('*.') ? 'default' : 'secondary'"
            size="xs"
            mono
          >
            {{ dom }}
          </Badge>
        </div>
      </section>

      <!-- 基本信息与密钥算法 -->
      <section class="grid gap-3 sm:grid-cols-2">
        <label class="block space-y-1">
          <span class="text-[11px] font-medium text-ink-muted">证书名称（留空默认主域名）</span>
          <Input
            v-model="name"
            size="sm"
            placeholder="例如：主站通配符证书"
          />
        </label>

        <div class="space-y-1">
          <span class="text-[11px] font-medium text-ink-muted">ACME 签发账户（必填）</span>
          <Select
            v-model="acmeAccountId"
            :options="acmeOptions"
            placeholder="选择 ACME 账户"
            aria-label="选择 ACME 账户"
            class="w-full"
          />
        </div>
      </section>

      <section class="space-y-1.5">
        <span class="text-[11px] font-medium text-ink-muted">私钥算法</span>
        <div
          role="group"
          aria-label="选择密钥算法"
          class="grid grid-cols-3 gap-1.5 rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-1"
        >
          <button
            v-for="algo in KEY_ALGO_LIST"
            :key="algo"
            type="button"
            class="flex h-7 cursor-pointer items-center justify-center rounded-[4px] px-2 text-xs font-medium transition-all"
            :class="
              keyAlgorithm === algo
                ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]'
                : 'text-ink-muted hover:text-ink'
            "
            @click="keyAlgorithm = algo"
          >
            {{ CERT_KEY_ALGO_META[algo].shortLabel }}
          </button>
        </div>
        <p class="text-[11px] text-ink-muted">{{ CERT_KEY_ALGO_META[keyAlgorithm].description }}</p>
      </section>

      <!-- DNS-01 验证方式与 CNAME 验证委派 -->
      <section class="space-y-3 rounded-lg border border-border bg-muted/15 p-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="inline-flex items-center gap-1.5 text-xs font-semibold text-ink">
            <Link2 class="h-3.5 w-3.5 text-ink-muted" />
            <span>DNS-01 验证与 CNAME 验证委派</span>
          </span>
          <div
            role="group"
            aria-label="默认验证模式"
            class="inline-flex rounded-[6px] border border-border bg-[var(--ds-gray-100)] p-0.5 text-[11px]"
          >
            <button
              type="button"
              class="cursor-pointer rounded-[4px] px-2 py-0.5 font-medium transition-all"
              :class="validationMode === 'direct' ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]' : 'text-ink-muted hover:text-ink'"
              @click="validationMode = 'direct'"
            >
              直连 DNS 账号
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-[4px] px-2 py-0.5 font-medium transition-all"
              :class="validationMode === 'cname_delegation' ? 'bg-card text-ink shadow-[var(--ds-shadow-small)]' : 'text-ink-muted hover:text-ink'"
              @click="validationMode = 'cname_delegation'"
            >
              CNAME 验证委派
            </button>
          </div>
        </div>

        <div class="grid gap-3 sm:grid-cols-2">
          <div class="space-y-1">
            <span class="text-[11px] font-medium text-ink-muted">
              {{ validationMode === 'cname_delegation' ? '委派目标所属共享 DNS 账号' : '默认共享 DNS 账号' }}
            </span>
            <Select
              v-model="defaultDnsAccountId"
              :options="dnsAccountOptions"
              placeholder="选择共享 DNS 账号"
              aria-label="选择默认共享 DNS 账号"
              class="w-full"
            />
          </div>

          <label v-if="validationMode === 'cname_delegation'" class="block space-y-1">
            <span class="text-[11px] font-medium text-ink-muted">默认 CNAME 委派目标 FQDN</span>
            <Input
              v-model="delegationTargetFqdn"
              size="sm"
              mono
              placeholder="_acme-challenge.verify.your-dns.com"
            />
          </label>
        </div>

        <!-- 单域验证规则覆写（混合多域或局部 CNAME 委派） -->
        <div v-if="parsedDomains.length > 0" class="space-y-2 border-t border-border/70 pt-2.5">
          <div class="text-[11px] font-medium text-ink-muted">
            按域名单独配置（可选：用于跨账号多 SAN 或仅对部分域名启用 CNAME 委派）
          </div>
          <div class="space-y-2">
            <div
              v-for="dom in parsedDomains"
              :key="dom"
              class="rounded-md border border-border/80 bg-card p-2.5"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex min-w-0 items-center gap-1.5">
                  <span class="font-mono-num truncate font-medium text-ink">{{ dom }}</span>
                  <Badge
                    :variant="getDomainOverride(dom).enabled ? 'default' : 'secondary'"
                    size="xs"
                  >
                    {{
                      getDomainOverride(dom).enabled
                        ? getDomainOverride(dom).mode === 'cname_delegation'
                          ? '单独 CNAME 委派'
                          : '单独直连规则'
                        : '跟随默认配置'
                    }}
                  </Badge>
                </div>
                <label class="inline-flex cursor-pointer items-center gap-1.5 text-[11px] text-ink-muted">
                  <span>单独配置</span>
                  <Switch
                    :model-value="getDomainOverride(dom).enabled"
                    :aria-label="`为 ${dom} 启用单独验证规则`"
                    @update:model-value="toggleDomainOverride(dom, $event)"
                  />
                </label>
              </div>

              <div v-if="getDomainOverride(dom).enabled" class="mt-2.5 grid gap-2 sm:grid-cols-3">
                <Select
                  :model-value="getDomainOverride(dom).mode"
                  :options="[
                    { value: 'direct', label: '直连 DNS-01' },
                    { value: 'cname_delegation', label: 'CNAME 验证委派' },
                  ]"
                  size="xs"
                  aria-label="单域验证模式"
                  class="w-full min-w-0"
                  @update:model-value="
                    updateDomainOverrideField(dom, 'mode', $event as CertValidationMode)
                  "
                />
                <Select
                  :model-value="getDomainOverride(dom).dnsAccountId"
                  :options="dnsAccountOptions"
                  size="xs"
                  aria-label="单域 DNS 账号"
                  class="w-full min-w-0"
                  @update:model-value="updateDomainOverrideField(dom, 'dnsAccountId', $event)"
                />
                <Input
                  v-if="getDomainOverride(dom).mode === 'cname_delegation'"
                  :model-value="getDomainOverride(dom).delegationTargetFqdn"
                  size="sm"
                  mono
                  placeholder="委派目标 FQDN"
                  @update:model-value="
                    updateDomainOverrideField(dom, 'delegationTargetFqdn', String($event))
                  "
                />
              </div>
            </div>
          </div>
        </div>

        <!-- CNAME 配置指引与一键生效检测 -->
        <div
          v-if="effectiveCnameItems.length > 0"
          class="space-y-2.5 rounded-md border border-[var(--ds-blue-400)] bg-[var(--ds-blue-100)]/40 p-3"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="inline-flex items-center gap-1.5 text-[11.5px] font-semibold text-ink">
              <Sparkles class="h-3.5 w-3.5 text-[var(--ds-blue-900)]" />
              <span>外部 DNS CNAME 委派配置指引</span>
            </span>
            <Button
              type="button"
              size="xs"
              variant="outline"
              :disabled="verifyingCname"
              @click="handleVerifyCname"
            >
              <RefreshCw class="h-3 w-3" :class="verifyingCname ? 'animate-spin' : ''" />
              <span>{{ verifyingCname ? '检测中…' : '一键检测 CNAME 是否生效' }}</span>
            </Button>
          </div>

          <div class="space-y-1.5">
            <div
              v-for="item in effectiveCnameItems"
              :key="item.domain"
              class="flex flex-wrap items-center justify-between gap-2 rounded border border-border/70 bg-card px-2.5 py-1.5 font-mono-num text-[11px]"
            >
              <code class="min-w-0 break-all text-ink">
                {{ computeAcmeChallengeFqdn(item.domain) }} CNAME {{ item.delegationTargetFqdn || '<请填写委派目标 FQDN>' }}
              </code>
              <button
                v-if="item.delegationTargetFqdn"
                type="button"
                class="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[10.5px] text-ink-muted hover:bg-muted hover:text-ink"
                @click="copyGuidance(`${computeAcmeChallengeFqdn(item.domain)} CNAME ${item.delegationTargetFqdn}`)"
              >
                <Check v-if="copiedGuidance === `${computeAcmeChallengeFqdn(item.domain)} CNAME ${item.delegationTargetFqdn}`" class="h-3 w-3 text-status-ok" />
                <Copy v-else class="h-3 w-3" />
                <span>复制</span>
              </button>
            </div>
          </div>

          <p v-if="cnameVerifyError" class="text-[11px] text-status-danger">
            {{ cnameVerifyError }}
          </p>

          <div v-if="cnameResults.length > 0" class="space-y-1.5 border-t border-border/60 pt-2">
            <p v-if="cnameSummaryMsg" class="text-[11px] font-medium text-ink">
              {{ cnameSummaryMsg }}
            </p>
            <div
              v-for="res in cnameResults"
              :key="res.domain"
              class="flex items-start gap-2 rounded border px-2.5 py-1.5 text-[11px]"
              :class="
                res.matched
                  ? 'border-[var(--ds-green-400)] bg-[var(--ds-green-100)]/60 text-ink'
                  : 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
              "
            >
              <CheckCircle2 v-if="res.matched" class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-ok" />
              <XCircle v-else class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-danger" />
              <div class="min-w-0 space-y-0.5">
                <div class="font-medium">{{ res.domain }}</div>
                <div class="break-words">{{ res.message }}</div>
              </div>
            </div>
          </div>
        </div>
      </section>

      <!-- 自动续期策略 -->
      <section class="grid gap-3 rounded-lg border border-border bg-muted/15 p-3 sm:grid-cols-2">
        <div class="flex items-center justify-between gap-2">
          <div>
            <div class="font-medium text-ink">启用自动续期</div>
            <div class="text-[11px] text-ink-muted">到期前自动巡检续签并按退避策略重试</div>
          </div>
          <Switch
            :model-value="autoRenew"
            aria-label="启用自动续期"
            @update:model-value="autoRenew = $event"
          />
        </div>

        <label class="block space-y-1">
          <span class="text-[11px] font-medium text-ink-muted">提前续期天数（1–90 天，默认 30）</span>
          <Input
            v-model="renewBeforeDays"
            type="number"
            size="sm"
            mono
            placeholder="30"
          />
        </label>
      </section>

      <div
        v-if="formError"
        class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger"
      >
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>{{ formError }}</span>
      </div>
    </form>

    <template #footer>
      <div class="flex items-center justify-between gap-2">
        <span class="inline-flex items-center gap-1 text-[11px] text-ink-muted">
          <ShieldCheck class="h-3.5 w-3.5" />
          <span>私钥仅在控制面加密落库，不覆盖探针观测</span>
        </span>
        <div class="flex items-center gap-1.5">
          <Button type="button" size="xs" variant="ghost" @click="emit('update:open', false)">
            取消
          </Button>
          <Button type="submit" form="managed-cert-form" size="xs" variant="default" :disabled="saving">
            <RefreshCw v-if="saving" class="h-3 w-3 animate-spin" />
            <Save v-else class="h-3 w-3" />
            <span>{{ saving ? '保存中…' : isEdit ? '保存修改' : '创建托管证书' }}</span>
          </Button>
        </div>
      </div>
    </template>
  </Sheet>
</template>
