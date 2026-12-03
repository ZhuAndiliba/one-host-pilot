<script setup lang="ts">
import { ref, computed } from 'vue'
import { withBase } from 'vitepress'

type PreviewTab = 'overview' | 'claude' | 'ssh' | 'topology'
type FlowMode = 'all' | 'probe' | 'ssh' | 'mcp'
type InstallTab = 'bootstrap' | 'ghcr' | 'source'

const activePreview = ref<PreviewTab>('overview')
const activeFlow = ref<FlowMode>('all')
const activeInstall = ref<InstallTab>('bootstrap')

// Interactive Hero Claude Diff approval state
const approvalState = ref<'pending' | 'approved' | 'rejected'>('pending')

// Interactive Bento Thinking slider state
const thinkingLevels = [
  { id: 'off', label: '关闭', desc: '零思考开销，极速响应' },
  { id: 'low', label: '轻度', desc: '日常只读巡检' },
  { id: 'medium', label: '均衡', desc: '默认多步诊断' },
  { id: 'high', label: '深度', desc: '跨容器与网络排障' },
  { id: 'max', label: '极限', desc: '复杂架构级根因分析' },
] as const
const thinkingIndex = ref(3)
const currentThinking = computed(() => thinkingLevels[thinkingIndex.value])

// Interactive Bento microkernel plugin toggles
const demoPlugins = ref([
  { id: 'web-ssh', name: 'Web SSH 网页终端', desc: 'xterm.js + Ed25519', enabled: true },
  { id: 'domains', name: '多账号域名资产', desc: 'Cloudflare · 阿里云', enabled: true },
  { id: 'bt-panel', name: '宝塔面板桥接', desc: '按机独立凭据', enabled: true },
  { id: 'looseleaf', name: 'Looseleaf 纸墨主题', desc: '手绘墨线外观层', enabled: false },
])

function toggleDemoPlugin(id: string) {
  const item = demoPlugins.value.find((p) => p.id === id)
  if (item) item.enabled = !item.enabled
}

// Copy buttons
const heroCopied = ref(false)
const installCopied = ref(false)

const heroCommand =
  'curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash'

const installCommands: Record<InstallTab, { title: string; subtitle: string; code: string }> = {
  bootstrap: {
    title: '一键引导脚本（推荐）',
    subtitle: '自动下载 GHCR 编排、生成 0600 随机密钥 .env 并启动 4 容器，已有 .env 绝不覆盖。',
    code: `curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash`,
  },
  ghcr: {
    title: '纯镜像 Docker Compose',
    subtitle: '免克隆代码、免手动 ssh-keygen，首次启动 ohp-api 自动初始化主控 Ed25519 密钥对。',
    code: `mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml -o docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/.env.docker.example -o .env && chmod 600 .env
# 编辑 .env 替换强随机密钥后启动：
docker compose --env-file .env pull && docker compose --env-file .env up -d`,
  },
  source: {
    title: '源码本地构建',
    subtitle: '适合二次开发或离线环境自建镜像（amd64 / arm64 自动交叉编译探针产物）。',
    code: `git clone https://github.com/ZhuAndiliba/one-host-pilot.git && cd one-host-pilot
cp .env.docker.example /etc/ohp/docker.env && chmod 600 /etc/ohp/docker.env
docker compose --env-file /etc/ohp/docker.env up -d --build`,
  },
}

async function copyText(text: string, target: 'hero' | 'install') {
  try {
    await navigator.clipboard.writeText(text)
    if (target === 'hero') {
      heroCopied.value = true
      setTimeout(() => (heroCopied.value = false), 2000)
    } else {
      installCopied.value = true
      setTimeout(() => (installCopied.value = false), 2000)
    }
  } catch {
    // ignore clipboard failures in restricted contexts
  }
}

// Mouse spotlight tracking for bento cards
function onCardMove(e: MouseEvent) {
  const el = e.currentTarget as HTMLElement | null
  if (!el) return
  const rect = el.getBoundingClientRect()
  el.style.setProperty('--mx', `${e.clientX - rect.left}px`)
  el.style.setProperty('--my', `${e.clientY - rect.top}px`)
}

const flowMeta: Record<
  FlowMode,
  {
    summary: string
    activeNodes: string[]
  }
> = {
  all: {
    summary: '4 个独立容器通过内部桥接网络 ohp-net 协作，数据库与 Claude 运行时均不向宿主机暴露任何端口。',
    activeNodes: ['web', 'api', 'pg', 'claude'],
  },
  probe: {
    summary: '被管机运行非 root ohp-probe（零监听端口），每 15 秒纯出站上报至 :19114；该端口对所有管理/AI 路由恒返回 404。',
    activeNodes: ['api', 'pg'],
  },
  ssh: {
    summary: '所有写操作与 Web SSH 均经 ohp-web → ohp-api，由主控专用 Ed25519 私钥 + known_hosts TOFU 校验后执行并写入只追加审计表。',
    activeNodes: ['web', 'api', 'pg'],
  },
  mcp: {
    summary: 'ohp-claude 为非 root (uid=1000) + CapDrop ALL 沙箱，无 SSH 私钥与 DB 密钥，仅凭单次短生命周期 X-OHP-Run-Token 调用 POST /api/v1/mcp。',
    activeNodes: ['web', 'api', 'claude'],
  },
}

function isNodeHighlighted(nodeId: string) {
  return flowMeta[activeFlow.value].activeNodes.includes(nodeId)
}

function jumpToClaudeDiagnosis() {
  approvalState.value = 'pending'
  activePreview.value = 'claude'
}
</script>

