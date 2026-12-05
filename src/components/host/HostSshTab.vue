<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { KeyRound, ShieldCheck, Terminal } from 'lucide-vue-next'
import type { CollectorState, ServerNode, SshKey, SshPolicy } from '@/types/domain'
import { usePluginStore } from '@/stores/plugins'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import CollectorStatusNotice from './CollectorStatusNotice.vue'
import { focusFrameClass, formatDateShort, formatFullLocalTime, formatTimeShort } from './hostFormat'

const props = defineProps<{
  host: ServerNode
  sshPolicy: SshPolicy
  sshKeys: SshKey[]
  collectorState?: CollectorState
  focusId: string | null
}>()

const router = useRouter()
const pluginStore = usePluginStore()
const webSshEnabled = computed(() => pluginStore.isEnabled('web-ssh'))

function openWebTerminal() {
  router.push({
    path: `/hosts/${props.host.id}`,
    query: { tab: 'terminal' },
  })
}

const isCollectorDegraded = computed(
  () => Boolean(props.collectorState && props.collectorState.status !== 'ok'),
)

type KeyFilter = 'all' | 'active' | 'revoked'
const keyFilter = ref<KeyFilter>('all')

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

function rootLoginLabel(val: SshPolicy['permitRootLogin']): string {
  if (val === 'no') return '禁止 Root 登录 (no)'
  if (val === 'prohibit-password') return '仅允许密钥 (prohibit-password)'
  if (val === 'yes') return '允许 Root 登录 (yes)'
  return '缺测'
}

const isPolicyUnavailable = computed(
  () => props.sshPolicy.port <= 0 && props.sshPolicy.permitRootLogin === 'unknown',
)
</script>

