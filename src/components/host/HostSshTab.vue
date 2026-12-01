<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { KeyRound, Plus, ShieldCheck, ShieldOff, X } from 'lucide-vue-next'
import type { ServerNode, SshKey, SshPolicy } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button, Input } from '@/components/ui'
import { focusFrameClass, formatDateShort, formatTimeShort } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  sshPolicy: SshPolicy
  sshKeys: SshKey[]
  focusId: string | null
}>()

const opsStore = useOpsStore()

type KeyFilter = 'all' | 'active' | 'revoked'
const keyFilter = ref<KeyFilter>('all')
const showAddForm = ref(false)

const newLabel = ref('')
const newOwner = ref('')
const newKeyType = ref<SshKey['keyType']>('ssh-ed25519')
const newPublicKeyPreview = ref('')
const formError = ref('')

const activeKeysCount = computed(
  () => props.sshKeys.filter((k) => k.status === 'active').length,
)
const revokedKeysCount = computed(
  () => props.sshKeys.filter((k) => k.status === 'revoked').length,
)

const filteredKeys = computed(() => {
  if (keyFilter.value === 'all') return props.sshKeys
  return props.sshKeys.filter((k) => k.status === keyFilter.value)
})

// 若内核确认后公钥列表长度增加，说明新增成功，清空并折叠表单
watch(
  () => props.sshKeys.length,
  (nextLen, prevLen) => {
    if (prevLen !== undefined && nextLen > prevLen) {
      newLabel.value = ''
      newOwner.value = ''
      newKeyType.value = 'ssh-ed25519'
      newPublicKeyPreview.value = ''
      formError.value = ''
      showAddForm.value = false
    }
  },
)

function rootLoginLabel(val: SshPolicy['permitRootLogin']): string {
  if (val === 'no') return '禁止 Root 登录 (no)'
  if (val === 'prohibit-password') return '仅允许密钥 (prohibit-password)'
  return '允许 Root 登录 (yes)'
}

function submitAddKey() {
  const cleanLabel = newLabel.value.trim()
  if (!cleanLabel) {
    formError.value = '请填写公钥名称标识（如 dev-laptop-ed25519）。'
    return
  }
  formError.value = ''
  opsStore.requestAddSshKey(props.host.id, {
    label: cleanLabel,
    owner: newOwner.value.trim() || 'lin-admin',
    keyType: newKeyType.value,
    publicKeyPreview: newPublicKeyPreview.value.trim() || undefined,
  })
}

function requestRevoke(key: SshKey) {
  opsStore.requestRevokeSshKey(props.host.id, key.id)
}
</script>

