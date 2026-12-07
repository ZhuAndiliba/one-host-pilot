<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  AlertTriangle,
  Pencil,
  Plus,
  RefreshCw,
  Send,
  Server,
  Terminal,
  Trash2,
  WifiOff,
} from 'lucide-vue-next'
import { Badge, Button } from '@/components/ui'
import { formatTimeShort } from '@/components/host/hostFormat'
import CertificateDeployTargetForm from './CertificateDeployTargetForm.vue'
import type { CertificateDeployTargetPrefill } from './certificateObservation'
import {
  getBtSiteTypeLabel,
  getDeployTargetStatusMeta,
  getDeployTargetTypeShortLabel,
  getHostReloadActionLabel,
  useCertificatesStore,
} from '@/stores/certificates'
import type {
  CertificateDeployTargetDTO,
  ManagedCertificateDTO,
} from '@/types/domain'

const props = defineProps<{
  cert: ManagedCertificateDTO
  initialTargetPrefill?: CertificateDeployTargetPrefill | null
}>()

const emit = defineEmits<{
  'prefill-consumed': []
}>()

const certStore = useCertificatesStore()

const showForm = ref(false)
const editingTarget = ref<CertificateDeployTargetDTO | null>(null)
const activePrefill = ref<CertificateDeployTargetPrefill | null>(null)

const targets = computed<CertificateDeployTargetDTO[]>(
  () => certStore.activeCertificateTargets.value[props.cert.id] ?? [],
)

const enabledTargetCount = computed(() => targets.value.filter((t) => t.enabled).length)
const isBatchDeploying = computed(() => certStore.isDeployingCert(props.cert.id))

watch(
  () => props.cert.id,
  () => {
    if (!props.initialTargetPrefill) {
      showForm.value = false
      editingTarget.value = null
      activePrefill.value = null
    }
  },
)

watch(
  [() => props.cert.id, () => props.initialTargetPrefill],
  ([, prefill]) => {
    if (prefill) {
      editingTarget.value = null
      activePrefill.value = prefill
      showForm.value = true
    }
  },
  { immediate: true },
)

function openAddForm() {
  editingTarget.value = null
  activePrefill.value = null
  showForm.value = true
}

function openEditForm(target: CertificateDeployTargetDTO) {
  editingTarget.value = target
  activePrefill.value = null
  showForm.value = true
}

function closeForm() {
  const hadPrefill = activePrefill.value !== null
  showForm.value = false
  editingTarget.value = null
  activePrefill.value = null
  if (hadPrefill) {
    emit('prefill-consumed')
  }
}

function handleBatchDeploy() {
  if (!props.cert.hasCertificate || enabledTargetCount.value === 0 || isBatchDeploying.value) return
  certStore.requestDeployCertificate(props.cert, enabledTargetCount.value)
}

function handleSingleDeploy(target: CertificateDeployTargetDTO) {
  if (!props.cert.hasCertificate || !target.enabled || certStore.isDeployingTarget(target.id)) return
  certStore.requestDeployTarget(props.cert, target)
}

function handleDeleteTarget(target: CertificateDeployTargetDTO) {
  certStore.requestDeleteDeployTarget(props.cert, target)
}

function hostStatusBadge(status: string | undefined): { label: string; variant: 'ok' | 'warn' | 'danger' | 'secondary' } {
  switch (status) {
    case 'online':
      return { label: '在线', variant: 'ok' }
    case 'stale':
      return { label: '旧样本', variant: 'warn' }
    case 'disconnected':
      return { label: '断联', variant: 'danger' }
    default:
      return { label: '未知', variant: 'secondary' }
  }
}
</script>

