<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  AlertTriangle,
  KeyRound,
  Lock,
  RefreshCw,
  Save,
  Trash2,
} from 'lucide-vue-next'
import type { PluginId, PluginSettingsDTO } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { Badge, Button, Input, Sheet } from '@/components/ui'
import { formatTimeShort } from '@/components/host/hostFormat'

const props = defineProps<{
  open: boolean
  pluginId: PluginId | null
  pluginName?: string
}>()

const emit = defineEmits<{
  'update:open': [open: boolean]
  saved: [dto: PluginSettingsDTO]
}>()

const opsStore = useOpsStore()

const loading = ref(false)
const saving = ref(false)
const loadError = ref<string | null>(null)
const saveError = ref<string | null>(null)
const settings = ref<PluginSettingsDTO | null>(null)

// Claude fields
const claudeBaseUrl = ref('')
const claudeModel = ref('')
const claudeApiKey = ref('')
const clearClaudeApiKey = ref(false)

// Domains fields
const domainsProvider = ref<'cloudflare' | 'aliyun' | 'mixed'>('cloudflare')
const cfApiToken = ref('')
const clearCfApiToken = ref(false)
const aliyunAkId = ref('')
const clearAliyunAkId = ref(false)
const aliyunAkSecret = ref('')
const clearAliyunAkSecret = ref(false)

const title = computed(() =>
  props.pluginName ? `配置插件 · ${props.pluginName}` : '全局插件配置',
)

const description = computed(() => {
  if (props.pluginId === 'claude') {
    return '配置只读排查助手上游模型地址与加密 API Key（仅控制面后端读取）。'
  }
  if (props.pluginId === 'domains') {
    return '预留域名商插件配置底座，后续接入域名商同步时自动读取到期日与 DNS 记录。'
  }
  return '保存全局插件参数与加密凭据。'
})

function resetDraftFromDto(dto: PluginSettingsDTO) {
  claudeBaseUrl.value = dto.config.apiBaseUrl ?? ''
  claudeModel.value = dto.config.model ?? ''
  claudeApiKey.value = ''
  clearClaudeApiKey.value = false

  const prov = (dto.config.defaultProvider ?? 'cloudflare').toLowerCase()
  domainsProvider.value =
    prov === 'aliyun' || prov === 'mixed' ? prov : 'cloudflare'
  cfApiToken.value = ''
  clearCfApiToken.value = false
  aliyunAkId.value = ''
  clearAliyunAkId.value = false
  aliyunAkSecret.value = ''
  clearAliyunAkSecret.value = false
}

async function loadSettings(id: PluginId) {
  loading.value = true
  loadError.value = null
  saveError.value = null
  try {
    const dto = await opsStore.getPluginSettings(id)
    settings.value = dto
    resetDraftFromDto(dto)
  } catch (err) {
    loadError.value = err instanceof Error ? err.message : '加载插件配置失败'
  } finally {
    loading.value = false
  }
}

watch(
  [() => props.open, () => props.pluginId],
  ([isOpen, pid]) => {
    if (isOpen && pid) {
      void loadSettings(pid)
    }
  },
  { immediate: true },
)

