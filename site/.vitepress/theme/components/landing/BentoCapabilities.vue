<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'

/* ==================== BENTO 1: AI THINKING & MARQUEE ==================== */
const thinkingLevels = [
  { id: 'off', label: '关闭', desc: '零思考开销，快速回复' },
  { id: 'low', label: '轻度', desc: '日常只读巡检' },
  { id: 'medium', label: '均衡', desc: '默认多步诊断' },
  { id: 'high', label: '深度', desc: '跨容器与网络排障' },
  { id: 'max', label: '极限', desc: '复杂问题根因分析' },
] as const

const thinkingIndex = ref(3)
const currentThinking = computed(() => thinkingLevels[thinkingIndex.value])

const marqueeModels = [
  'Anthropic Claude',
  'OpenAI',
  'DeepSeek',
  'Gemini',
  'Qwen',
  'API 中转站',
  '本地 Ollama',
  'MCP 外部接入',
] as const

const marqueeTools = [
  'inspect_host_disk_usage',
  'ssh_readonly_inspect',
  'docker_compose_diff',
  'prune_dangling_images',
  'inspect_container_logs',
  'open_web_ssh',
  'nginx_test_reload',
  'systemd_journal_tail',
  'ufw_rules_inspect',
  'dns_record_inspect',
  'bt_panel_bridge',
] as const

/* ==================== BENTO 2: COMPOSE 3-STEP SAFEGUARD ==================== */
type ComposeStepId = 'diff' | 'backup' | 'rollback'

interface ComposeStepLine {
  kind: 'del' | 'add' | 'info' | 'warn'
  text: string
}

interface ComposeStep {
  id: ComposeStepId
  label: string
  badge: string
  badgeTone: 'green' | 'blue' | 'amber'
  footLeft: string
  lines: ComposeStepLine[]
}

const composeSteps: readonly ComposeStep[] = [
  {
    id: 'diff',
    label: 'Diff 预览',
    badge: 'config 校验通过',
    badgeTone: 'green',
    footLeft: '变更 2 处 · 自动语法预检',
    lines: [
      { kind: 'del', text: '- mem_limit: 512m' },
      { kind: 'add', text: '+ mem_limit: 1024m' },
      { kind: 'add', text: '+ restart: unless-stopped' },
    ],
  },
  {
    id: 'backup',
    label: '自动备份校验',
    badge: '已备份 .20261204',
    badgeTone: 'blue',
    footLeft: '写入前留快照 · 零语法报错',
    lines: [
      { kind: 'info', text: '✓ snapshot -> docker-compose.yml.20261204' },
      { kind: 'add', text: '✓ docker compose config --quiet (exit 0)' },
      { kind: 'add', text: '✓ services: api, worker, redis 校验通过' },
    ],
  },
  {
    id: 'rollback',
    label: '一键回滚',
    badge: '已回滚至稳定版',
    badgeTone: 'amber',
    footLeft: '秒级还原备份 · 写入操作审计',
    lines: [
      { kind: 'warn', text: '↺ restore <- docker-compose.yml.20261204' },
      { kind: 'del', text: '- mem_limit: 1024m' },
      { kind: 'add', text: '+ mem_limit: 512m (容器恢复健康)' },
    ],
  },
]

const activeComposeStepId = ref<ComposeStepId>('diff')
const activeComposeStep = computed(
  () => composeSteps.find((s) => s.id === activeComposeStepId.value) ?? composeSteps[0],
)

/* ==================== BENTO 3: DNS PROXY TOGGLE ==================== */
const originProxied = ref(false)
function toggleOriginProxy() {
  originProxied.value = !originProxied.value
}

/* ==================== BENTO 4: SINGLE-HOST GOVERNANCE ==================== */
type GovGroupId = 'disk' | 'proc' | 'net' | 'ext'

interface GovGroup {
  id: GovGroupId
  title: string
  chips: string[]
  guardrail: string
}

const govGroups: readonly GovGroup[] = [
  {
    id: 'disk',
    title: '磁盘与终端',
    chips: ['真实磁盘占用', 'Web SSH 终端'],
    guardrail: '真实挂载去重 · 缺测不伪装 0%',
  },
  {
    id: 'proc',
    title: '进程与服务',
    chips: ['进程与端口归属', 'Docker & Compose', 'systemd 日志'],
    guardrail: 'Compose 校验与 systemd 日志直查',
  },
  {
    id: 'net',
    title: '站点与网络',
    chips: ['多来源站点（Nginx / 1Panel）', 'UFW 防火墙', 'SSH 公钥管理'],
    guardrail: '重载前自动 nginx -t · 聚合本机 Nginx 与 1Panel 站点',
  },
  {
    id: 'ext',
    title: '扩展与策略',
    chips: ['宝塔 / 1Panel 面板按机桥接', 'AI 4 档主机权限'],
    guardrail: '按机独立宝塔 / 1Panel 凭据 · AI 4 档权限边界',
  },
]

const activeGovId = ref<GovGroupId>('disk')
const activeGovGroup = computed(
  () => govGroups.find((g) => g.id === activeGovId.value) ?? govGroups[0],
)

/* ==================== BENTO 6: PLUGINS + LIVE LOOSELEAF PREVIEW ==================== */
const demoPlugins = ref([
  { id: 'web-ssh', name: 'Web SSH 网页终端', desc: '@xterm/xterm · Ed25519', enabled: true },
  { id: 'domains', name: '多账号域名管理', desc: 'Cloudflare · 阿里云 · 腾讯云 · DNSPod', enabled: true },
  { id: 'bt-panel', name: '宝塔 / 1Panel 面板桥接', desc: '按主机独立凭据', enabled: true },
  { id: 'looseleaf', name: 'Looseleaf 纸墨主题', desc: '可选手绘风格外观', enabled: false },
])

function toggleDemoPlugin(id: string) {
  const item = demoPlugins.value.find((p) => p.id === id)
  if (item) item.enabled = !item.enabled
}

const enabledPluginCount = computed(
  () => demoPlugins.value.filter((p) => p.enabled).length,
)

const isLooseleafPreview = computed(
  () => demoPlugins.value.find((p) => p.id === 'looseleaf')?.enabled ?? false,
)

/* ==================== OFF-SCREEN & TAB VISIBILITY PAUSE ==================== */
const marqueeRef = ref<HTMLElement | null>(null)
const chainRef = ref<HTMLElement | null>(null)
const flowRef = ref<HTMLElement | null>(null)

const marqueeVisible = ref(true)
const chainVisible = ref(true)
const flowVisible = ref(true)
const tabHidden = ref(false)