<template>
  <div class="space-y-4">
    <!-- 1. sshd 登录安全策略基线 -->
    <InkCard :seed="`ssh-policy-${host.id}`" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <ShieldCheck class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">SSH 登录策略与安全基线</h2>
          </div>
          <Badge
            :variant="sshPolicy.fail2banEnabled ? 'ok' : 'warn'"
            size="xs"
            mono
          >
            fail2ban {{ sshPolicy.fail2banEnabled ? `运行中 · 已封禁 ${sshPolicy.bannedCount} IP` : '未启用' }}
          </Badge>
        </div>
      </template>

      <div class="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
        <div class="rounded-[4px] border border-ink-border-subtle bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">SSH 监听端口</div>
          <div class="mt-0.5 font-mono-num text-sm font-semibold text-ink">
            {{ sshPolicy.port }}
          </div>
        </div>

        <div class="rounded-[4px] border border-ink-border-subtle bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">Root 登录</div>
          <div class="mt-1">
            <Badge
              :variant="sshPolicy.permitRootLogin === 'no' ? 'ok' : sshPolicy.permitRootLogin === 'prohibit-password' ? 'warn' : 'danger'"
              size="xs"
            >
              {{ rootLoginLabel(sshPolicy.permitRootLogin) }}
            </Badge>
          </div>
        </div>

        <div class="rounded-[4px] border border-ink-border-subtle bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">密码登录</div>
          <div class="mt-1">
            <Badge :variant="sshPolicy.passwordAuth ? 'danger' : 'ok'" size="xs">
              {{ sshPolicy.passwordAuth ? '已开启 (高风险)' : '已禁用' }}
            </Badge>
          </div>
        </div>

        <div class="rounded-[4px] border border-ink-border-subtle bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">公钥认证</div>
          <div class="mt-1">
            <Badge :variant="sshPolicy.pubkeyAuth ? 'ok' : 'danger'" size="xs">
              {{ sshPolicy.pubkeyAuth ? '已启用' : '未启用' }}
            </Badge>
          </div>
        </div>

        <div class="rounded-[4px] border border-ink-border-subtle bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">最大重试次数</div>
          <div class="mt-0.5 font-mono-num text-sm font-semibold text-ink">
            {{ sshPolicy.maxAuthTries }} 次
          </div>
        </div>

        <div class="rounded-[4px] border border-ink-border-subtle bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">fail2ban 封禁</div>
          <div class="mt-0.5 font-mono-num text-sm font-semibold text-ink">
            {{ sshPolicy.fail2banEnabled ? `${sshPolicy.bannedCount} IP` : '未开启' }}
          </div>
        </div>
      </div>
    </InkCard>

    <!-- 2. 授权公钥管理（列表 + 添加表单） -->
    <InkCard :seed="`ssh-keys-${host.id}`" density="crisp" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-2">
            <div class="flex items-center gap-1.5">
              <KeyRound class="h-4 w-4 text-marker" />
              <h2 class="font-hand text-[14.5px] font-semibold text-ink">授权公钥列表</h2>
              <Badge variant="secondary" size="xs" mono>
                {{ activeKeysCount }} 生效 / {{ sshKeys.length }} 总计
              </Badge>
            </div>

            <div class="flex items-center gap-1">
              <Button
                size="xs"
                :variant="keyFilter === 'all' ? 'default' : 'outline'"
                @click="keyFilter = 'all'"
              >
                全部 ({{ sshKeys.length }})
              </Button>
              <Button
                size="xs"
                :variant="keyFilter === 'active' ? 'default' : 'outline'"
                @click="keyFilter = 'active'"
              >
                生效中 ({{ activeKeysCount }})
              </Button>
              <Button
                size="xs"
                :variant="keyFilter === 'revoked' ? 'default' : 'outline'"
                @click="keyFilter = 'revoked'"
              >
                已吊销 ({{ revokedKeysCount }})
              </Button>
            </div>
          </div>

          <Button
            size="xs"
            :variant="showAddForm ? 'outline' : 'default'"
            @click="showAddForm = !showAddForm"
          >
            <X v-if="showAddForm" class="h-3 w-3" />
            <Plus v-else class="h-3 w-3" />
            {{ showAddForm ? '收起表单' : '添加新公钥' }}
          </Button>
        </div>
      </template>

      <!-- 添加新公钥交互表单 -->
      <form
        v-if="showAddForm"
        class="mb-3 space-y-2.5 rounded-[var(--ll-radius)] border border-[var(--ll-marker-border)] bg-paper p-3"
        @submit.prevent="submitAddKey"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-semibold text-ink">
            向 {{ host.id }} 追加 SSH 授权公钥（将走内核高危确认并写入审计）
          </span>
        </div>

        <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
          <label class="space-y-1 text-[11px] text-ink-muted">
            <span>公钥名称标识 <span class="text-status-danger">*</span></span>
            <Input
              v-model="newLabel"
              size="sm"
              mono
              placeholder="如 ops-mbp-2026"
            />
          </label>

          <label class="space-y-1 text-[11px] text-ink-muted">
            <span>归属人 / 用途</span>
            <Input
              v-model="newOwner"
              size="sm"
              placeholder="如 林深 (运维值班)"
            />
          </label>

          <label class="space-y-1 text-[11px] text-ink-muted">
            <span>密钥算法类型</span>
            <select
              v-model="newKeyType"
              class="h-7 w-full rounded-[var(--ll-radius)] border border-[var(--ll-border)] bg-surface px-2 font-mono-num text-xs text-ink focus:border-[var(--ll-marker)] focus:outline-none focus:ring-2 focus:ring-[var(--ll-marker-soft)]"
            >
              <option value="ssh-ed25519">ssh-ed25519 (推荐)</option>
              <option value="ecdsa-sha2-nistp256">ecdsa-sha2-nistp256</option>
              <option value="ssh-rsa">ssh-rsa</option>
            </select>
          </label>
        </div>

        <label class="block space-y-1 text-[11px] text-ink-muted">
          <span>公钥文本片段（可选，用于生成 SHA256 指纹）</span>
          <textarea
            v-model="newPublicKeyPreview"
            rows="2"
            placeholder="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI... user@host"
            class="w-full rounded-[var(--ll-radius)] border border-[var(--ll-border)] bg-surface px-2.5 py-1.5 font-mono-num text-xs text-ink placeholder:text-ink-faint focus:border-[var(--ll-marker)] focus:outline-none focus:ring-2 focus:ring-[var(--ll-marker-soft)]"
          />
        </label>

        <p v-if="formError" class="text-xs text-status-danger">
          {{ formError }}
        </p>

        <div class="flex flex-wrap items-center justify-end gap-2">
          <Button
            type="button"
            size="xs"
            variant="ghost"
            @click="showAddForm = false"
          >
            取消
          </Button>
          <Button type="submit" size="xs">
            提交内核确认并写入
          </Button>
        </div>
      </form>

      <!-- 公钥清单 -->
      <div v-if="filteredKeys.length === 0" class="py-2 text-xs text-ink-muted">
        当前筛选条件下暂无授权公钥。
      </div>

      <div v-else class="space-y-2">
        <div
          v-for="key in filteredKeys"
          :key="key.id"
          :data-focus-id="key.id"
          class="flex flex-wrap items-center justify-between gap-2 rounded-[var(--ll-radius)] border border-ink-border-subtle bg-paper px-3 py-2 text-xs"
          :class="[
            key.status === 'revoked' ? 'opacity-65' : '',
            focusFrameClass(focusId === key.id),
          ]"
        >
          <div class="min-w-0 flex-1 space-y-1">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="font-mono-num font-semibold text-ink">{{ key.label }}</span>
              <Badge variant="outline" size="xs" mono>
                {{ key.keyType }}
              </Badge>
              <InkBadge
                :status="key.status === 'active' ? 'ok' : 'muted'"
                :label="key.status === 'active' ? '生效中' : '已吊销'"
                size="xs"
              />
              <span class="text-[11px] text-ink-2">归属：{{ key.owner }}</span>
            </div>

            <div class="flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono-num text-[11px] text-ink-muted">
              <span class="truncate max-w-full sm:max-w-[360px]" :title="key.fingerprint">
                {{ key.fingerprint }}
              </span>
              <span>添加于 {{ formatDateShort(key.addedAt) }}</span>
              <span>
                最近登录 {{ key.lastUsedAt ? formatTimeShort(key.lastUsedAt) : '从未使用' }}
              </span>
            </div>
          </div>

          <div class="shrink-0">
            <Button
              v-if="key.status === 'active'"
              size="xs"
              variant="destructive-outline"
              @click="requestRevoke(key)"
            >
              <ShieldOff class="h-3 w-3" />
              吊销公钥
            </Button>
            <span v-else class="text-[11px] text-ink-faint">已吊销</span>
          </div>
        </div>
      </div>
    </InkCard>
  </div>
</template>
