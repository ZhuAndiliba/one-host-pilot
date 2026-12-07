<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  AlertTriangle,
  Boxes,
  CheckCircle2,
  Clock,
  Database,
  Globe,
  HardDriveDownload,
  KeyRound,
  Link2,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Settings2,
  Shield,
  ShieldCheck,
  Square,
  Terminal,
  Trash2,
  Unlink,
} from 'lucide-vue-next'
import type { BtTestConnectionResponse } from '@/lib/api'
import type {
  BtCrontab,
  BtDatabase,
  BtFirewallRule,
  BtPanelBinding,
  BtPanelOverview,
  BtProject,
  BtProjectLogsResponse,
  BtSite,
  HostSSHConfig,
  ServerNode,
} from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input, Sheet } from '@/components/ui'
import { focusFrameClass, formatClockOnly, formatFullLocalTime } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  focusId?: string | null
}>()

const router = useRouter()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const isCertificatesEnabled = computed(() => pluginStore.isEnabled('certificates'))
const hasPendingConfirm = computed(() => opsStore.pendingAction.value !== null)

function bindManagedCertificateForBtSite(site: BtSite) {
  const isDocker = (site.projectType ?? '').toLowerCase().includes('docker')
  const query: Record<string, string> = {
    action: 'bind_target',
    targetType: 'bt_panel_site',
    hostId: props.host.id,
    hostName: props.host.name,
    siteName: site.name,
    siteType: isDocker ? 'docker' : 'classic',
    domain: site.name,
  }
  if (site.id > 0) {
    query.siteId = String(site.id)
  }
  if (site.projectType) {
    query.projectType = site.projectType
  }
  void router.push({ path: '/certificates', query })
}

type SubTab = 'projects' | 'sites' | 'firewall' | 'crontabs' | 'databases'
const activeSubTab = ref<SubTab>('projects')

const loading = ref(false)
const loadError = ref<string | null>(null)
const binding = ref<BtPanelBinding | null>(null)
const overview = ref<BtPanelOverview | null>(null)
const hostSshConfig = ref<HostSSHConfig | null>(null)
const showConfigForm = ref(false)

// Binding configuration form state
const formPanelUrl = ref('http://127.0.0.1:8888')
const formApiKey = ref('')
const formSkipTls = ref(false)
const isSavingBinding = ref(false)
const isTesting = ref(false)
const testResult = ref<BtTestConnectionResponse | null>(null)
const formError = ref<string | null>(null)

const isLocalMaster = computed<boolean>(() => Boolean(hostSshConfig.value?.isLocalHost))

const remoteHostAddr = computed<string>(() => {
  const candidates = [hostSshConfig.value?.sshHost, props.host.ip]
  for (const raw of candidates) {
    const clean = (raw ?? '').trim()
    if (
      clean &&
      clean !== '127.0.0.1' &&
      clean.toLowerCase() !== 'localhost' &&
      clean !== '::1' &&
      clean !== '0.0.0.0'
    ) {
      return clean
    }
  }
  return ''
})

const suggestedPanelUrl = computed<string>(() => {
  if (!isLocalMaster.value && remoteHostAddr.value) {
    const addr = remoteHostAddr.value.includes(':')
      ? `[${remoteHostAddr.value}]`
      : remoteHostAddr.value
    return `http://${addr}:8888`
  }
  return 'http://127.0.0.1:8888'
})

const isLoopbackUrlOnRemote = computed<boolean>(() => {
  if (isLocalMaster.value) return false
  const raw = formPanelUrl.value.trim()
  if (!raw) return false
  return /^https?:\/\/(127\.0\.0\.1|localhost|\[::1\]|0\.0\.0\.0)(:|\/|$)/i.test(raw)
})

// Firewall quick-add form + filter
const fwPort = ref('')
const fwProtocol = ref<'tcp' | 'udp' | 'tcp/udp'>('tcp')
const fwRemark = ref('')
const fwFormError = ref<string | null>(null)
const fwSearch = ref('')

const isBound = computed(() => Boolean(binding.value?.bound))

const filteredFirewallRules = computed<BtFirewallRule[]>(() => {
  const list = overview.value?.firewallRules ?? []
  const kw = fwSearch.value.trim().toLowerCase()
  if (!kw) return list
  return list.filter((r) =>
    `${r.port} ${r.protocol ?? ''} ${r.types ?? ''} ${r.source ?? ''} ${r.ps} ${r.addtime}`
      .toLowerCase()
      .includes(kw),
  )
})

const hasAnyFirewallMeta = computed(() =>
  (overview.value?.firewallRules ?? []).some((r) => Boolean(r.protocol || r.types || r.source)),
)

function syncFormFromBinding(b: BtPanelBinding) {
  formPanelUrl.value = b.panelUrl || suggestedPanelUrl.value
  formApiKey.value = ''
  formSkipTls.value = Boolean(b.skipTlsVerify)
}

async function loadData(options?: { silent?: boolean }) {
  if (!options?.silent) {
    loading.value = true
  }
  loadError.value = null
  try {
    const [b, sshCfg] = await Promise.all([
      opsStore.getBtBinding(props.host.id),
      opsStore.getHostSshConfig(props.host.id).catch(() => null),
    ])
    hostSshConfig.value = sshCfg
    binding.value = b
    if (!showConfigForm.value) {
      syncFormFromBinding(b)
    }

    if (b.bound) {
      try {
        const ov = await opsStore.getBtOverview(props.host.id)
        overview.value = ov
        binding.value = ov.binding
      } catch (err) {
        loadError.value = err instanceof Error ? err.message : '拉取宝塔面板实时数据失败'
      }
    } else {
      overview.value = null
      showConfigForm.value = true
    }
  } catch (err) {
    loadError.value = err instanceof Error ? err.message : '读取宝塔绑定状态失败'
  } finally {
    loading.value = false
  }
}

watch(
  () => props.host.id,
  () => {
    showConfigForm.value = false
    testResult.value = null
    formError.value = null
    void loadData()
  },
  { immediate: true },
)