const marqueePaused = computed(() => !marqueeVisible.value || tabHidden.value)
const chainPaused = computed(() => !chainVisible.value || tabHidden.value)
const flowPaused = computed(() => !flowVisible.value || tabHidden.value)

let io: IntersectionObserver | null = null
let onVisibilityChange: (() => void) | null = null

onMounted(() => {
  if (typeof window === 'undefined' || typeof document === 'undefined') return

  tabHidden.value = document.hidden
  onVisibilityChange = () => {
    tabHidden.value = document.hidden
  }
  document.addEventListener('visibilitychange', onVisibilityChange)

  if (typeof window.IntersectionObserver !== 'undefined') {
    io = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (entry.target === marqueeRef.value) {
            marqueeVisible.value = entry.isIntersecting
          } else if (entry.target === chainRef.value) {
            chainVisible.value = entry.isIntersecting
          } else if (entry.target === flowRef.value) {
            flowVisible.value = entry.isIntersecting
          }
        }
      },
      { threshold: 0.05 },
    )
    if (marqueeRef.value) io.observe(marqueeRef.value)
    if (chainRef.value) io.observe(chainRef.value)
    if (flowRef.value) io.observe(flowRef.value)
  }
})

onUnmounted(() => {
  if (io) {
    io.disconnect()
    io = null
  }
  if (onVisibilityChange && typeof document !== 'undefined') {
    document.removeEventListener('visibilitychange', onVisibilityChange)
    onVisibilityChange = null
  }
})
</script>