<template>
  <section class="space-y-2.5 rounded-lg border border-border bg-card p-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex flex-wrap items-center gap-1.5">
        <span class="inline-flex items-center gap-1.5 font-semibold text-ink">
          <Server class="h-3.5 w-3.5 text-ink-muted" />
          <span>证书部署目标</span>
        </span>
        <Badge variant="secondary" size="xs" mono>
          {{ targets.length }} 个目标
        </Badge>
        <Badge v-if="cert.targetSummary.synced > 0" variant="ok" size="xs" mono>
          已同步 {{ cert.targetSummary.synced }}
        </Badge>
        <Badge v-if="cert.targetSummary.pendingCatchup > 0" variant="warn" size="xs" mono>
          待补发 {{ cert.targetSummary.pendingCatchup }}
        </Badge>
        <Badge v-if="cert.targetSummary.failed > 0" variant="danger" size="xs" mono>
          失败 {{ cert.targetSummary.failed }}
        </Badge>
      </div>

      <div class="flex flex-wrap items-center gap-1.5">
        <Button
          v-if="enabledTargetCount > 0"
          size="xs"
          variant="outline"
          :disabled="!cert.hasCertificate || isBatchDeploying"
          @click="handleBatchDeploy"
        >
          <RefreshCw v-if="isBatchDeploying" class="h-3 w-3 animate-spin" />
          <Send v-else class="h-3 w-3" />
          <span>{{ isBatchDeploying ? '下发中…' : `批量下发 (${enabledTargetCount})` }}</span>
        </Button>

        <Button
          size="xs"
          variant="default"
          @click="openAddForm"
        >
          <Plus class="h-3 w-3" />
          <span>添加部署目标</span>
        </Button>
      </div>
    </div>

    <!-- 新增 / 编辑目标表单 -->
    <CertificateDeployTargetForm
      v-if="showForm"
      :cert="cert"
      :editing-target="editingTarget"
      :prefill="activePrefill"
      @cancel="closeForm"
      @saved="closeForm"
    />

    <!-- 仅托管模式空状态 -->
    <div
      v-if="targets.length === 0 && !showForm"
      class="rounded-md border border-dashed border-border bg-muted/15 px-3 py-3 text-[11px] text-ink-muted"
    >
      当前处于「仅托管模式」，无需绑定目标即可自动签发、续期与审计导出 PEM；点击右上角「添加部署目标」即可将证书原子下发到受管主机并触发白名单重载。
    </div>

    <!-- 部署目标卡片列表 -->
    <div v-else-if="targets.length > 0" class="space-y-2">
      <div
        v-for="target in targets"
        :key="target.id"
        class="space-y-2 rounded-md border border-border/80 bg-muted/15 p-2.5"
        :class="!target.enabled ? 'opacity-70' : ''"
      >
        <div class="flex flex-wrap items-start justify-between gap-2">
          <div class="min-w-0 flex-1 space-y-1">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="truncate font-semibold text-ink" :title="target.name">
                {{ target.name }}
              </span>
              <Badge variant="outline" size="xs">
                {{ getDeployTargetTypeShortLabel(target.targetType) }}
              </Badge>
              <Badge
                :variant="getDeployTargetStatusMeta(target.status, target.needsSync).variant"
                size="xs"
              >
                {{ getDeployTargetStatusMeta(target.status, target.needsSync).label }}
              </Badge>
              <Badge v-if="!target.enabled" variant="secondary" size="xs">已停用</Badge>
            </div>

            <div class="flex flex-wrap items-center gap-1.5 text-[11px] text-ink-2">
              <span>主机：{{ target.hostName || target.hostId }}</span>
              <Badge :variant="hostStatusBadge(target.hostProbeStatus).variant" size="xs">
                <WifiOff v-if="target.hostProbeStatus === 'disconnected'" class="mr-0.5 h-2.5 w-2.5" />
                {{ hostStatusBadge(target.hostProbeStatus).label }}
              </Badge>
              <template v-if="target.targetType === 'managed_host_file'">
                <span class="text-ink-faint">·</span>
                <span>重载：{{ getHostReloadActionLabel(target.config.reloadAction) }}</span>
                <span
                  v-if="target.config.systemdUnit"
                  class="font-mono-num text-ink-muted"
                >
                  ({{ target.config.systemdUnit }})
                </span>
                <span
                  v-if="target.config.dockerContainer"
                  class="font-mono-num text-ink-muted"
                >
                  ({{ target.config.dockerContainer }})
                </span>
              </template>
              <template v-else-if="target.targetType === 'one_panel_site'">
                <span class="text-ink-faint">·</span>
                <span>
                  {{
                    target.config.deployMode === 'website_id'
                      ? `1Panel 绑定网站 #${target.config.websiteId ?? '—'}`
                      : `1Panel 覆盖证书 #${target.config.sslId ?? '—'}`
                  }}
                </span>
              </template>
              <template v-else-if="target.targetType === 'bt_panel_site'">
                <span class="text-ink-faint">·</span>
                <span>{{ getBtSiteTypeLabel(target.config.siteType) }}</span>
                <span v-if="target.config.projectType" class="text-ink-muted">
                  ({{ target.config.projectType }})
                </span>
              </template>
            </div>
          </div>

          <div class="flex shrink-0 items-center gap-1">
            <Button
              size="xs"
              variant="outline"
              class="h-6 px-2 text-[11px]"
              :disabled="!cert.hasCertificate || !target.enabled || certStore.isDeployingTarget(target.id) || isBatchDeploying"
              @click="handleSingleDeploy(target)"
            >
              <RefreshCw v-if="certStore.isDeployingTarget(target.id)" class="h-3 w-3 animate-spin" />
              <Send v-else class="h-3 w-3" />
              <span>
                {{
                  target.status === 'blocked_disconnected' || target.status === 'pending_retry'
                    ? '立即补发'
                    : '立即下发'
                }}
              </span>
            </Button>

            <Button
              size="xs"
              variant="ghost"
              class="h-6 px-1.5 text-[11px]"
              @click="openEditForm(target)"
            >
              <Pencil class="h-3 w-3" />
            </Button>

            <Button
              size="xs"
              variant="ghost"
              class="h-6 px-1.5 text-[11px] text-ink-muted hover:bg-status-danger-bg hover:text-status-danger"
              @click="handleDeleteTarget(target)"
            >
              <Trash2 class="h-3 w-3" />
            </Button>
          </div>
        </div>

        <!-- 路径与自定义命令摘要 -->
        <div
          v-if="target.targetType === 'managed_host_file'"
          class="space-y-1 rounded border border-border/60 bg-card/80 px-2.5 py-1.5 text-[10.5px]"
        >
          <div class="font-mono-num truncate text-ink-2" :title="target.config.certPath">
            <span class="text-ink-muted">fullchain (0644):</span> {{ target.config.certPath }}
          </div>
          <div class="font-mono-num truncate text-ink-2" :title="target.config.keyPath">
            <span class="text-ink-muted">privkey (0600):</span> {{ target.config.keyPath }}
          </div>
          <div
            v-if="target.config.reloadAction === 'custom_shell' && target.config.customShellCommand"
            class="flex items-start gap-1.5 pt-0.5 text-ink-2"
          >
            <Terminal class="mt-0.5 h-3 w-3 shrink-0 text-status-warn" />
            <code class="font-mono-num break-all text-ink">{{ target.config.customShellCommand }}</code>
            <Badge variant="outline" size="xs" class="shrink-0">
              {{ target.config.rollbackOnFailure === false ? '失败不回滚' : '失败自动回滚' }}
            </Badge>
          </div>
        </div>

        <!-- 1Panel 网站证书目标摘要 -->
        <div
          v-else-if="target.targetType === 'one_panel_site'"
          class="space-y-1 rounded border border-border/60 bg-card/80 px-2.5 py-1.5 text-[10.5px]"
        >
          <div class="flex flex-wrap items-center justify-between gap-1.5 text-ink-2">
            <span>
              <span class="text-ink-muted">下发模式：</span>
              {{
                target.config.deployMode === 'website_id'
                  ? '按指定网站 ID 绑定上传（POST /websites/:id/https）'
                  : '按已有证书 ID 覆盖更新并同步关联站点（POST /websites/ssl/upload）'
              }}
            </span>
            <Badge variant="outline" size="xs">仅网站 SSL</Badge>
          </div>
          <div class="font-mono-num truncate text-ink-2">
            <template v-if="target.config.deployMode === 'website_id'">
              <span class="text-ink-muted">websiteId:</span> #{{ target.config.websiteId ?? '—' }}
              <span v-if="target.config.websiteName" class="text-ink-muted">
                · {{ target.config.websiteName }}
              </span>
            </template>
            <template v-else>
              <span class="text-ink-muted">sslId:</span> #{{ target.config.sslId ?? '—' }}
              <span v-if="target.config.sslPrimaryDomain" class="text-ink-muted">
                · {{ target.config.sslPrimaryDomain }}
              </span>
              <span v-if="target.config.description" class="text-ink-muted">
                · {{ target.config.description }}
              </span>
            </template>
          </div>
        </div>

        <!-- 宝塔面板站点 SSL 摘要 -->
        <div
          v-else-if="target.targetType === 'bt_panel_site'"
          class="space-y-1 rounded border border-border/60 bg-card/80 px-2.5 py-1.5 text-[10.5px]"
        >
          <div class="flex flex-wrap items-center gap-1.5 text-ink-2">
            <span class="text-ink-muted">宝塔站点：</span>
            <span class="font-mono-num font-medium text-ink">{{ target.config.siteName || '—' }}</span>
            <Badge
              :variant="target.config.siteType === 'docker' ? 'default' : 'secondary'"
              size="xs"
            >
              {{ getBtSiteTypeLabel(target.config.siteType) }}
            </Badge>
            <span v-if="target.config.siteId" class="font-mono-num text-ink-muted">
              #{{ target.config.siteId }}
            </span>
          </div>
          <div class="font-mono-num text-ink-muted">
            接口：{{
              target.config.siteType === 'docker'
                ? '/mod/docker/com/set_site_ssl'
                : '/site?action=SetSSL'
            }}
            · 复用主机加密宝塔凭据（仅网站 SSL）
          </div>
        </div>

        <!-- 最近下发指纹与时间 / 报错提示 -->
        <div class="flex flex-wrap items-center justify-between gap-2 text-[10.5px] text-ink-faint">
          <span class="font-mono-num">
            <template v-if="target.lastDeployedFingerprint">
              上次下发指纹 {{ target.lastDeployedFingerprint.slice(0, 16) }}…
            </template>
            <template v-else>尚未下发</template>
          </span>
          <span v-if="target.lastDeployedAt" class="font-mono-num">
            上次成功：{{ formatTimeShort(target.lastDeployedAt) }}
          </span>
        </div>

        <div
          v-if="target.lastError"
          class="flex items-start gap-1.5 rounded border border-[var(--ll-danger-border)] bg-status-danger-bg/80 px-2 py-1.5 text-[11px] text-status-danger"
        >
          <AlertTriangle class="mt-0.5 h-3 w-3 shrink-0" />
          <span class="break-words">{{ target.lastError }}</span>
        </div>
      </div>
    </div>
  </section>
</template>
