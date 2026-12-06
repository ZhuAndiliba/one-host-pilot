<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, useId, watch } from 'vue'
import { Settings2 } from 'lucide-vue-next'
import { Button, Input, Select, Sheet } from '@/components/ui'
import { ohpApi } from '@/lib/api'
import { ApiError } from '@/lib/http'
import {
  ONE_PANEL_ID,
  ONE_PANEL_API_VERSIONS,
  isOnePanelAPIVersion,
  isOnePanelConfigured,
  normalizePanelUrl,
  onePanelApi,
  onePanelErrorMessage,
  readOnePanelBinding,
  type OnePanelBinding,
  type OnePanelConnectionResult,
} from './api'

const props = defineProps<{ hostId: string; binding: OnePanelBinding }>()
const emit = defineEmits<{ saved: [binding: OnePanelBinding] }>()
const formId = useId()
const versions = ONE_PANEL_API_VERSIONS.map((version) => ({ value: version, label: `API ${version}` }))

const open = shallowRef(false)
const panelUrl = shallowRef(props.binding.panelUrl)
const apiVersion = shallowRef<string>(props.binding.apiVersion)
const keyId = shallowRef(props.binding.keyId)
const apiKey = shallowRef('')
const saving = shallowRef(false)
const attemptedSave = shallowRef(false)
const saveError = shallowRef('')
const saveNotice = shallowRef('')
const testing = shallowRef(false)
const testResult = shallowRef<OnePanelConnectionResult | null>(null)
const testError = shallowRef('')

const normalizedUrl = computed(() => normalizePanelUrl(panelUrl.value))
const isV2 = computed(() => apiVersion.value === 'v2')
const configured = computed(() => isOnePanelConfigured(props.binding))
const addressChanged = computed(() => props.binding.hasKey && normalizedUrl.value !== props.binding.panelUrl)
const keyRequired = computed(() => !props.binding.hasKey || addressChanged.value)
const dirty = computed(() =>
  (normalizedUrl.value ?? panelUrl.value.trim()) !== props.binding.panelUrl ||
  apiVersion.value !== props.binding.apiVersion ||
  (isV2.value ? keyId.value.trim() : '') !== props.binding.keyId ||
  Boolean(apiKey.value.trim()),
)
const urlInvalid = computed(() => attemptedSave.value && !normalizedUrl.value)
const versionInvalid = computed(() => attemptedSave.value && !isOnePanelAPIVersion(apiVersion.value))
const apiKeyInvalid = computed(() => attemptedSave.value && keyRequired.value && !apiKey.value.trim())
const keyIdValid = computed(() => !isV2.value || /^[\x21-\x7e]{0,128}$/.test(keyId.value.trim()))

let testController: AbortController | null = null
let disposed = false

function applyDraft(binding: OnePanelBinding) {
  panelUrl.value = binding.panelUrl
  apiVersion.value = binding.apiVersion
  keyId.value = binding.keyId
  apiKey.value = ''
  attemptedSave.value = false
  testResult.value = null
  testError.value = ''
}

function setOpen(next: boolean) {
  if (!next && saving.value) return
  open.value = next
}

watch(open, () => {
  testController?.abort()
  testController = null
  testing.value = false
  saveNotice.value = ''
  saveError.value = ''
  applyDraft(props.binding)
})

async function saveSettings() {
  if (saving.value || testing.value || (configured.value && !dirty.value)) return
  const url = normalizedUrl.value
  const version = apiVersion.value
  const key = apiKey.value.trim()
  const id = keyId.value.trim()
  attemptedSave.value = true
  saveNotice.value = ''
  saveError.value = ''
  if (!url || !isOnePanelAPIVersion(version) || !keyIdValid.value || (keyRequired.value && !key)) return

  saving.value = true
  try {
    const result = await ohpApi.savePluginSettings(ONE_PANEL_ID, {
      config: { panelUrl: url, apiVersion: version, ...(version === 'v2' && id ? { keyId: id } : {}) },
      ...(key ? { secrets: { apiKey: key } } : {}),
    }, props.hostId)
    if (disposed) return
    const binding = readOnePanelBinding(result)
    applyDraft(binding)
    emit('saved', binding)
    saveNotice.value = '配置已保存到 OH Pilot，未访问面板。'
  } catch (error) {
    if (disposed) return
    saveError.value = error instanceof ApiError && error.status === 400
      ? '配置未保存。请核对设置；若面板地址已更换，请重新输入对应的 API 密钥。'
      : onePanelErrorMessage(error, '保存配置失败，请稍后重试。')
  } finally {
    if (!disposed) saving.value = false
  }
}

async function testConnection() {
  if (!configured.value || dirty.value || saving.value || testing.value) return
  const pending = new AbortController()
  testController = pending
  testing.value = true
  testResult.value = null
  testError.value = ''
  try {
    const result = await onePanelApi.test(props.hostId, pending.signal)
    if (pending.signal.aborted) return
    if (result?.ok !== true) throw new Error('Invalid connection result')
    testResult.value = result
  } catch (error) {
    if (!pending.signal.aborted) {
      testError.value = onePanelErrorMessage(error, '连接测试失败，请检查面板地址、API 代际、密钥和白名单。')
    }
  } finally {
    if (testController === pending) {
      testing.value = false
      testController = null
    }
  }
}

onBeforeUnmount(() => {
  disposed = true
  testController?.abort()
})
</script>