<template>
  <section id="capabilities" class="lp-section">
    <div class="lp-container">
      <div class="lp-sec-header" data-reveal>
        <span class="lp-eyebrow">CORE CAPABILITIES</span>
        <h2>把日常管服务器最常做的事，收进一个面板</h2>
        <p>覆盖多机监控、容器编排、Web SSH、域名解析和 AI 排障，开箱就能上手。</p>
      </div>

      <div class="lp-bento">
        <!-- BENTO 1 (Span 7): Multi-Model AI Ops Assistant -->
        <div class="lp-card span-7">
          <div class="lp-card-tag">
            <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M12 3l1.9 5.8L20 11l-6.1 2.2L12 19l-1.9-5.8L4 11l6.1-2.2L12 3z" />
            </svg>
            <span>内置核心 · 多模型 AI 运维助手</span>
          </div>
          <h3>支持你常用的模型，AI 排障过程看得见、控得住</h3>
          <p>
            原生支持 <strong>Anthropic Claude、OpenAI、DeepSeek、Gemini、Qwen、API 中转站与本地 Ollama</strong>；内置 34 个运维与官方 API 工具（磁盘/日志巡检、安全 SSH 白名单、Compose Diff 审批、多云 DNS、宝塔反代/SSL、1Panel 应用/网站/备份、拉起 Web SSH），执行命令实时投屏到悬浮终端，写操作经能力权限矩阵与审批卡精细管控。
          </p>

          <!-- 2-Row Opposite-Direction Infinite CSS Marquee -->
          <div
            ref="marqueeRef"
            class="lp-marquee"
            :class="{ 'is-paused': marqueePaused }"
            aria-label="支持的 AI 模型协议与内置运维工具"
          >
            <div class="lp-marquee-row">
              <div class="lp-marquee-track dir-left">
                <div class="lp-marquee-group">
                  <span v-for="item in marqueeModels" :key="`m1-${item}`" class="lp-mchip is-model">
                    <i class="lp-mchip-dot model" aria-hidden="true" />
                    {{ item }}
                  </span>
                </div>
                <div class="lp-marquee-group is-dup" aria-hidden="true">
                  <span v-for="item in marqueeModels" :key="`m2-${item}`" class="lp-mchip is-model">
                    <i class="lp-mchip-dot model" />
                    {{ item }}
                  </span>
                </div>
              </div>
            </div>
            <div class="lp-marquee-row">
              <div class="lp-marquee-track dir-right">
                <div class="lp-marquee-group">
                  <span v-for="tool in marqueeTools" :key="`t1-${tool}`" class="lp-mchip is-tool">
                    <i class="lp-mchip-dot tool" aria-hidden="true" />
                    {{ tool }}
                  </span>
                </div>
                <div class="lp-marquee-group is-dup" aria-hidden="true">
                  <span v-for="tool in marqueeTools" :key="`t2-${tool}`" class="lp-mchip is-tool">
                    <i class="lp-mchip-dot tool" />
                    {{ tool }}
                  </span>
                </div>
              </div>
            </div>
          </div>

          <!-- Interactive Thinking Effort Selector -->
          <div class="lp-bento-widget">
            <div class="lp-widget-head">
              <span>5 档思考强度（可点选体验）</span>
              <span class="lp-thinking-badge">{{ currentThinking.label }} · {{ currentThinking.id }}</span>
            </div>
            <div class="lp-thinking-track" role="group" aria-label="思考强度选择">
              <button
                v-for="(lv, idx) in thinkingLevels"
                :key="lv.id"
                type="button"
                class="lp-thinking-stop"
                :class="{ active: idx <= thinkingIndex, current: idx === thinkingIndex }"
                :aria-pressed="idx === thinkingIndex"
                @click="thinkingIndex = idx"
              >
                <span>{{ lv.label }}</span>
              </button>
            </div>
            <div class="lp-widget-foot">
              <span>{{ currentThinking.desc }}</span>
              <div class="lp-sec-pills">
                <span>34 个运维工具</span>
                <span>PiP 终端直播</span>
                <span>按机 4 档权限</span>
              </div>
            </div>
          </div>
        </div>

        <!-- BENTO 2 (Span 5): Docker Compose Editor & Rollback + Web SSH -->
        <div class="lp-card span-5">
          <div class="lp-card-tag">
            <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M4 6h16M4 12h16M4 18h10" />
            </svg>
            <span>高频日常 · 容器与终端</span>
          </div>
          <h3>Compose 在线编辑带 Diff 回滚，内置 Web SSH</h3>
          <p>
            按 Compose 项目归组容器，改配置前先预览 Diff、自动备份并跑语法校验，异常一键回滚；需要进命令行时直接打开浏览器 Web SSH。
          </p>

          <div class="lp-diff-card">
            <div class="lp-diff-head">
              <span>docker-compose.yml</span>
              <Transition name="lp-step-swap" mode="out-in">
                <span
                  :key="activeComposeStep.id"
                  :class="`lp-badge-${activeComposeStep.badgeTone}`"
                >
                  {{ activeComposeStep.badge }}
                </span>
              </Transition>
            </div>

            <div class="lp-diff-steps" role="tablist" aria-label="Compose 变更安全保障步骤">
              <button
                v-for="step in composeSteps"
                :key="step.id"
                type="button"
                role="tab"
                class="lp-diff-step-btn"
                :class="{ active: activeComposeStepId === step.id }"
                :aria-selected="activeComposeStepId === step.id"
                @click="activeComposeStepId = step.id"
              >
                {{ step.label }}
              </button>
            </div>

            <div class="lp-diff-body">
              <Transition name="lp-step-swap" mode="out-in">
                <div :key="activeComposeStep.id" class="lp-diff-lines">
                  <div
                    v-for="(line, lIdx) in activeComposeStep.lines"
                    :key="`${activeComposeStep.id}-${lIdx}`"
                    class="lp-diff-line"
                    :class="line.kind"
                  >
                    {{ line.text }}
                  </div>
                </div>
              </Transition>
            </div>

            <div class="lp-diff-foot">
              <span>{{ activeComposeStep.footLeft }}</span>
              <span>@xterm/xterm Web SSH</span>
            </div>
          </div>
        </div>

        <!-- BENTO 3 (Span 5): Multi-Account Multi-Cloud DNS -->
        <div class="lp-card span-5">
          <div class="lp-card-tag">
            <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <circle cx="12" cy="12" r="9" />
              <path d="M3.6 9h16.8M3.6 15h16.8M12 3a14.5 14.5 0 0 0 0 18M12 3a14.5 14.5 0 0 1 0 18" />
            </svg>
            <span>域名资产 · 多云解析</span>
          </div>
          <h3>多账号多云 DNS 解析统一管理</h3>
          <p>
            统一管理 Cloudflare / 阿里云 / 腾讯云 DNS / DNSPod 多账号解析记录，自动识别 Cloudflare 小黄云 CDN 代理与源站 IP 暴露风险，支持一键切换代理、查看 SSL 到期并直跳对应主机站点（Nginx / 1Panel）。
          </p>

          <div class="lp-dns-list">
            <div class="lp-dns-row">
              <div class="lp-dns-meta">
                <strong>api.demo-ops.dev</strong>
                <span>Cloudflare · SSL 剩余 78 天</span>
              </div>
              <span class="lp-badge-amber">☁ 小黄云已代理</span>
            </div>

            <div class="lp-dns-row is-interactive" :class="{ 'is-proxied': originProxied }">
              <div class="lp-dns-meta">
                <strong>origin.demo-ops.dev</strong>
                <span class="lp-dns-status" :class="{ protected: originProxied }">
                  <i class="lp-dns-dot" aria-hidden="true" />
                  {{ originProxied ? '已开启 CDN 代理 · 源站 IP 已隐藏' : '仅 DNS · 提示源站 IP 暴露' }}
                </span>
              </div>
              <button
                type="button"
                class="lp-proxy-btn"
                :class="originProxied ? 'is-on' : 'is-off'"
                :aria-pressed="originProxied"
                @click="toggleOriginProxy"
              >
                {{ originProxied ? '☁ 小黄云已代理' : '一键开代理' }}
              </button>
            </div>
          </div>

          <div
            ref="chainRef"
            class="lp-chain-strip"
            :class="{ 'is-paused': chainPaused, 'is-proxied': originProxied }"
          >
            <span class="lp-chain-node">域名解析</span>
            <span class="lp-chain-flow" aria-hidden="true">
              <i class="c1">›</i><i class="c2">›</i>
            </span>
            <span class="lp-chain-node is-edge">Edge Gateway</span>
            <span class="lp-chain-flow" aria-hidden="true">
              <i class="c1">›</i><i class="c2">›</i>
            </span>
            <span class="lp-chain-node">站点（Nginx / 1Panel）</span>
          </div>
        </div>

        <!-- BENTO 4 (Span 7): Single-Host Daily Ops -->
        <div class="lp-card span-7">
          <div class="lp-card-tag">
            <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <rect x="2" y="3" width="20" height="14" rx="2" />
              <path d="M8 21h8m-4-4v4" />
            </svg>
            <span>单机日常运维</span>
          </div>
          <h3>单机日常运维，常用工具一屏全搞定</h3>
          <p>
            点进任意服务器，4 组清晰的折叠导航把日常排障和维护归置妥当，从磁盘、进程到多来源站点（Nginx / 1Panel）、防火墙和宝塔 / 1Panel 面板按机桥接都能直接操作。
          </p>

          <div class="lp-gov-groups" role="tablist" aria-label="单机运维功能分组">
            <button
              v-for="group in govGroups"
              :key="group.id"
              type="button"
              role="tab"
              class="lp-gov-group"
              :class="{ active: activeGovId === group.id }"
              :aria-selected="activeGovId === group.id"
              @click="activeGovId = group.id"
            >
              <div class="lp-gov-head">
                <span class="lp-gov-title">{{ group.title }}</span>
                <span class="lp-gov-indicator" aria-hidden="true" />
              </div>
              <div class="lp-gov-chips">
                <span v-for="chip in group.chips" :key="chip">{{ chip }}</span>
              </div>
            </button>
          </div>

          <div class="lp-gov-guardrail" aria-live="polite">
            <span class="lp-guardrail-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
                <path d="m9 12 2 2 4-4" />
              </svg>
              <span>安全护栏 · {{ activeGovGroup.title }}</span>
            </span>
            <Transition name="lp-step-swap" mode="out-in">
              <span :key="activeGovGroup.id" class="lp-guardrail-text">
                {{ activeGovGroup.guardrail }}
              </span>
            </Transition>
          </div>
        </div>

        <!-- BENTO 5 (Span 6): Secure & Agentless-Port Design -->
        <div class="lp-card span-6">
          <div class="lp-card-tag">
            <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
            </svg>
            <span>安全可控 · 最小权限</span>
          </div>
          <h3>安全可控，被管机免开端口</h3>
          <p>
            被管机只需运行轻量的非 root 只读探针，定时向主控上报指标、无需开放额外入站端口；所有主动变更与 Web SSH 统一走主控 Ed25519 SSH 密钥连接，并写入操作记录。
          </p>

          <div ref="flowRef" class="lp-dual-paths" :class="{ 'is-paused': flowPaused }">
            <!-- Channel 1: Read-only outbound telemetry -->
            <div class="lp-path-box read">
              <div class="lp-path-title">
                <span>状态采集（只读）</span>
                <span class="lp-badge-green">被管机免开端口</span>
              </div>
              <svg
                class="lp-flow-svg"
                viewBox="0 0 480 68"
                role="img"
                aria-label="状态采集通道：ohp-probe 非 root 只读 0 入站端口，每 15 秒出站上报至 ohp-api 19114 端口"
              >
                <!-- Source Node -->
                <rect x="2" y="7" width="174" height="54" rx="7" class="svg-node" />
                <circle cx="15" cy="24" r="3.5" class="svg-dot-green" />
                <text x="25" y="28" class="svg-title">ohp-probe</text>
                <text x="14" y="47" class="svg-sub">非 root 只读 · 0 入站端口</text>

                <!-- Flow Track -->
                <line x1="178" y1="34" x2="322" y2="34" class="svg-track-base" />
                <line x1="178" y1="34" x2="322" y2="34" class="svg-pulse green" />
                <polygon points="320,29.5 329,34 320,38.5" class="svg-arrow-green" />
                <text x="252" y="21" text-anchor="middle" class="svg-label-green">每 15s 出站上报</text>
                <text x="252" y="53" text-anchor="middle" class="svg-sub-dim">单向 HTTPS · Token</text>

                <!-- Target Node -->
                <rect x="332" y="7" width="146" height="54" rx="7" class="svg-node" />
                <text x="344" y="28" class="svg-title">ohp-api :19114</text>
                <text x="344" y="47" class="svg-sub">主控只读指标入库</text>
              </svg>
            </div>

            <!-- Channel 2: Controlled active SSH -->
            <div class="lp-path-box write">
              <div class="lp-path-title">
                <span>主动运维与 Web SSH</span>
                <span class="lp-badge-blue">Ed25519 + 操作记录</span>
              </div>
              <svg
                class="lp-flow-svg"
                viewBox="0 0 480 68"
                role="img"
                aria-label="主动运维通道：ohp-api 经 Ed25519 二次审批与审计，通过受控 SSH 连接目标机 22 端口"
              >
                <!-- Source Node -->
                <rect x="2" y="7" width="174" height="54" rx="7" class="svg-node" />
                <circle cx="15" cy="24" r="3.5" class="svg-dot-blue" />
                <text x="25" y="28" class="svg-title">ohp-api</text>
                <text x="14" y="47" class="svg-sub">Ed25519 · 二次审批 · 审计</text>

                <!-- Flow Track -->
                <line x1="178" y1="34" x2="322" y2="34" class="svg-track-base" />
                <line x1="178" y1="34" x2="322" y2="34" class="svg-pulse blue" />
                <polygon points="320,29.5 329,34 320,38.5" class="svg-arrow-blue" />
                <text x="252" y="21" text-anchor="middle" class="svg-label-blue">受控 SSH</text>
                <text x="252" y="53" text-anchor="middle" class="svg-sub-dim">命令审计 · 最小权限</text>

                <!-- Target Node -->
                <rect x="332" y="7" width="146" height="54" rx="7" class="svg-node" />
                <text x="344" y="28" class="svg-title">目标机 :22</text>
                <text x="344" y="47" class="svg-sub">被管宿主机 SSH</text>
              </svg>
            </div>
          </div>
        </div>

        <!-- BENTO 6 (Span 6): 11 Toggleable Modules + Dual Themes (Live Looseleaf Preview!) -->
        <div class="lp-card span-6 lp-plugin-card" :class="{ 'is-looseleaf': isLooseleafPreview }">
          <div class="lp-card-tag-row">
            <div class="lp-card-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <rect x="2" y="7" width="20" height="10" rx="5" />
                <circle cx="16" cy="12" r="3" />
              </svg>
              <span>内置插件 + Claude AI 原生核心</span>
            </div>
            <span class="lp-plugin-counter">示例模块 {{ enabledPluginCount }}/4 已开启</span>
          </div>

          <div class="lp-plugin-heading-row">
            <h3>功能模块按需开关，支持双外观</h3>
            <Transition name="lp-stamp-pop">
              <span v-if="isLooseleafPreview" class="lp-looseleaf-stamp">
                Looseleaf 纸墨模式已预览
              </span>
            </Transition>
          </div>

          <p>
            在「插件与设置 → 插件中心」可随时关闭用不到的模块，让界面保持清爽，不会删除已有数据或影响服务器上的服务。默认提供 Vercel Geist 日/夜间主题，也可一键启用 Looseleaf 纸墨手绘外观。
          </p>

          <div class="lp-plugin-list">
            <button
              v-for="p in demoPlugins"
              :key="p.id"
              type="button"
              class="lp-plugin-row"
              :class="{ 'is-theme-trigger': p.id === 'looseleaf', 'is-on': p.enabled }"
              :aria-pressed="p.enabled"
              @click="toggleDemoPlugin(p.id)"
            >
              <div class="lp-plugin-info">
                <strong>
                  {{ p.name }}
                  <em v-if="p.id === 'looseleaf'" class="lp-try-tag">
                    {{ p.enabled ? '已启用' : '点此预览' }}
                  </em>
                </strong>
                <span>{{ p.desc }}</span>
              </div>
              <span class="lp-switch" :class="{ on: p.enabled }" aria-hidden="true">
                <i />
              </span>
            </button>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
