<script setup lang="ts">
import { computed } from 'vue'
import {
  ArrowUpRight,
  Boxes,
  Container,
  FolderKanban,
  Globe,
  Terminal,
} from 'lucide-vue-next'
import { InkCard } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import { focusFrameClass } from '@/components/host/hostFormat'
import {
  getInstanceStatusMeta,
  getRuntimePillClass,
  getRuntimeProviderMeta,
  getShortImageLabel,
  PORT_PILL_CLASS,
  type HostServiceCardModel,
} from './serviceFormat'

const props = withDefaults(
  defineProps<{
    card: HostServiceCardModel
    selected?: boolean
    focused?: boolean
    seedPrefix?: string
    otherHostNames?: string[]
  }>(),
  {
    selected: false,
    focused: false,
    seedPrefix: 'svc-card',
  },
)

const emit = defineEmits<{
  select: [card: HostServiceCardModel]
  jumpRuntime: [card: HostServiceCardModel]
}>()

const resolvedOtherHosts = computed(() => props.otherHostNames ?? props.card.otherHostNames)

const ENTRY_STATUS_LABELS: Record<string, string> = {
  ok: '正常',
  warn: '异常',
  fail: '不可达',
}

const entryStatusFallback = computed(
  () => ENTRY_STATUS_LABELS[props.card.entryStatus] ?? '未探测',
)

const multiHostTitle = computed(() =>
  resolvedOtherHosts.value.length > 0
    ? `同时部署于：${resolvedOtherHosts.value.join('、')}`
    : `跨 ${props.card.uniqueHostCount} 台主机部署`,
)
</script>