<template>
  <div class="space-y-4">
    <CollectorStatusNotice
      v-if="isCollectorDegraded"
      :state="collectorState"
      label="SSH 安全基线与授权公钥"
    />

    <!-- 1. sshd 登录安全策略基线 -->
    <InkCard :seed="`ssh-policy-${host.id}`" padding="sm">
      <template #header>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5">
            <ShieldCheck class="h-4 w-4 text-marker" />
            <h2 class="font-hand text-[14.5px] font-semibold text-ink">SSH 登录策略与安全基线</h2>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <Badge
              :variant="sshPolicy.fail2banEnabled ? 'ok' : 'warn'"
              size="xs"
              mono
            >
              fail2ban {{ sshPolicy.fail2banEnabled ? `运行中 · 已封禁 ${sshPolicy.bannedCount} IP` : '未启用' }}
            </Badge>
            <Button
              v-if="webSshEnabled"
              size="xs"
              variant="outline"
              @click="openWebTerminal"
            >
              <Terminal class="h-3 w-3" />
              <span>打开 SSH 终端</span>
            </Button>
          </div>
        </div>
      </template>

      <div class="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
        <div class="rounded-md border border-border/70 bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">SSH 监听端口</div>
          <div class="mt-0.5 font-mono-num text-sm font-semibold text-ink">
            {{ sshPolicy.port > 0 ? sshPolicy.port : '缺测' }}
          </div>
        </div>

        <div class="rounded-md border border-border/70 bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">Root 登录</div>
          <div class="mt-1">
            <Badge
              :variant="
                sshPolicy.permitRootLogin === 'no'
                  ? 'ok'
                  : sshPolicy.permitRootLogin === 'prohibit-password'
                    ? 'warn'
                    : sshPolicy.permitRootLogin === 'yes'
                      ? 'danger'
                      : 'muted'
              "
              size="xs"
              class="max-w-full h-auto min-h-5 py-0.5 whitespace-normal text-left leading-tight"
            >
              {{ rootLoginLabel(sshPolicy.permitRootLogin) }}
            </Badge>
          </div>
        </div>

        <div class="rounded-md border border-border/70 bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">密码登录</div>
          <div class="mt-1">
            <Badge
              :variant="isPolicyUnavailable ? 'muted' : sshPolicy.passwordAuth ? 'danger' : 'ok'"
              size="xs"
            >
              {{ isPolicyUnavailable ? '缺测' : sshPolicy.passwordAuth ? '已开启 (高风险)' : '已禁用' }}
            </Badge>
          </div>
        </div>

        <div class="rounded-md border border-border/70 bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">公钥认证</div>
          <div class="mt-1">
            <Badge
              :variant="isPolicyUnavailable ? 'muted' : sshPolicy.pubkeyAuth ? 'ok' : 'danger'"
              size="xs"
            >
              {{ isPolicyUnavailable ? '缺测' : sshPolicy.pubkeyAuth ? '已启用' : '未启用' }}
            </Badge>
          </div>
        </div>

        <div class="rounded-md border border-border/70 bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">最大重试次数</div>
          <div class="mt-0.5 font-mono-num text-sm font-semibold text-ink">
            {{ sshPolicy.maxAuthTries > 0 ? `${sshPolicy.maxAuthTries} 次` : '缺测' }}
          </div>
        </div>

        <div class="rounded-md border border-border/70 bg-paper px-2.5 py-1.5">
          <div class="text-[11px] text-ink-muted">fail2ban 封禁</div>
          <div class="mt-0.5 font-mono-num text-sm font-semibold text-ink">
            {{ sshPolicy.fail2banEnabled ? `${sshPolicy.bannedCount} IP` : '未开启' }}
          </div>
        </div>
      </div>
    </InkCard>

    <!-- 2. 授权公钥审计清单（只读视图） -->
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

            <div v-if="revokedKeysCount > 0" class="flex items-center gap-1">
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

          <Badge variant="secondary" size="xs">只读</Badge>
        </div>
      </template>

      <!-- 公钥清单 -->
      <div v-if="filteredKeys.length === 0" class="py-2 text-xs text-ink-muted">
        {{
          isCollectorDegraded && sshKeys.length === 0
            ? '授权公钥当前缺测（探针采集受限，详见上方提示）。'
            : '当前筛选条件下暂无授权公钥。'
        }}
      </div>

      <div v-else class="overflow-x-auto">
        <table class="w-full min-w-[600px] border-collapse text-left text-xs">
          <thead>
            <tr class="border-b border-border bg-muted/50 text-xs font-medium text-muted-foreground">
              <th class="py-1.5 pl-2 pr-3 font-medium">标识 / 归属</th>
              <th class="py-1.5 px-3 font-medium">算法</th>
              <th class="py-1.5 px-3 font-medium">指纹</th>
              <th class="py-1.5 px-3 font-medium">添加日期</th>
              <th class="py-1.5 px-3 font-medium">最近登录</th>
              <th class="py-1.5 pl-3 pr-2 text-right font-medium">状态</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border">
            <tr
              v-for="key in filteredKeys"
              :key="key.id"
              :data-focus-id="key.id"
              class="transition-colors hover:bg-surface-hover"
              :class="[
                key.status === 'revoked' ? 'opacity-65' : '',
                focusFrameClass(focusId === key.id),
              ]"
            >
              <td class="py-2 pr-3">
                <div class="font-mono-num font-semibold text-ink">{{ key.label || '—' }}</div>
                <div v-if="key.owner" class="text-[11px] text-ink-muted">{{ key.owner }}</div>
              </td>
              <td class="whitespace-nowrap py-2 px-3">
                <Badge variant="outline" size="xs" mono>
                  {{ key.keyType }}
                </Badge>
              </td>
              <td class="py-2 px-3">
                <span
                  class="block max-w-[260px] truncate font-mono-num text-[11px] text-ink-2"
                  :title="key.fingerprint"
                >
                  {{ key.fingerprint }}
                </span>
              </td>
              <td
                class="whitespace-nowrap py-2 px-3 font-mono-num text-[11px] text-ink-muted"
                :title="key.addedAt ? formatFullLocalTime(key.addedAt) : undefined"
              >
                {{ key.addedAt ? formatDateShort(key.addedAt) : '—' }}
              </td>
              <td
                class="whitespace-nowrap py-2 px-3 font-mono-num text-[11px] text-ink-muted"
                :title="key.lastUsedAt ? formatFullLocalTime(key.lastUsedAt) : undefined"
              >
                {{ key.lastUsedAt ? formatTimeShort(key.lastUsedAt) : '—' }}
              </td>
              <td class="whitespace-nowrap py-2 pl-3 text-right">
                <InkBadge
                  :status="key.status === 'active' ? 'ok' : 'muted'"
                  :label="key.status === 'active' ? '生效中' : '已吊销'"
                  size="xs"
                />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </InkCard>
  </div>
</template>