/* ==================== CONTAINER & SECTION HEADER ==================== */
.lp-container {
  max-width: 1180px;
  margin: 0 auto;
  padding: 0 24px;
}

.lp-section {
  padding: 84px 0;
}

.lp-sec-header {
  text-align: center;
  max-width: 660px;
  margin: 0 auto 44px;
}

.lp-eyebrow {
  display: inline-block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 600;
  letter-spacing: 0.08em;
  color: var(--lp-muted);
  margin-bottom: 10px;
}

.lp-sec-header h2 {
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
  font-size: clamp(1.65rem, 3vw, 2.3rem);
  font-weight: 700;
  letter-spacing: -0.035em;
  line-height: 1.2;
  color: var(--lp-text);
}

.lp-sec-header p {
  margin: 12px 0 0;
  font-size: 0.95rem;
  line-height: 1.68;
  color: var(--lp-muted);
}

.lp-ico-xs {
  width: 14px;
  height: 14px;
  flex-shrink: 0;
}

button:focus-visible {
  outline: none;
  box-shadow: var(--lp-focus-ring);
}

/* ==================== SHARED GEIST BADGES ==================== */
.lp-badge-green,
.lp-badge-blue,
.lp-badge-amber {
  display: inline-flex;
  align-items: center;
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  font-weight: 550;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid transparent;
  white-space: nowrap;
}

