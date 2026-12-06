<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  AlertTriangle,
  ArrowRight,
  Check,
  CheckCircle2,
  Copy,
  ExternalLink,
  Loader2,
  RefreshCw,
  RotateCcw,
  ShieldCheck,
  Sparkles,
  Terminal,
  Wrench,
} from 'lucide-vue-next'
import { Badge, Button, Dialog } from '@/components/ui'
import { useThemeStore } from '@/stores/theme'
import { useUpdateStore } from '@/stores/update'

const router = useRouter()
const { isLooseleaf } = useThemeStore()
const updateStore = useUpdateStore()

const copiedKey = ref<string | null>(null)
let copyTimer: ReturnType<typeof setTimeout> | null = null

onBeforeUnmount(() => {
  if (copyTimer) {
    clearTimeout(copyTimer)
    copyTimer = null
  }
})

async function copyText(text: string, key: string) {
  if (!text) return
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
    } else {
      const ta = document.createElement('textarea')
      ta.value = text
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      document.body.removeChild(ta)
    }
    copiedKey.value = key
    if (copyTimer) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => {
      copiedKey.value = null
    }, 2000)
  } catch {
    // ignore clipboard errors
  }
}

const info = updateStore.updateInfo
const masterPhase = updateStore.masterUpgradePhase
const masterMode = updateStore.masterDialogMode
const isMasterUpgrading = updateStore.isMasterUpgrading

const masterTitle = computed(() => {
  if (updateStore.hasMasterUpdate.value && updateStore.latestVersion.value) {
    return `更新控制面至 v${updateStore.latestVersion.value}`
  }
  return '控制面更新管理'
})

const masterDescription = computed(() => {
  if (isMasterUpgrading.value) {
    return '正在宿主机执行更新，请勿关闭页面；新版若启动失败将自动回滚旧版。'
  }
  return '请选择「一键更新」或「自己手动更新」。两种方式均保留 .env、数据库与密钥数据。'
})

const effectiveManualCommand = computed(
  () => updateStore.masterUpgradeManualCmd.value || info.value?.manualCommand || '',
)

const isDemoMode = import.meta.env.VITE_DEMO_MODE === 'true'

function handleMasterOpenChange(nextOpen: boolean) {
  if (!nextOpen) {
    updateStore.closeMasterUpdateDialog()
  }
}

function goConfigureHostSSH(hostId?: string) {
  updateStore.closeMasterUpdateDialog()
  updateStore.closeProbeUpgradeDialog()
  if (hostId) {
    void router.push({ path: `/hosts/${encodeURIComponent(hostId)}`, query: { tab: 'settings' } })
  } else {
    void router.push('/')
  }
}

function reloadPageNow() {
  if (typeof window !== 'undefined') {
    window.location.reload()
  }
}

function switchToManualFallback() {
  updateStore.masterDialogMode.value = 'manual'
}

// Probe dialog computed
const probeHost = updateStore.probeDialogHost
const probeMode = updateStore.probeDialogMode
const probeResult = updateStore.probeUpgradeResult
const probeUpgrading = computed(() =>
  probeHost.value ? updateStore.isProbeUpgrading(probeHost.value.hostId) : false,
)

function handleProbeOpenChange(nextOpen: boolean) {
  if (!nextOpen) {
    updateStore.closeProbeUpgradeDialog()
  }
}
</script>