<template>
  <InkCard
    :seed="`${seedPrefix}-${card.key}`"
    :data-focus-id="card.service.id"
    density="crisp"
    padding="none"
    interactive
    :selected="selected"
    :status="card.cardStatus"
    role="button"
    tabindex="0"
    class="flex h-full flex-col [&>div:last-child]:flex [&>div:last-child]:h-full [&>div:last-child]:flex-1 [&>div:last-child]:flex-col"
    :class="focusFrameClass(focused)"
    @click="emit('select', card)"
    @keydown.enter.prevent="emit('select', card)"
    @keydown.space.prevent="emit('select', card)"
  >
    <div class="flex flex-1 flex-col gap-2.5 p-3">
      <!-- Layer 1: Header -->
      <div class="flex items-start justify-between gap-2">
        <div class="min-w-0 flex-1 space-y-1">
          <div class="flex min-w-0 items-center gap-1.5">
            <span
              class="h-2 w-2 shrink-0 rounded-full"
              :class="card.statusDotClass"
            />
            <h3
              class="font-mono-num truncate text-[13.5px] font-semibold text-ink"
              :title="card.service.name"
            >
              {{ card.service.name }}
            </h3>
          </div>

          <div class="flex flex-wrap items-center gap-1">
            <span
              class="font-mono-num inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-medium leading-none"
              :class="getRuntimePillClass(card.runtimeCategory, Boolean(card.poolStats))"
            >
              <FolderKanban v-if="card.runtimeCategory === 'compose'" class="h-2.5 w-2.5 shrink-0" />
              <Boxes v-else-if="card.runtimeCategory === 'bt'" class="h-2.5 w-2.5 shrink-0" />
              <Terminal v-else-if="card.runtimeCategory === 'systemd'" class="h-2.5 w-2.5 shrink-0" />
              <Container v-else class="h-2.5 w-2.5 shrink-0" />
              <span>{{ card.runtimePill }}</span>
            </span>

            <Badge
              v-if="card.uniqueHostCount > 1"
              variant="secondary"
              size="xs"
              mono
              :title="multiHostTitle"
            >
              跨 {{ card.uniqueHostCount }} 机
            </Badge>

            <span
              v-if="card.projectTag"
              class="font-mono-num truncate rounded border border-border/70 bg-muted/30 px-1 py-0.5 text-[10px] leading-none text-ink-faint"
            >
              {{ card.projectTag }}
            </span>

            <Badge v-if="card.abnormalCount > 0" variant="danger" size="xs" mono>
              异常 {{ card.abnormalCount }}
            </Badge>
          </div>
        </div>

        <!-- 对外端口（去重，最多 3 个 + +N） -->
        <div
          v-if="card.ports.length > 0"
          class="flex max-w-[44%] shrink-0 flex-wrap items-center justify-end gap-1"
        >
          <span
            v-for="p in card.ports.slice(0, 3)"
            :key="p"
            :class="PORT_PILL_CLASS"
          >
            :{{ p }}
          </span>
          <span
            v-if="card.ports.length > 3"
            class="font-mono-num text-[10px] text-ink-muted"
          >
            +{{ card.ports.length - 3 }}
          </span>
        </div>
      </div>

      <!-- Layer 2: 对外域名 OR 工作目录（仅真实存在时展示，绝不渲染空灰框） -->
      <div
        v-if="card.entryHost"
        class="flex items-center justify-between gap-2 text-[11px]"
      >
        <div class="flex min-w-0 items-center gap-1.5 text-ink-2">
          <Globe class="h-3 w-3 shrink-0 text-marker" />
          <span class="font-mono-num truncate font-medium text-ink" :title="card.entryHost">
            {{ card.entryHost }}
          </span>
        </div>
        <Badge
          v-if="card.entryProbed"
          :variant="
            card.entryStatus === 'fail'
              ? 'danger'
              : card.entryStatus === 'warn'
                ? 'warn'
                : 'ok'
          "
          size="xs"
          :mono="card.entryHttpCode !== null"
        >
          {{ card.entryHttpCode !== null ? `HTTP ${card.entryHttpCode}` : entryStatusFallback }}
        </Badge>
      </div>
      <div
        v-else-if="card.workdir"
        class="font-mono-num truncate text-[10.5px] text-ink-faint"
        :title="card.workdir"
      >
        {{ card.workdir }}
      </div>

      <!-- Layer 3: Inner Instance Micro-List（flex-1 齐平卡片底边） -->
      <div class="min-h-0 flex-1">
        <div class="space-y-0.5 rounded-md border border-border/60 bg-muted/20 p-1.5">
          <!-- 3A. 工作池副本摘要行 -->
          <div
            v-if="card.poolStats"
            class="flex items-center justify-between gap-2 px-1 py-0.5 text-[11.5px]"
          >
            <div class="flex min-w-0 items-center gap-1.5">
              <span
                class="h-1.5 w-1.5 shrink-0 rounded-full"
                :class="getInstanceStatusMeta(card.firstInst.status).dotClass"
              />
              <span class="font-mono-num font-medium text-ink">
                {{ card.poolStats.poolRunning }}/{{ card.poolStats.poolSize }} 副本运行中
              </span>
            </div>
            <span
              v-if="card.firstInst.version"
              class="font-mono-num max-w-[46%] truncate text-[10.5px] text-ink-muted"
              :title="card.firstInst.version"
            >
              {{ getShortImageLabel(card.firstInst.version) }}
            </span>
          </div>

          <!-- 3B. Compose / 多实例微列表（最多 4 行 + +N 更多） -->
          <template v-else-if="card.hostInstances.length > 1">
            <div
              v-for="inst in card.hostInstances.slice(0, 4)"
              :key="inst.id"
              class="flex items-center justify-between gap-2 px-1 py-0.5 text-[11px]"
            >
              <div class="flex min-w-0 items-center gap-1.5">
                <span
                  class="h-1.5 w-1.5 shrink-0 rounded-full"
                  :class="getInstanceStatusMeta(inst.status).dotClass"
                />
                <span
                  class="font-mono-num truncate font-medium text-ink"
                  :title="inst.targetObjectId"
                >
                  {{ inst.targetObjectId }}
                </span>
              </div>
              <span
                class="font-mono-num shrink-0 text-[10.5px] text-ink-muted"
                :title="inst.version"
              >
                {{
                  inst.port > 0
                    ? `:${inst.port}`
                    : getShortImageLabel(inst.version) || '—'
                }}
              </span>
            </div>
            <div
              v-if="card.hostInstances.length > 4"
              class="px-1 pt-0.5 font-mono-num text-[10px] text-ink-faint"
            >
              +{{ card.hostInstances.length - 4 }} 更多实例
            </div>
          </template>

          <!-- 3C. 单实例摘要行 -->
          <div
            v-else
            class="flex items-center justify-between gap-2 px-1 py-0.5 text-[11px]"
          >
            <div class="flex min-w-0 items-center gap-1.5">
              <span
                class="h-1.5 w-1.5 shrink-0 rounded-full"
                :class="getInstanceStatusMeta(card.firstInst.status).dotClass"
              />
              <span
                class="font-mono-num truncate font-medium text-ink"
                :title="card.firstInst.providerMeta?.runCmd || card.firstInst.targetObjectId"
              >
                {{
                  card.firstInst.providerMeta?.runCmd || card.firstInst.targetObjectId
                }}
              </span>
            </div>
            <span
              v-if="card.firstInst.version"
              class="font-mono-num max-w-[46%] truncate text-[10.5px] text-ink-muted"
              :title="card.firstInst.version"
            >
              {{ getShortImageLabel(card.firstInst.version) }}
            </span>
          </div>
        </div>
      </div>

      <!-- Layer 4: Subtle Footer Strip -->
      <div class="mt-auto flex items-center justify-between gap-2 border-t border-border/60 pt-2 text-[11px]">
        <span
          :class="
            card.cardStatus === 'danger'
              ? 'font-medium text-status-danger'
              : card.cardStatus === 'degraded'
                ? 'font-medium text-status-warn'
                : 'text-ink-muted'
          "
        >
          {{ card.statusText }}
        </span>

        <div class="flex items-center gap-1">
          <Button
            size="xs"
            variant="ghost"
            class="h-6 px-1.5 text-[11px] text-ink-2 hover:text-ink"
            @click.stop="emit('jumpRuntime', card)"
          >
            <span>{{ getRuntimeProviderMeta(card.firstInst).shortLabel }}</span>
            <ArrowUpRight class="h-3 w-3" />
          </Button>
          <span class="font-medium text-marker">详情 →</span>
        </div>
      </div>
    </div>
  </InkCard>
</template>