.lp-badge-green {
  background: var(--lp-badge-green-bg);
  color: var(--lp-badge-green-fg);
  border-color: var(--lp-badge-green-border);
}

.lp-badge-blue {
  background: var(--lp-badge-blue-bg);
  color: var(--lp-badge-blue-fg);
  border-color: var(--lp-badge-blue-border);
}

.lp-badge-amber {
  background: var(--lp-badge-amber-bg);
  color: var(--lp-badge-amber-fg);
  border-color: var(--lp-badge-amber-border);
}

/* ==================== SWISS 1PX HAIRLINE BENTO GRID ==================== */
.lp-bento {
  display: grid;
  grid-template-columns: repeat(12, minmax(0, 1fr));
  gap: 1px;
  background: var(--lp-border);
  border: 1px solid var(--lp-border);
  border-radius: 12px;
  overflow: hidden;
}

.lp-card {
  --card-surface: var(--lp-surface);
  position: relative;
  background: var(--card-surface);
  padding: 28px;
  display: flex;
  flex-direction: column;
  gap: 12px;
  transition: background 0.18s ease, color 0.24s ease, box-shadow 0.24s ease;
}

.lp-card:hover {
  --card-surface: var(--lp-surface-hover);
}

.span-7 { grid-column: span 7; }
.span-6 { grid-column: span 6; }
.span-5 { grid-column: span 5; }

.lp-card-tag {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  font-weight: 550;
  color: var(--lp-muted);
}

.lp-card h3 {
  margin: 0 !important;
  font-size: 1.16rem;
  font-weight: 650;
  letter-spacing: -0.025em;
  line-height: 1.32;
  color: var(--lp-text);
}

.lp-card p {
  margin: 0;
  font-size: 0.87rem;
  line-height: 1.68;
  color: var(--lp-muted);
}

/* ==================== BENTO 1: 2-ROW MARQUEE + THINKING WIDGET ==================== */
.lp-marquee {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 7px;
  margin-top: 2px;
  padding: 4px 0;
  overflow: hidden;
}

.lp-marquee::before,
.lp-marquee::after {
  content: '';
  position: absolute;
  top: 0;
  bottom: 0;
  width: 34px;
  z-index: 2;
  pointer-events: none;
  transition: background 0.18s ease;
}

.lp-marquee::before {
  left: 0;
  background: linear-gradient(to right, var(--card-surface) 0%, transparent 100%);
}

.lp-marquee::after {
  right: 0;
  background: linear-gradient(to left, var(--card-surface) 0%, transparent 100%);
}

.lp-marquee-row {
  overflow: hidden;
  width: 100%;
}

.lp-marquee-track {
  display: flex;
  width: max-content;
  will-change: transform;
}

.lp-marquee-track.dir-left {
  animation: lp-marquee-left 28s linear infinite;
}

.lp-marquee-track.dir-right {
  animation: lp-marquee-right 36s linear infinite;
}

.lp-marquee.is-paused .lp-marquee-track,
.lp-marquee:hover .lp-marquee-track {
  animation-play-state: paused;
}

.lp-marquee-group {
  display: flex;
  align-items: center;
  gap: 7px;
  padding-right: 7px;
  flex-shrink: 0;
}

.lp-mchip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border-radius: 6px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  white-space: nowrap;
  line-height: 1.3;
}

.lp-mchip.is-model {
  font-family: var(--vp-font-family-base);
  font-size: 0.73rem;
  font-weight: 550;
  color: var(--lp-text);
}

.lp-mchip.is-tool {
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
  color: var(--lp-muted);
}

.lp-mchip-dot {
  width: 5px;
  height: 5px;
  border-radius: 999px;
  flex-shrink: 0;
}

.lp-mchip-dot.model {
  background: var(--lp-accent);
}

.lp-mchip-dot.tool {
  background: var(--lp-badge-green-fg);
}

@keyframes lp-marquee-left {
  0% {
    transform: translateX(0);
  }
  100% {
    transform: translateX(-50%);
  }
}

@keyframes lp-marquee-right {
  0% {
    transform: translateX(-50%);
  }
  100% {
    transform: translateX(0);
  }
}

.lp-bento-widget {
  margin-top: auto;
  padding: 14px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
}

.lp-widget-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 0.76rem;
  color: var(--lp-muted);
  margin-bottom: 10px;
}

.lp-thinking-badge {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 600;
  color: var(--lp-text);
}

.lp-thinking-track {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 6px;
}

.lp-thinking-stop {
  padding: 7px 4px;
  border-radius: 6px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  color: var(--lp-muted);
  font-size: 0.75rem;
  font-weight: 550;
  cursor: pointer;
  transition: border-color 0.14s ease, background 0.14s ease, color 0.14s ease;
}

.lp-thinking-stop:hover {
  border-color: var(--lp-border-strong);
  color: var(--lp-text);
}

.lp-thinking-stop.active {
  border-color: var(--lp-border-strong);
  background: var(--lp-surface-2);
  color: var(--lp-text);
}

.lp-thinking-stop.current {
  border-color: var(--lp-btn-primary-bg);
  background: var(--lp-btn-primary-bg);
  color: var(--lp-btn-primary-fg);
}

.lp-widget-foot {
  margin-top: 10px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 0.74rem;
  color: var(--lp-muted);
}

.lp-sec-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.lp-sec-pills span {
  font-family: var(--vp-font-family-mono);
  font-size: 0.67rem;
  padding: 2px 7px;
  border-radius: 5px;
  background: var(--lp-surface);
  border: 1px solid var(--lp-border);
  color: var(--lp-muted);
}

/* ==================== BENTO 2: COMPOSE 3-STEP DIFF CARD ==================== */
.lp-diff-card {
  margin-top: auto;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  overflow: hidden;
}

.lp-diff-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 9px 12px;
  border-bottom: 1px solid var(--lp-border);
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  font-weight: 600;
  color: var(--lp-text);
}

.lp-diff-steps {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 4px;
  padding: 6px 8px;
  border-bottom: 1px solid var(--lp-border);
  background: var(--lp-surface);
}

.lp-diff-step-btn {
  padding: 5px 6px;
  border-radius: 5px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--lp-muted);
  font-size: 0.71rem;
  font-weight: 550;
  cursor: pointer;
  white-space: nowrap;
  transition: background 0.14s ease, color 0.14s ease, border-color 0.14s ease;
}

.lp-diff-step-btn:hover {
  color: var(--lp-text);
  background: var(--lp-surface-2);
}

