<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { ArrowUpRight, Server, Terminal } from 'lucide-vue-next'
import { InkCard, InkDivider, MetricReading } from '@/components/looseleaf'
import { Badge, Button } from '@/components/ui'
import { useOpsStore } from '@/stores/ops'
import { useThemeStore } from '@/stores/theme'
import type { UnmappedHostProcess } from '@/types/domain'

const router = useRouter()
const opsStore = useOpsStore()
const { isLooseleaf } = useThemeStore()

const processes = computed(() => opsStore.unmappedHostProcesses.value)

/** 按进程名统计同名出现次数，突出展示不同主机上的同名进程 */
const nameCounts = computed(() => {
  const counts: Record<string, number> = {}
  for (const proc of processes.value) {
    counts[proc.processName] = (counts[proc.processName] ?? 0) + 1
  }
  return counts
})

const runtimeLabel: Record<UnmappedHostProcess['runtimeType'], string> = {
  docker: 'Docker',
  systemd: 'systemd',
  process: '独立进程',
}

function goToHost(proc: UnmappedHostProcess) {
  const tab =
    proc.runtimeType === 'docker'
      ? 'docker'
      : proc.runtimeType === 'systemd'
        ? 'systemd'
        : 'processes'
  router.push({
    path: `/hosts/${proc.hostId}`,
    query: proc.runtimeType === 'process' ? { tab, focus: `pid-${proc.pid}` } : { tab },
  })
}
</script>

<template>
  <section class="mt-6 flex flex-col gap-3">
    <InkDivider seed="unmapped-processes-divider" label="未归并的同名 / 独立主机进程" />

    <InkCard seed="unmapped-processes-panel" density="subtle" padding="sm">
      <div class="flex flex-col gap-3">
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-ink-muted">
          <span>不同主机上的同名进程保持独立展示，不自动合并。</span>
          <Badge variant="outline" size="xs" mono>
            {{ processes.length }} 个进程
          </Badge>
        </div>

        <!-- 进程条目列表 -->
        <p v-if="processes.length === 0" class="py-2 text-xs text-ink-muted">
          当前暂无未归并的同名或独立主机进程记录。
        </p>

        <div v-else class="grid grid-cols-1 gap-2 xl:grid-cols-2">
          <div
            v-for="proc in processes"
            :key="proc.id"
            class="flex flex-col justify-between gap-2 px-3 py-2.5 transition-colors"
            :class="
              isLooseleaf
                ? 'll-ink-shadow-sm rounded-[5px] border-[1.5px] border-[var(--ll-border)] bg-surface hover:bg-surface-hover/70'
                : 'rounded-lg border border-border bg-card hover:border-[var(--ds-gray-alpha-600)]'
            "
          >
            <div class="flex flex-col gap-1.5">
              <div class="flex flex-wrap items-center justify-between gap-1.5">
                <div class="flex flex-wrap items-center gap-1.5">
                  <span class="inline-flex items-center gap-1 font-mono-num text-xs font-semibold text-ink">
                    <Terminal class="h-3.5 w-3.5 text-marker" />
                    {{ proc.processName }}
                  </span>
                  <Badge
                    v-if="(nameCounts[proc.processName] ?? 0) > 1"
                    variant="warn"
                    size="xs"
                  >
                    跨机同名 · 不合并
                  </Badge>
                  <Badge variant="secondary" size="xs">{{ runtimeLabel[proc.runtimeType] }}</Badge>
                  <span class="font-mono-num text-[11px] text-ink-muted">PID {{ proc.pid }}</span>
                </div>

                <MetricReading
                  layout="inline"
                  label="内存"
                  :value="proc.memMb"
                  unit="MB"
                  missing-text="缺测"
                  tone="muted"
                />
              </div>

              <div class="flex flex-wrap items-center gap-1.5 text-[11px] text-ink-2">
                <Server class="h-3 w-3 shrink-0 text-ink-muted" />
                <span class="font-hand text-[12.5px] font-semibold text-ink">
                  {{ opsStore.serverById(proc.hostId)?.name ?? proc.hostId }}
                </span>
                <span class="font-mono-num text-ink-muted">({{ proc.hostId }})</span>
                <span class="text-ink-faint">·</span>
                <span class="font-mono-num text-ink-muted">cwd: {{ proc.cwd }}</span>
              </div>

              <div
                class="font-mono-num overflow-x-auto rounded-[4px] border border-ink-border-subtle bg-paper-2/70 px-2 py-1 text-[11px] text-ink-2 whitespace-nowrap"
                :title="proc.commandLine"
              >
                {{ proc.commandLine }}
              </div>

              <p class="text-[11px] leading-relaxed text-ink-muted">
                {{ proc.reason }}
              </p>
            </div>

            <div class="flex justify-end border-t border-ink-border-subtle pt-1.5">
              <Button variant="outline" size="xs" @click="goToHost(proc)">
                <span>前往主机查看</span>
                <ArrowUpRight class="h-3 w-3" />
              </Button>
            </div>
          </div>
        </div>
      </div>
    </InkCard>
  </section>
</template>
