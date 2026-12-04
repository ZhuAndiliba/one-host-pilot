<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  AlertTriangle,
  Archive,
  FileCode2,
  GitCompareArrows,
  RefreshCw,
  RotateCcw,
  Save,
} from 'lucide-vue-next'
import { computeLineDiff } from '@/lib/lineDiff'
import type { ComposeFileResponse, ServerNode } from '@/types/domain'
import { useOpsStore } from '@/stores/ops'
import { Badge, Button, Sheet } from '@/components/ui'

const props = defineProps<{
  open: boolean
  host: ServerNode
  project: string | null
}>()

const emit = defineEmits<{
  'update:open': [open: boolean]
}>()

const opsStore = useOpsStore()

const loading = ref(false)
const loadError = ref<string | null>(null)
const composeFile = ref<ComposeFileResponse | null>(null)
const draftContent = ref('')
const viewMode = ref<'edit' | 'diff'>('edit')
const applyUp = ref(false)

const hasPendingConfirm = computed(() => opsStore.pendingAction.value !== null)

const diff = computed(() =>
  computeLineDiff(composeFile.value?.content ?? '', draftContent.value),
)

const draftLineCount = computed(() =>
  draftContent.value === '' ? 0 : draftContent.value.replace(/\r\n/g, '\n').split('\n').length,
)

const canSave = computed(
  () =>
    Boolean(composeFile.value?.editable) &&
    !loading.value &&
    draftContent.value.trim().length > 0 &&
    diff.value.hasChanges,
)

async function loadComposeFile() {
  if (!props.project) return
  loading.value = true
  loadError.value = null
  composeFile.value = null
  viewMode.value = 'edit'
  applyUp.value = false
  try {
    const resp = await opsStore.getComposeFile(props.host.id, props.project)
    composeFile.value = resp
    draftContent.value = resp.content
  } catch (err) {
    loadError.value = err instanceof Error ? err.message : '读取 docker-compose.yml 失败'
  } finally {
    loading.value = false
  }
}

watch(
  [() => props.open, () => props.project],
  ([isOpen, nextProj], [prevOpen, prevProj]) => {
    if (isOpen && nextProj && (!prevOpen || nextProj !== prevProj)) {
      void loadComposeFile()
    }
  },
  { immediate: true },
)

function handleOpenChange(next: boolean) {
  if (!next && hasPendingConfirm.value) return
  emit('update:open', next)
}

function resetDraft() {
  if (!composeFile.value) return
  draftContent.value = composeFile.value.content
}

function submitSave() {
  if (!composeFile.value || !canSave.value) return
  opsStore.requestUpdateComposeFile(props.host.id, {
    project: composeFile.value.project,
    path: composeFile.value.path,
    backupDir: composeFile.value.backupDir,
    content: draftContent.value,
    applyUp: applyUp.value,
    addedLines: diff.value.added,
    removedLines: diff.value.removed,
    onSuccess: () => {
      emit('update:open', false)
    },
  })
}
</script>