.lp-diff-step-btn.active {
  background: var(--lp-btn-primary-bg);
  color: var(--lp-btn-primary-fg);
  border-color: var(--lp-btn-primary-bg);
}

.lp-diff-body {
  padding: 10px 12px;
  min-height: 92px;
  display: flex;
  flex-direction: column;
  justify-content: center;
  font-family: var(--vp-font-family-mono);
  font-size: 0.73rem;
  line-height: 1.55;
}

.lp-diff-lines {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.lp-diff-line {
  padding: 2px 7px;
  border-radius: 4px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.lp-diff-line.del {
  background: var(--lp-badge-red-bg);
  color: var(--lp-badge-red-fg);
}

.lp-diff-line.add {
  background: var(--lp-badge-green-bg);
  color: var(--lp-badge-green-fg);
}

.lp-diff-line.info {
  background: var(--lp-badge-blue-bg);
  color: var(--lp-badge-blue-fg);
}

.lp-diff-line.warn {
  background: var(--lp-badge-amber-bg);
  color: var(--lp-badge-amber-fg);
}

.lp-diff-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 8px 12px;
  border-top: 1px solid var(--lp-border);
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
  color: var(--lp-muted);
}

/* ==================== BENTO 3: INTERACTIVE DNS PROXY TOGGLE & CHAIN ==================== */
.lp-dns-list {
  margin-top: auto;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.lp-dns-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  transition: border-color 0.2s ease, background 0.2s ease;
}

.lp-dns-row.is-interactive.is-proxied {
  border-color: var(--lp-badge-amber-border);
  background: var(--lp-surface);
}

.lp-dns-meta {
  min-width: 0;
}

.lp-dns-meta strong {
  display: block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.79rem;
  font-weight: 600;
  color: var(--lp-text);
}

.lp-dns-meta span {
  font-size: 0.72rem;
  color: var(--lp-muted);
}

.lp-dns-status {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  transition: color 0.18s ease;
}

.lp-dns-status.protected {
  color: var(--lp-badge-green-fg);
}

.lp-dns-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--lp-badge-red-fg);
  flex-shrink: 0;
  transition: background 0.18s ease;
}

.lp-dns-status.protected .lp-dns-dot {
  background: var(--lp-badge-green-fg);
}

.lp-proxy-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.69rem;
  font-weight: 600;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid transparent;
  white-space: nowrap;
  cursor: pointer;
  flex-shrink: 0;
  transition: background 0.18s ease, color 0.18s ease, border-color 0.18s ease, transform 0.14s ease;
}

.lp-proxy-btn:active {
  transform: scale(0.96);
}

.lp-proxy-btn.is-off {
  background: var(--lp-badge-blue-bg);
  color: var(--lp-badge-blue-fg);
  border-color: var(--lp-badge-blue-border);
}

.lp-proxy-btn.is-off:hover {
  border-color: var(--lp-badge-blue-fg);
}

.lp-proxy-btn.is-on {
  background: var(--lp-badge-amber-bg);
  color: var(--lp-badge-amber-fg);
  border-color: var(--lp-badge-amber-border);
}

.lp-proxy-btn.is-on:hover {
  border-color: var(--lp-badge-amber-fg);
}

.lp-chain-strip {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 10px 13px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  font-weight: 550;
  color: var(--lp-text);
  transition: border-color 0.2s ease;
}

.lp-chain-node {
  padding: 2px 6px;
  border-radius: 5px;
  transition: background 0.2s ease, color 0.2s ease;
}

.lp-chain-strip.is-proxied .lp-chain-node.is-edge {
  background: var(--lp-badge-amber-bg);
  color: var(--lp-badge-amber-fg);
}

.lp-chain-flow {
  display: inline-flex;
  align-items: center;
  gap: 1px;
  color: var(--lp-dim);
  font-size: 0.85rem;
  line-height: 1;
}

.lp-chain-flow i {
  font-style: normal;
  animation: lp-chevron-pulse 1.5s ease-in-out infinite;
}

.lp-chain-flow i.c2 {
  animation-delay: 0.28s;
}

.lp-chain-strip.is-paused .lp-chain-flow i {
  animation-play-state: paused;
}

@keyframes lp-chevron-pulse {
  0%,
  100% {
    opacity: 0.3;
    transform: translateX(0);
  }
  50% {
    opacity: 1;
    color: var(--lp-accent);
    transform: translateX(1.5px);
  }
}

/* ==================== BENTO 4: SINGLE-HOST GOVERNANCE ==================== */
.lp-gov-groups {
  margin-top: auto;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 9px;
}

.lp-gov-group {
  padding: 11px 12px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  text-align: left;
  cursor: pointer;
  transition: border-color 0.15s ease, background 0.15s ease;
}

.lp-gov-group:hover {
  border-color: var(--lp-border-strong);
  background: var(--lp-surface-2);
}

.lp-gov-group.active {
  border-color: var(--lp-btn-primary-bg);
  background: var(--lp-surface);
}

.lp-gov-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  margin-bottom: 7px;
}

.lp-gov-title {
  display: block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.71rem;
  font-weight: 600;
  color: var(--lp-muted);
}

.lp-gov-group.active .lp-gov-title {
  color: var(--lp-text);
}

.lp-gov-indicator {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--lp-border-strong);
  transition: background 0.16s ease;
}

.lp-gov-group.active .lp-gov-indicator {
  background: var(--lp-accent);
}

.lp-gov-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.lp-gov-chips span {
  font-size: 0.71rem;
  padding: 2px 7px;
  border-radius: 5px;
  background: var(--lp-surface);
  border: 1px solid var(--lp-border);
  color: var(--lp-text);
}

.lp-gov-group.active .lp-gov-chips span {
  background: var(--lp-bg-alt);
}

.lp-gov-guardrail {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 9px 12px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  font-size: 0.74rem;
}

.lp-guardrail-tag {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
  font-weight: 600;
  color: var(--lp-badge-green-fg);
  white-space: nowrap;
}

.lp-guardrail-text {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  color: var(--lp-text);
}

/* ==================== BENTO 5: DUAL-CHANNEL ANIMATED SVG FLOW ==================== */
.lp-dual-paths {
  margin-top: auto;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.lp-path-box {
  padding: 12px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
}

.lp-path-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 0.79rem;
  font-weight: 600;
  color: var(--lp-text);
  margin-bottom: 8px;
}

.lp-flow-svg {
  display: block;
  width: 100%;
  height: auto;
  overflow: visible;
}

.svg-node {
  fill: var(--lp-surface);
  stroke: var(--lp-border-strong);
  stroke-width: 1;
}