<template>
  <Sheet
    :open="open"
    size="lg"
    title="1Panel 连接配置"
    description="按主机保存。读取与测试连接不会触发运维操作；写操作需在对应列表单独确认。"
    :prevent-close="saving"
    :show-close="!saving"
    @update:open="setOpen"
  >
    <template #trigger>
      <Button size="xs">
        <Settings2 data-icon="inline-start" class="size-3" aria-hidden="true" />
        连接配置
      </Button>
    </template>

    <form :id="formId" novalidate @submit.prevent="saveSettings">
      <fieldset class="flex min-w-0 flex-col gap-4" :disabled="saving || testing">
        <div class="flex min-w-0 flex-col gap-1.5">
          <label :for="`${formId}-url`" class="text-xs font-medium text-ink">面板地址</label>
          <Input
            :id="`${formId}-url`"
            v-model="panelUrl"
            mono
            inputmode="url"
            autocomplete="off"
            :spellcheck="false"
            placeholder="https://panel.example.com:8443"
            maxlength="512"
            aria-required="true"
            :aria-invalid="urlInvalid || undefined"
            :aria-describedby="`${formId}-url-hint`"
          />
          <p :id="`${formId}-url-hint`" class="text-xs leading-relaxed text-ink-muted">
            只填协议、主机与端口，不填登录安全入口。HTTPS 会校验证书；可使用私网 HTTP。
          </p>
          <p v-if="urlInvalid" class="text-xs text-status-danger" role="alert">请输入有效的 HTTP 或 HTTPS 面板地址。</p>
        </div>
        <div class="flex min-w-0 flex-col gap-1.5" role="group" :aria-labelledby="`${formId}-version`" :aria-describedby="`${formId}-version-hint`">
          <span :id="`${formId}-version`" class="text-xs font-medium text-ink">API 代际</span>
          <Select
            v-model="apiVersion"
            :options="versions"
            placeholder="选择面板提供的 API"
            aria-label="API 代际（必选）"
            :disabled="saving || testing"
          />
          <p :id="`${formId}-version-hint`" class="text-xs leading-relaxed text-ink-muted">
            1Panel 1.x 选 API v1，2.x 选 API v2；无需填写小版本。
          </p>
          <p v-if="versionInvalid" class="text-xs text-status-danger" role="alert">请选择 API v1 或 API v2。</p>
        </div>
        <div class="flex min-w-0 flex-col gap-1.5">
          <label :for="`${formId}-key`" class="text-xs font-medium text-ink">API 密钥</label>
          <Input
            :id="`${formId}-key`"
            v-model="apiKey"
            type="password"
            autocomplete="new-password"
            :placeholder="keyRequired ? '输入 1Panel API 密钥' : '已保存，留空保留现有密钥'"
            :aria-required="keyRequired"
            :aria-invalid="apiKeyInvalid || undefined"
            :aria-describedby="`${formId}-key-hint`"
          />
          <p :id="`${formId}-key-hint`" class="text-xs leading-relaxed" :class="addressChanged ? 'text-status-warn' : 'text-ink-muted'">
            {{ addressChanged ? '面板地址已更改，请重新输入对应的密钥。' : '请在 1Panel 启用 API，并将 OH Pilot 控制面的出口 IP 加入 API 白名单。' }}
          </p>
          <p v-if="apiKeyInvalid" class="text-xs text-status-danger" role="alert">保存前需输入 API 密钥。</p>
        </div>
        <div v-if="isV2" class="flex min-w-0 flex-col gap-1.5">
          <label :for="`${formId}-key-id`" class="text-xs font-medium text-ink">API Key ID（可选）</label>
          <Input
            :id="`${formId}-key-id`"
            v-model="keyId"
            mono
            autocomplete="off"
            :spellcheck="false"
            placeholder="填面板签发的 Key ID"
            maxlength="128"
            :aria-invalid="(attemptedSave && !keyIdValid) || undefined"
            :aria-describedby="`${formId}-key-id-hint`"
          />
          <p :id="`${formId}-key-id-hint`" class="text-xs leading-relaxed text-ink-muted">
            独立密钥填写对应的 Key ID，使用 HMAC。使用旧式密钥时仍要填写 API 密钥，只将 Key ID 留空。
          </p>
          <p v-if="attemptedSave && !keyIdValid" class="text-xs text-status-danger" role="alert">请填写面板签发的 Key ID，不要包含空格或中文。</p>
        </div>
      </fieldset>
    </form>

    <template #footer>
      <div class="flex flex-col gap-2">
        <div class="flex flex-wrap items-center gap-2">
          <Button type="submit" :form="formId" variant="default" :loading="saving" :disabled="testing || (configured && !dirty)">保存配置</Button>
          <Button :loading="testing" :disabled="!configured || dirty || saving" @click="testConnection">测试连接</Button>
        </div>
        <p v-if="saveError" class="text-xs text-status-danger" role="alert">{{ saveError }}</p>
        <p v-else-if="saveNotice && !dirty" class="text-xs text-status-ok" role="status">{{ saveNotice }}</p>
        <p v-if="testError && !dirty" class="text-xs text-status-danger" role="alert">{{ testError }}</p>
        <p v-else-if="testResult && !dirty" class="text-xs text-status-ok wrap-anywhere" role="status">
          连接成功。系统：{{ testResult.os || '—' }}；平台：{{ testResult.platform || '—' }}。
        </p>
        <p v-else class="text-xs text-ink-muted">{{ dirty || !configured ? '保存后可测试。' : '测试只使用已保存的配置。' }}</p>
      </div>
    </template>
  </Sheet>
</template>
