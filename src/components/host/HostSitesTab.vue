<script setup lang="ts">
import { computed } from 'vue'
import { Globe, RefreshCw } from 'lucide-vue-next'
import { InkCard } from '@/components/looseleaf'
import { Button } from '@/components/ui'
import { useOpsStore } from '@/stores/ops'
import type { CollectorState, NginxSite, ServerNode } from '@/types/domain'
import CollectorStatusNotice from './CollectorStatusNotice.vue'
import HostNginxSiteRow from './HostNginxSiteRow.vue'

const props = defineProps<{
  host: ServerNode
  nginxSites: NginxSite[]
  collectorState?: CollectorState
  focusId: string | null
}>()

const ops = useOpsStore()
const nginxDegraded = computed(() => props.collectorState && props.collectorState.status !== 'ok')
const hasRows = computed(() => props.nginxSites.length > 0)

function reloadNginx() {
  ops.requestReloadNginx(props.host.id)
}
</script>

<template>
  <div class="flex min-w-0 flex-col gap-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="flex items-center gap-1.5 font-hand text-sm font-semibold text-ink">
        <Globe class="size-4 text-marker" aria-hidden="true" />
        站点
      </h2>
      <div class="flex flex-wrap items-center gap-1.5">
        <Button v-if="nginxSites.length > 0" size="xs" @click="reloadNginx">
          <RefreshCw class="size-3" aria-hidden="true" />
          校验并重载本机 Nginx
        </Button>
      </div>
    </div>

    <CollectorStatusNotice v-if="nginxDegraded" :state="collectorState" label="本机 Nginx 站点" />

    <InkCard
      v-if="hasRows || !nginxDegraded"
      :seed="`host-sites-${host.id}`"
      as="section"
      aria-label="站点清单"
      density="crisp"
      padding="none"
    >
      <div v-if="hasRows" class="overflow-x-auto rounded-t-[inherit]">
        <table class="w-full min-w-[760px] border-collapse text-left text-xs">
          <caption class="sr-only">当前主机的站点清单</caption>
          <thead>
            <tr class="border-b border-border bg-muted/40 text-[11px] text-ink-muted">
              <th scope="col" class="py-2 pl-3 pr-2 font-medium">站点 / 域名</th>
              <th scope="col" class="px-2 py-2 font-medium">来源</th>
              <th scope="col" class="px-2 py-2 font-medium">状态</th>
              <th scope="col" class="px-2 py-2 font-medium">监听端口</th>
              <th scope="col" class="px-2 py-2 font-medium">配置摘要</th>
              <th scope="col" class="px-2 py-2 font-medium">TLS 证书</th>
              <th scope="col" class="py-2 pl-2 pr-3 text-right font-medium">HTTP 检查</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
            <HostNginxSiteRow v-for="site in nginxSites" :key="`nginx:${site.id}`" :host="host" :site="site" :focus-id="focusId" />
          </tbody>
        </table>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs text-ink-muted" :class="{ 'border-t border-border': hasRows }">
        <p v-if="!nginxDegraded && !nginxSites.length" aria-live="polite">当前主机未检测到 Nginx 站点。</p>
        <span v-if="hasRows" class="ml-auto tabular-nums">Nginx {{ nginxSites.length }} 条</span>
      </div>
    </InkCard>
  </div>
</template>