.svg-title {
  font-family: var(--vp-font-family-mono);
  font-size: 11.5px;
  font-weight: 650;
  fill: var(--lp-text);
}

.svg-sub {
  font-family: var(--vp-font-family-base);
  font-size: 9.5px;
  fill: var(--lp-muted);
}

.svg-sub-dim {
  font-family: var(--vp-font-family-mono);
  font-size: 8.8px;
  fill: var(--lp-dim);
}

.svg-dot-green {
  fill: var(--lp-badge-green-fg);
}

.svg-dot-blue {
  fill: var(--lp-badge-blue-fg);
}

.svg-track-base {
  stroke: var(--lp-border);
  stroke-width: 1.5;
}

.svg-pulse {
  fill: none;
  stroke-width: 2;
  stroke-linecap: round;
  stroke-dasharray: 6 8;
  animation: lp-svg-flow 1.2s linear infinite;
}

.svg-pulse.green {
  stroke: var(--lp-badge-green-fg);
}

.svg-pulse.blue {
  stroke: var(--lp-badge-blue-fg);
  animation-duration: 1.45s;
}

.lp-dual-paths.is-paused .svg-pulse {
  animation-play-state: paused;
}

.svg-arrow-green {
  fill: var(--lp-badge-green-fg);
}

.svg-arrow-blue {
  fill: var(--lp-badge-blue-fg);
}

.svg-label-green {
  font-family: var(--vp-font-family-mono);
  font-size: 9.8px;
  font-weight: 600;
  fill: var(--lp-badge-green-fg);
}

.svg-label-blue {
  font-family: var(--vp-font-family-mono);
  font-size: 9.8px;
  font-weight: 600;
  fill: var(--lp-badge-blue-fg);
}

@keyframes lp-svg-flow {
  from {
    stroke-dashoffset: 28;
  }
  to {
    stroke-dashoffset: 0;
  }
}

/* ==================== BENTO 6: PLUGINS + LIVE LOOSELEAF THEME TRANSFORM ==================== */
.lp-card-tag-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.lp-plugin-counter {
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  color: var(--lp-text);
  white-space: nowrap;
  transition: background 0.24s ease, border-color 0.24s ease, color 0.24s ease, box-shadow 0.24s ease;
}

.lp-plugin-heading-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.lp-looseleaf-stamp {
  display: inline-flex;
  align-items: center;
  padding: 3px 9px;
  border-radius: 5px;
  border: 1.5px dashed rgba(148, 85, 8, 0.76);
  background: rgba(243, 220, 122, 0.52);
  color: #784f22;
  font-family: 'Shantell Sans', 'LXGW WenKai', 'Kaiti SC', 'STKaiti', 'KaiTi', var(--vp-font-family-base);
  font-size: 0.72rem;
  font-weight: 650;
  letter-spacing: 0.01em;
  transform: rotate(-2.8deg);
  box-shadow: 1.5px 1.5px 0 rgba(28, 25, 21, 0.65);
  white-space: nowrap;
}

.lp-plugin-list {
  margin-top: auto;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.lp-plugin-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  text-align: left;
  cursor: pointer;
  transition: border-color 0.16s ease, background 0.16s ease, box-shadow 0.16s ease, transform 0.12s ease;
}

.lp-plugin-row:hover {
  border-color: var(--lp-border-strong);
  background: var(--lp-surface-2);
}

.lp-plugin-info {
  min-width: 0;
}

.lp-plugin-info strong {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
  font-size: 0.79rem;
  font-weight: 600;
  color: var(--lp-text);
}

.lp-plugin-info span {
  display: block;
  margin-top: 2px;
  font-size: 0.7rem;
  color: var(--lp-muted);
}

.lp-try-tag {
  font-style: normal;
  font-family: var(--vp-font-family-mono);
  font-size: 0.62rem;
  font-weight: 600;
  padding: 1px 5px;
  border-radius: 4px;
  border: 1px solid var(--lp-badge-amber-border);
  background: var(--lp-badge-amber-bg);
  color: var(--lp-badge-amber-fg);
}

.lp-switch {
  box-sizing: border-box;
  width: 36px;
  height: 22px;
  border-radius: 999px;
  border: 1px solid transparent;
  background: var(--lp-border-strong);
  padding: 2px;
  display: inline-flex;
  align-items: center;
  transition: background 0.16s ease, border-color 0.16s ease;
  flex-shrink: 0;
}

.lp-switch i {
  width: 16px;
  height: 16px;
  border-radius: 999px;
  background: var(--lp-surface);
  transition: transform 0.16s ease, background 0.16s ease;
}

.lp-switch.on {
  background: var(--lp-btn-primary-bg);
}

.lp-switch.on i {
  background: var(--lp-btn-primary-fg);
  transform: translateX(14px);
}

/* ---- Authentic OH Pilot Looseleaf Paper & Ink Transformation (Light) ---- */
.lp-card.is-looseleaf {
  background-color: #f5efe0;
  background-image: radial-gradient(circle, rgba(28, 25, 21, 0.14) 1.05px, transparent 1.15px);
  background-size: 20px 20px;
  background-position: 6px 6px;
  box-shadow: inset 0 0 0 1.5px rgba(28, 25, 21, 0.55);
}

.lp-card.is-looseleaf::after {
  content: '';
  position: absolute;
  inset: 7px;
  border-radius: 7px;
  border: 1.5px dashed rgba(28, 25, 21, 0.28);
  pointer-events: none;
}

.lp-card.is-looseleaf:hover {
  background-color: #f5efe0;
}

.lp-card.is-looseleaf .lp-card-tag {
  color: #696156;
}

.lp-card.is-looseleaf h3 {
  color: #1c1915;
  font-family: 'Shantell Sans', 'LXGW WenKai', 'Kaiti SC', 'STKaiti', 'KaiTi', var(--vp-font-family-base);
  letter-spacing: 0.005em;
}

.lp-card.is-looseleaf p {
  color: #3f3931;
}

.lp-card.is-looseleaf .lp-plugin-counter {
  border: 1.5px solid rgba(28, 25, 21, 0.72);
  background: rgba(243, 220, 122, 0.5);
  color: #1c1915;
  box-shadow: 1.5px 1.5px 0 rgba(28, 25, 21, 0.76);
}

.lp-card.is-looseleaf .lp-plugin-row {
  background: #fdfaf2;
  border: 1.5px solid rgba(28, 25, 21, 0.68);
  border-radius: 6px;
  box-shadow: 2px 2px 0 rgba(28, 25, 21, 0.78);
}