async function handleTestConnection() {
  formError.value = null
  testResult.value = null
  const url = formPanelUrl.value.trim()
  if (!url || !/^https?:\/\//i.test(url)) {
    formError.value = '请输入以 http:// 或 https:// 开头的面板地址。'
    return
  }
  isTesting.value = true
  try {
    const res = await opsStore.testBtConnection(props.host.id, {
      panelUrl: url,
      apiKey: formApiKey.value.trim() || undefined,
      skipTlsVerify: formSkipTls.value,
    })
    testResult.value = res
  } catch (err) {
    testResult.value = {
      ok: false,
      btVersion: '',
      system: '',
      message: err instanceof Error ? err.message : '连接测试失败',
      checkedAt: new Date().toISOString(),
    }
  } finally {
    isTesting.value = false
  }
}

async function handleSaveBinding() {
  formError.value = null
  const url = formPanelUrl.value.trim()
  const key = formApiKey.value.trim()
  if (!url || !/^https?:\/\//i.test(url)) {
    formError.value = '请输入以 http:// 或 https:// 开头的面板地址。'
    return
  }
  if (!isBound.value && !key) {
    formError.value = '首次绑定需要填写宝塔面板 API 密钥。'
    return
  }

  isSavingBinding.value = true
  try {
    const saved = await opsStore.saveBtBinding(props.host.id, {
      panelUrl: url,
      apiKey: key,
      skipTlsVerify: formSkipTls.value,
    })
    binding.value = saved
    syncFormFromBinding(saved)
    showConfigForm.value = false
    testResult.value = null
    await loadData({ silent: true })
  } catch (err) {
    formError.value = err instanceof Error ? err.message : '保存绑定失败'
  } finally {
    isSavingBinding.value = false
  }
}

function handleDeleteBinding() {
  if (!binding.value?.bound) return
  opsStore.requestDeleteBtBinding(props.host.id, binding.value.panelUrl, () => {
    overview.value = null
    testResult.value = null
    showConfigForm.value = true
    void loadData()
  })
}

function isSiteRunning(site: BtSite): boolean {
  const s = String(site.status).trim().toLowerCase()
  return s === '1' || s === 'running' || s === 'true' || s === 'ok'
}

function requestSiteToggle(site: BtSite) {
  const running = isSiteRunning(site)
  const action = running ? 'bt_site_stop' : 'bt_site_start'
  const verb = running ? '停用' : '启用'
  const projectType = site.projectType || ''
  opsStore.requestBtAction(props.host.id, {
    action,
    targetId: String(site.id),
    targetLabel: site.name,
    params: { id: String(site.id), name: site.name, projectType },
    title: `${verb}宝塔站点 ${site.name}`,
    description: `将通过宝塔面板 API ${verb}站点 ${site.name}${projectType ? `（${projectType}）` : ''}（ID: ${site.id}）。`,
    riskLevel: running ? 'high' : 'medium',
    confirmButtonText: `确认${verb}站点`,
    commandPreview: `bt ${action} --id=${site.id} --name=${site.name}${projectType ? ` --type="${projectType}"` : ''}`,
    impactSummary: running
      ? '停用后外部访问该站点将返回停用页，操作将写入审计日志。'
      : '启用后将恢复该站点的 Nginx 站点配置并对外提供服务。',
    onSuccess: () => void loadData({ silent: true }),
  })
}

function submitAddFirewall() {
  fwFormError.value = null
  const port = fwPort.value.trim()
  const ps = fwRemark.value.trim()
  const protocol = fwProtocol.value
  if (!/^\d{1,5}(:\d{1,5})?$/.test(port)) {
    fwFormError.value = '端口格式需为单个端口（如 8080）或范围（如 8000:8010）。'
    return
  }
  const [start, end = start] = port.split(':').map(Number)
  if (start! < 1 || end! > 65535 || start! > end!) {
    fwFormError.value = '端口需在 1–65535 之间，且范围起始端口不大于结束端口。'
    return
  }
  opsStore.requestBtAction(props.host.id, {
    action: 'bt_firewall_add',
    targetId: port,
    targetLabel: ps ? `${port}/${protocol} (${ps})` : `${port}/${protocol}`,
    params: {
      port,
      ps: ps || `OH Pilot 放行 ${port}`,
      protocol,
      types: 'accept',
      source: '',
    },
    title: `放行宝塔防火墙端口 ${port} (${protocol.toUpperCase()})`,
    description: `在 ${props.host.name} 的宝塔防火墙中添加放行规则：端口 ${port} (${protocol})，备注「${ps || '无'}」。`,
    riskLevel: 'high',
    confirmButtonText: '确认放行端口',
    commandPreview: `bt firewall allow --port=${port} --protocol=${protocol} --ps="${ps || `OH Pilot 放行 ${port}`}"`,
    impactSummary: '放行后外部流量可访问该端口，请确认对应服务已做好鉴权与安全加固。',
    onSuccess: () => {
      fwPort.value = ''
      fwRemark.value = ''
      void loadData({ silent: true })
    },
  })
}

function requestDeleteFirewall(rule: BtFirewallRule) {
  const protocol = rule.protocol || 'tcp'
  const types = rule.types || 'accept'
  const address = rule.source || ''
  opsStore.requestBtAction(props.host.id, {
    action: 'bt_firewall_del',
    targetId: String(rule.id),
    targetLabel: rule.ps ? `${rule.port} (${rule.ps})` : rule.port,
    params: {
      id: String(rule.id),
      port: rule.port,
      protocol,
      types,
      address,
    },
    title: `删除宝塔防火墙规则 ${rule.port}`,
    description: `移除端口 ${rule.port}（${protocol.toUpperCase()} / ${types}）规则${rule.ps ? `（备注：${rule.ps}）` : ''}。`,
    riskLevel: 'high',
    confirmButtonText: '确认删除规则',
    commandPreview: `bt firewall delete --id=${rule.id} --port=${rule.port} --protocol=${protocol}`,
    impactSummary: '删除后外部将无法访问该端口，请确认不会误封 SSH（22）或正在使用的业务端口。',
    onSuccess: () => void loadData({ silent: true }),
  })
}

function isCronEnabled(cron: BtCrontab): boolean {
  const s = String(cron.status).trim().toLowerCase()
  return s === '1' || s === 'running' || s === 'true' || s === 'active'
}