<template>
  <!-- ==================== 1. 控制面更新弹窗（一键更新 / 自己手动更新） ==================== -->
  <Dialog
    :open="updateStore.masterDialogOpen.value"
    :title="masterTitle"
    :description="masterDescription"
    size="lg"
    :prevent-close="isMasterUpgrading"
    @update:open="handleMasterOpenChange"
  >
    <div class="space-y-3.5">
      <!-- 版本对比条 -->
      <div
        :class="
          isLooseleaf
            ? 'flex flex-wrap items-center justify-between gap-2 rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-paper-2/85 px-3 py-2'
            : 'flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2'
        "
      >
        <div class="flex flex-wrap items-center gap-2 text-xs">
          <span class="text-ink-muted">当前版本</span>
          <Badge variant="secondary" size="xs" class="font-mono-num">
            v{{ info?.currentVersion || '—' }}
          </Badge>
          <template v-if="info?.latestVersion">
            <ArrowRight class="h-3.5 w-3.5 text-ink-faint" aria-hidden="true" />
            <span class="text-ink-muted">目标版本</span>
            <Badge
              :variant="updateStore.hasMasterUpdate.value ? 'ok' : 'secondary'"
              size="xs"
              class="font-mono-num"
            >
              v{{ info.latestVersion }}
            </Badge>
          </template>
        </div>

        <a
          v-if="info?.releaseUrl"
          :href="info.releaseUrl"
          target="_blank"
          rel="noopener noreferrer"
          class="inline-flex items-center gap-1 text-[11.5px] font-medium text-ink-2 underline-offset-2 hover:text-ink hover:underline"
        >
          <span>查看 GitHub Release</span>
          <ExternalLink class="h-3 w-3" />
        </a>
      </div>

      <!-- 更新说明摘要（非执行中时展示） -->
      <div
        v-if="info?.releaseNotes && !isMasterUpgrading && masterPhase === 'idle'"
        class="max-h-24 overflow-y-auto rounded-md border border-border/80 bg-background/70 px-3 py-2 text-[11.5px] leading-relaxed text-ink-2 whitespace-pre-wrap"
      >
        {{ info.releaseNotes }}
      </div>

      <!-- 两选一模式切换（一键更新 vs 自己手动更新） -->
      <div
        v-if="!isMasterUpgrading && masterPhase !== 'done'"
        class="grid grid-cols-1 gap-2.5 sm:grid-cols-2"
        role="radiogroup"
        aria-label="选择更新方式"
      >
        <button
          type="button"
          role="radio"
          :aria-checked="masterMode === 'one-click'"
          class="flex cursor-pointer flex-col gap-1.5 rounded-lg border p-3 text-left transition-colors"
          :class="
            masterMode === 'one-click'
              ? isLooseleaf
                ? 'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)]/35 shadow-[var(--ll-shadow-sm)]'
                : 'border-foreground bg-muted/50 ring-1 ring-foreground/15'
              : 'border-border bg-card hover:border-foreground/40'
          "
          @click="masterMode = 'one-click'"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="flex items-center gap-1.5 text-[13px] font-semibold text-ink">
              <Sparkles class="h-3.5 w-3.5 text-[var(--ll-marker)]" aria-hidden="true" />
              <span>一键更新</span>
            </span>
            <Badge :variant="info?.canSelfUpgrade ? 'ok' : 'warn'" size="xs">
              {{ info?.canSelfUpgrade ? '推荐 · 自动回滚' : 'SSH 未就绪' }}
            </Badge>
          </div>
          <p class="text-[11.5px] leading-snug text-ink-muted">
            通过宿主机 SSH 自动拉取新镜像并重建容器，失败自动回滚到旧版。
          </p>
        </button>

        <button
          type="button"
          role="radio"
          :aria-checked="masterMode === 'manual'"
          class="flex cursor-pointer flex-col gap-1.5 rounded-lg border p-3 text-left transition-colors"
          :class="
            masterMode === 'manual'
              ? isLooseleaf
                ? 'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)]/35 shadow-[var(--ll-shadow-sm)]'
                : 'border-foreground bg-muted/50 ring-1 ring-foreground/15'
              : 'border-border bg-card hover:border-foreground/40'
          "
          @click="masterMode = 'manual'"
        >
          <div class="flex items-center justify-between gap-2">
            <span class="flex items-center gap-1.5 text-[13px] font-semibold text-ink">
              <Terminal class="h-3.5 w-3.5 text-ink-2" aria-hidden="true" />
              <span>自己手动更新</span>
            </span>
            <Badge variant="secondary" size="xs">完全可控</Badge>
          </div>
          <p class="text-[11.5px] leading-snug text-ink-muted">
            复制 Docker Compose 命令，自行登录宿主机终端执行更新。
          </p>
        </button>
      </div>

      <!-- 一键更新：执行进度 / 结果视图 -->
      <div
        v-if="masterPhase !== 'idle' && (isMasterUpgrading || masterPhase === 'done' || masterMode === 'one-click')"
        class="space-y-3 rounded-lg border border-border bg-background/80 p-3"
      >
        <!-- 三步进度条 -->
        <div class="grid grid-cols-3 gap-2 text-[11px]">
          <div class="flex items-center gap-1.5">
            <Loader2
              v-if="masterPhase === 'pulling'"
              class="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--ll-marker)]"
            />
            <CheckCircle2
              v-else-if="masterPhase === 'restarting' || masterPhase === 'done'"
              class="h-3.5 w-3.5 shrink-0 text-status-ok"
            />
            <AlertTriangle
              v-else
              class="h-3.5 w-3.5 shrink-0 text-status-danger"
            />
            <span class="font-medium text-ink">1. 快照并拉取镜像</span>
          </div>

          <div class="flex items-center gap-1.5">
            <Loader2
              v-if="masterPhase === 'restarting'"
              class="h-3.5 w-3.5 shrink-0 animate-spin text-[var(--ll-marker)]"
            />
            <CheckCircle2
              v-else-if="masterPhase === 'done'"
              class="h-3.5 w-3.5 shrink-0 text-status-ok"
            />
            <span
              v-else
              class="h-2 w-2 shrink-0 rounded-full bg-border"
              aria-hidden="true"
            />
            <span :class="masterPhase === 'pulling' ? 'text-ink-faint' : 'font-medium text-ink'">
              2. 后台切换容器
            </span>
          </div>

          <div class="flex items-center gap-1.5">
            <CheckCircle2
              v-if="masterPhase === 'done'"
              class="h-3.5 w-3.5 shrink-0 text-status-ok"
            />
            <Loader2
              v-else-if="masterPhase === 'restarting'"
              class="h-3.5 w-3.5 shrink-0 animate-spin text-ink-muted"
            />
            <span
              v-else
              class="h-2 w-2 shrink-0 rounded-full bg-border"
              aria-hidden="true"
            />
            <span :class="masterPhase === 'done' ? 'font-medium text-status-ok' : 'text-ink-muted'">
              3. 核验上线<template v-if="masterPhase === 'restarting' && updateStore.masterPollSeconds.value > 0">
                ({{ updateStore.masterPollSeconds.value }}s)
              </template>
            </span>
          </div>
        </div>

        <!-- 状态说明条 -->
        <div
          class="rounded-md border px-2.5 py-2 text-xs leading-relaxed"
          :class="
            masterPhase === 'done'
              ? 'border-[var(--ll-ok-border)] bg-status-ok-bg text-status-ok'
              : masterPhase === 'failed'
                ? 'border-[var(--ll-danger-border)] bg-status-danger-bg text-status-danger'
                : 'border-border bg-muted/40 text-ink-2'
          "
        >
          {{ updateStore.masterUpgradeMessage.value }}
        </div>

        <!-- 执行输出 -->
        <pre
          v-if="updateStore.masterUpgradeOutput.value"
          class="max-h-32 overflow-auto rounded-md border border-border bg-muted/50 p-2 font-mono-num text-[11px] leading-snug text-ink-2 whitespace-pre-wrap break-all"
        >{{ updateStore.masterUpgradeOutput.value }}</pre>

        <!-- 失败兜底说明 -->
        <div
          v-if="masterPhase === 'failed'"
          class="space-y-2 rounded-md border border-[var(--ll-warn-border)] bg-status-warn-bg/60 p-2.5 text-[11.5px] text-ink-2"
        >
          <div class="flex items-center gap-1.5 font-semibold text-status-warn">
            <RotateCcw class="h-3.5 w-3.5 shrink-0" />
            <span>更新失败保护与排查</span>
          </div>
          <p>
            • 拉取阶段失败不会停掉现有容器；重启阶段若新版健康检查未通过，宿主机脚本会自动恢复旧版 <code class="font-mono-num">.env</code> 与镜像快照。
          </p>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="font-mono-num text-[11px] text-ink-muted">
              宿主机日志：{{ updateStore.masterUpgradeLogPath.value }}
            </span>
            <div class="flex items-center gap-1.5">
              <Button
                size="xs"
                variant="outline"
                @click="copyText(`cat ${updateStore.masterUpgradeLogPath.value}`, 'log-cmd')"
              >
                <Check v-if="copiedKey === 'log-cmd'" class="h-3 w-3 text-status-ok" />
                <Copy v-else class="h-3 w-3" />
                <span>{{ copiedKey === 'log-cmd' ? '已复制' : '复制看日志命令' }}</span>
              </Button>
              <Button size="xs" variant="outline" @click="switchToManualFallback">
                <Terminal class="h-3 w-3" />
                <span>改用手动更新</span>
              </Button>
            </div>
          </div>
        </div>
      </div>

      <!-- 一键更新：未执行前的目标详情 + 失败回滚保障 -->
      <template v-else-if="masterMode === 'one-click'">
        <div
          v-if="info?.canSelfUpgrade"
          class="space-y-2.5 rounded-lg border border-border bg-background/70 p-3 text-xs"
        >
          <div class="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
            <div>
              <span class="text-ink-muted">宿主机：</span>
              <span class="font-mono-num font-medium text-ink">
                {{ info.selfUpgradeHostName || info.selfUpgradeHostId }}
              </span>
            </div>
            <div>
              <span class="text-ink-muted">Compose 目录：</span>
              <span class="font-mono-num font-medium text-ink">
                {{ info.composeWorkdir || '/opt/one-host-pilot' }}
              </span>
            </div>
            <div class="sm:col-span-2">
              <span class="text-ink-muted">仅更新运行中服务：</span>
              <span class="font-mono-num font-medium text-ink">
                {{ (info.runningServices ?? []).join(', ') || 'ohp-api, ohp-web' }}
              </span>
            </div>
          </div>

          <div class="space-y-1 border-t border-border/70 pt-2 text-[11.5px] text-ink-muted">
            <div class="flex items-center gap-1.5 font-medium text-ink">
              <ShieldCheck class="h-3.5 w-3.5 text-status-ok" aria-hidden="true" />
              <span>一键更新失败怎么办？（内置三层保护）</span>
            </div>
            <p>1. <strong>先拉镜像再切换</strong>：拉取失败直接中止，当前面板不中断。</p>
            <p>2. <strong>异常自动回滚</strong>：切换容器后自动探测健康接口 35 秒，异常立刻还原旧版 <code class="font-mono-num">.env</code> 与旧镜像快照。</p>
            <p>3. <strong>日志可查 + 手动兜底</strong>：完整日志留在宿主机 <code class="font-mono-num">/tmp/ohp-self-upgrade.log</code>，随时可切回手动命令更新。</p>
          </div>
        </div>

        <!-- SSH / Compose 目标未就绪提示 -->
        <div
          v-else
          class="space-y-2.5 rounded-lg border border-[var(--ll-warn-border)] bg-status-warn-bg/60 p-3 text-xs"
        >
          <div class="flex items-start gap-2 text-status-warn">
            <AlertTriangle class="mt-0.5 h-4 w-4 shrink-0" />
            <div class="space-y-1">
              <p class="font-semibold">当前暂不满足一键更新条件</p>
              <p class="text-[11.5px] leading-relaxed text-ink-2">
                {{ info?.selfUpgradeReason || '未识别到可 SSH 连接的主控宿主机或 Docker Compose 目录。' }}
              </p>
            </div>
          </div>
          <div class="flex flex-wrap items-center gap-2 pt-0.5">
            <Button
              size="xs"
              variant="outline"
              @click="goConfigureHostSSH(info?.selfUpgradeHostId)"
            >
              <Wrench class="h-3 w-3" />
              <span>配置宿主机 SSH</span>
            </Button>
            <Button size="xs" @click="masterMode = 'manual'">
              <Terminal class="h-3 w-3" />
              <span>改用自己手动更新</span>
            </Button>
          </div>
        </div>
      </template>

      <!-- 自己手动更新命令卡片 -->
      <div
        v-else-if="masterMode === 'manual'"
        class="space-y-2.5 rounded-lg border border-border bg-background/70 p-3 text-xs"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="font-medium text-ink">在主控宿主机终端执行以下命令：</span>
          <Button
            size="xs"
            variant="outline"
            @click="copyText(effectiveManualCommand, 'master-manual')"
          >
            <Check v-if="copiedKey === 'master-manual'" class="h-3 w-3 text-status-ok" />
            <Copy v-else class="h-3 w-3" />
            <span>{{ copiedKey === 'master-manual' ? '已复制' : '复制命令' }}</span>
          </Button>
        </div>

        <pre
          class="overflow-x-auto rounded-md border border-border bg-muted/60 p-2.5 font-mono-num text-[11.5px] leading-relaxed text-ink select-all whitespace-pre-wrap break-all"
        >{{ effectiveManualCommand || 'docker compose pull && docker compose up -d' }}</pre>

        <p class="text-[11px] leading-relaxed text-ink-muted">
          提示：若你的 <code class="font-mono-num">.env</code> 中把 <code class="font-mono-num">OHP_IMAGE_TAG</code> 固定成了具体版本号（非 <code class="font-mono-num">latest</code>），请先将其改为
          <code class="font-mono-num">{{ info?.latestVersion || '目标版本号' }}</code>
          后再执行上述命令。数据库与 SSH 密钥保存在持久化卷中，不会丢失。
        </p>
      </div>
    </div>

    <template #footer>
      <template v-if="isMasterUpgrading">
        <span class="mr-auto text-[11px] text-ink-muted">
          更新进行中，面板可能会短暂重连…
        </span>
        <Button size="sm" disabled>
          <Loader2 class="h-3.5 w-3.5 animate-spin" />
          <span>{{ masterPhase === 'pulling' ? '拉取镜像中…' : '等待新版本上线…' }}</span>
        </Button>
      </template>

      <template v-else-if="masterPhase === 'done'">
        <Button size="sm" variant="outline" @click="updateStore.closeMasterUpdateDialog()">
          关闭
        </Button>
        <Button v-if="!isDemoMode" size="sm" @click="reloadPageNow">
          <RefreshCw class="h-3.5 w-3.5" />
          <span>立即刷新页面</span>
        </Button>
      </template>

      <template v-else-if="masterMode === 'one-click'">
        <Button size="sm" variant="outline" @click="updateStore.closeMasterUpdateDialog()">
          取消
        </Button>
        <Button
          size="sm"
          :disabled="!info?.canSelfUpgrade"
          @click="updateStore.startMasterSelfUpgrade()"
        >
          <Sparkles class="h-3.5 w-3.5" />
          <span>{{ masterPhase === 'failed' ? '重试一键更新' : '开始一键更新' }}</span>
        </Button>
      </template>

      <template v-else>
        <Button
          size="sm"
          variant="outline"
          @click="copyText(effectiveManualCommand, 'master-manual-footer')"
        >
          <Check v-if="copiedKey === 'master-manual-footer'" class="h-3.5 w-3.5 text-status-ok" />
          <Copy v-else class="h-3.5 w-3.5" />
          <span>{{ copiedKey === 'master-manual-footer' ? '已复制命令' : '复制命令' }}</span>
        </Button>
        <Button size="sm" @click="updateStore.closeMasterUpdateDialog()">
          完成
        </Button>
      </template>
    </template>
  </Dialog>

  <!-- ==================== 2. 单台受管主机探针升级弹窗 ==================== -->
  <Dialog
    :open="updateStore.probeDialogOpen.value"
    :title="probeHost ? `升级探针 · ${probeHost.hostName}` : '升级主机探针'"
    description="使用 --upgrade-only 仅替换探针二进制并重启服务，不改动 /etc/ohp/probe.env、不轮换凭据。"
    size="md"
    :prevent-close="probeUpgrading"
    @update:open="handleProbeOpenChange"
  >
    <div v-if="probeHost" class="space-y-3.5">
      <div
        class="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs"
      >
        <div class="flex items-center gap-2">
          <Badge variant="secondary" size="xs" class="font-mono-num">
            {{ probeHost.currentVersion || 'unknown' }}
          </Badge>
          <ArrowRight class="h-3.5 w-3.5 text-ink-faint" aria-hidden="true" />
          <Badge variant="ok" size="xs" class="font-mono-num">
            v{{ probeHost.targetVersion }}
          </Badge>
        </div>
        <Badge :variant="probeHost.sshConfigured ? 'ok' : 'warn'" size="xs">
          {{ probeHost.sshConfigured ? 'SSH 就绪' : 'SSH 未就绪' }}
        </Badge>
      </div>

      <!-- 两选一：一键远程升级 vs 手动升级 -->
      <div class="grid grid-cols-1 gap-2 sm:grid-cols-2" role="radiogroup" aria-label="探针升级方式">
        <button
          type="button"
          role="radio"
          :aria-checked="probeMode === 'one-click'"
          class="flex cursor-pointer flex-col gap-1 rounded-lg border p-2.5 text-left transition-colors"
          :class="
            probeMode === 'one-click'
              ? isLooseleaf
                ? 'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)]/35'
                : 'border-foreground bg-muted/50 ring-1 ring-foreground/15'
              : 'border-border bg-card hover:border-foreground/40'
          "
          @click="probeMode = 'one-click'"
        >
          <span class="flex items-center gap-1.5 text-[12.5px] font-semibold text-ink">
            <Sparkles class="h-3.5 w-3.5 text-[var(--ll-marker)]" />
            <span>一键远程升级</span>
          </span>
          <span class="text-[11px] text-ink-muted">通过主控 SSH 自动下载并重启探针</span>
        </button>

        <button
          type="button"
          role="radio"
          :aria-checked="probeMode === 'manual'"
          class="flex cursor-pointer flex-col gap-1 rounded-lg border p-2.5 text-left transition-colors"
          :class="
            probeMode === 'manual'
              ? isLooseleaf
                ? 'border-[var(--ll-marker)] bg-[var(--ll-marker-soft)]/35'
                : 'border-foreground bg-muted/50 ring-1 ring-foreground/15'
              : 'border-border bg-card hover:border-foreground/40'
          "
          @click="probeMode = 'manual'"
        >
          <span class="flex items-center gap-1.5 text-[12.5px] font-semibold text-ink">
            <Terminal class="h-3.5 w-3.5 text-ink-2" />
            <span>自己手动升级</span>
          </span>
          <span class="text-[11px] text-ink-muted">复制命令到目标主机终端执行</span>
        </button>
      </div>

      <!-- 一键升级区域 -->
      <div v-if="probeMode === 'one-click'" class="space-y-2.5">
        <div
          v-if="!probeHost.sshConfigured"
          class="space-y-2 rounded-lg border border-[var(--ll-warn-border)] bg-status-warn-bg/60 p-3 text-xs"
        >
          <p class="text-status-warn font-medium">
            该主机尚未配置可用的 SSH 通道（或主机已断联），暂不支持一键远程升级。
          </p>
          <div class="flex flex-wrap gap-2">
            <Button size="xs" variant="outline" @click="goConfigureHostSSH(probeHost.hostId)">
              <Wrench class="h-3 w-3" />
              <span>去配置主机 SSH</span>
            </Button>
            <Button size="xs" @click="probeMode = 'manual'">
              <span>改用手动命令</span>
            </Button>
          </div>
        </div>

        <div
          v-else-if="!probeResult && !probeUpgrading"
          class="rounded-lg border border-border bg-background/70 p-2.5 text-xs text-ink-2"
        >
          将在主机 <strong class="text-ink">{{ probeHost.hostName }}</strong> 上通过 SSH 执行
          <code class="font-mono-num">install-probe.sh --upgrade-only</code>，校验 SHA-256 后平滑重启
          <code class="font-mono-num">ohp-probe.service</code>。
        </div>

        <div
          v-if="probeResult"
          class="space-y-2 rounded-lg border p-2.5 text-xs"
          :class="
            probeResult.ok
              ? 'border-[var(--ll-ok-border)] bg-status-ok-bg/60 text-status-ok'
              : 'border-[var(--ll-danger-border)] bg-status-danger-bg/60 text-status-danger'
          "
        >
          <p class="font-medium">{{ probeResult.message }}</p>
          <pre
            v-if="probeResult.output"
            class="max-h-36 overflow-auto rounded border border-border bg-background/85 p-2 font-mono-num text-[11px] leading-snug text-ink-2 whitespace-pre-wrap break-all"
          >{{ probeResult.output }}</pre>
        </div>
      </div>

      <!-- 手动升级命令区域 -->
      <div v-else class="space-y-2 rounded-lg border border-border bg-background/70 p-3 text-xs">
        <div class="flex items-center justify-between gap-2">
          <span class="font-medium text-ink">在目标主机执行以下命令：</span>
          <Button
            size="xs"
            variant="outline"
            @click="copyText(probeHost.manualCommand, 'probe-manual')"
          >
            <Check v-if="copiedKey === 'probe-manual'" class="h-3 w-3 text-status-ok" />
            <Copy v-else class="h-3 w-3" />
            <span>{{ copiedKey === 'probe-manual' ? '已复制' : '复制命令' }}</span>
          </Button>
        </div>
        <pre
          class="overflow-x-auto rounded-md border border-border bg-muted/60 p-2.5 font-mono-num text-[11.5px] leading-relaxed text-ink select-all whitespace-pre-wrap break-all"
        >{{ probeHost.manualCommand }}</pre>
      </div>
    </div>

    <template #footer>
      <template v-if="probeMode === 'one-click'">
        <Button
          size="sm"
          variant="outline"
          :disabled="probeUpgrading"
          @click="updateStore.closeProbeUpgradeDialog()"
        >
          {{ probeResult?.ok ? '完成' : '取消' }}
        </Button>
        <Button
          v-if="!probeResult?.ok"
          size="sm"
          :disabled="!probeHost?.sshConfigured || probeUpgrading"
          @click="probeHost && updateStore.runProbeUpgrade(probeHost.hostId)"
        >
          <Loader2 v-if="probeUpgrading" class="h-3.5 w-3.5 animate-spin" />
          <Sparkles v-else class="h-3.5 w-3.5" />
          <span>{{ probeUpgrading ? '正在升级探针…' : '开始一键升级' }}</span>
        </Button>
      </template>

      <template v-else>
        <Button
          v-if="probeHost"
          size="sm"
          variant="outline"
          @click="copyText(probeHost.manualCommand, 'probe-manual-footer')"
        >
          <Check v-if="copiedKey === 'probe-manual-footer'" class="h-3.5 w-3.5 text-status-ok" />
          <Copy v-else class="h-3.5 w-3.5" />
          <span>{{ copiedKey === 'probe-manual-footer' ? '已复制命令' : '复制命令' }}</span>
        </Button>
        <Button size="sm" @click="updateStore.closeProbeUpgradeDialog()">
          完成
        </Button>
      </template>
    </template>
  </Dialog>
</template>
