<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { PowerOff, Puzzle, RotateCw } from 'lucide-vue-next'
import { InkBadge, InkCard } from '@/components/looseleaf'
import { Button } from '@/components/ui'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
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
const { isLooseleaf } = useThemeStore()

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
    class="flex flex-wrap items-center justify-between gap-2 border-dashed px-2.5 py-2 text-xs text-ink-2"
    :class="
      isLooseleaf
        ? 'll-ink-shadow-sm rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2/75'
        : 'rounded-md border border-border bg-muted/40'
    "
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
            class="flex h-6 w-6 shrink-0 items-center justify-center text-ink-muted"
            :class="
              isLooseleaf
                ? 'll-ink-shadow-sm rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-paper-2'
                : 'rounded-md border border-border bg-muted/60'
            "
            aria-hidden="true"
          >
            <PowerOff class="h-3.5 w-3.5" />
          </span>
          <h2 class="font-hand text-[15px] font-semibold text-ink">
            {{ notice.title }}
          </h2>
        </div>
        <InkBadge status="muted" label="已停用" />
      </div>
    </template>

    <div class="space-y-2 text-xs leading-relaxed text-ink-2">
      <p>插件已停用，历史数据已保留，主机上的服务不受影响。</p>
      <p v-if="contextNote" class="text-ink-muted">
        {{ contextNote }}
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
          启用「{{ notice.pluginName }}」
        </Button>
        <Button
          v-if="showPluginsLink"
          variant="outline"
          size="sm"
          @click="goPlugins"
        >
          <Puzzle class="h-3.5 w-3.5" />
          插件与设置
        </Button>
      </div>
    </template>
  </InkCard>
</template>