function requestCronRun(cron: BtCrontab) {
  opsStore.requestBtAction(props.host.id, {
    action: 'bt_crontab_run',
    targetId: String(cron.id),
    targetLabel: cron.name,
    params: { id: String(cron.id) },
    title: `立即执行计划任务「${cron.name}」`,
    description: `通过宝塔 API 立即触发计划任务 ${cron.name}（ID: ${cron.id}，周期：${cron.cycle || cron.type}）。`,
    riskLevel: 'medium',
    confirmButtonText: '确认立即执行',
    commandPreview: `bt crontab start --id=${cron.id}`,
    impactSummary: '将在目标主机后台立即执行一次该计划任务并记入审计日志。',
    onSuccess: () => void loadData({ silent: true }),
  })
}

function requestCronToggle(cron: BtCrontab) {
  const enabled = isCronEnabled(cron)
  const verb = enabled ? '停用' : '启用'
  opsStore.requestBtAction(props.host.id, {
    action: 'bt_crontab_toggle',
    targetId: String(cron.id),
    targetLabel: cron.name,
    params: { id: String(cron.id) },
    title: `${verb}计划任务「${cron.name}」`,
    description: `在宝塔面板中${verb}计划任务 ${cron.name}（ID: ${cron.id}）。`,
    riskLevel: 'medium',
    confirmButtonText: `确认${verb}`,
    commandPreview: `bt crontab toggle --id=${cron.id}`,
    impactSummary: `${verb}后将即时更新该计划任务的调度状态并记录到审计流水。`,
    onSuccess: () => void loadData({ silent: true }),
  })
}

function requestDatabaseBackup(db: BtDatabase) {
  const dbType = db.type || 'MySQL'
  opsStore.requestBtAction(props.host.id, {
    action: 'bt_database_backup',
    targetId: String(db.id),
    targetLabel: db.name,
    params: { id: String(db.id), dbType, name: db.name },
    title: `立即备份数据库 ${db.name}`,
    description: `通过宝塔 API 创建 ${dbType} 数据库 ${db.name}（用户：${db.username || '—'}）的即时备份。`,
    riskLevel: 'medium',
    confirmButtonText: '确认立即备份',
    commandPreview: `bt database backup --type=${dbType} --id=${db.id} --name=${db.name}`,
    impactSummary: '将触发宝塔备份脚本并在宝塔备份目录生成新快照，大库备份可能短暂增加磁盘 I/O。',
    onSuccess: () => void loadData({ silent: true }),
  })
}

function formatSiteExpiry(edate: string): string {
  const clean = (edate ?? '').trim()
  if (!clean || clean === '0000-00-00' || clean === '0000-00-00 00:00:00') return '永久'
  return clean
}

function formatBtAddtime(addtime: string, fallback = '系统默认'): string {
  const clean = (addtime ?? '').trim()
  if (!clean || clean === '0000-00-00' || clean === '0000-00-00 00:00:00') return fallback
  return clean
}

function projectTypeBadgeVariant(projectType: string) {
  const t = (projectType ?? '').toLowerCase()
  if (t.includes('docker')) return 'secondary'
  return 'outline'
}

// Project logs drawer state
const logSheetOpen = ref(false)
const activeLogProject = ref<BtProject | null>(null)
const logTail = ref<50 | 100 | 300>(100)
const logFilter = ref('')
const logsLoading = ref(false)
const logsError = ref<string | null>(null)
const logsData = ref<BtProjectLogsResponse | null>(null)
const logViewerEl = ref<HTMLElement | null>(null)

const filteredProjectLogLines = computed<string[]>(() => {
  const lines = logsData.value?.lines ?? []
  const kw = logFilter.value.trim().toLowerCase()
  if (!kw) return lines
  return lines.filter((line) => line.toLowerCase().includes(kw))
})

function isProjectRunning(proj: BtProject): boolean {
  const s = String(proj.runStatus).trim().toLowerCase()
  return s === '1' || s === 'running' || s === 'true' || s === 'active' || s === 'ok'
}

async function fetchProjectLogs(proj: BtProject) {
  logsLoading.value = true
  logsError.value = null
  try {
    const res = await opsStore.getBtProjectLogs(
      props.host.id,
      proj.name,
      proj.projectType || 'Node',
      logTail.value,
    )
    logsData.value = res
    await nextTick()
    if (logViewerEl.value) {
      logViewerEl.value.scrollTop = logViewerEl.value.scrollHeight
    }
  } catch (err) {
    logsError.value = err instanceof Error ? err.message : '拉取宝塔项目日志失败'
  } finally {
    logsLoading.value = false
  }
}

function openProjectLogs(proj: BtProject) {
  activeLogProject.value = proj
  logFilter.value = ''
  logsData.value = null
  logsError.value = null
  logSheetOpen.value = true
  void fetchProjectLogs(proj)
}

function handleLogSheetOpenChange(next: boolean) {
  if (!next && hasPendingConfirm.value) return
  logSheetOpen.value = next
}

watch(logTail, () => {
  if (logSheetOpen.value && activeLogProject.value) {
    void fetchProjectLogs(activeLogProject.value)
  }
})

function requestProjectAction(proj: BtProject, verb: 'start' | 'stop' | 'restart') {
  opsStore.requestBtProjectAction(props.host.id, proj, verb, () => {
    void loadData({ silent: true })
  })
}

watch(
  [() => props.focusId, overview],
  ([fid, ov]) => {
    if (!ov) return
    if (fid) {
      if (ov.projects.some((p) => p.name === fid || String(p.id) === fid)) {
        activeSubTab.value = 'projects'
        return
      }
      if (ov.sites.some((s) => s.name === fid || String(s.id) === fid)) {
        activeSubTab.value = 'sites'
        return
      }
    }
    if (activeSubTab.value === 'projects' && ov.projects.length === 0 && ov.sites.length > 0) {
      activeSubTab.value = 'sites'
    }
  },
  { immediate: true },
)

function firewallPolicyLabel(types?: string): string {
  const t = (types ?? '').toLowerCase()
  if (t === 'drop' || t === 'reject' || t === 'deny') return '拒绝'
  return '放行'
}

function firewallPolicyVariant(types?: string) {
  const t = (types ?? '').toLowerCase()
  if (t === 'drop' || t === 'reject' || t === 'deny') return 'danger'
  return 'ok'
}
</script>