async function handleSave() {
  if (!props.pluginId) return
  saveError.value = null
  saving.value = true
  try {
    const config: Record<string, string> = {}
    const secrets: Record<string, string> = {}
    const clearSecrets: string[] = []

    if (props.pluginId === 'claude') {
      config.apiBaseUrl = claudeBaseUrl.value.trim()
      config.model = claudeModel.value.trim()
      if (clearClaudeApiKey.value) {
        clearSecrets.push('apiKey')
      } else if (claudeApiKey.value.trim()) {
        secrets.apiKey = claudeApiKey.value.trim()
      }
    } else if (props.pluginId === 'domains') {
      config.defaultProvider = domainsProvider.value
      if (clearCfApiToken.value) {
        clearSecrets.push('cloudflareApiToken')
      } else if (cfApiToken.value.trim()) {
        secrets.cloudflareApiToken = cfApiToken.value.trim()
      }
      if (clearAliyunAkId.value) {
        clearSecrets.push('aliyunAccessKeyId')
      } else if (aliyunAkId.value.trim()) {
        secrets.aliyunAccessKeyId = aliyunAkId.value.trim()
      }
      if (clearAliyunAkSecret.value) {
        clearSecrets.push('aliyunAccessKeySecret')
      } else if (aliyunAkSecret.value.trim()) {
        secrets.aliyunAccessKeySecret = aliyunAkSecret.value.trim()
      }
    }

    const updated = await opsStore.savePluginSettings(props.pluginId, {
      config,
      secrets,
      clearSecrets,
    })
    settings.value = updated
    resetDraftFromDto(updated)
    emit('saved', updated)
  } catch (err) {
    saveError.value = err instanceof Error ? err.message : '保存插件配置失败'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <Sheet
    :open="open"
    side="right"
    size="md"
    :title="title"
    :description="description"
    @update:open="emit('update:open', $event)"
  >
    <div class="space-y-4 text-xs">
      <!-- Security invariant notice -->
      <div class="flex items-start gap-2 rounded-md border border-dashed border-border bg-muted/35 px-3 py-2 text-[11px] leading-relaxed text-ink-2">
        <Lock class="mt-0.5 h-3.5 w-3.5 shrink-0 text-marker" />
        <span>
          密钥经 <strong class="font-medium text-ink">AES-256-GCM</strong> 加密存库，绝不下发给浏览器；留空保存将保留现有加密密钥，停用插件不会删除已保存的配置。
        </span>
      </div>

      <div v-if="loading && !settings" class="flex items-center gap-2 py-4 text-ink-muted">
        <RefreshCw class="h-3.5 w-3.5 animate-spin" />
        <span>正在读取插件配置…</span>
      </div>

      <div
        v-else-if="loadError"
        class="flex items-start gap-2 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-2 text-status-danger"
      >
        <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>{{ loadError }}</span>
      </div>

      <!-- Claude Global Settings -->
      <form
        v-else-if="pluginId === 'claude'"
        class="space-y-3.5"
        @submit.prevent="handleSave"
      >
        <label class="block space-y-1">
          <span class="font-medium text-ink">API Base URL</span>
          <Input
            v-model="claudeBaseUrl"
            size="sm"
            mono
            placeholder="https://api.anthropic.com"
          />
        </label>

        <label class="block space-y-1">
          <span class="font-medium text-ink">模型名称</span>
          <Input
            v-model="claudeModel"
            size="sm"
            mono
            placeholder="claude-sonnet-4-20250514"
          />
        </label>

        <div class="space-y-1.5 rounded-md border border-border bg-card p-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="inline-flex items-center gap-1 font-medium text-ink">
              <KeyRound class="h-3.5 w-3.5 text-ink-muted" />
              API Key
            </span>
            <Badge
              v-if="settings?.secretsMasked?.apiKey && !clearClaudeApiKey"
              variant="secondary"
              size="xs"
              mono
            >
              已保存 {{ settings.secretsMasked.apiKey }}
            </Badge>
            <Badge v-else-if="clearClaudeApiKey" variant="warn" size="xs">
              保存后清除
            </Badge>
          </div>
          <Input
            v-model="claudeApiKey"
            type="password"
            size="sm"
            mono
            :disabled="clearClaudeApiKey"
            :placeholder="
              settings?.secretsMasked?.apiKey
                ? '留空保持原密钥不变，输入新值将覆盖'
                : '输入上游 API Key'
            "
          />
          <button
            v-if="settings?.secretsMasked?.apiKey"
            type="button"
            class="inline-flex cursor-pointer items-center gap-1 text-[11px] text-ink-muted hover:text-status-danger"
            @click="clearClaudeApiKey = !clearClaudeApiKey"
          >
            <Trash2 class="h-3 w-3" />
            <span>{{ clearClaudeApiKey ? '撤销清除' : '清除已保存密钥' }}</span>
          </button>
        </div>

        <p v-if="saveError" class="text-xs text-status-danger">{{ saveError }}</p>

        <div class="flex items-center justify-between gap-2 border-t border-border pt-3">
          <span v-if="settings?.updatedAt" class="font-mono-num text-[11px] text-ink-muted">
            上次更新 {{ formatTimeShort(settings.updatedAt) }}
          </span>
          <span v-else class="text-[11px] text-ink-faint">尚未保存配置</span>

          <Button type="submit" size="sm" :disabled="saving">
            <RefreshCw v-if="saving" class="h-3.5 w-3.5 animate-spin" />
            <Save v-else class="h-3.5 w-3.5" />
            <span>{{ saving ? '保存中…' : '保存配置' }}</span>
          </Button>
        </div>
      </form>

      <!-- Domains Global Settings -->
      <form
        v-else-if="pluginId === 'domains'"
        class="space-y-3.5"
        @submit.prevent="handleSave"
      >
        <div class="rounded-md border border-border bg-muted/30 px-2.5 py-2 text-[11px] text-ink-2">
          预留配置底座，后续接入域名商插件后自动读取同步到期日与 DNS。
        </div>

        <label class="block space-y-1">
          <span class="font-medium text-ink">默认域名商标识</span>
          <select
            v-model="domainsProvider"
            aria-label="默认域名商标识"
            class="h-8 w-full rounded-md border border-border bg-card px-2.5 text-xs text-foreground focus:border-ring focus:outline-none"
          >
            <option value="cloudflare">Cloudflare</option>
            <option value="aliyun">阿里云</option>
            <option value="mixed">混合（Cloudflare + 阿里云）</option>
          </select>
        </label>

        <!-- Cloudflare API Token -->
        <div class="space-y-1.5 rounded-md border border-border bg-card p-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="font-medium text-ink">Cloudflare API Token</span>
            <Badge
              v-if="settings?.secretsMasked?.cloudflareApiToken && !clearCfApiToken"
              variant="secondary"
              size="xs"
              mono
            >
              已保存 {{ settings.secretsMasked.cloudflareApiToken }}
            </Badge>
            <Badge v-else-if="clearCfApiToken" variant="warn" size="xs">保存后清除</Badge>
          </div>
          <Input
            v-model="cfApiToken"
            type="password"
            size="sm"
            mono
            :disabled="clearCfApiToken"
            :placeholder="
              settings?.secretsMasked?.cloudflareApiToken
                ? '留空保持原 Token 不变'
                : '输入 Cloudflare Zone/DNS 只读 Token'
            "
          />
          <button
            v-if="settings?.secretsMasked?.cloudflareApiToken"
            type="button"
            class="inline-flex cursor-pointer items-center gap-1 text-[11px] text-ink-muted hover:text-status-danger"
            @click="clearCfApiToken = !clearCfApiToken"
          >
            <Trash2 class="h-3 w-3" />
            <span>{{ clearCfApiToken ? '撤销清除' : '清除已保存 Token' }}</span>
          </button>
        </div>

        <!-- Aliyun AccessKey ID / Secret -->
        <div class="space-y-2.5 rounded-md border border-border bg-card p-3">
          <div class="font-medium text-ink">阿里云域名 / DNS 凭据</div>

          <div class="space-y-1">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class="text-[11px] text-ink-muted">AccessKey ID</span>
              <Badge
                v-if="settings?.secretsMasked?.aliyunAccessKeyId && !clearAliyunAkId"
                variant="secondary"
                size="xs"
                mono
              >
                已保存 {{ settings.secretsMasked.aliyunAccessKeyId }}
              </Badge>
              <Badge v-else-if="clearAliyunAkId" variant="warn" size="xs">保存后清除</Badge>
            </div>
            <Input
              v-model="aliyunAkId"
              type="password"
              size="sm"
              mono
              :disabled="clearAliyunAkId"
              :placeholder="
                settings?.secretsMasked?.aliyunAccessKeyId
                  ? '留空保持不变'
                  : '输入阿里云 AccessKey ID'
              "
            />
            <button
              v-if="settings?.secretsMasked?.aliyunAccessKeyId"
              type="button"
              class="inline-flex cursor-pointer items-center gap-1 text-[11px] text-ink-muted hover:text-status-danger"
              @click="clearAliyunAkId = !clearAliyunAkId"
            >
              <Trash2 class="h-3 w-3" />
              <span>{{ clearAliyunAkId ? '撤销清除' : '清除已保存 AccessKey ID' }}</span>
            </button>
          </div>

          <div class="space-y-1">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class="text-[11px] text-ink-muted">AccessKey Secret</span>
              <Badge
                v-if="settings?.secretsMasked?.aliyunAccessKeySecret && !clearAliyunAkSecret"
                variant="secondary"
                size="xs"
                mono
              >
                已保存 {{ settings.secretsMasked.aliyunAccessKeySecret }}
              </Badge>
              <Badge v-else-if="clearAliyunAkSecret" variant="warn" size="xs">保存后清除</Badge>
            </div>
            <Input
              v-model="aliyunAkSecret"
              type="password"
              size="sm"
              mono
              :disabled="clearAliyunAkSecret"
              :placeholder="
                settings?.secretsMasked?.aliyunAccessKeySecret
                  ? '留空保持不变'
                  : '输入阿里云 AccessKey Secret'
              "
            />
            <button
              v-if="settings?.secretsMasked?.aliyunAccessKeySecret"
              type="button"
              class="inline-flex cursor-pointer items-center gap-1 text-[11px] text-ink-muted hover:text-status-danger"
              @click="clearAliyunAkSecret = !clearAliyunAkSecret"
            >
              <Trash2 class="h-3 w-3" />
              <span>{{ clearAliyunAkSecret ? '撤销清除' : '清除已保存 Secret' }}</span>
            </button>
          </div>
        </div>

        <p v-if="saveError" class="text-xs text-status-danger">{{ saveError }}</p>

        <div class="flex items-center justify-between gap-2 border-t border-border pt-3">
          <span v-if="settings?.updatedAt" class="font-mono-num text-[11px] text-ink-muted">
            上次更新 {{ formatTimeShort(settings.updatedAt) }}
          </span>
          <span v-else class="text-[11px] text-ink-faint">尚未保存配置</span>

          <Button type="submit" size="sm" :disabled="saving">
            <RefreshCw v-if="saving" class="h-3.5 w-3.5 animate-spin" />
            <Save v-else class="h-3.5 w-3.5" />
            <span>{{ saving ? '保存中…' : '保存配置' }}</span>
          </Button>
        </div>
      </form>
    </div>
  </Sheet>
</template>