<template>
  <div class="ohp-lp">
    <!-- ==================== HERO ==================== -->
    <section class="lp-hero">
      <div class="lp-hero-bg" aria-hidden="true">
        <div class="lp-hero-grid" />
        <div class="lp-hero-glow lp-hero-glow-1" />
        <div class="lp-hero-glow lp-hero-glow-2" />
      </div>

      <div class="lp-container lp-hero-inner">
        <a class="lp-pill-badge" :href="withBase('/guide/claude-ai.html')">
          <span class="lp-pulse-dot" />
          <span>4 容器物理隔离 · 原生 Claude Code 运维中枢 · 个人非商业免费</span>
          <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path d="M5 12h14m-6-6 6 6-6 6" />
          </svg>
        </a>

        <h1 class="lp-hero-title">
          一台主控，优雅掌控<br />
          <span class="lp-gradient-text">每一台 Linux 服务器</span>
        </h1>

        <p class="lp-hero-sub">
          告别臃肿面板与黑盒 Agent。以非 root 零端口只读探针、浏览器 Web SSH、四层服务拓扑与独立容器 Claude Code，构建透明、可控、可审计的个人多机运维控制面。
        </p>

        <div class="lp-hero-actions">
          <a class="lp-btn lp-btn-primary" :href="withBase('/guide/quick-start.html')">
            <span>30 秒快速部署</span>
            <svg class="lp-ico-sm" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M5 12h14m-6-6 6 6-6 6" />
            </svg>
          </a>

          <a class="lp-btn lp-btn-demo" :href="withBase('/demo/')" target="_self">
            <span class="lp-demo-dot" />
            <span>在线体验互动 Demo</span>
          </a>

          <a
            class="lp-btn lp-btn-ghost"
            href="https://github.com/ZhuAndiliba/one-host-pilot"
            target="_blank"
            rel="noopener noreferrer"
          >
            <svg class="lp-ico-sm" viewBox="0 0 24 24" fill="currentColor">
              <path
                d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.53 1.032 1.53 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0 1 12 6.844a9.59 9.59 0 0 1 2.504.337c1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.02 10.02 0 0 0 22 12.017C22 6.484 17.522 2 12 2Z"
              />
            </svg>
            <span>GitHub</span>
          </a>
        </div>

        <!-- 1-Line Copyable Quick Install Bar -->
        <div class="lp-cmd-pill">
          <span class="lp-cmd-prompt">$</span>
          <code class="lp-cmd-text">{{ heroCommand }}</code>
          <button
            type="button"
            class="lp-copy-btn"
            :class="{ copied: heroCopied }"
            @click="copyText(heroCommand, 'hero')"
          >
            <svg
              v-if="!heroCopied"
              class="lp-ico-xs"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2"
            >
              <rect x="9" y="9" width="13" height="13" rx="2" />
              <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
            </svg>
            <svg
              v-else
              class="lp-ico-xs"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="2.4"
            >
              <path d="M20 6 9 17l-5-5" />
            </svg>
            <span>{{ heroCopied ? '已复制' : '复制' }}</span>
          </button>
        </div>

        <!-- ==================== HERO INTERACTIVE SHOWCASE WINDOW ==================== -->
        <div class="lp-showcase-outer">
          <div class="lp-showcase-shine" aria-hidden="true" />
          <div class="lp-window">
            <!-- Window Top Bar -->
            <div class="lp-window-bar">
              <div class="lp-window-dots" aria-hidden="true">
                <span class="dot-r" />
                <span class="dot-y" />
                <span class="dot-g" />
              </div>

              <div class="lp-preview-tabs" role="tablist" aria-label="产品界面预览">
                <button
                  type="button"
                  role="tab"
                  :aria-selected="activePreview === 'overview'"
                  class="lp-ptab"
                  :class="{ active: activePreview === 'overview' }"
                  @click="activePreview = 'overview'"
                >
                  服务器总览
                </button>
                <button
                  type="button"
                  role="tab"
                  :aria-selected="activePreview === 'claude'"
                  class="lp-ptab"
                  :class="{ active: activePreview === 'claude' }"
                  @click="activePreview = 'claude'"
                >
                  Claude AI + 直播终端
                </button>
                <button
                  type="button"
                  role="tab"
                  :aria-selected="activePreview === 'ssh'"
                  class="lp-ptab"
                  :class="{ active: activePreview === 'ssh' }"
                  @click="activePreview = 'ssh'"
                >
                  Web SSH
                </button>
                <button
                  type="button"
                  role="tab"
                  :aria-selected="activePreview === 'topology'"
                  class="lp-ptab"
                  :class="{ active: activePreview === 'topology' }"
                  @click="activePreview = 'topology'"
                >
                  服务拓扑与 DNS
                </button>
              </div>

              <div class="lp-window-addr">ops.example.com</div>
            </div>

            <!-- Window Body -->
            <div class="lp-window-body">
              <!-- TAB 1: SERVERS OVERVIEW -->
              <div v-if="activePreview === 'overview'" class="lp-mock-shell">
                <aside class="lp-mock-sidebar">
                  <div class="lp-mock-brand">
                    <span class="lp-mock-logo-dot" />
                    <span>OH Pilot</span>
                  </div>
                  <div class="lp-mock-nav">
                    <div class="lp-mock-nav-item active">服务器总览</div>
                    <div class="lp-mock-nav-item" @click="activePreview = 'topology'">服务总览</div>
                    <div class="lp-mock-nav-item" @click="activePreview = 'topology'">域名资产</div>
                    <div class="lp-mock-nav-item">插件与设置</div>
                  </div>
                  <button
                    type="button"
                    class="lp-mock-claude-btn"
                    @click="activePreview = 'claude'"
                  >
                    <span class="lp-spark" />
                    <span>Claude AI</span>
                    <span class="lp-mini-tag">CLI</span>
                  </button>
                </aside>

                <div class="lp-mock-main">
                  <div class="lp-mock-kpi-bar">
                    <div class="lp-kpi">
                      <span class="lp-kpi-label">纳管主机</span>
                      <span class="lp-kpi-val">2<small>/3 在线</small></span>
                    </div>
                    <div class="lp-kpi">
                      <span class="lp-kpi-label">容器实例</span>
                      <span class="lp-kpi-val">11<small> 运行中</small></span>
                    </div>
                    <div class="lp-kpi">
                      <span class="lp-kpi-label">活跃异常</span>
                      <span class="lp-kpi-val text-amber">2<small> 待处理</small></span>
                    </div>
                    <div class="lp-kpi">
                      <span class="lp-kpi-label">探针安全</span>
                      <span class="lp-kpi-val text-green">0<small> 监听端口</small></span>
                    </div>
                  </div>

                  <div class="lp-host-cards">
                    <!-- Host 1 -->
                    <div class="lp-host-card">
                      <div class="lp-hc-top">
                        <div class="lp-hc-name">
                          <span class="lp-status-dot green" />
                          <strong>hk-edge-01</strong>
                        </div>
                        <span class="lp-hc-tier tier-full">full_access</span>
                      </div>
                      <div class="lp-hc-meta">203.0.113.10 · Ubuntu 24.04 · aarch64</div>
                      <div class="lp-meters">
                        <div class="lp-meter">
                          <span>CPU</span>
                          <div class="lp-bar"><i style="width: 18%" /></div>
                          <b>18%</b>
                        </div>
                        <div class="lp-meter">
                          <span>内存</span>
                          <div class="lp-bar"><i style="width: 42%" /></div>
                          <b>42%</b>
                        </div>
                        <div class="lp-meter">
                          <span>磁盘</span>
                          <div class="lp-bar"><i style="width: 31%" /></div>
                          <b>31%</b>
                        </div>
                      </div>
                      <div class="lp-hc-foot">
                        <span class="lp-chip-ok">Docker 5/5</span>
                        <span class="lp-chip-ok">Nginx 3 站点</span>
                        <button type="button" class="lp-chip-act" @click="activePreview = 'ssh'">
                          Web SSH
                        </button>
                      </div>
                    </div>

                    <!-- Host 2 (clickable anomaly!) -->
                    <div class="lp-host-card warn">
                      <div class="lp-hc-top">
                        <div class="lp-hc-name">
                          <span class="lp-status-dot green" />
                          <strong>sg-app-01</strong>
                        </div>
                        <span class="lp-hc-tier tier-confirm">confirm_write</span>
                      </div>
                      <div class="lp-hc-meta">198.51.100.24 · Debian 12 · x86_64</div>
                      <div class="lp-meters">
                        <div class="lp-meter">
                          <span>CPU</span>
                          <div class="lp-bar"><i style="width: 34%" /></div>
                          <b>34%</b>
                        </div>
                        <div class="lp-meter">
                          <span>内存</span>
                          <div class="lp-bar"><i style="width: 61%" /></div>
                          <b>61%</b>
                        </div>
                        <div class="lp-meter">
                          <span>/data</span>
                          <div class="lp-bar warn"><i style="width: 88%" /></div>
                          <b class="text-amber">88%</b>
                        </div>
                      </div>
                      <div class="lp-hc-foot">
                        <button
                          type="button"
                          class="lp-anomaly-pill"
                          @click="jumpToClaudeDiagnosis"
                          title="点击用 Claude AI 排查"
                        >
                          billing-worker 已退出 → AI 排查
                        </button>
                      </div>
                    </div>

                    <!-- Host 3 (disconnected semantic rule #3) -->
                    <div class="lp-host-card offline">
                      <div class="lp-hc-top">
                        <div class="lp-hc-name">
                          <span class="lp-status-dot red" />
                          <strong>tokyo-db-01</strong>
                        </div>
                        <span class="lp-hc-tier tier-ro">read_only</span>
                      </div>
                      <div class="lp-hc-meta">192.0.2.88 · 探针断联 6 分钟（快照已冻结）</div>
                      <div class="lp-meters">
                        <div class="lp-meter">
                          <span>CPU</span>
                          <div class="lp-bar muted"><i style="width: 0%" /></div>
                          <b class="text-muted">缺测</b>
                        </div>
                        <div class="lp-meter">
                          <span>内存</span>
                          <div class="lp-bar muted"><i style="width: 58%" /></div>
                          <b class="text-muted">冻结 58%</b>
                        </div>
                        <div class="lp-meter">
                          <span>写保护</span>
                          <div class="lp-bar danger"><i style="width: 100%" /></div>
                          <b class="text-red">409 拦截</b>
                        </div>
                      </div>
                      <div class="lp-hc-foot">
                        <span class="lp-chip-danger">断联 ≠ 故障恢复</span>
                        <span class="lp-chip-muted">保留历史异常</span>
                      </div>
                    </div>
                  </div>
                </div>
              </div>

              <!-- TAB 2: CLAUDE AI + LIVE PIP TERMINAL -->
              <div v-else-if="activePreview === 'claude'" class="lp-mock-claude">
                <div class="lp-claude-chat">
                  <div class="lp-claude-head">
                    <div class="lp-claude-head-left">
                      <span class="lp-spark" />
                      <strong>Claude AI 运维中枢</strong>
                      <span class="lp-badge-green">ohp-claude · 2.1.335</span>
                    </div>
                    <div class="lp-claude-head-right">
                      <span class="lp-ctx-pill">8.1k ctx</span>
                      <span class="lp-effort-pill">深度思考 · high</span>
                    </div>
                  </div>

                  <div class="lp-chat-user">
                    排查 sg-app-01 上退出的 billing-worker 容器，确认原因后帮我重启。
                  </div>

                  <div class="lp-chat-assistant">
                    <div class="lp-tool-trace">
                      <span class="lp-trace-dot" />
                      <code>ssh_readonly_inspect</code>
                      <span class="lp-trace-meta">sg-app-01 · 0.42s · MCP 实时流</span>
                    </div>
                    <p>
                      已定位到 <code>billing-worker</code> 在 4 分钟前因 <strong>OOMKilled (Exit 137)</strong> 退出；当前内存余量 6.2 GB 充足，可安全重启。由于 <code>sg-app-01</code> 策略为 <code>confirm_write</code>，执行前需你确认：
                    </p>

                    <!-- Interactive Approval Card -->
                    <div class="lp-approval-card" :class="approvalState">
                      <div class="lp-approval-head">
                        <span>写操作审批 · sg-app-01</span>
                        <code>docker restart billing-worker</code>
                      </div>
                      <div v-if="approvalState === 'pending'" class="lp-approval-actions">
                        <button
                          type="button"
                          class="lp-app-btn approve"
                          @click="approvalState = 'approved'"
                        >
                          批准执行
                        </button>
                        <button
                          type="button"
                          class="lp-app-btn reject"
                          @click="approvalState = 'rejected'"
                        >
                          拒绝
                        </button>
                      </div>
                      <div v-else-if="approvalState === 'approved'" class="lp-approval-result ok">
                        <span>✓ 已通过审批并重启 billing-worker（Up 2s），操作已写入审计流水。</span>
                        <button type="button" class="lp-reset-link" @click="approvalState = 'pending'">
                          重演
                        </button>
                      </div>
                      <div v-else class="lp-approval-result denied">
                        <span>已拒绝该写操作，容器状态保持不变并记入审计流水。</span>
                        <button type="button" class="lp-reset-link" @click="approvalState = 'pending'">
                          重演
                        </button>
                      </div>
                    </div>
                  </div>
                </div>

                <!-- Live Floating PiP Terminal -->
                <div class="lp-pip-terminal">
                  <div class="lp-pip-bar">
                    <span class="lp-live-pill"><i /> LIVE PiP</span>
                    <span>sg-app-01 · ssh_readonly_inspect</span>
                  </div>
                  <pre v-pre class="lp-term-code"><span class="t-dim">[ssh]</span> <span class="t-cyan">$ docker ps -a --filter name=billing-worker</span>
NAMES            STATUS                      PORTS
billing-worker   <span class="t-red">Exited (137) 4 minutes ago</span>

<span class="t-dim">[ssh]</span> <span class="t-cyan">$ docker inspect --format '{{.State.OOMKilled}}' billing-worker</span>
<span class="t-amber">true</span>

<span class="t-dim">[ssh]</span> <span class="t-cyan">$ free -h | head -n 2</span>
               total    used    free   available
Mem:            15Gi   8.9Gi   1.4Gi       <span class="t-green">6.2Gi</span>

<span class="t-green">✓ 命令执行完成 · 耗时 420ms · 令牌已自动吊销</span></pre>
                </div>
              </div>

              <!-- TAB 3: WEB SSH TERMINAL -->
              <div v-else-if="activePreview === 'ssh'" class="lp-mock-ssh">
                <div class="lp-ssh-topbar">
                  <div class="lp-ssh-tags">
                    <span class="lp-badge-green">● 已连接 · root@hk-edge-01:22</span>
                    <span class="lp-badge-slate">Ed25519 · known_hosts TOFU</span>
                    <span class="lp-badge-slate">PTY 会话审计中</span>
                  </div>
                  <span class="lp-ssh-rtt">RTT 12ms</span>
                </div>
                <pre v-pre class="lp-term-code lp-term-lg"><span class="t-green">root@hk-edge-01</span>:<span class="t-blue">~</span># docker ps --format "table {{.Names}}\t{{.Status}}\t{{.Ports}}"
NAMES           STATUS                   PORTS
edge-nginx      <span class="t-green">Up 18 days (healthy)</span>     0.0.0.0:80->80/tcp, 0.0.0.0:443->443/tcp
ohp-demo-api    <span class="t-green">Up 18 days (healthy)</span>     127.0.0.1:8080->8080/tcp
redis-cache     <span class="t-green">Up 18 days (healthy)</span>     127.0.0.1:6379->6379/tcp

<span class="t-green">root@hk-edge-01</span>:<span class="t-blue">~</span># systemctl is-active ohp-probe ohp-docker-ro-proxy
<span class="t-green">active</span>
<span class="t-green">active</span>

<span class="t-green">root@hk-edge-01</span>:<span class="t-blue">~</span># ss -tlnp | grep ohp-probe || echo "0 listening sockets (strictly outbound-only)"
<span class="t-cyan">0 listening sockets (strictly outbound-only)</span>
<span class="t-green">root@hk-edge-01</span>:<span class="t-blue">~</span># <span class="lp-cursor" /></pre>
              </div>

              <!-- TAB 4: TOPOLOGY & MULTI-ACCOUNT DNS -->
              <div v-else class="lp-mock-topo">
                <div class="lp-topo-flow">
                  <div class="lp-topo-col">
                    <div class="lp-topo-label">多账号权威 DNS</div>
                    <div class="lp-topo-box">
                      <div class="lp-topo-row">
                        <strong>ops-demo.dev</strong>
                        <span class="lp-badge-amber">Cloudflare</span>
                      </div>
                      <div class="lp-topo-sub">权威 NS 一致 · TLS 剩余 78 天 · HTTP 200</div>
                    </div>
                    <div class="lp-topo-box">
                      <div class="lp-topo-row">
                        <strong>demo-cloud.io</strong>
                        <span class="lp-badge-blue">阿里云 DNS</span>
                      </div>
                      <div class="lp-topo-sub">多账号独立加密存储 · 支持在线编辑 A/CNAME/TXT</div>
                    </div>
                  </div>

                  <div class="lp-topo-arrow" aria-hidden="true">→</div>

                  <div class="lp-topo-col">
                    <div class="lp-topo-label">业务服务层</div>
                    <div class="lp-topo-box active">
                      <div class="lp-topo-row">
                        <strong>Edge Gateway</strong>
                        <span class="lp-badge-green">健康 2/2</span>
                      </div>
                      <div class="lp-topo-sub">跨机混布：Docker + systemd 实例运行态与入口探测分离</div>
                    </div>
                    <div class="lp-topo-box">
                      <div class="lp-topo-row">
                        <strong>未归属同名进程</strong>
                        <span class="lp-badge-slate">防误归并</span>
                      </div>
                      <div class="lp-topo-sub">2 台机器上的同名 <code>node</code> 进程独立展示，绝不强行合并</div>
                    </div>
                  </div>

                  <div class="lp-topo-arrow" aria-hidden="true">→</div>

                  <div class="lp-topo-col">
                    <div class="lp-topo-label">部署实例 → 主机</div>
                    <div class="lp-topo-box">
                      <div class="lp-topo-row">
                        <strong>edge-nginx</strong>
                        <span class="lp-badge-slate">hk-edge-01</span>
                      </div>
                      <div class="lp-topo-sub">Docker 容器 · 域名 ↔ 服务 ↔ Nginx 一键互跳</div>
                    </div>
                    <div class="lp-topo-box">
                      <div class="lp-topo-row">
                        <strong>gateway-worker.service</strong>
                        <span class="lp-badge-slate">sg-app-01</span>
                      </div>
                      <div class="lp-topo-sub">systemd 单元 · 日志与受控重载直达单机</div>
                    </div>
                  </div>
                </div>
              </div>
            </div>

            <!-- Window Bottom Strip -->
            <div class="lp-window-foot">
              <span>点击上方页签或异常胶囊可直接交互预览</span>
              <a class="lp-foot-cta" :href="withBase('/demo/')" target="_self">
                打开完整可交互静态 Demo 面板 →
              </a>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- ==================== KEY METRICS PILLAR STRIP ==================== -->
    <section class="lp-strip">
      <div class="lp-container lp-strip-grid">
        <div class="lp-stat">
          <div class="lp-stat-num">0 端口</div>
          <div class="lp-stat-desc">被管机探针纯出站零监听</div>
        </div>
        <div class="lp-stat">
          <div class="lp-stat-num">4 容器</div>
          <div class="lp-stat-desc">数据库与 Claude 物理零端口隔离</div>
        </div>
        <div class="lp-stat">
          <div class="lp-stat-num">10 插件</div>
          <div class="lp-stat-desc">内置热开关，停用绝不删数据</div>
        </div>
        <div class="lp-stat">
          <div class="lp-stat-num">30 秒</div>
          <div class="lp-stat-desc">GHCR 免拉代码一键部署</div>
        </div>
      </div>
    </section>

    <!-- ==================== ASYMMETRIC BENTO GRID ==================== -->
    <section class="lp-section">
      <div class="lp-container">
        <div class="lp-sec-header">
          <span class="lp-eyebrow">CORE CAPABILITIES</span>
          <h2>为真实 Linux 运维打磨的每一个细节</h2>
          <p>不做花哨堆砌，只把多机巡检、受控执行、AI 排障与安全边界做到极致清晰。</p>
        </div>

        <div class="lp-bento">
          <!-- BENTO 1 (Span 7): Native Claude Code Container -->
          <div class="lp-card span-7" @mousemove="onCardMove">
            <div class="lp-card-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M12 3l1.9 5.8L20 11l-6.1 2.2L12 19l-1.9-5.8L4 11l6.1-2.2L12 3z" />
              </svg>
              <span>原生系统核心 · ohp-claude</span>
            </div>
            <h3>官方 Claude Code 独立容器，看得见的 AI 运维</h3>
            <p>
              支持官方 CLI 容器（原生 <code>--resume</code> 与 <code>/compact</code>）和直连 API 双引擎、中转站 Base URL 与实时模型拉取；AI 执行的每条 SSH 命令实时投屏到悬浮终端，写操作强制走审批与审计。
            </p>

            <!-- Interactive Starry Thinking Slider -->
            <div class="lp-bento-widget">
              <div class="lp-widget-head">
                <span>5 档星光思考强度（可点选体验）</span>
                <span class="lp-thinking-badge">{{ currentThinking.label }} · {{ currentThinking.id }}</span>
              </div>
              <div class="lp-thinking-track">
                <button
                  v-for="(lv, idx) in thinkingLevels"
                  :key="lv.id"
                  type="button"
                  class="lp-thinking-stop"
                  :class="{ active: idx <= thinkingIndex, current: idx === thinkingIndex }"
                  @click="thinkingIndex = idx"
                >
                  <span>{{ lv.label }}</span>
                </button>
              </div>
              <div class="lp-widget-foot">
                <span>{{ currentThinking.desc }}</span>
                <div class="lp-sec-pills">
                  <span>uid=1000</span>
                  <span>CapDrop ALL</span>
                  <span>无 SSH 私钥</span>
                </div>
              </div>
            </div>
          </div>

          <!-- BENTO 2 (Span 5): Three Semantic Iron Rules -->
          <div class="lp-card span-5" @mousemove="onCardMove">
            <div class="lp-card-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
              </svg>
              <span>可观测性铁律</span>
            </div>
            <h3>三条语义铁律，绝不伪造“健康”</h3>
            <p>宁可显式标注未知，绝不用虚假的 0% 或静默清空告警误导值班判断。</p>

            <div class="lp-iron-list">
              <div class="lp-iron-item">
                <div>
                  <strong>1. 缺测 ≠ 0%</strong>
                  <span>权限不足或采集失败保持 <code>null</code></span>
                </div>
                <span class="lp-badge-amber">显示「缺测」</span>
              </div>
              <div class="lp-iron-item">
                <div>
                  <strong>2. 重复旧样本 ≠ 新采样</strong>
                  <span>超过 <code>120s</code> 无实质变更即告警</span>
                </div>
                <span class="lp-badge-amber">stale</span>
              </div>
              <div class="lp-iron-item">
                <div>
                  <strong>3. 断联 ≠ 故障恢复</strong>
                  <span><code>180s</code> 失联冻结快照并保留异常</span>
                </div>
                <span class="lp-badge-red">写拦截 409</span>
              </div>
            </div>
          </div>

          <!-- BENTO 3 (Span 5): Read/Write Separation -->
          <div class="lp-card span-5" @mousemove="onCardMove">
            <div class="lp-card-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M7 16V4m0 0L3 8m4-4 4 4M17 8v12m0 0 4-4m-4 4-4-4" />
              </svg>
              <span>纵深防御</span>
            </div>
            <h3>读写物理双链路分离</h3>
            <p>被管机探针彻底剥离执行能力，主动运维收敛至主控 SSH 与二次确认闸门。</p>

            <div class="lp-dual-paths">
              <div class="lp-path-box read">
                <div class="lp-path-title">
                  <span>只读遥测链路</span>
                  <span class="lp-badge-green">0 监听端口</span>
                </div>
                <code>ohp-probe ──15s 纯出站──▶ :19114</code>
              </div>
              <div class="lp-path-box write">
                <div class="lp-path-title">
                  <span>受控写操作链路</span>
                  <span class="lp-badge-blue">Ed25519 + TOFU</span>
                </div>
                <code>ohp-api ──二次确认 + 审计──▶ SSH :22</code>
              </div>
            </div>
          </div>

          <!-- BENTO 4 (Span 7): Full Host Governance -->
          <div class="lp-card span-7" @mousemove="onCardMove">
            <div class="lp-card-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <rect x="2" y="3" width="20" height="14" rx="2" />
                <path d="M8 21h8m-4-4v4" />
              </svg>
              <span>全链路单机治理</span>
            </div>
            <h3>异常胶囊一键直达，折叠分组清爽收纳</h3>
            <p>
              单机详情采用轻量化 4 组折叠导航，告别 12 标签横向拥挤，覆盖从底层磁盘进程到浏览器 Web SSH 与宝塔桥接的全部高频动作。
            </p>

            <div class="lp-gov-groups">
              <div class="lp-gov-group">
                <span class="lp-gov-title">总览与终端</span>
                <div class="lp-gov-chips">
                  <span>去重真实磁盘</span>
                  <span>Web SSH 终端</span>
                </div>
              </div>
              <div class="lp-gov-group">
                <span class="lp-gov-title">运行与服务</span>
                <div class="lp-gov-chips">
                  <span>进程↔端口归属</span>
                  <span>Docker & Compose 回滚</span>
                  <span>systemd</span>
                </div>
              </div>
              <div class="lp-gov-group">
                <span class="lp-gov-title">网络与安全</span>
                <div class="lp-gov-chips">
                  <span>Nginx 站点与重载</span>
                  <span>UFW 防火墙</span>
                  <span>SSH 公钥基线</span>
                </div>
              </div>
              <div class="lp-gov-group">
                <span class="lp-gov-title">扩展与管理</span>
                <div class="lp-gov-chips">
                  <span>宝塔面板按机桥接</span>
                  <span>Claude 4 档主机策略</span>
                </div>
              </div>
            </div>
          </div>

          <!-- BENTO 5 (Span 6): Services & Multi-Account DNS -->
          <div class="lp-card span-6" @mousemove="onCardMove">
            <div class="lp-card-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <circle cx="12" cy="12" r="9" />
                <path d="M3.6 9h16.8M3.6 15h16.8M12 3a14.5 14.5 0 0 0 0 18M12 3a14.5 14.5 0 0 1 0 18" />
              </svg>
              <span>业务拓扑与域名资产</span>
            </div>
            <h3>多账号权威 DNS 与三方互跳闭环</h3>
            <p>
              同时托管多个 Cloudflare 与阿里云账号，自动校验权威 NS 委托与 TLS 到期；支持「项目 → 服务 → 部署实例 → 服务器」跨机混布，实现域名、业务服务与主机 Nginx 一键互跳。
            </p>
            <div class="lp-chain-strip">
              <span>ops-demo.dev</span>
              <i>↔</i>
              <span>Edge Gateway</span>
              <i>↔</i>
              <span>hk-edge-01 · Nginx</span>
            </div>
          </div>

          <!-- BENTO 6 (Span 6): Microkernel & Interactive Plugin Toggles -->
          <div class="lp-card span-6" @mousemove="onCardMove">
            <div class="lp-card-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <rect x="2" y="7" width="20" height="10" rx="5" />
                <circle cx="16" cy="12" r="3" />
              </svg>
              <span>微内核 + 内置可开关插件</span>
            </div>
            <h3>按需热开关，双主题随心切</h3>
            <p>停用插件仅隐藏 UI 并返回 <code>403 plugin_disabled</code>，绝不删数据、绝不停宿主机服务。</p>

            <div class="lp-plugin-list">
              <button
                v-for="p in demoPlugins"
                :key="p.id"
                type="button"
                class="lp-plugin-row"
                @click="toggleDemoPlugin(p.id)"
              >
                <div class="lp-plugin-info">
                  <strong>{{ p.name }}</strong>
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

    <!-- ==================== INTERACTIVE 4-CONTAINER ARCHITECTURE ==================== -->
    <section class="lp-section lp-section-alt">
      <div class="lp-container">
        <div class="lp-sec-header">
          <span class="lp-eyebrow">SECURITY ARCHITECTURE</span>
          <h2>4 容器物理隔离，一眼看清每一道边界</h2>
          <p>点击下方链路视角，查看每个容器在对应场景中的权限与网络边界。</p>
        </div>

        <div class="lp-flow-tabs">
          <button
            type="button"
            class="lp-ftab"
            :class="{ active: activeFlow === 'all' }"
            @click="activeFlow = 'all'"
          >
            全部 4 容器拓扑
          </button>
          <button
            type="button"
            class="lp-ftab"
            :class="{ active: activeFlow === 'probe' }"
            @click="activeFlow = 'probe'"
          >
            只读探针流 (:19114)
          </button>
          <button
            type="button"
            class="lp-ftab"
            :class="{ active: activeFlow === 'ssh' }"
            @click="activeFlow = 'ssh'"
          >
            受控 SSH 运维
          </button>
          <button
            type="button"
            class="lp-ftab"
            :class="{ active: activeFlow === 'mcp' }"
            @click="activeFlow = 'mcp'"
          >
            Claude MCP 短令牌
          </button>
        </div>

        <div class="lp-arch-box">
          <div class="lp-arch-net-badge">
            <span class="lp-pulse-dot blue" />
            <span>内部隔离网络 ohp-net（宿主机本身通过 host.docker.internal:22 纳管）</span>
          </div>

          <div class="lp-arch-nodes">
            <div class="lp-anode" :class="{ lit: isNodeHighlighted('web'), dim: !isNodeHighlighted('web') }">
              <div class="lp-anode-top">
                <strong>ohp-web</strong>
                <span class="lp-badge-blue">:5173 → 80</span>
              </div>
              <div class="lp-anode-role">只读根文件系统 Nginx 前端</div>
              <p>托管静态面板并反代 <code>/api</code>，原生支持 Web SSH WebSocket 与 Claude SSE 零缓冲流。</p>
            </div>

            <div class="lp-anode" :class="{ lit: isNodeHighlighted('api'), dim: !isNodeHighlighted('api') }">
              <div class="lp-anode-top">
                <strong>ohp-api</strong>
                <span class="lp-badge-amber">:18090 / :19114</span>
              </div>
              <div class="lp-anode-role">Go 微内核控制面 (ohpd)</div>
              <p>双端口物理隔离：<code>:19114</code> 仅受理探针上报与 <code>amd64/arm64</code> 产物分发，管理接口全 404。</p>
            </div>

            <div class="lp-anode" :class="{ lit: isNodeHighlighted('pg'), dim: !isNodeHighlighted('pg') }">
              <div class="lp-anode-top">
                <strong>ohp-postgres</strong>
                <span class="lp-badge-slate">0 宿主机端口</span>
              </div>
              <div class="lp-anode-role">PostgreSQL 18 状态与审计库</div>
              <p>仅内部可达，使用命名卷 <code>ohp-pgdata</code> 持久化主机状态、AES-256-GCM 密文与只追加审计。</p>
            </div>

            <div class="lp-anode" :class="{ lit: isNodeHighlighted('claude'), dim: !isNodeHighlighted('claude') }">
              <div class="lp-anode-top">
                <strong>ohp-claude</strong>
                <span class="lp-badge-green">0 宿主机端口</span>
              </div>
              <div class="lp-anode-role">官方 Claude Code 沙箱容器</div>
              <p><code>uid=1000</code> + <code>CapDrop ALL</code>，无 SSH 私钥、无 DB 密钥，仅凭单次 <code>X-OHP-Run-Token</code> 调 MCP。</p>
            </div>
          </div>

          <div class="lp-arch-caption">
            {{ flowMeta[activeFlow].summary }}
          </div>
        </div>
      </div>
    </section>

    <!-- ==================== 30s DEPLOYMENT SWITCHER ==================== -->
    <section class="lp-section">
      <div class="lp-container">
        <div class="lp-sec-header">
          <span class="lp-eyebrow">QUICK START</span>
          <h2>免克隆源码，一条命令启动主控</h2>
          <p>仅需 Docker Engine + Compose v2（支持 <code>linux/amd64</code> 与 <code>linux/arm64</code>）。</p>
        </div>

        <div class="lp-deploy-card">
          <div class="lp-deploy-head">
            <div class="lp-deploy-tabs">
              <button
                type="button"
                class="lp-dtab"
                :class="{ active: activeInstall === 'bootstrap' }"
                @click="activeInstall = 'bootstrap'"
              >
                一键引导脚本
              </button>
              <button
                type="button"
                class="lp-dtab"
                :class="{ active: activeInstall === 'ghcr' }"
                @click="activeInstall = 'ghcr'"
              >
                纯镜像 Compose
              </button>
              <button
                type="button"
                class="lp-dtab"
                :class="{ active: activeInstall === 'source' }"
                @click="activeInstall = 'source'"
              >
                源码本地构建
              </button>
            </div>

            <button
              type="button"
              class="lp-copy-btn"
              :class="{ copied: installCopied }"
              @click="copyText(installCommands[activeInstall].code, 'install')"
            >
              <span>{{ installCopied ? '已复制 ✓' : '复制命令' }}</span>
            </button>
          </div>

          <div class="lp-deploy-sub">{{ installCommands[activeInstall].subtitle }}</div>
          <pre class="lp-deploy-code"><code>{{ installCommands[activeInstall].code }}</code></pre>
        </div>

        <!-- 4 Guide Quick-Links -->
        <div class="lp-guide-grid">
          <a class="lp-guide-card" :href="withBase('/guide/quick-start.html')">
            <span class="lp-gstep">01</span>
            <strong>快速安装与首次登录</strong>
            <p>部署方式对比、环境变量生成与健康检查清单</p>
          </a>
          <a class="lp-guide-card" :href="withBase('/guide/onboarding-hosts.html')">
            <span class="lp-gstep">02</span>
            <strong>接入宿主机与远端节点</strong>
            <p>用 host.docker.internal 纳管本机、SSH 公钥与探针安装</p>
          </a>
          <a class="lp-guide-card" :href="withBase('/guide/claude-ai.html')">
            <span class="lp-gstep">03</span>
            <strong>配置原生 Claude AI</strong>
            <p>中转站拉取模型、主机 4 档权限、PiP 直播与外部 MCP</p>
          </a>
          <a class="lp-guide-card" :href="withBase('/guide/security-and-troubleshooting.html')">
            <span class="lp-gstep">04</span>
            <strong>安全红线与排错手册</strong>
            <p>HTTPS 反代、PostgreSQL 备份恢复与常见问题排查</p>
          </a>
        </div>
      </div>
    </section>

    <!-- ==================== FINAL CTA BANNER ==================== -->
    <section class="lp-section lp-cta-sec">
      <div class="lp-container">
        <div class="lp-cta-banner">
          <div class="lp-cta-glow" aria-hidden="true" />
          <h2>把服务器的掌控权，收归自己手中</h2>
          <p>
            数据 100% 留存在你自己的 PostgreSQL，无外部遥测、无供应商锁定。<br />
            仅限个人学习与非商业自用，禁止未经授权的任何商业用途。
          </p>
          <div class="lp-hero-actions">
            <a class="lp-btn lp-btn-primary" :href="withBase('/guide/quick-start.html')">
              <span>阅读安装文档</span>
              <svg class="lp-ico-sm" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M5 12h14m-6-6 6 6-6 6" />
              </svg>
            </a>
            <a class="lp-btn lp-btn-demo" :href="withBase('/demo/')" target="_self">
              <span class="lp-demo-dot" />
              <span>立即打开在线 Demo</span>
            </a>
          </div>
        </div>
      </div>
    </section>
  </div>
</template>

<style scoped>
/* ==================== ROOT ==================== */
.ohp-lp {
  color: var(--lp-text);
  background: var(--lp-bg);
  overflow-x: hidden;
}

.lp-container {
  max-width: 1180px;
  margin: 0 auto;
  padding: 0 24px;
}

.lp-ico-xs {
  width: 14px;
  height: 14px;
  flex-shrink: 0;
}

.lp-ico-sm {
  width: 16px;
  height: 16px;
  flex-shrink: 0;
}

/* ==================== HERO ==================== */
.lp-hero {
  position: relative;
  padding: 72px 0 84px;
}

.lp-hero-bg {
  position: absolute;
  inset: 0;
  pointer-events: none;
  overflow: hidden;
}

.lp-hero-grid {
  position: absolute;
  inset: 0;
  background-image:
    linear-gradient(to right, var(--lp-grid-line) 1px, transparent 1px),
    linear-gradient(to bottom, var(--lp-grid-line) 1px, transparent 1px);
  background-size: 44px 44px;
  mask-image: radial-gradient(ellipse 75% 58% at 50% 18%, #000 10%, transparent 82%);
  -webkit-mask-image: radial-gradient(ellipse 75% 58% at 50% 18%, #000 10%, transparent 82%);
}

.lp-hero-glow {
  position: absolute;
  border-radius: 999px;
  filter: blur(90px);
}

.lp-hero-glow-1 {
  top: -140px;
  left: 50%;
  transform: translateX(-50%);
  width: 740px;
  height: 360px;
  background: radial-gradient(circle, rgba(59, 130, 246, 0.24), rgba(99, 102, 241, 0.1) 50%, transparent 75%);
}

.lp-hero-glow-2 {
  top: 260px;
  left: 50%;
  transform: translateX(-50%);
  width: 920px;
  height: 300px;
  background: radial-gradient(circle, rgba(14, 165, 233, 0.14), rgba(16, 185, 129, 0.06) 55%, transparent 75%);
}

.lp-hero-inner {
  position: relative;
  z-index: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
}

.lp-pill-badge {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 6px 14px;
  border-radius: 999px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  backdrop-filter: blur(10px);
  font-size: 0.8rem;
  font-weight: 500;
  color: var(--lp-muted);
  text-decoration: none;
  transition: border-color 0.2s, color 0.2s, transform 0.2s;
}

.lp-pill-badge:hover {
  border-color: var(--lp-border-strong);
  color: var(--lp-text);
  transform: translateY(-1px);
}

.lp-pulse-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  background: #10b981;
  box-shadow: 0 0 0 4px rgba(16, 185, 129, 0.22);
}

.lp-pulse-dot.blue {
  background: #3b82f6;
  box-shadow: 0 0 0 4px rgba(59, 130, 246, 0.22);
}

.lp-hero-title {
  margin: 24px 0 0;
  font-size: clamp(2.35rem, 5.1vw, 4.1rem);
  font-weight: 760;
  line-height: 1.12;
  letter-spacing: -0.04em;
  color: var(--lp-text);
}

.lp-gradient-text {
  background: var(--lp-title-gradient);
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
}

.lp-hero-sub {
  margin: 20px 0 0;
  max-width: 660px;
  font-size: clamp(0.98rem, 1.45vw, 1.12rem);
  line-height: 1.72;
  color: var(--lp-muted);
}

.lp-hero-actions {
  margin-top: 30px;
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 12px;
}

.lp-btn {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  height: 44px;
  padding: 0 20px;
  border-radius: 11px;
  font-size: 0.92rem;
  font-weight: 600;
  text-decoration: none;
  transition: transform 0.18s ease, box-shadow 0.2s ease, border-color 0.2s ease, background 0.2s ease;
}

.lp-btn:hover {
  transform: translateY(-1px);
}

.lp-btn-primary {
  background: linear-gradient(180deg, #3b82f6 0%, #2563eb 100%);
  color: #ffffff !important;
  box-shadow: 0 1px 0 rgba(255, 255, 255, 0.25) inset, 0 8px 24px -6px rgba(37, 99, 235, 0.55);
}

.lp-btn-primary:hover {
  background: linear-gradient(180deg, #60a5fa 0%, #2563eb 100%);
  box-shadow: 0 1px 0 rgba(255, 255, 255, 0.3) inset, 0 12px 30px -6px rgba(37, 99, 235, 0.72);
}

.lp-btn-demo {
  border: 1px solid var(--lp-border-strong);
  background: var(--lp-surface);
  color: var(--lp-text) !important;
  backdrop-filter: blur(10px);
}

.lp-btn-demo:hover {
  border-color: var(--lp-accent);
}

.lp-demo-dot {
  width: 8px;
  height: 8px;
  border-radius: 999px;
  background: #10b981;
  box-shadow: 0 0 10px #10b981;
}

.lp-btn-ghost {
  border: 1px solid var(--lp-border);
  background: transparent;
  color: var(--lp-muted) !important;
}

.lp-btn-ghost:hover {
  border-color: var(--lp-border-strong);
  color: var(--lp-text) !important;
}

/* 1-line Copyable Command Pill */
.lp-cmd-pill {
  margin-top: 22px;
  max-width: 100%;
  display: inline-flex;
  align-items: center;
  gap: 10px;
  padding: 7px 8px 7px 14px;
  border-radius: 12px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  backdrop-filter: blur(10px);
  font-family: var(--vp-font-family-mono);
  font-size: 0.78rem;
}

.lp-cmd-prompt {
  color: #10b981;
  font-weight: 700;
  user-select: none;
}

.lp-cmd-text {
  color: var(--lp-text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: min(640px, 64vw);
  background: transparent !important;
  padding: 0 !important;
}

.lp-copy-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 5px 10px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface-2);
  color: var(--lp-text);
  font-size: 0.75rem;
  font-weight: 600;
  cursor: pointer;
  transition: border-color 0.18s, background 0.18s, color 0.18s;
}

.lp-copy-btn:hover {
  border-color: var(--lp-border-strong);
}

.lp-copy-btn.copied {
  border-color: rgba(16, 185, 129, 0.5);
  background: rgba(16, 185, 129, 0.14);
  color: #10b981;
}

/* ==================== HERO PRODUCT SHOWCASE WINDOW ==================== */
.lp-showcase-outer {
  position: relative;
  width: 100%;
  max-width: 1080px;
  margin-top: 46px;
  text-align: left;
}

.lp-showcase-shine {
  position: absolute;
  top: -1px;
  left: 12%;
  right: 12%;
  height: 2px;
  background: linear-gradient(90deg, transparent, rgba(96, 165, 250, 0.75), rgba(167, 139, 250, 0.65), transparent);
  z-index: 2;
  pointer-events: none;
}

.lp-window {
  --lp-badge-green-fg: #6ee7b7;
  --lp-badge-blue-fg: #93c5fd;
  --lp-badge-amber-fg: #fcd34d;
  --lp-badge-red-fg: #fca5a5;
  --lp-badge-slate-fg: #cbd5e1;
  border-radius: 16px;
  border: 1px solid var(--lp-window-border);
  background: var(--lp-window-bg);
  box-shadow: var(--lp-shadow-xl);
  overflow: hidden;
  color: #e4e4e7;
}

.lp-window-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 16px;
  background: var(--lp-window-bar);
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
}

.lp-window-dots {
  display: flex;
  gap: 7px;
}

.lp-window-dots span {
  width: 10px;
  height: 10px;
  border-radius: 999px;
}

.dot-r { background: #ef4444; opacity: 0.85; }
.dot-y { background: #f59e0b; opacity: 0.85; }
.dot-g { background: #10b981; opacity: 0.85; }

.lp-preview-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  padding: 3px;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.04);
  border: 1px solid rgba(255, 255, 255, 0.06);
}

.lp-ptab {
  padding: 5px 12px;
  border-radius: 7px;
  border: none;
  background: transparent;
  color: #a1a1aa;
  font-size: 0.77rem;
  font-weight: 550;
  cursor: pointer;
  transition: background 0.16s, color 0.16s;
}

.lp-ptab:hover {
  color: #f4f4f5;
}

.lp-ptab.active {
  background: rgba(59, 130, 246, 0.22);
  color: #93c5fd;
  box-shadow: inset 0 0 0 1px rgba(96, 165, 250, 0.35);
}

.lp-window-addr {
  font-family: var(--vp-font-family-mono);
  font-size: 0.73rem;
  color: #71717a;
}

.lp-window-body {
  min-height: 368px;
  padding: 18px;
}

/* Mock Tab 1: Overview */
.lp-mock-shell {
  display: grid;
  grid-template-columns: 168px 1fr;
  gap: 16px;
}

.lp-mock-sidebar {
  display: flex;
  flex-direction: column;
  padding: 12px;
  border-radius: 12px;
  background: rgba(255, 255, 255, 0.025);
  border: 1px solid rgba(255, 255, 255, 0.06);
}

.lp-mock-brand {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 0.86rem;
  font-weight: 700;
  color: #f4f4f5;
  padding-bottom: 12px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.06);
}

.lp-mock-logo-dot {
  width: 10px;
  height: 10px;
  border-radius: 3px;
  background: linear-gradient(135deg, #3b82f6, #818cf8);
}

.lp-mock-nav {
  margin-top: 10px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  flex: 1;
}

.lp-mock-nav-item {
  padding: 7px 10px;
  border-radius: 8px;
  font-size: 0.78rem;
  color: #a1a1aa;
  cursor: pointer;
}

.lp-mock-nav-item.active {
  background: rgba(59, 130, 246, 0.16);
  color: #93c5fd;
  font-weight: 600;
}

.lp-mock-claude-btn {
  margin-top: 12px;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 10px;
  border-radius: 9px;
  border: 1px solid rgba(129, 140, 248, 0.35);
  background: linear-gradient(135deg, rgba(59, 130, 246, 0.18), rgba(129, 140, 248, 0.18));
  color: #e0e7ff;
  font-size: 0.76rem;
  font-weight: 600;
  cursor: pointer;
}

.lp-spark {
  width: 8px;
  height: 8px;
  border-radius: 999px;
  background: linear-gradient(135deg, #60a5fa, #c084fc);
  box-shadow: 0 0 10px rgba(129, 140, 248, 0.9);
}

.lp-mini-tag {
  margin-left: auto;
  padding: 1px 5px;
  border-radius: 5px;
  font-size: 0.65rem;
  background: rgba(255, 255, 255, 0.1);
}

.lp-mock-main {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.lp-mock-kpi-bar {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}

.lp-kpi {
  padding: 10px 12px;
  border-radius: 10px;
  background: rgba(255, 255, 255, 0.03);
  border: 1px solid rgba(255, 255, 255, 0.06);
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.lp-kpi-label {
  font-size: 0.7rem;
  color: #71717a;
}

.lp-kpi-val {
  font-family: var(--vp-font-family-mono);
  font-size: 1.02rem;
  font-weight: 700;
  color: #f4f4f5;
}

.lp-kpi-val small {
  font-size: 0.7rem;
  font-weight: 500;
  color: #a1a1aa;
}

.lp-host-cards {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}

.lp-host-card {
  padding: 13px;
  border-radius: 12px;
  background: rgba(255, 255, 255, 0.03);
  border: 1px solid rgba(255, 255, 255, 0.07);
  display: flex;
  flex-direction: column;
  gap: 9px;
}

.lp-host-card.warn {
  border-color: rgba(245, 158, 11, 0.34);
  background: linear-gradient(180deg, rgba(245, 158, 11, 0.06), rgba(255, 255, 255, 0.02));
}

.lp-host-card.offline {
  border-color: rgba(239, 68, 68, 0.25);
  background: rgba(239, 68, 68, 0.03);
}

.lp-hc-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

.lp-hc-name {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 0.85rem;
  color: #f4f4f5;
}

.lp-status-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
}

.lp-status-dot.green { background: #10b981; box-shadow: 0 0 8px #10b981; }
.lp-status-dot.red { background: #ef4444; box-shadow: 0 0 8px #ef4444; }

.lp-hc-tier {
  font-family: var(--vp-font-family-mono);
  font-size: 0.66rem;
  padding: 2px 6px;
  border-radius: 6px;
}

.tier-full { background: rgba(16, 185, 129, 0.16); color: #6ee7b7; }
.tier-confirm { background: rgba(59, 130, 246, 0.18); color: #93c5fd; }
.tier-ro { background: rgba(148, 163, 184, 0.16); color: #cbd5e1; }

.lp-hc-meta {
  font-family: var(--vp-font-family-mono);
  font-size: 0.69rem;
  color: #71717a;
}

.lp-meters {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.lp-meter {
  display: grid;
  grid-template-columns: 36px 1fr 48px;
  align-items: center;
  gap: 8px;
  font-size: 0.71rem;
  color: #a1a1aa;
}

.lp-meter b {
  font-family: var(--vp-font-family-mono);
  text-align: right;
  font-weight: 600;
  color: #e4e4e7;
}

.lp-bar {
  height: 5px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.08);
  overflow: hidden;
}

.lp-bar i {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: linear-gradient(90deg, #3b82f6, #60a5fa);
}

.lp-bar.warn i { background: linear-gradient(90deg, #f59e0b, #fbbf24); }
.lp-bar.muted i { background: #52525b; }
.lp-bar.danger i { background: rgba(239, 68, 68, 0.65); }

.lp-hc-foot {
  margin-top: auto;
  padding-top: 6px;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.lp-chip-ok,
.lp-chip-act,
.lp-chip-danger,
.lp-chip-muted,
.lp-anomaly-pill {
  font-size: 0.68rem;
  padding: 3px 8px;
  border-radius: 6px;
  border: none;
}

.lp-chip-ok { background: rgba(16, 185, 129, 0.12); color: #6ee7b7; }
.lp-chip-act { background: rgba(59, 130, 246, 0.18); color: #93c5fd; cursor: pointer; }
.lp-chip-danger { background: rgba(239, 68, 68, 0.15); color: #fca5a5; }
.lp-chip-muted { background: rgba(255, 255, 255, 0.06); color: #a1a1aa; }
.lp-anomaly-pill {
  width: 100%;
  text-align: left;
  background: rgba(245, 158, 11, 0.18);
  color: #fcd34d;
  border: 1px solid rgba(245, 158, 11, 0.35);
  cursor: pointer;
  font-weight: 600;
  transition: background 0.15s;
}
.lp-anomaly-pill:hover { background: rgba(245, 158, 11, 0.28); }

/* Mock Tab 2: Claude AI + PiP */
.lp-mock-claude {
  display: grid;
  grid-template-columns: 1.15fr 0.85fr;
  gap: 16px;
  align-items: stretch;
}

.lp-claude-chat {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 14px;
  border-radius: 12px;
  background: rgba(255, 255, 255, 0.025);
  border: 1px solid rgba(255, 255, 255, 0.07);
}

.lp-claude-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-bottom: 10px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
  font-size: 0.82rem;
}

.lp-claude-head-left,
.lp-claude-head-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.lp-ctx-pill,
.lp-effort-pill {
  font-family: var(--vp-font-family-mono);
  font-size: 0.69rem;
  padding: 2px 8px;
  border-radius: 999px;
}

.lp-ctx-pill { background: rgba(255, 255, 255, 0.07); color: #cbd5e1; }
.lp-effort-pill {
  background: linear-gradient(90deg, rgba(59, 130, 246, 0.22), rgba(168, 85, 247, 0.22));
  color: #c4b5fd;
  border: 1px solid rgba(167, 139, 250, 0.3);
}

.lp-chat-user {
  align-self: flex-end;
  padding: 9px 13px;
  border-radius: 12px 12px 4px 12px;
  background: linear-gradient(135deg, #2563eb, #4f46e5);
  color: #ffffff;
  font-size: 0.82rem;
  line-height: 1.5;
}

.lp-chat-assistant {
  display: flex;
  flex-direction: column;
  gap: 10px;
  font-size: 0.82rem;
  line-height: 1.65;
  color: #d4d4d8;
}

.lp-chat-assistant p {
  margin: 0;
}

.lp-chat-assistant code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.76rem;
  padding: 1px 5px;
  border-radius: 4px;
  background: rgba(255, 255, 255, 0.08);
  color: #93c5fd;
}

.lp-tool-trace {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 5px 10px;
  border-radius: 8px;
  background: rgba(16, 185, 129, 0.09);
  border: 1px solid rgba(16, 185, 129, 0.24);
  font-size: 0.74rem;
}

.lp-trace-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #10b981;
}

.lp-trace-meta {
  color: #94a3b8;
  font-size: 0.71rem;
}

.lp-approval-card {
  padding: 12px;
  border-radius: 10px;
  border: 1px solid rgba(245, 158, 11, 0.35);
  background: rgba(245, 158, 11, 0.07);
}

.lp-approval-card.approved {
  border-color: rgba(16, 185, 129, 0.4);
  background: rgba(16, 185, 129, 0.08);
}

.lp-approval-card.rejected {
  border-color: rgba(148, 163, 184, 0.3);
  background: rgba(148, 163, 184, 0.06);
}

.lp-approval-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  font-size: 0.76rem;
  font-weight: 600;
  color: #fde68a;
  margin-bottom: 9px;
}

.lp-approval-actions {
  display: flex;
  gap: 8px;
}

.lp-app-btn {
  padding: 5px 12px;
  border-radius: 7px;
  border: none;
  font-size: 0.76rem;
  font-weight: 600;
  cursor: pointer;
}

.lp-app-btn.approve {
  background: #10b981;
  color: #052e16;
}

.lp-app-btn.reject {
  background: rgba(255, 255, 255, 0.09);
  color: #e4e4e7;
}

.lp-approval-result {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  font-size: 0.76rem;
}

.lp-approval-result.ok { color: #6ee7b7; }
.lp-approval-result.denied { color: #cbd5e1; }

.lp-reset-link {
  border: none;
  background: transparent;
  color: #93c5fd;
  text-decoration: underline;
  font-size: 0.73rem;
  cursor: pointer;
}

.lp-pip-terminal {
  display: flex;
  flex-direction: column;
  border-radius: 12px;
  border: 1px solid rgba(96, 165, 250, 0.28);
  background: #05070c;
  overflow: hidden;
  box-shadow: 0 12px 32px -12px rgba(0, 0, 0, 0.65);
}

.lp-pip-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 9px 12px;
  background: #0d1220;
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  color: #94a3b8;
}

.lp-live-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: #34d399;
  font-weight: 700;
}

.lp-live-pill i {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #34d399;
  box-shadow: 0 0 8px #34d399;
}

.lp-term-code {
  margin: 0;
  padding: 14px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.75rem;
  line-height: 1.65;
  color: #cbd5e1;
  overflow-x: auto;
}

.lp-term-lg {
  font-size: 0.8rem;
  padding: 16px;
}

.t-dim { color: #64748b; }
.t-cyan { color: #38bdf8; }
.t-green { color: #4ade80; }
.t-amber { color: #fbbf24; }
.t-red { color: #f87171; }
.t-blue { color: #60a5fa; }

/* Mock Tab 3: Web SSH */
.lp-mock-ssh {
  border-radius: 12px;
  border: 1px solid rgba(255, 255, 255, 0.08);
  background: #05070c;
  overflow: hidden;
}

.lp-ssh-topbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 14px;
  background: #0d1220;
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
}

.lp-ssh-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.lp-ssh-rtt {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  color: #6ee7b7;
}

.lp-cursor {
  display: inline-block;
  width: 8px;
  height: 14px;
  background: #60a5fa;
  vertical-align: middle;
  animation: lpBlink 1.1s steps(1) infinite;
}

@keyframes lpBlink {
  50% { opacity: 0; }
}

/* Mock Tab 4: Topology */
.lp-topo-flow {
  display: grid;
  grid-template-columns: 1fr auto 1fr auto 1fr;
  gap: 12px;
  align-items: center;
  padding: 14px 4px;
}

.lp-topo-col {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.lp-topo-label {
  font-size: 0.72rem;
  font-weight: 650;
  letter-spacing: 0.04em;
  color: #71717a;
  text-transform: uppercase;
}

.lp-topo-box {
  padding: 13px;
  border-radius: 11px;
  background: rgba(255, 255, 255, 0.03);
  border: 1px solid rgba(255, 255, 255, 0.08);
}

.lp-topo-box.active {
  border-color: rgba(59, 130, 246, 0.4);
  background: rgba(59, 130, 246, 0.08);
}

.lp-topo-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 0.84rem;
  color: #f4f4f5;
  margin-bottom: 6px;
}

.lp-topo-sub {
  font-size: 0.74rem;
  line-height: 1.55;
  color: #94a3b8;
}

.lp-topo-arrow {
  font-size: 1.2rem;
  color: #3b82f6;
  font-weight: 700;
}

.lp-window-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 11px 18px;
  background: rgba(255, 255, 255, 0.02);
  border-top: 1px solid rgba(255, 255, 255, 0.07);
  font-size: 0.78rem;
  color: #94a3b8;
}

.lp-foot-cta {
  color: #93c5fd !important;
  font-weight: 600;
  text-decoration: none;
}

.lp-foot-cta:hover {
  text-decoration: underline;
}

/* ==================== METRICS STRIP ==================== */
.lp-strip {
  border-top: 1px solid var(--lp-border);
  border-bottom: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
}

.lp-strip-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
}

.lp-stat {
  padding: 26px 18px;
  text-align: center;
  border-right: 1px solid var(--lp-border);
}

.lp-stat:last-child {
  border-right: none;
}

.lp-stat-num {
  font-family: var(--vp-font-family-mono);
  font-size: 1.55rem;
  font-weight: 760;
  letter-spacing: -0.03em;
  color: var(--lp-text);
}

.lp-stat-desc {
  margin-top: 4px;
  font-size: 0.82rem;
  color: var(--lp-muted);
}

/* ==================== SECTIONS & BENTO GRID ==================== */
.lp-section {
  padding: 84px 0;
}

.lp-section-alt {
  background: var(--lp-bg-alt);
  border-top: 1px solid var(--lp-border);
  border-bottom: 1px solid var(--lp-border);
}

.lp-sec-header {
  text-align: center;
  max-width: 660px;
  margin: 0 auto 44px;
}

.lp-eyebrow {
  display: inline-block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.73rem;
  font-weight: 700;
  letter-spacing: 0.1em;
  color: var(--lp-accent);
  margin-bottom: 10px;
}

.lp-sec-header h2 {
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
  font-size: clamp(1.65rem, 3vw, 2.3rem);
  font-weight: 740;
  letter-spacing: -0.03em;
  line-height: 1.22;
  color: var(--lp-text);
}

.lp-sec-header p {
  margin: 12px 0 0;
  font-size: 0.96rem;
  line-height: 1.68;
  color: var(--lp-muted);
}

.lp-bento {
  display: grid;
  grid-template-columns: repeat(12, minmax(0, 1fr));
  gap: 16px;
}

.lp-card {
  position: relative;
  border-radius: 16px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  padding: 24px;
  display: flex;
  flex-direction: column;
  gap: 12px;
  overflow: hidden;
  transition: border-color 0.22s ease, transform 0.22s ease;
}

.lp-card::before {
  content: '';
  position: absolute;
  inset: 0;
  background: radial-gradient(
    420px circle at var(--mx, 50%) var(--my, 0%),
    var(--lp-spotlight),
    transparent 65%
  );
  opacity: 0;
  transition: opacity 0.28s ease;
  pointer-events: none;
}

.lp-card:hover {
  border-color: var(--lp-border-strong);
  transform: translateY(-2px);
}

.lp-card:hover::before {
  opacity: 1;
}

.span-7 { grid-column: span 7; }
.span-6 { grid-column: span 6; }
.span-5 { grid-column: span 5; }

.lp-card-tag {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 0.76rem;
  font-weight: 600;
  color: var(--lp-accent);
}

.lp-card h3 {
  margin: 0 !important;
  font-size: 1.18rem;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--lp-text);
}

.lp-card p {
  margin: 0;
  font-size: 0.88rem;
  line-height: 1.68;
  color: var(--lp-muted);
}

.lp-card code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.8em;
  padding: 2px 6px;
  border-radius: 5px;
  background: var(--lp-surface-2);
  color: var(--lp-text);
}

/* Bento 1: Interactive Thinking Widget */
.lp-bento-widget {
  margin-top: auto;
  padding: 14px;
  border-radius: 12px;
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
  font-weight: 650;
  color: var(--lp-accent-2);
}

.lp-thinking-track {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 6px;
}

.lp-thinking-stop {
  padding: 8px 4px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  color: var(--lp-muted);
  font-size: 0.76rem;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.18s ease;
}

.lp-thinking-stop.active {
  border-color: rgba(99, 102, 241, 0.45);
  background: linear-gradient(135deg, rgba(59, 130, 246, 0.18), rgba(139, 92, 246, 0.22));
  color: var(--lp-text);
}

.lp-thinking-stop.current {
  border-color: #6366f1;
  box-shadow: 0 0 16px -4px rgba(99, 102, 241, 0.65);
}

.lp-widget-foot {
  margin-top: 10px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 0.75rem;
  color: var(--lp-muted);
}

.lp-sec-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.lp-sec-pills span {
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  padding: 2px 7px;
  border-radius: 6px;
  background: var(--lp-surface-2);
  border: 1px solid var(--lp-border);
  color: var(--lp-muted);
}

/* Bento 2: Iron Rules */
.lp-iron-list {
  margin-top: auto;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.lp-iron-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
}

.lp-iron-item strong {
  display: block;
  font-size: 0.83rem;
  color: var(--lp-text);
}

.lp-iron-item span {
  font-size: 0.75rem;
  color: var(--lp-muted);
}

/* Bento 3: Dual Paths */
.lp-dual-paths {
  margin-top: auto;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.lp-path-box {
  padding: 12px;
  border-radius: 11px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
}

.lp-path-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 0.8rem;
  font-weight: 650;
  color: var(--lp-text);
  margin-bottom: 7px;
}

.lp-path-box code {
  display: block;
  font-size: 0.75rem;
  padding: 6px 8px;
}

/* Bento 4: Host Governance Groups */
.lp-gov-groups {
  margin-top: auto;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.lp-gov-group {
  padding: 11px 12px;
  border-radius: 10px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
}

.lp-gov-title {
  display: block;
  font-size: 0.73rem;
  font-weight: 700;
  color: var(--lp-accent);
  margin-bottom: 7px;
}

.lp-gov-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.lp-gov-chips span {
  font-size: 0.72rem;
  padding: 2px 7px;
  border-radius: 6px;
  background: var(--lp-surface);
  border: 1px solid var(--lp-border);
  color: var(--lp-text);
}

/* Bento 5: Chain strip */
.lp-chain-strip {
  margin-top: auto;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 12px 14px;
  border-radius: 11px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  font-family: var(--vp-font-family-mono);
  font-size: 0.78rem;
  font-weight: 600;
  color: var(--lp-text);
}

.lp-chain-strip i {
  font-style: normal;
  color: var(--lp-accent);
}

/* Bento 6: Interactive Plugin Toggles */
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
  border-radius: 10px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  text-align: left;
  cursor: pointer;
  transition: border-color 0.16s;
}

.lp-plugin-row:hover {
  border-color: var(--lp-border-strong);
}

.lp-plugin-info strong {
  display: block;
  font-size: 0.8rem;
  color: var(--lp-text);
}

.lp-plugin-info span {
  font-size: 0.71rem;
  color: var(--lp-muted);
}

.lp-switch {
  width: 34px;
  height: 20px;
  border-radius: 999px;
  background: rgba(148, 163, 184, 0.35);
  padding: 2px;
  display: inline-flex;
  align-items: center;
  transition: background 0.18s;
  flex-shrink: 0;
}

.lp-switch i {
  width: 16px;
  height: 16px;
  border-radius: 999px;
  background: #ffffff;
  transition: transform 0.18s;
}

.lp-switch.on {
  background: #2563eb;
}

.lp-switch.on i {
  transform: translateX(14px);
}

/* ==================== ARCHITECTURE BLUEPRINT ==================== */
.lp-flow-tabs {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-bottom: 22px;
}

.lp-ftab {
  padding: 7px 14px;
  border-radius: 999px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  color: var(--lp-muted);
  font-size: 0.82rem;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.18s;
}

.lp-ftab:hover {
  border-color: var(--lp-border-strong);
  color: var(--lp-text);
}

.lp-ftab.active {
  border-color: var(--lp-accent);
  background: rgba(59, 130, 246, 0.15);
  color: var(--lp-accent);
}

.lp-arch-box {
  padding: 22px;
  border-radius: 18px;
  border: 1px dashed var(--lp-border-strong);
  background: var(--lp-surface);
}

.lp-arch-net-badge {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 0.78rem;
  font-weight: 600;
  color: var(--lp-muted);
  margin-bottom: 16px;
}

.lp-arch-nodes {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
}

.lp-anode {
  padding: 16px;
  border-radius: 13px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg);
  transition: opacity 0.22s, border-color 0.22s, transform 0.22s;
}

.lp-anode.lit {
  border-color: var(--lp-border-strong);
}

.lp-anode.dim {
  opacity: 0.36;
}

.lp-anode-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  margin-bottom: 8px;
}

.lp-anode-top strong {
  font-family: var(--vp-font-family-mono);
  font-size: 0.9rem;
  color: var(--lp-text);
}

.lp-anode-role {
  font-size: 0.81rem;
  font-weight: 650;
  color: var(--lp-text);
  margin-bottom: 6px;
}

.lp-anode p {
  margin: 0;
  font-size: 0.79rem;
  line-height: 1.62;
  color: var(--lp-muted);
}

.lp-arch-caption {
  margin-top: 16px;
  padding: 12px 14px;
  border-radius: 10px;
  background: var(--lp-surface-2);
  font-size: 0.84rem;
  color: var(--lp-text);
  line-height: 1.6;
}

/* ==================== DEPLOYMENT TERMINAL ==================== */
.lp-deploy-card {
  --lp-surface-2: rgba(255, 255, 255, 0.08);
  --lp-border: rgba(255, 255, 255, 0.14);
  --lp-text: #f4f4f5;
  max-width: 920px;
  margin: 0 auto;
  border-radius: 16px;
  border: 1px solid var(--lp-window-border);
  background: var(--lp-window-bg);
  color: #e4e4e7;
  overflow: hidden;
  box-shadow: var(--lp-shadow-xl);
}

.lp-deploy-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 12px 16px;
  background: var(--lp-window-bar);
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
}

.lp-deploy-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.lp-dtab {
  padding: 6px 12px;
  border-radius: 8px;
  border: none;
  background: transparent;
  color: #a1a1aa;
  font-size: 0.8rem;
  font-weight: 600;
  cursor: pointer;
}

.lp-dtab.active {
  background: rgba(59, 130, 246, 0.22);
  color: #93c5fd;
}

.lp-deploy-sub {
  padding: 11px 18px 0;
  font-size: 0.8rem;
  color: #94a3b8;
}

.lp-deploy-code {
  margin: 0;
  padding: 14px 18px 20px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.82rem;
  line-height: 1.75;
  color: #e2e8f0;
  overflow-x: auto;
}

.lp-guide-grid {
  margin-top: 28px;
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
}

.lp-guide-card {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 18px;
  border-radius: 14px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  text-decoration: none;
  transition: transform 0.18s, border-color 0.18s;
}

.lp-guide-card:hover {
  transform: translateY(-2px);
  border-color: var(--lp-border-strong);
}

.lp-gstep {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 700;
  color: var(--lp-accent);
}

.lp-guide-card strong {
  font-size: 0.94rem;
  color: var(--lp-text);
}

.lp-guide-card p {
  margin: 0;
  font-size: 0.81rem;
  line-height: 1.58;
  color: var(--lp-muted);
}

/* ==================== FINAL CTA ==================== */
.lp-cta-sec {
  padding-top: 24px;
  padding-bottom: 92px;
}

.lp-cta-banner {
  position: relative;
  text-align: center;
  padding: 56px 28px;
  border-radius: 22px;
  border: 1px solid var(--lp-border-strong);
  background: var(--lp-surface);
  overflow: hidden;
}

.lp-cta-glow {
  position: absolute;
  inset: -40% 10% auto 10%;
  height: 260px;
  background: radial-gradient(circle, rgba(59, 130, 246, 0.22), rgba(99, 102, 241, 0.08) 55%, transparent 75%);
  filter: blur(45px);
  pointer-events: none;
}

.lp-cta-banner h2 {
  position: relative;
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
  font-size: clamp(1.55rem, 3vw, 2.2rem);
  font-weight: 760;
  letter-spacing: -0.03em;
  color: var(--lp-text);
}

.lp-cta-banner p {
  position: relative;
  margin: 14px auto 0;
  max-width: 560px;
  font-size: 0.94rem;
  line-height: 1.72;
  color: var(--lp-muted);
}

/* ==================== SHARED BADGES ==================== */
.lp-badge-green,
.lp-badge-blue,
.lp-badge-amber,
.lp-badge-red,
.lp-badge-slate {
  display: inline-flex;
  align-items: center;
  font-family: var(--vp-font-family-mono);
  font-size: 0.69rem;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 999px;
  white-space: nowrap;
}

.lp-badge-green { background: rgba(16, 185, 129, 0.14); color: var(--lp-badge-green-fg); }
.lp-badge-blue { background: rgba(59, 130, 246, 0.15); color: var(--lp-badge-blue-fg); }
.lp-badge-amber { background: rgba(245, 158, 11, 0.16); color: var(--lp-badge-amber-fg); }
.lp-badge-red { background: rgba(239, 68, 68, 0.16); color: var(--lp-badge-red-fg); }
.lp-badge-slate { background: rgba(148, 163, 184, 0.15); color: var(--lp-badge-slate-fg); }

.text-amber { color: #fbbf24 !important; }
.text-green { color: #34d399 !important; }
.text-red { color: #f87171 !important; }
.text-muted { color: #94a3b8 !important; }

/* ==================== RESPONSIVE ==================== */
@media (max-width: 1024px) {
  .lp-mock-shell { grid-template-columns: 1fr; }
  .lp-mock-sidebar { display: none; }
  .lp-host-cards { grid-template-columns: 1fr; }
  .lp-mock-claude { grid-template-columns: 1fr; }
  .lp-topo-flow { grid-template-columns: 1fr; }
  .lp-topo-arrow { transform: rotate(90deg); justify-self: center; }
  .lp-arch-nodes { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .lp-guide-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .span-7, .span-6, .span-5 { grid-column: span 12; }
}

@media (max-width: 640px) {
  .lp-hero { padding: 48px 0 60px; }
  .lp-window-addr { display: none; }
  .lp-mock-kpi-bar { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .lp-strip-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .lp-stat { border-right: none; border-bottom: 1px solid var(--lp-border); }
  .lp-arch-nodes { grid-template-columns: 1fr; }
  .lp-guide-grid { grid-template-columns: 1fr; }
  .lp-gov-groups, .lp-plugin-list { grid-template-columns: 1fr; }
}
</style>