<template>
  <div class="space-y-3">
    <!-- 顶部紧凑状态栏（已绑定时展示） -->
    <InkCard
      v-if="isBound && binding"
      :seed="`bt-header-${host.id}`"
      density="subtle"
      padding="xs"
    >
      <div class="flex flex-wrap items-center justify-between gap-2 px-1 py-0.5">
        <div class="flex min-w-0 flex-wrap items-center gap-2 text-xs">
          <span class="inline-flex items-center gap-1.5 font-medium text-ink">
            <span
              class="h-2 w-2 rounded-full"
              :class="
                loadError || binding.lastStatus === 'error'
                  ? 'bg-status-danger'
                  : 'bg-status-ok'
              "
            />
            宝塔面板桥接
          </span>
          <span class="font-mono-num text-[11px] text-ink-2">{{ binding.panelUrl }}</span>
          <Badge v-if="overview?.system?.version || binding.btVersion" variant="secondary" size="xs" mono>
            v{{ overview?.system?.version || binding.btVersion }}
          </Badge>
          <span
            v-if="overview?.fetchedAt"
            class="font-mono-num hidden text-[11px] text-ink-muted sm:inline"
            :title="formatFullLocalTime(overview.fetchedAt)"
          >
            同步 {{ formatClockOnly(overview.fetchedAt) }}
          </span>
        </div>

        <div class="flex shrink-0 items-center gap-1.5">
          <Button
            size="xs"
            variant="outline"
            :disabled="loading"
            @click="loadData()"
          >
            <RefreshCw class="h-3 w-3" :class="loading ? 'animate-spin' : ''" />
            刷新
          </Button>
          <Button
            size="xs"
            :variant="showConfigForm ? 'default' : 'outline'"
            @click="showConfigForm = !showConfigForm"
          >
            <Settings2 class="h-3 w-3" />
            连接配置
          </Button>
        </div>
      </div>
    </InkCard>

    <!-- 绑定 / 连接配置表单（未绑定时默认显示，已绑定时按需展开） -->
    <InkCard
      v-if="!isBound || showConfigForm"
      :seed="`bt-config-${host.id}`"
      density="crisp"
      padding="sm"
    >
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <Link2 class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">
              {{ isBound ? '宝塔面板连接配置' : '绑定主机宝塔面板 API' }}
            </h2>
            <Badge v-if="isBound && binding?.apiKeyMasked" variant="outline" size="xs" mono>
              <KeyRound class="h-3 w-3" />
              {{ binding.apiKeyMasked }}
            </Badge>
          </div>
          <Button
            v-if="isBound"
            size="xs"
            variant="ghost"
            class="text-status-danger hover:bg-status-danger-bg hover:text-status-danger"
            @click="handleDeleteBinding"
          >
            <Unlink class="h-3 w-3" />
            解除绑定
          </Button>
        </div>
      </template>

      <div class="space-y-3 text-xs">
        <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          <label class="space-y-1 text-[11px] text-ink-muted">
            <span>面板地址（Panel URL）</span>
            <Input
              v-model="formPanelUrl"
              size="sm"
              mono
              :placeholder="suggestedPanelUrl"
            />
            <div
              v-if="isLoopbackUrlOnRemote"
              class="mt-1 flex items-start gap-1.5 rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg/75 px-2 py-1.5 text-[11px] leading-snug text-status-warn"
            >
              <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>
                注意：宝塔 API 由主控机发起，远端主机填 127.0.0.1 会连到主控机自身；请填写主控可达地址（如
                <span class="font-mono-num font-medium">{{ suggestedPanelUrl }}</span>）。
              </span>
            </div>
          </label>

          <label class="space-y-1 text-[11px] text-ink-muted">
            <span>API 密钥（加密存储）</span>
            <Input
              v-model="formApiKey"
              type="password"
              size="sm"
              mono
              :placeholder="
                isBound && binding?.apiKeyMasked
                  ? `已配置 ${binding.apiKeyMasked}（留空保持不变）`
                  : '在宝塔「面板设置 -> API 接口」获取密钥'
              "
            />
          </label>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-2">
          <label class="inline-flex cursor-pointer items-center gap-1.5 text-xs text-ink-2 select-none">
            <input
              v-model="formSkipTls"
              type="checkbox"
              class="h-3.5 w-3.5 rounded border-border accent-[var(--ll-marker)]"
            />
            <span>跳过自签名 HTTPS 证书校验</span>
          </label>

          <div class="flex flex-wrap items-center gap-1.5">
            <Button
              size="xs"
              variant="outline"
              :disabled="isTesting || isSavingBinding"
              @click="handleTestConnection"
            >
              <RefreshCw v-if="isTesting" class="h-3 w-3 animate-spin" />
              测试连接
            </Button>
            <Button
              size="xs"
              :disabled="isSavingBinding"
              @click="handleSaveBinding"
            >
              {{ isSavingBinding ? '保存中…' : '保存绑定' }}
            </Button>
          </div>
        </div>

        <p v-if="formError" class="text-xs text-status-danger">{{ formError }}</p>

        <div
          v-if="testResult"
          class="flex items-center gap-2 rounded-md border px-2.5 py-1.5 text-xs"
          :class="
            testResult.ok
              ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
              : 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
          "
        >
          <CheckCircle2 v-if="testResult.ok" class="h-3.5 w-3.5 shrink-0" />
          <AlertTriangle v-else class="h-3.5 w-3.5 shrink-0" />
          <span>
            {{ testResult.message || (testResult.ok ? '连接成功' : '连接失败') }}
            <template v-if="testResult.ok && testResult.btVersion">
              · 宝塔 v{{ testResult.btVersion }}
            </template>
          </span>
        </div>
      </div>
    </InkCard>

    <!-- 加载中 / 错误提示 -->
    <InkCard
      v-if="loading && !overview && isBound"
      :seed="`bt-loading-${host.id}`"
      status="muted"
      padding="md"
    >
      <div class="flex items-center gap-2 text-xs text-ink-muted">
        <RefreshCw class="h-3.5 w-3.5 animate-spin text-marker" />
        <span>加载宝塔面板数据中…</span>
      </div>
    </InkCard>

    <div
      v-if="loadError"
      class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger"
    >
      <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
      <span>{{ loadError }}</span>
    </div>

    <!-- 部分降级警告（不阻断其余区块渲染） -->
    <div
      v-if="overview && overview.warnings.length > 0"
      class="flex items-start gap-2 rounded-md border border-dashed border-[var(--ll-warn-border)] bg-status-warn-bg/65 px-3 py-2 text-xs text-status-warn"
    >
      <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
      <div class="space-y-0.5">
        <div v-for="(w, idx) in overview.warnings" :key="idx">{{ w }}</div>
      </div>
    </div>

    <!-- 已绑定主工作区：分段切换（站点 / 防火墙 / 计划任务 / 数据库） -->
    <template v-if="isBound && overview">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div
          role="tablist"
          aria-label="宝塔管理模块"
          class="inline-flex flex-wrap items-center gap-1 rounded-md border border-border bg-muted/40 p-0.5"
        >
          <button
            type="button"
            role="tab"
            :aria-selected="activeSubTab === 'projects'"
            class="inline-flex h-6.5 cursor-pointer items-center gap-1.5 rounded px-2.5 text-xs font-medium transition-colors"
            :class="
              activeSubTab === 'projects'
                ? 'bg-card text-foreground shadow-xs'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="activeSubTab = 'projects'"
          >
            <Boxes class="h-3.5 w-3.5" />
            <span>项目</span>
            <span class="font-mono-num text-[11px] opacity-75">{{ overview.projects.length }}</span>
          </button>

          <button
            type="button"
            role="tab"
            :aria-selected="activeSubTab === 'sites'"
            class="inline-flex h-6.5 cursor-pointer items-center gap-1.5 rounded px-2.5 text-xs font-medium transition-colors"
            :class="
              activeSubTab === 'sites'
                ? 'bg-card text-foreground shadow-xs'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="activeSubTab = 'sites'"
          >
            <Globe class="h-3.5 w-3.5" />
            <span>站点</span>
            <span class="font-mono-num text-[11px] opacity-75">{{ overview.sites.length }}</span>
          </button>

          <button
            type="button"
            role="tab"
            :aria-selected="activeSubTab === 'firewall'"
            class="inline-flex h-6.5 cursor-pointer items-center gap-1.5 rounded px-2.5 text-xs font-medium transition-colors"
            :class="
              activeSubTab === 'firewall'
                ? 'bg-card text-foreground shadow-xs'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="activeSubTab = 'firewall'"
          >
            <Shield class="h-3.5 w-3.5" />
            <span>防火墙</span>
            <span class="font-mono-num text-[11px] opacity-75">{{ overview.firewallRules.length }}</span>
          </button>

          <button
            type="button"
            role="tab"
            :aria-selected="activeSubTab === 'crontabs'"
            class="inline-flex h-6.5 cursor-pointer items-center gap-1.5 rounded px-2.5 text-xs font-medium transition-colors"
            :class="
              activeSubTab === 'crontabs'
                ? 'bg-card text-foreground shadow-xs'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="activeSubTab = 'crontabs'"
          >
            <Clock class="h-3.5 w-3.5" />
            <span>计划任务</span>
            <span class="font-mono-num text-[11px] opacity-75">{{ overview.crontabs.length }}</span>
          </button>

          <button
            type="button"
            role="tab"
            :aria-selected="activeSubTab === 'databases'"
            class="inline-flex h-6.5 cursor-pointer items-center gap-1.5 rounded px-2.5 text-xs font-medium transition-colors"
            :class="
              activeSubTab === 'databases'
                ? 'bg-card text-foreground shadow-xs'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="activeSubTab = 'databases'"
          >
            <Database class="h-3.5 w-3.5" />
            <span>数据库</span>
            <span class="font-mono-num text-[11px] opacity-75">{{ overview.databases.length }}</span>
          </button>
        </div>
      </div>

      <!-- 0. 宝塔托管项目（Node / Go / Python / Other） -->
      <InkCard
        v-if="activeSubTab === 'projects'"
        :seed="`bt-projects-${host.id}`"
        density="crisp"
        padding="none"
      >
        <div v-if="overview.projects.length === 0" class="p-4 text-xs text-ink-muted">
          宝塔面板当前未检测到 Node / Go / Python 托管项目。
        </div>
        <div v-else class="overflow-x-auto">
          <table class="w-full min-w-[700px] border-collapse text-left text-xs">
            <thead>
              <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
                <th class="py-2 pl-3 pr-2 font-medium">项目名 / 语言</th>
                <th class="py-2 px-2 font-medium">状态</th>
                <th class="py-2 px-2 font-medium">端口</th>
                <th class="py-2 px-2 font-medium">路径</th>
                <th class="py-2 px-2 font-medium">备注</th>
                <th class="py-2 pl-2 pr-3 text-right font-medium">操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border/60">
              <tr
                v-for="proj in overview.projects"
                :key="`${proj.projectType}-${proj.id}-${proj.name}`"
                :data-focus-id="proj.name"
                class="transition-colors hover:bg-surface-hover"
                :class="[
                  !isProjectRunning(proj) ? 'opacity-75' : '',
                  focusFrameClass(focusId === proj.name || focusId === String(proj.id)),
                ]"
              >
                <td class="py-1.5 pl-3 pr-2">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span
                      class="h-2 w-2 shrink-0 rounded-full"
                      :class="isProjectRunning(proj) ? 'bg-status-ok' : 'bg-ink-faint'"
                    />
                    <span class="font-mono-num font-semibold text-ink">{{ proj.name }}</span>
                    <Badge
                      v-if="proj.projectType"
                      :variant="projectTypeBadgeVariant(proj.projectType)"
                      size="xs"
                    >
                      {{ proj.projectType }}
                    </Badge>
                  </div>
                </td>
                <td class="whitespace-nowrap py-1.5 px-2">
                  <InkBadge
                    :status="isProjectRunning(proj) ? 'ok' : 'muted'"
                    :label="isProjectRunning(proj) ? '运行中' : '已停止'"
                    size="xs"
                  />
                </td>
                <td class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink">
                  {{ proj.port ? `:${proj.port}` : '—' }}
                </td>
                <td class="py-1.5 px-2">
                  <div
                    class="max-w-[240px] truncate font-mono-num text-[11px] text-ink-2"
                    :title="proj.runCmd ? `${proj.path}\n启动命令：${proj.runCmd}` : proj.path"
                  >
                    {{ proj.path || '—' }}
                  </div>
                </td>
                <td
                  class="max-w-[160px] truncate py-1.5 px-2 text-[11px] text-ink-muted"
                  :title="proj.ps"
                >
                  {{ proj.ps || '—' }}
                </td>
                <td class="whitespace-nowrap py-1.5 pl-2 pr-3 text-right">
                  <div class="inline-flex items-center justify-end gap-1">
                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 px-2 text-[11px] text-ink-2 hover:text-ink"
                      @click="openProjectLogs(proj)"
                    >
                      <Terminal class="h-3 w-3" />
                      日志
                    </Button>
                    <Button
                      size="xs"
                      variant="outline"
                      class="h-6 px-2 text-[11px]"
                      @click="requestProjectAction(proj, 'restart')"
                    >
                      <RotateCcw class="h-3 w-3" />
                      重启
                    </Button>
                    <Button
                      v-if="isProjectRunning(proj)"
                      size="xs"
                      variant="ghost"
                      class="h-6 px-2 text-[11px] text-status-danger hover:bg-status-danger-bg hover:text-status-danger"
                      @click="requestProjectAction(proj, 'stop')"
                    >
                      <Square class="h-3 w-3" />
                      停止
                    </Button>
                    <Button
                      v-else
                      size="xs"
                      variant="outline"
                      class="h-6 px-2 text-[11px]"
                      @click="requestProjectAction(proj, 'start')"
                    >
                      <Play class="h-3 w-3" />
                      启动
                    </Button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </InkCard>

      <!-- 1. 站点表格 -->
      <InkCard
        v-else-if="activeSubTab === 'sites'"
        :seed="`bt-sites-${host.id}`"
        density="crisp"
        padding="none"
      >
        <div v-if="overview.sites.length === 0" class="p-4 text-xs text-ink-muted">
          宝塔面板当前没有托管站点。
        </div>
        <div v-else class="overflow-x-auto">
          <table class="w-full min-w-[680px] border-collapse text-left text-xs">
            <thead>
              <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
                <th class="py-2 pl-3 pr-2 font-medium">站点名 / 类型</th>
                <th class="py-2 px-2 font-medium">路径 / 代理目标</th>
                <th class="py-2 px-2 font-medium">备注</th>
                <th class="py-2 px-2 font-medium">状态</th>
                <th class="py-2 px-2 font-medium">到期</th>
                <th class="py-2 pl-2 pr-3 text-right font-medium">操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border/60">
              <tr
                v-for="site in overview.sites"
                :key="site.id"
                :data-focus-id="site.name"
                class="transition-colors hover:bg-surface-hover"
                :class="[
                  !isSiteRunning(site) ? 'opacity-75' : '',
                  focusFrameClass(focusId === site.name || focusId === String(site.id)),
                ]"
              >
                <td class="py-1.5 pl-3 pr-2">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="font-mono-num font-semibold text-ink">{{ site.name }}</span>
                    <Badge
                      v-if="site.projectType"
                      :variant="projectTypeBadgeVariant(site.projectType)"
                      size="xs"
                    >
                      {{ site.projectType }}
                    </Badge>
                  </div>
                </td>
                <td class="py-1.5 px-2">
                  <span
                    class="block max-w-[240px] truncate font-mono-num text-[11px] text-ink-2"
                    :title="site.path"
                  >
                    {{ site.path || '—' }}
                  </span>
                </td>
                <td class="max-w-[180px] truncate py-1.5 px-2 text-[11px] text-ink-muted" :title="site.ps">
                  {{ site.ps || '—' }}
                </td>
                <td class="whitespace-nowrap py-1.5 px-2">
                  <InkBadge
                    :status="isSiteRunning(site) ? 'ok' : 'muted'"
                    :label="isSiteRunning(site) ? '运行中' : '已停用'"
                    size="xs"
                  />
                </td>
                <td class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink-muted">
                  {{ formatSiteExpiry(site.edate) }}
                </td>
                <td class="whitespace-nowrap py-1.5 pl-2 pr-3 text-right">
                  <div class="inline-flex items-center justify-end gap-1">
                    <Button
                      v-if="isCertificatesEnabled"
                      size="xs"
                      variant="outline"
                      class="h-6 px-2 text-[11px]"
                      @click="bindManagedCertificateForBtSite(site)"
                    >
                      <ShieldCheck class="h-3 w-3 text-marker" />
                      绑定托管证书
                    </Button>
                    <Button
                      v-if="isSiteRunning(site)"
                      size="xs"
                      variant="ghost"
                      class="h-6 px-2 text-[11px] text-status-danger hover:bg-status-danger-bg hover:text-status-danger"
                      @click="requestSiteToggle(site)"
                    >
                      <Square class="h-3 w-3" />
                      停用
                    </Button>
                    <Button
                      v-else
                      size="xs"
                      variant="outline"
                      class="h-6 px-2 text-[11px]"
                      @click="requestSiteToggle(site)"
                    >
                      <Play class="h-3 w-3" />
                      启用
                    </Button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </InkCard>

      <!-- 2. 防火墙规则（带中文备注 + 快捷放行） -->
      <div v-else-if="activeSubTab === 'firewall'" class="space-y-2.5">
        <InkCard :seed="`bt-fw-add-${host.id}`" density="subtle" padding="xs">
          <form
            class="flex flex-wrap items-center gap-2 px-1 py-0.5"
            @submit.prevent="submitAddFirewall"
          >
            <Input
              v-model="fwPort"
              size="sm"
              mono
              placeholder="端口（如 8080 或 8000:8010）"
              class="w-full sm:w-44"
            />
            <select
              v-model="fwProtocol"
              aria-label="防火墙协议"
              class="h-7 rounded-md border border-border bg-card px-2 font-mono-num text-xs text-foreground focus:border-ring focus:outline-none"
            >
              <option value="tcp">TCP</option>
              <option value="udp">UDP</option>
              <option value="tcp/udp">TCP/UDP</option>
            </select>
            <Input
              v-model="fwRemark"
              size="sm"
              placeholder="中文备注（如 业务 API 端口）"
              class="min-w-[160px] flex-1"
            />
            <Button type="submit" size="xs">
              <Plus class="h-3 w-3" />
              放行端口
            </Button>
            <div class="relative w-full sm:w-44">
              <Search class="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
              <Input
                v-model="fwSearch"
                size="sm"
                placeholder="筛选端口、协议或备注…"
                class="pl-7"
              />
            </div>
          </form>
          <p v-if="fwFormError" class="mt-1 px-1 text-[11px] text-status-danger">
            {{ fwFormError }}
          </p>
        </InkCard>

        <InkCard :seed="`bt-fw-table-${host.id}`" density="crisp" padding="none">
          <div v-if="filteredFirewallRules.length === 0" class="p-4 text-xs text-ink-muted">
            {{ overview.firewallRules.length === 0 ? '暂无宝塔防火墙放行规则。' : '没有匹配的防火墙规则。' }}
          </div>
          <div v-else class="overflow-x-auto">
            <table class="w-full min-w-[600px] border-collapse text-left text-xs">
              <thead>
                <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
                  <th class="py-2 pl-3 pr-2 font-medium">端口</th>
                  <th v-if="hasAnyFirewallMeta" class="py-2 px-2 font-medium">协议 / 策略</th>
                  <th v-if="hasAnyFirewallMeta" class="py-2 px-2 font-medium">来源</th>
                  <th class="py-2 px-2 font-medium">中文备注</th>
                  <th class="py-2 px-2 font-medium">添加时间</th>
                  <th class="py-2 pl-2 pr-3 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-border/60">
                <tr
                  v-for="rule in filteredFirewallRules"
                  :key="`${rule.id}-${rule.port}-${rule.protocol ?? ''}`"
                  class="transition-colors hover:bg-surface-hover"
                >
                  <td class="whitespace-nowrap py-1.5 pl-3 pr-2 font-mono-num font-semibold text-ink">
                    {{ rule.port }}
                  </td>
                  <td v-if="hasAnyFirewallMeta" class="whitespace-nowrap py-1.5 px-2">
                    <div class="flex items-center gap-1">
                      <Badge v-if="rule.protocol" variant="outline" size="xs" mono>
                        {{ rule.protocol.toUpperCase() }}
                      </Badge>
                      <Badge :variant="firewallPolicyVariant(rule.types)" size="xs">
                        {{ firewallPolicyLabel(rule.types) }}
                      </Badge>
                    </div>
                  </td>
                  <td v-if="hasAnyFirewallMeta" class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink-muted">
                    {{ rule.source || '全部来源' }}
                  </td>
                  <td class="py-1.5 px-2 text-ink-2">
                    {{ rule.ps || '—' }}
                  </td>
                  <td class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink-muted">
                    {{ formatBtAddtime(rule.addtime, '系统默认') }}
                  </td>
                  <td class="whitespace-nowrap py-1.5 pl-2 pr-3 text-right">
                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 px-2 text-[11px] text-status-danger hover:bg-status-danger-bg hover:text-status-danger"
                      @click="requestDeleteFirewall(rule)"
                    >
                      <Trash2 class="h-3 w-3" />
                      删除
                    </Button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </InkCard>
      </div>

      <!-- 3. 计划任务（Crontab） -->
      <InkCard
        v-else-if="activeSubTab === 'crontabs'"
        :seed="`bt-cron-${host.id}`"
        density="crisp"
        padding="none"
      >
        <div v-if="overview.crontabs.length === 0" class="p-4 text-xs text-ink-muted">
          宝塔面板当前没有计划任务。
        </div>
        <div v-else class="overflow-x-auto">
          <table class="w-full min-w-[640px] border-collapse text-left text-xs">
            <thead>
              <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
                <th class="py-2 pl-3 pr-2 font-medium">任务名称</th>
                <th class="py-2 px-2 font-medium">执行周期</th>
                <th class="py-2 px-2 font-medium">状态</th>
                <th class="py-2 pl-2 pr-3 text-right font-medium">操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border/60">
              <tr
                v-for="cron in overview.crontabs"
                :key="cron.id"
                class="transition-colors hover:bg-surface-hover"
                :class="!isCronEnabled(cron) ? 'opacity-75' : ''"
              >
                <td class="py-1.5 pl-3 pr-2">
                  <div class="font-medium text-ink">{{ cron.name }}</div>
                  <div v-if="cron.type" class="text-[10.5px] text-ink-muted">{{ cron.type }}</div>
                </td>
                <td class="py-1.5 px-2 text-[11px] text-ink-2">
                  {{ cron.cycle || '—' }}
                </td>
                <td class="whitespace-nowrap py-1.5 px-2">
                  <InkBadge
                    :status="isCronEnabled(cron) ? 'ok' : 'muted'"
                    :label="isCronEnabled(cron) ? '已启用' : '已停用'"
                    size="xs"
                  />
                </td>
                <td class="whitespace-nowrap py-1.5 pl-2 pr-3 text-right">
                  <div class="inline-flex items-center gap-1">
                    <Button
                      size="xs"
                      variant="outline"
                      class="h-6 px-2 text-[11px]"
                      @click="requestCronRun(cron)"
                    >
                      <Play class="h-3 w-3" />
                      立即执行
                    </Button>
                    <Button
                      size="xs"
                      variant="ghost"
                      class="h-6 px-2 text-[11px]"
                      :class="isCronEnabled(cron) ? 'text-status-danger hover:bg-status-danger-bg' : 'text-ink-2'"
                      @click="requestCronToggle(cron)"
                    >
                      {{ isCronEnabled(cron) ? '停用' : '启用' }}
                    </Button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </InkCard>

      <!-- 4. 托管数据库 -->
      <InkCard
        v-else
        :seed="`bt-db-${host.id}`"
        density="crisp"
        padding="none"
      >
        <div v-if="overview.databases.length === 0" class="p-4 text-xs text-ink-muted">
          宝塔面板当前没有托管数据库记录。
        </div>
        <div v-else class="overflow-x-auto">
          <table class="w-full min-w-[640px] border-collapse text-left text-xs">
            <thead>
              <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
                <th class="py-2 pl-3 pr-2 font-medium">库名</th>
                <th class="py-2 px-2 font-medium">用户名</th>
                <th class="py-2 px-2 font-medium">类型</th>
                <th class="py-2 px-2 font-medium">备注</th>
                <th class="py-2 px-2 font-medium">备份数</th>
                <th class="py-2 pl-2 pr-3 text-right font-medium">操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-border/60">
              <tr
                v-for="db in overview.databases"
                :key="db.id"
                class="transition-colors hover:bg-surface-hover"
              >
                <td class="py-1.5 pl-3 pr-2 font-mono-num font-semibold text-ink">
                  {{ db.name }}
                </td>
                <td class="py-1.5 px-2 font-mono-num text-[11px] text-ink-2">
                  {{ db.username || '—' }}
                </td>
                <td class="whitespace-nowrap py-1.5 px-2">
                  <Badge variant="outline" size="xs">{{ db.type || 'MySQL' }}</Badge>
                </td>
                <td class="max-w-[180px] truncate py-1.5 px-2 text-[11px] text-ink-muted" :title="db.ps">
                  {{ db.ps || '—' }}
                </td>
                <td class="whitespace-nowrap py-1.5 px-2 font-mono-num text-[11px] text-ink-2">
                  {{ db.backupCount }}
                </td>
                <td class="whitespace-nowrap py-1.5 pl-2 pr-3 text-right">
                  <Button
                    size="xs"
                    variant="outline"
                    class="h-6 px-2 text-[11px]"
                    @click="requestDatabaseBackup(db)"
                  >
                    <HardDriveDownload class="h-3 w-3" />
                    立即备份
                  </Button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </InkCard>
    </template>

    <!-- 宝塔项目实时日志抽屉 -->
    <Sheet
      :open="logSheetOpen"
      :prevent-close="hasPendingConfirm"
      side="right"
      size="lg"
      body-class="flex flex-col gap-3 p-4 overflow-hidden"
      @update:open="handleLogSheetOpenChange"
    >
      <template #header>
        <div v-if="activeLogProject" class="space-y-1.5 pr-1">
          <div class="flex flex-wrap items-center gap-2">
            <h2 class="font-mono-num truncate text-[15px] font-semibold text-ink">
              {{ activeLogProject.name }}
            </h2>
            <Badge variant="outline" size="xs">{{ activeLogProject.projectType || 'Node' }}</Badge>
            <InkBadge
              :status="isProjectRunning(activeLogProject) ? 'ok' : 'muted'"
              :label="isProjectRunning(activeLogProject) ? '运行中' : '已停止'"
              size="xs"
            />
          </div>
          <div class="font-mono-num flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-ink-muted">
            <span v-if="activeLogProject.port">端口 :{{ activeLogProject.port }}</span>
            <span v-if="activeLogProject.path" class="truncate" :title="activeLogProject.path">
              {{ activeLogProject.path }}
            </span>
          </div>
          <div class="flex flex-wrap items-center gap-1.5 pt-1">
            <Button
              size="xs"
              variant="outline"
              @click="requestProjectAction(activeLogProject, 'restart')"
            >
              <RotateCcw class="h-3 w-3" />
              重启
            </Button>
            <Button
              v-if="isProjectRunning(activeLogProject)"
              size="xs"
              variant="destructive-outline"
              @click="requestProjectAction(activeLogProject, 'stop')"
            >
              <Square class="h-3 w-3" />
              停止
            </Button>
            <Button
              v-else
              size="xs"
              variant="outline"
              @click="requestProjectAction(activeLogProject, 'start')"
            >
              <Play class="h-3 w-3" />
              启动
            </Button>
          </div>
        </div>
      </template>

      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="relative min-w-[160px] flex-1">
          <Search class="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-faint" />
          <Input
            v-model="logFilter"
            size="sm"
            placeholder="过滤日志关键词…"
            class="pl-8"
          />
        </div>
        <div class="flex items-center gap-1.5">
          <div class="inline-flex items-center rounded-md border border-border bg-muted/40 p-0.5">
            <button
              v-for="n in ([50, 100, 300] as const)"
              :key="n"
              type="button"
              class="h-6 cursor-pointer rounded px-2 font-mono-num text-[11px] font-medium transition-colors"
              :class="
                logTail === n
                  ? 'bg-card text-foreground shadow-xs'
                  : 'text-muted-foreground hover:text-foreground'
              "
              @click="logTail = n"
            >
              {{ n }} 行
            </button>
          </div>
          <Button
            size="xs"
            variant="outline"
            :disabled="logsLoading || !activeLogProject"
            @click="activeLogProject && fetchProjectLogs(activeLogProject)"
          >
            <RefreshCw class="h-3 w-3" :class="logsLoading ? 'animate-spin' : ''" />
            刷新
          </Button>
        </div>
      </div>

      <div
        v-if="logsError"
        class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-xs text-status-danger"
      >
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>{{ logsError }}</span>
      </div>

      <div
        ref="logViewerEl"
        class="min-h-0 flex-1 overflow-auto rounded-md border border-border bg-muted/35 p-3 font-mono-num text-[11px] leading-relaxed text-ink"
      >
        <div v-if="logsLoading && !logsData" class="flex items-center gap-2 text-ink-muted">
          <RefreshCw class="h-3.5 w-3.5 animate-spin" />
          <span>正在拉取宝塔项目日志…</span>
        </div>
        <div
          v-else-if="filteredProjectLogLines.length === 0"
          class="text-ink-muted"
        >
          {{ logsData?.lines.length ? '当前关键词下无匹配日志行。' : '暂无项目日志输出。' }}
        </div>
        <pre v-else class="whitespace-pre-wrap break-words">{{ filteredProjectLogLines.join('\n') }}</pre>
      </div>

      <div
        v-if="logsData?.fetchedAt"
        class="flex items-center justify-between text-[11px] text-ink-muted"
      >
        <span class="font-mono-num">
          共 {{ filteredProjectLogLines.length }} / {{ logsData.lines.length }} 行
        </span>
        <span class="font-mono-num">拉取于 {{ formatClockOnly(logsData.fetchedAt) }}</span>
      </div>
    </Sheet>
  </div>
</template>
