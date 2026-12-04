<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { Puzzle, ArrowLeft } from 'lucide-vue-next'
import type { PluginId } from '@/types/domain'
import { usePluginStore } from '@/stores/plugins'
import { useThemeStore } from '@/stores/theme'
import { InkCard, InkBadge } from '@/components/looseleaf'
import { Button } from '@/components/ui'

const props = defineProps<{
  pluginId: PluginId
  tabLabel: string
}>()

const emit = defineEmits<{
  backToKernel: []
}>()

const router = useRouter()
const pluginStore = usePluginStore()
const { isLooseleaf } = useThemeStore()

const notice = computed(() => pluginStore.getDisabledNotice(props.pluginId))

function goToPlugins() {
  router.push({ path: '/plugins', query: { highlight: props.pluginId } })
}
</script>

<template>
  <InkCard
    :seed="`disabled-tab-${pluginId}`"
    status="muted"
    status-position="left"
    density="crisp"
    padding="md"
    class="max-w-2xl"
  >
    <div class="flex flex-col gap-3">
      <div class="flex flex-wrap items-center gap-2">
        <span
          :class="
            isLooseleaf
              ? 'll-ink-shadow-sm inline-flex h-7 w-7 items-center justify-center rounded-[var(--ll-radius)] border-[1.5px] border-[var(--ll-border)] bg-paper-2 text-ink-muted'
              : 'inline-flex h-7 w-7 items-center justify-center rounded-md border border-border bg-muted/60 text-ink-muted'
          "
        >
          <Puzzle class="h-4 w-4" />
        </span>
        <div class="min-w-0 flex-1">
          <div class="flex flex-wrap items-center gap-2">
            <h3 class="font-hand text-[15px] font-semibold text-ink">
              {{ notice.title }}
            </h3>
            <InkBadge status="muted" label="插件已停用" size="xs" />
          </div>
          <p class="mt-0.5 text-xs text-ink-muted">
            当前链接指向「{{ tabLabel }}」栏目（由内置插件 <span class="font-mono-num">{{ pluginId }}</span> 提供）
          </p>
        </div>
      </div>

      <p class="text-xs text-ink-muted">
        插件已停用，历史数据已保留，真实服务不受影响。
      </p>

      <div class="flex flex-wrap items-center gap-2 pt-0.5">
        <Button size="sm" @click="goToPlugins">
          <Puzzle class="h-3.5 w-3.5" />
          前往插件与设置启用
        </Button>
        <Button size="sm" variant="outline" @click="emit('backToKernel')">
          <ArrowLeft class="h-3.5 w-3.5" />
          返回部署项目
        </Button>
      </div>
    </div>
  </InkCard>
</template>
