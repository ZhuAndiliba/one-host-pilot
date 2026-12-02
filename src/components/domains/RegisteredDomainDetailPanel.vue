<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import {
  AlertTriangle,
  ArrowUpRight,
  CalendarClock,
  Globe,
  MessageSquareText,
  Server,
  ShieldAlert,
  ShieldCheck,
} from 'lucide-vue-next'
import { InkBadge, InkCard, InkDivider } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import { useClaudeStore } from '@/stores/claude'
import { useOpsStore } from '@/stores/ops'
import { usePluginStore } from '@/stores/plugins'
import type { RegisteredDomain } from '@/types/domain'
import {
  formatHttpSummary,
  formatTlsDaysLeft,
  getEndpointHealthMeta,
  getRegisteredDomainMeta,
  hasKnownDomainExpiry,
  isDomainExpiringSoon,
  PENDING_REGISTRAR_HINT,
} from './domainFormat'

const props = defineProps<{
  domain: RegisteredDomain
  outsideFilter?: boolean
}>()

const emit = defineEmits<{
  'select-endpoint': [endpointId: string]
}>()

const route = useRoute()
const opsStore = useOpsStore()
const pluginStore = usePluginStore()
const claudeStore = useClaudeStore()

const childEndpoints = computed(() => opsStore.getEndpointsByDomain(props.domain.id))
const claudeEnabled = computed(() => pluginStore.isEnabled('claude'))
const domainMeta = computed(() => getRegisteredDomainMeta(props.domain))
const hasExpiry = computed(() => hasKnownDomainExpiry(props.domain))
const isExpiringUrgent = computed(() => isDomainExpiringSoon(props.domain))