.lp-card.is-looseleaf .lp-plugin-row:hover {
  background: #f7f1e1;
  border-color: rgba(28, 25, 21, 0.9);
  transform: translate(-0.5px, -0.5px);
  box-shadow: 3px 3px 0 rgba(28, 25, 21, 0.86);
}

.lp-card.is-looseleaf .lp-plugin-row:active {
  transform: translate(1.5px, 1.5px);
  box-shadow: none;
}

.lp-card.is-looseleaf .lp-plugin-info strong {
  color: #1c1915;
}

.lp-card.is-looseleaf .lp-plugin-info span {
  color: #696156;
}

.lp-card.is-looseleaf .lp-try-tag {
  border-color: rgba(36, 90, 79, 0.72);
  background: rgba(36, 90, 79, 0.14);
  color: #245a4f;
}

.lp-card.is-looseleaf .lp-switch {
  background: rgba(28, 25, 21, 0.22);
  border: 1px solid rgba(28, 25, 21, 0.65);
}

.lp-card.is-looseleaf .lp-switch i {
  background: #fdfaf2;
}

.lp-card.is-looseleaf .lp-switch.on {
  background: #245a4f;
  border-color: #1c483f;
}

.lp-card.is-looseleaf .lp-switch.on i {
  background: #fdfaf2;
}

/* ---- Authentic OH Pilot Looseleaf Paper & Ink Transformation (Dark Draftbook) ---- */
:root.dark .lp-card.is-looseleaf {
  background-color: #15181e;
  background-image: radial-gradient(circle, rgba(236, 229, 213, 0.14) 1.05px, transparent 1.15px);
  box-shadow: inset 0 0 0 1.5px rgba(236, 229, 213, 0.45);
}

:root.dark .lp-card.is-looseleaf::after {
  border-color: rgba(236, 229, 213, 0.24);
}

:root.dark .lp-card.is-looseleaf:hover {
  background-color: #15181e;
}

:root.dark .lp-card.is-looseleaf .lp-card-tag {
  color: #948d80;
}

:root.dark .lp-card.is-looseleaf h3 {
  color: #ece5d5;
}

:root.dark .lp-card.is-looseleaf p {
  color: #c5beb0;
}

:root.dark .lp-card.is-looseleaf .lp-plugin-counter {
  border-color: rgba(236, 229, 213, 0.56);
  background: rgba(234, 204, 108, 0.22);
  color: #ece5d5;
  box-shadow: 1.5px 1.5px 0 rgba(5, 7, 10, 0.9);
}

:root.dark .lp-card.is-looseleaf .lp-looseleaf-stamp {
  border-color: rgba(229, 178, 91, 0.68);
  background: rgba(229, 178, 91, 0.18);
  color: #e5b25b;
  box-shadow: 1.5px 1.5px 0 rgba(5, 7, 10, 0.88);
}

:root.dark .lp-card.is-looseleaf .lp-plugin-row {
  background: #1c2028;
  border-color: rgba(236, 229, 213, 0.5);
  box-shadow: 2px 2px 0 rgba(5, 7, 10, 0.92);
}

:root.dark .lp-card.is-looseleaf .lp-plugin-row:hover {
  background: #232833;
  border-color: rgba(236, 229, 213, 0.78);
  box-shadow: 3px 3px 0 rgba(5, 7, 10, 0.96);
}

:root.dark .lp-card.is-looseleaf .lp-plugin-info strong {
  color: #ece5d5;
}

:root.dark .lp-card.is-looseleaf .lp-plugin-info span {
  color: #948d80;
}

:root.dark .lp-card.is-looseleaf .lp-try-tag {
  border-color: rgba(108, 183, 164, 0.68);
  background: rgba(108, 183, 164, 0.18);
  color: #6cb7a4;
}

:root.dark .lp-card.is-looseleaf .lp-switch {
  background: rgba(236, 229, 213, 0.18);
  border-color: rgba(236, 229, 213, 0.5);
}

:root.dark .lp-card.is-looseleaf .lp-switch i {
  background: #ece5d5;
}

:root.dark .lp-card.is-looseleaf .lp-switch.on {
  background: #6cb7a4;
  border-color: #7fc6b4;
}

:root.dark .lp-card.is-looseleaf .lp-switch.on i {
  background: #101514;
}

/* ==================== MICRO TRANSITIONS ==================== */
.lp-step-swap-enter-active,
.lp-step-swap-leave-active {
  transition: opacity 0.16s ease, transform 0.16s ease;
}

.lp-step-swap-enter-from {
  opacity: 0;
  transform: translateY(4px);
}

.lp-step-swap-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}

.lp-stamp-pop-enter-active,
.lp-stamp-pop-leave-active {
  transition: opacity 0.2s ease, transform 0.22s cubic-bezier(0.22, 1, 0.36, 1);
}

.lp-stamp-pop-enter-from,
.lp-stamp-pop-leave-to {
  opacity: 0;
  transform: rotate(-7deg) scale(0.9);
}

/* ==================== RESPONSIVE ==================== */
@media (max-width: 1024px) {
  .span-7,
  .span-6,
  .span-5 {
    grid-column: span 12;
  }
}

@media (max-width: 640px) {
  .lp-container {
    padding: 0 16px;
  }

  .lp-section {
    padding: 60px 0;
  }

  .lp-card {
    padding: 20px 16px;
  }

  .lp-gov-groups,
  .lp-plugin-list {
    grid-template-columns: 1fr;
  }

  .lp-dns-row {
    flex-wrap: wrap;
  }

  .lp-diff-steps {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }

  .lp-diff-step-btn {
    font-size: 0.67rem;
    padding: 5px 4px;
  }

  .lp-chain-strip {
    font-size: 0.7rem;
    padding: 9px 10px;
  }
}

/* ==================== REDUCED MOTION ==================== */
@media (prefers-reduced-motion: reduce) {
  .lp-marquee::before,
  .lp-marquee::after {
    display: none;
  }

  .lp-marquee-track {
    animation: none !important;
    width: 100%;
  }

  .lp-marquee-group {
    flex-wrap: wrap;
    padding-right: 0;
  }

  .lp-marquee-group.is-dup {
    display: none;
  }

  .lp-chain-flow i,
  .svg-pulse {
    animation: none !important;
  }

  .svg-pulse {
    stroke-dashoffset: 0;
  }

  .lp-step-swap-enter-active,
  .lp-step-swap-leave-active,
  .lp-stamp-pop-enter-active,
  .lp-stamp-pop-leave-active {
    transition: none !important;
  }
}
</style>