<template>
  <Sheet
    :open="open"
    :prevent-close="hasPendingConfirm"
    side="right"
    size="xl"
    :title="project ? `编辑 Compose 配置 · ${project}` : '编辑 Compose 配置'"
    :description="`${host.name} (${host.id}) · 写入前自动备份并执行 docker compose config 语法校验`"
    body-class="flex flex-col gap-3 p-4"
    @update:open="handleOpenChange"
  >
    <div
      v-if="loading"
      class="flex items-center gap-2 rounded-md border border-border bg-muted/30 px-3 py-4 text-xs text-ink-muted"
    >
      <RefreshCw class="h-4 w-4 animate-spin text-marker" />
      <span>正在读取 {{ project }} 的 Compose 配置文件…</span>
    </div>

    <div
      v-else-if="loadError"
      class="space-y-2.5 rounded-md border border-[var(--ll-danger-border)] bg-status-danger-bg px-3 py-3 text-xs text-status-danger"
    >
      <div class="flex items-center gap-1.5 font-medium">
        <AlertTriangle class="h-4 w-4 shrink-0" />
        <span>无法读取 Compose 配置文件</span>
      </div>
      <p class="font-mono-num text-[11px] opacity-90">{{ loadError }}</p>
      <Button size="xs" variant="outline" @click="loadComposeFile">
        <RefreshCw class="h-3 w-3" />
        重试读取
      </Button>
    </div>

    <template v-else-if="composeFile">
      <!-- 文件路径与备份信息 -->
      <div class="space-y-1.5 rounded-md border border-border bg-muted/35 px-3 py-2 text-[11px]">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex min-w-0 items-center gap-1.5">
            <FileCode2 class="h-3.5 w-3.5 shrink-0 text-marker" />
            <span class="font-mono-num truncate font-medium text-ink" :title="composeFile.path">
              {{ composeFile.path }}
            </span>
          </div>
          <div class="flex shrink-0 items-center gap-1.5">
            <Badge :variant="composeFile.editable ? 'ok' : 'muted'" size="xs">
              {{ composeFile.editable ? '可编辑' : '只读' }}
            </Badge>
            <Badge v-if="diff.hasChanges" variant="warn" size="xs" mono>
              +{{ diff.added }} / -{{ diff.removed }}
            </Badge>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-ink-muted">
          <span class="inline-flex items-center gap-1 font-mono-num">
            <Archive class="h-3 w-3 shrink-0" />
            自动备份目录：{{ composeFile.backupDir || '/var/lib/ohp/backups/compose' }}
          </span>
          <span>语法校验失败将自动回滚原文件</span>
        </div>
      </div>

      <!-- 编辑 / 改动预览切换 -->
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div
          role="tablist"
          aria-label="编辑与改动预览切换"
          class="inline-flex items-center gap-0.5 rounded-md border border-border bg-muted/50 p-0.5 text-xs"
        >
          <button
            type="button"
            role="tab"
            :aria-selected="viewMode === 'edit'"
            class="inline-flex h-6 cursor-pointer items-center gap-1 rounded px-2.5 text-[11px] font-medium transition-colors"
            :class="
              viewMode === 'edit'
                ? 'bg-card text-foreground shadow-xs'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="viewMode = 'edit'"
          >
            <FileCode2 class="h-3 w-3" />
            编辑内容
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="viewMode === 'diff'"
            class="inline-flex h-6 cursor-pointer items-center gap-1 rounded px-2.5 text-[11px] font-medium transition-colors"
            :class="
              viewMode === 'diff'
                ? 'bg-card text-foreground shadow-xs'
                : 'text-muted-foreground hover:text-foreground'
            "
            @click="viewMode = 'diff'"
          >
            <GitCompareArrows class="h-3 w-3" />
            改动预览
            <span
              v-if="diff.hasChanges"
              class="font-mono-num ml-0.5 text-[10px] text-ink-muted"
            >
              (+{{ diff.added }}/-{{ diff.removed }})
            </span>
          </button>
        </div>

        <div class="flex items-center gap-2 text-[11px] text-ink-muted">
          <span class="font-mono-num">{{ draftLineCount }} 行</span>
          <Button
            v-if="diff.hasChanges"
            size="xs"
            variant="ghost"
            @click="resetDraft"
          >
            <RotateCcw class="h-3 w-3" />
            还原修改
          </Button>
        </div>
      </div>

      <!-- 编辑区 -->
      <div v-if="viewMode === 'edit'" class="flex min-h-0 flex-1 flex-col">
        <textarea
          v-model="draftContent"
          :readonly="!composeFile.editable"
          spellcheck="false"
          aria-label="docker-compose.yml 配置内容"
          class="min-h-[340px] w-full flex-1 resize-y rounded-[6px] border border-border bg-card px-3 py-2.5 font-mono-num text-[12px] leading-[1.55] text-ink focus:border-[var(--ds-gray-alpha-600)] focus:shadow-[0_0_0_3px_var(--ds-gray-alpha-200)] focus:outline-none"
        />
      </div>

      <!-- Diff 对比区 -->
      <div
        v-else
        class="min-h-[340px] flex-1 overflow-auto rounded-md border border-border bg-paper font-mono-num text-[11.5px] leading-[1.55]"
      >
        <div
          v-if="!diff.hasChanges"
          class="flex h-full min-h-[220px] items-center justify-center p-4 text-xs text-ink-muted"
        >
          当前内容与磁盘文件一致，尚未产生改动。
        </div>
        <div v-else class="divide-y divide-border/40">
          <div
            v-for="(line, idx) in diff.lines"
            :key="idx"
            class="grid grid-cols-[36px_36px_18px_minmax(0,1fr)] px-2 py-0.5"
            :class="
              line.type === 'add'
                ? 'bg-status-ok-bg/70 text-status-ok'
                : line.type === 'del'
                  ? 'bg-status-danger-bg/70 text-status-danger'
                  : 'text-ink-2'
            "
          >
            <span class="select-none pr-1.5 text-right text-[10px] opacity-60">
              {{ line.oldLine ?? '' }}
            </span>
            <span class="select-none pr-1.5 text-right text-[10px] opacity-60">
              {{ line.newLine ?? '' }}
            </span>
            <span class="select-none font-semibold">
              {{ line.type === 'add' ? '+' : line.type === 'del' ? '-' : ' ' }}
            </span>
            <span class="whitespace-pre-wrap break-all">{{ line.text }}</span>
          </div>
        </div>
      </div>
    </template>

    <template v-if="composeFile" #footer>
      <div class="flex flex-col gap-2.5 sm:flex-row sm:items-center sm:justify-between">
        <label class="inline-flex cursor-pointer items-center gap-1.5 text-xs text-ink-2 select-none">
          <input
            v-model="applyUp"
            type="checkbox"
            class="h-3.5 w-3.5 rounded border-border accent-[var(--ll-marker)]"
          />
          <span>
            保存后执行 <code class="font-mono-num text-[11px]">docker compose up -d</code> 应用变更
          </span>
        </label>

        <div class="flex shrink-0 items-center justify-end gap-2">
          <Button size="xs" variant="outline" @click="emit('update:open', false)">
            取消
          </Button>
          <Button size="xs" :disabled="!canSave" @click="submitSave">
            <Save class="h-3 w-3" />
            保存变更
          </Button>
        </div>
      </div>
    </template>
  </Sheet>
</template>