function openClaudeForDomain() {
  claudeStore.openWithScope({
    type: 'domain',
    targetId: props.domain.id,
    label: `注册域：${props.domain.domain}`,
    sublabel: hasExpiry.value
      ? `${props.domain.registrar || '未接入域名商'} · 剩余 ${props.domain.daysUntilExpiry} 天`
      : `${props.domain.registrar || '待接入域名商插件'} · 下属 ${childEndpoints.value.length} 个入口`,
    routePath: route.fullPath,
  })
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <!-- 不在左侧筛选结果内的提示 -->
    <div
      v-if="outsideFilter"
      class="flex items-center gap-1.5 rounded-[5px] border border-dashed border-[var(--ll-border-strong)] bg-paper-2/70 px-2.5 py-1.5 text-[11px] text-ink-muted"
    >
      <ShieldAlert class="h-3.5 w-3.5 shrink-0 text-status-warn" />
      <span>当前注册域不在左侧筛选结果中（已保留你的筛选条件未重置）。</span>
    </div>

    <!-- 顶栏：注册域名 + 状态 + Claude -->
    <div class="flex items-start justify-between gap-2">
      <div class="min-w-0">
        <div class="flex flex-wrap items-center gap-1.5">
          <Globe class="h-4 w-4 shrink-0 text-marker" />
          <h2 class="font-mono-num truncate text-[15px] font-semibold text-ink">
            {{ domain.domain }}
          </h2>
          <InkBadge :status="domainMeta.badgeStatus" :label="domainMeta.label" size="xs" />
        </div>
        <p class="mt-1 text-xs text-ink-muted">
          注册商：{{ domain.registrar || '待接入域名商插件' }} · 下属 {{ childEndpoints.length }} 个主机名入口
        </p>
      </div>

      <Button
        v-if="claudeEnabled"
        variant="outline"
        size="xs"
        class="shrink-0"
        @click="openClaudeForDomain"
      >
        <MessageSquareText class="h-3.5 w-3.5 text-marker" />
        <span>Claude 排查</span>
      </Button>
    </div>

    <!-- 临期与手动续费强提醒 -->
    <div
      v-if="isExpiringUrgent"
      class="ll-ink-shadow-sm flex items-start gap-2 rounded-[5px] border-[1.5px] border-l-[3.5px] border-[var(--ll-danger-border)] border-l-[var(--ll-danger-bar)] bg-status-danger-bg px-2.5 py-2 text-xs leading-relaxed text-ink"
    >
      <AlertTriangle class="mt-0.5 h-3.5 w-3.5 shrink-0 text-status-danger" />
      <div>
        <span class="font-hand text-[13px] font-semibold text-status-danger">
          域名即将于 <span class="font-mono-num">{{ domain.expiresAt }}</span> 到期（仅剩 <span class="font-mono-num">{{ domain.daysUntilExpiry }}</span> 天）
        </span>
        <span v-if="!domain.autoRenew">
          ，且当前为<strong>手动续费</strong>，请尽快登录 {{ domain.registrar }} 完成续费以避免下属解析中断。
        </span>
        <span v-else>，已开启自动续费，建议核对绑卡与账单余额。</span>
      </div>
    </div>

    <!-- 注册生命周期信息卡 -->
    <InkDivider :seed="`dom-div-meta-${domain.id}`" label="注册信息与续费周期" />

    <InkCard :seed="`dom-meta-card-${domain.id}`" :status="domainMeta.cardStatus" padding="sm">
      <div class="flex flex-col gap-2.5">
        <div class="grid grid-cols-2 gap-2">
          <div class="rounded-[4px] bg-paper-2/60 px-2.5 py-1.5">
            <div class="text-[10px] text-ink-muted">注册商</div>
            <div class="mt-0.5 text-xs font-medium text-ink">
              {{ domain.registrar || '未接入域名商插件' }}
            </div>
          </div>

          <div class="rounded-[4px] bg-paper-2/60 px-2.5 py-1.5">
            <div class="text-[10px] text-ink-muted">续费方式</div>
            <div class="mt-0.5 flex flex-wrap items-center gap-1.5">
              <template v-if="hasExpiry">
                <Badge :variant="domain.autoRenew ? 'ok' : 'danger'" size="xs">
                  {{ domain.autoRenew ? '自动续费' : '手动续费' }}
                </Badge>
                <Badge :variant="domain.dnssec ? 'outline' : 'secondary'" size="xs">
                  <ShieldCheck v-if="domain.dnssec" class="h-3 w-3 text-status-ok" />
                  DNSSEC {{ domain.dnssec ? '已启' : '未启' }}
                </Badge>
              </template>
              <span v-else class="text-[11px] text-ink-muted">待同步</span>
            </div>
          </div>

          <div class="rounded-[4px] bg-paper-2/60 px-2.5 py-1.5">
            <div class="text-[10px] text-ink-muted">注册日期</div>
            <div class="font-mono-num mt-0.5 text-xs font-medium text-ink">
              {{ domain.registeredAt || '—' }}
            </div>
          </div>

          <div class="rounded-[4px] bg-paper-2/60 px-2.5 py-1.5">
            <div class="flex items-center gap-1 text-[10px] text-ink-muted">
              <CalendarClock class="h-3 w-3" />
              <span>到期时间</span>
            </div>
            <div v-if="hasExpiry" class="mt-0.5 flex items-baseline gap-1.5">
              <span
                class="font-mono-num text-xs font-semibold"
                :class="isExpiringUrgent ? 'text-status-danger' : 'text-ink'"
              >
                {{ domain.expiresAt }}
              </span>
              <span
                class="font-mono-num text-[11px]"
                :class="isExpiringUrgent ? 'font-semibold text-status-danger' : 'text-ink-muted'"
              >
                (剩 {{ domain.daysUntilExpiry }} 天)
              </span>
            </div>
            <div v-else class="mt-0.5 text-[11px] leading-snug text-ink-muted">
              {{ PENDING_REGISTRAR_HINT }}
            </div>
          </div>
        </div>

        <!-- 权威 NS 列表 -->
        <div class="border-t border-ink-border-subtle pt-2">
          <div class="mb-1 text-[11px] font-medium text-ink-muted">权威名称服务器 (NS)</div>
          <div v-if="domain.nameservers.length > 0" class="flex flex-wrap gap-1.5">
            <span
              v-for="ns in domain.nameservers"
              :key="ns"
              class="font-mono-num inline-flex items-center gap-1 rounded-[4px] border border-ink-border-subtle bg-paper/80 px-2 py-0.5 text-[11px] text-ink-2"
            >
              <Server class="h-3 w-3 text-ink-faint" />
              {{ ns }}
            </span>
          </div>
          <p v-else class="text-[11px] text-ink-faint">待接入域名商插件后自动同步权威 NS 记录</p>
        </div>

        <p v-if="domain.ownerNote" class="border-t border-ink-border-subtle pt-2 text-xs leading-relaxed text-ink-2">
          <span class="font-medium text-ink">备注：</span>{{ domain.ownerNote }}
        </p>
      </div>
    </InkCard>

    <!-- 下属主机名入口清单 -->
    <InkDivider :seed="`dom-div-eps-${domain.id}`" :label="`下属主机名入口（${childEndpoints.length}）`" />

    <p class="text-[11px] leading-relaxed text-ink-muted">
      注册域负责管理注册商与续费周期，下属主机名入口独立追踪 DNS 单点观测、TLS 证书与 HTTP 可用性。点击任一项可切换至「主机名入口」页签查看详情。
    </p>

    <div v-if="childEndpoints.length > 0" class="flex flex-col gap-2">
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
            <div class="font-mono-num mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-ink-muted">
              <span>DNS {{ ep.dnsMatch ? '匹配' : '偏差' }}</span>
              <span>·</span>
              <span>TLS {{ formatTlsDaysLeft(ep.tlsDaysLeft) }}</span>
              <span>·</span>
              <span
                :class="
                  ep.httpStatus === null
                    ? 'text-ink-faint'
                    : ep.httpStatus >= 500
                      ? 'font-medium text-status-danger'
                      : 'text-ink-2'
                "
              >
                {{ formatHttpSummary(ep) }}
              </span>
            </div>
          </div>

          <Button
            variant="ghost"
            size="xs"
            class="shrink-0"
            @click.stop="emit('select-endpoint', ep.id)"
          >
            <span>切换查看</span>
            <ArrowUpRight class="h-3 w-3" />
          </Button>
        </div>
      </InkCard>
    </div>

    <p v-else class="rounded-[5px] border border-dashed border-ink-border p-3 text-center text-xs text-ink-muted">
      该注册域下暂无已纳管的主机名入口。
    </p>
  </div>
</template>
