<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { PowerOff, Puzzle, RotateCw } from 'lucide-vue-next'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Button } from '@/components/ui'
import { usePluginStore } from '@/stores/plugins'
import type { PluginId } from '@/types/domain'

export interface PluginDisabledNoticeProps {
  pluginId: PluginId
  /** Compact inline notice style for cards or narrow containers */
  compact?: boolean
  /** Allow one-click re-enable directly from notice */
  showEnableButton?: boolean
  /** Show link to /plugins management center */
  showPluginsLink?: boolean
  /** Optional extra context sentence */
  contextNote?: string
}

const props = withDefaults(defineProps<PluginDisabledNoticeProps>(), {
  compact: false,
  showEnableButton: true,
  showPluginsLink: true,
})

const emit = defineEmits<{
  enabled: [pluginId: PluginId]
}>()

const router = useRouter()
const pluginStore = usePluginStore()

const notice = computed(() => pluginStore.getDisabledNotice(props.pluginId))

function handleEnable() {
  pluginStore.setPluginEnabled(props.pluginId, true)
  emit('enabled', props.pluginId)
}

function goPlugins() {
  router.push('/plugins')
}
</script>

<template>
  <div
    v-if="compact"
    class="ll-ink-shadow-sm flex flex-wrap items-center justify-between gap-2 rounded-[var(--ll-radius)] border-[1.5px] border-dashed border-[var(--ll-border)] bg-paper-2/75 px-2.5 py-2 text-xs text-ink-2"
  >
    <div class="flex min-w-0 items-center gap-2">
      <PowerOff class="h-3.5 w-3.5 shrink-0 text-ink-muted" aria-hidden="true" />
      <span class="font-hand truncate text-[12.5px] font-semibold text-ink">{{ notice.title }}</span>
    </div>
    <div class="flex shrink-0 items-center gap-1.5">
      <Button
        v-if="showEnableButton"
        variant="outline"
        size="xs"
        @click.stop="handleEnable"
      >
        重新启用
      </Button>
      <Button
        v-if="showPluginsLink"
        variant="ghost"
        size="xs"
        @click.stop="goPlugins"
      >
        插件中心
      </Button>
    </div>
  </div>

  <InkCard
    v-else
    :seed="`plugin-disabled:${pluginId}`"
    status="muted"
    density="crisp"
    padding="md"
    class="max-w-2xl"
  >
    <template #header>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <span
            class="ll-ink-shadow-sm flex h-6 w-6 shrink-0 items-center justify-center rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-paper-2 text-ink-muted"
            aria-hidden="true"
          >
            <PowerOff class="h-3.5 w-3.5" />
          </span>
          <h2 class="font-hand text-[15px] font-semibold text-ink">
            {{ notice.title }}
          </h2>
        </div>
        <InkBadge status="muted" label="入口已撤除 · 数据保留" />
      </div>
    </template>

    <div class="space-y-2.5 text-xs leading-relaxed text-ink-2">
      <p>{{ notice.description }}</p>
      <p v-if="contextNote" class="text-ink-muted">
        {{ contextNote }}
      </p>
      <p class="rounded-[4px] border border-ink-border-subtle bg-paper-2/70 px-2.5 py-1.5 text-[11px] text-ink-muted">
        说明：停用内置插件不会删除历史配置、观测记录或本地会话，也不会停止宿主机上对应的真实服务与探针进程。
      </p>
    </div>

    <template #footer>
      <div class="flex flex-wrap items-center gap-2">
        <Button
          v-if="showEnableButton"
          variant="default"
          size="sm"
          @click="handleEnable"
        >
          <RotateCw class="h-3.5 w-3.5" />
          立即重新启用「{{ notice.pluginName }}」
        </Button>
        <Button
          v-if="showPluginsLink"
          variant="outline"
          size="sm"
          @click="goPlugins"
        >
          <Puzzle class="h-3.5 w-3.5" />
          前往插件与内核管理
        </Button>
      </div>
    </template>
  </InkCard>
</template>
