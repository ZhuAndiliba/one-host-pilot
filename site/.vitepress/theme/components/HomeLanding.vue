<script setup lang="ts">
import { ref, computed } from 'vue'
import { withBase } from 'vitepress'

type PreviewTab = 'overview' | 'claude' | 'ssh' | 'topology'
type ScenarioId = 'onboard' | 'ai-disk' | 'compose' | 'dns'
type InstallTab = 'docker' | 'source'

const activePreview = ref<PreviewTab>('overview')
const activeScenario = ref<ScenarioId>('onboard')
const activeInstall = ref<InstallTab>('docker')

// Interactive Hero AI Diff/Approval state
const approvalState = ref<'pending' | 'approved' | 'rejected'>('pending')

// Interactive Bento Thinking slider state
const thinkingLevels = [
  { id: 'off', label: '关闭', desc: '零思考开销，快速回复' },
  { id: 'low', label: '轻度', desc: '日常只读巡检' },
  { id: 'medium', label: '均衡', desc: '默认多步诊断' },
  { id: 'high', label: '深度', desc: '跨容器与网络排障' },
  { id: 'max', label: '极限', desc: '复杂问题根因分析' },
] as const
const thinkingIndex = ref(3)
const currentThinking = computed(() => thinkingLevels[thinkingIndex.value])

// Interactive Bento plugin toggles
const demoPlugins = ref([
  { id: 'web-ssh', name: 'Web SSH 网页终端', desc: '@xterm/xterm · Ed25519', enabled: true },
  { id: 'domains', name: '多账号域名管理', desc: 'Cloudflare · 阿里云 DNS', enabled: true },
  { id: 'bt-panel', name: '宝塔面板桥接', desc: '按主机独立凭据', enabled: true },
  { id: 'looseleaf', name: 'Looseleaf 纸墨主题', desc: '可选手绘风格外观', enabled: false },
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
  docker: {
    title: 'Docker Compose 部署（推荐）',
    subtitle: '免克隆源码，直接拉取 GHCR 多架构镜像（amd64/arm64），1–2 分钟即可启动，首次运行自动生成主控 SSH 密钥。',
    code: `# 方式 A：一键引导脚本（自动下载 Compose、生成 0600 随机 .env 并启动）
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash

# 方式 B：手动 3 步启动（方便先检查配置再拉起）
mkdir -p /opt/one-host-pilot && cd /opt/one-host-pilot
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/docker/docker-compose.ghcr.yml -o docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/.env.docker.example -o .env && chmod 600 .env
# 编辑 .env 填入强随机密钥与访问来源后执行：
docker compose --env-file .env pull && docker compose --env-file .env up -d`,
  },
  source: {
    title: '源码直接运行',
    subtitle: '适合本地开发或无 Docker 环境（需要 Go 1.24+、Bun 1.1+ 与 PostgreSQL 16+），启动后可直接配置多模型直连 API。',
    code: `# 1. 克隆仓库并启动后端（自动执行 SQL 迁移）
git clone https://github.com/ZhuAndiliba/one-host-pilot.git && cd one-host-pilot
export OHP_DATABASE_URL="postgres://ohp:your_password@127.0.0.1:5432/ohp?sslmode=disable"
export OHP_SECRET_KEY="$(openssl rand -hex 32)" OHP_ADMIN_KEY="ohp_$(openssl rand -hex 16)"
export OHP_LISTEN_ADDR="127.0.0.1:18090" OHP_PROBE_LISTEN_ADDR="0.0.0.0:19114"
export OHP_INSTALL_SCRIPT_PATH="$(pwd)/deploy/install-probe.sh"
cd backend && go run ./cmd/ohpd serve

# 2. 新开终端启动前端面板（默认 5173，自动反代 /api 到 18090）
bun install && bun run dev`,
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

interface ScenarioItem {
  id: ScenarioId
  tab: string
  badge: string
  title: string
  desc: string
  steps: string[]
  codeTitle: string
  code: string
}

const scenarios: ScenarioItem[] = [
  {
    id: 'onboard',
    tab: '① 一键接入新 VPS 与 Web SSH',
    badge: '新机上线 · 约 1 分钟',
    title: '复制公钥 + 一行探针脚本，马上打开浏览器终端',
    desc: '新买一台 VPS 后不用在本地反复改 SSH config，在主控面板添加主机即可实时监控并随时用 Web SSH 连上去维护。',
    steps: [
      '在「插件与设置」顶栏（或添加主机向导中）点击「复制主控 SSH 公钥」，追加到新 VPS 的 ~/.ssh/authorized_keys',
      '在「服务器总览」点击添加主机，填入 IP、端口与用户名并测通 SSH 连接',
      '在 VPS 上运行面板生成的一行探针安装命令（或一键远程安装），十几秒后点开 Web SSH',
    ],
    codeTitle: '新机接入示例 · hk-edge-01',
    code: `# 1. 在面板生成并复制的探针安装命令（被管机免开入站端口）
$ curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- \\
    --server "http://203.0.113.10:19114" \\
    --host-id "hk-edge-01" --cred-id "..." --token "..."
[ohp-probe] 已安装非 root 只读探针 (aarch64)
[ohp-probe] systemd 服务已启动，每 15s 上报至主控

# 2. 回到面板打开 Web SSH，直接开始日常维护
root@hk-edge-01:~# uptime && docker ps -q | wc -l
 14:22:08 up 18 days,  3:41,  load average: 0.14, 0.19, 0.16
5`,
  },
  {
    id: 'ai-disk',
    tab: '② 让 AI 查磁盘爆满并审批清理',
    badge: 'AI 排障 · 审批可控',
    title: '一句话让 AI 定位大文件与悬空镜像，核对后再清理',
    desc: '主机磁盘告警时直接问右侧 AI 助手。AI 会调用只读工具排查原因并实时直播命令过程，真正清理前弹出审批卡片由你确认。',
    steps: [
      '输入提问：「sg-app-01 的 /data 快满了，帮我找出最大的目录和可清理的 Docker 悬空镜像」',
      'AI 自动调用 inspect_host_disk_usage 巡检挂载点、大文件 Top 15 与悬空镜像，命令输出实时投屏到右下角 PiP 终端',
      '核对 AI 给出的清理清单后点击「批准执行」，释放空间并自动写入操作记录',
    ],
    codeTitle: 'AI 排障会话 · sg-app-01 (confirm_write)',
    code: `你：帮我查 sg-app-01 上 /data 占用 88% 的原因，列出可安全清理项。

[tool] inspect_host_disk_usage(hostId="sg-app-01", paths=["/data"])  0.54s
  目录汇总: 18.4G /data/docker/overlay2 · 6.2G /data/logs/app-2026-09.log
  悬空镜像: 11 个可回收镜像，共 7.8 GB（journalctl 日志 1.4 GB）

[等待审批] docker image prune -f && truncate -s 0 /data/logs/app-2026-09.log
  → 经你点击「批准执行」后运行，释放 14.0 GB 空间`,
  },
  {
    id: 'compose',
    tab: '③ 改 Docker Compose 预览 Diff 自动校验',
    badge: '容器运维 · 带回滚',
    title: '在线改 Compose 先看 Diff、自动备份并校验语法',
    desc: '调整内存限制、环境变量或镜像版本时不用翻终端敲 vim，面板自带 Diff 预览、自动备份和 docker compose config 校验。',
    steps: [
      '进入主机 Docker 页面，按 Compose 项目展开并打开 docker-compose.yml 编辑器',
      '修改配置后先对比逐行 Diff，保存前自动备份旧版本并执行语法校验',
      '确认无误后应用更新；如果新配置启动失败，直接从备份记录一键回滚',
    ],
    codeTitle: 'docker-compose.yml · Diff 预览与校验',
    code: `--- /srv/billing/docker-compose.yml (backup .20261204-2055)
+++ /srv/billing/docker-compose.yml (pending)
@@ -12,4 +12,5 @@
   billing-worker:
-    image: ghcr.io/acme/billing:1.4.2
-    mem_limit: 512m
+    image: ghcr.io/acme/billing:1.4.3
+    mem_limit: 1024m
+    restart: unless-stopped

✓ docker compose config 校验通过 · 已自动备份原文件`,
  },
  {
    id: 'dns',
    tab: '④ 改 Cloudflare 解析并直跳主机 Nginx',
    badge: '多云 DNS · 站点联动',
    title: '一眼识别 Cloudflare 小黄云代理，顺手改好源站 Nginx',
    desc: '把多个 Cloudflare 和阿里云账号的域名收在一起管理，切完解析或小黄云代理后，直接点进目标主机调整 Nginx 配置。',
    steps: [
      '在「域名资产」绑定多个 Cloudflare / 阿里云账号，统一查看全部解析记录与 SSL 证书到期时间',
      '界面自动标出 Cloudflare CDN 代理状态与源站 IP 暴露提醒，支持在线改记录或一键切换小黄云',
      '点击域名关联的主机站点，直接跳到该主机的 Nginx 配置页，改完自动跑 nginx -t 再重载',
    ],
    codeTitle: '域名资产 → 主机 Nginx 联动',
    code: `[Cloudflare · 账号 A]
  api.demo-ops.dev    A     203.0.113.10   ☁ 小黄云已代理   TLS 剩余 78 天
  img.demo-ops.dev    A     203.0.113.10   ⚠ 仅 DNS（暴露源站 IP）→ [开启代理]

[阿里云 DNS · 账号 B]
  app.cloud-site.cn   CNAME edge.demo.dev  TTL 600          TLS 剩余 54 天

→ 点击 api.demo-ops.dev 跳转至 hk-edge-01 / Nginx 站点：
  $ nginx -t && systemctl reload nginx   ✓ 校验通过并已平滑重载`,
  },
]

const currentScenario = computed(
  () => scenarios.find((item) => item.id === activeScenario.value) ?? scenarios[0],
)

const compactContainers = [
  {
    name: 'ohp-web',
    port: ':5173 → 80',
    desc: '静态前端与 /api 反代（支持 Web SSH 与 SSE 流）',
  },
  {
    name: 'ohp-api',
    port: ':18090 / :19114',
    desc: 'Go 后端控制面，:19114 仅处理探针上报与安装脚本',
  },
  {
    name: 'ohp-postgres',
    port: '仅内网',
    desc: 'PostgreSQL 18，存主机状态、加密凭据与操作记录',
  },
  {
    name: 'ohp-claude',
    port: '仅内网',
    desc: '独立 AI CLI 运行环境，不暴露宿主机端口与 SSH 密钥',
  },
]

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
      </div>

      <div class="lp-container lp-hero-inner">
        <a class="lp-pill-badge" :href="withBase('/guide/claude-ai.html')">
          <span class="lp-status-indicator" />
          <span>支持 Claude / DeepSeek / OpenAI / Ollama · 个人非商业免费</span>
          <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path d="M5 12h14m-6-6 6 6-6 6" />
          </svg>
        </a>

        <h1 class="lp-hero-title">
          一台主控，管好你所有的<br />
          <span class="lp-hero-emphasis">Linux 服务器</span>
        </h1>

        <p class="lp-hero-sub">
          轻量、自托管的多机运维面板。在一个界面里完成多机监控、浏览器 Web SSH、Docker Compose 在线编辑与回滚、Nginx 与防火墙管理、Cloudflare / 阿里云 DNS 解析，以及可审批的多模型 AI 排障。
        </p>

        <div class="lp-hero-actions">
          <a class="lp-btn lp-btn-primary" :href="withBase('/guide/quick-start.html')">
            <span>快速开始部署</span>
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
          <div class="lp-window">
            <!-- Window Top Bar -->
            <div class="lp-window-bar">
              <div class="lp-window-dots" aria-hidden="true">
                <span />
                <span />
                <span />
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
                  AI 助手 + 终端直播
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
                  DNS 与服务拓扑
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
                    <span class="lp-mock-logo-mark" aria-hidden="true">
                      <svg viewBox="14 13 100 100" fill="none">
                        <path d="M64 18L99.8 38.7L81.6 49.2L64 39L46.4 49.2L28.2 38.7Z" fill="currentColor" />
                        <path d="M24.2 45.6L42.3 56.1V76.5L60 86.7V107.7L24.2 87Z" fill="currentColor" fill-opacity="0.68" />
                        <path d="M103.8 45.6V87L68 107.7V86.7L85.7 76.5V56.1Z" fill="currentColor" fill-opacity="0.4" />
                        <path d="M64 46.5C64 56.5 71.5 64 81.5 64C71.5 64 64 71.5 64 81.5C64 71.5 56.5 64 46.5 64C56.5 64 64 56.5 64 46.5Z" fill="currentColor" />
                      </svg>
                    </span>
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
                    <span>AI 助手</span>
                    <span class="lp-mini-tag">多模型</span>
                  </button>
                </aside>

                <div class="lp-mock-main">
                  <div class="lp-mock-kpi-bar">
                    <div class="lp-kpi">
                      <span class="lp-kpi-label">纳管主机</span>
                      <span class="lp-kpi-val">3<small>/3 在线</small></span>
                    </div>
                    <div class="lp-kpi">
                      <span class="lp-kpi-label">运行容器</span>
                      <span class="lp-kpi-val">14<small> Docker</small></span>
                    </div>
                    <div class="lp-kpi">
                      <span class="lp-kpi-label">待处理告警</span>
                      <span class="lp-kpi-val text-amber">1<small> 容器退出</small></span>
                    </div>
                    <div class="lp-kpi">
                      <span class="lp-kpi-label">托管域名</span>
                      <span class="lp-kpi-val text-green">6<small> CF · 阿里云</small></span>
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

                    <!-- Host 3 (PostgreSQL + Redis production node) -->
                    <div class="lp-host-card">
                      <div class="lp-hc-top">
                        <div class="lp-hc-name">
                          <span class="lp-status-dot green" />
                          <strong>tokyo-db-01</strong>
                        </div>
                        <span class="lp-hc-tier tier-ro">read_only</span>
                      </div>
                      <div class="lp-hc-meta">192.0.2.88 · Ubuntu 24.04 · PostgreSQL &amp; Redis</div>
                      <div class="lp-meters">
                        <div class="lp-meter">
                          <span>CPU</span>
                          <div class="lp-bar"><i style="width: 12%" /></div>
                          <b>12%</b>
                        </div>
                        <div class="lp-meter">
                          <span>内存</span>
                          <div class="lp-bar"><i style="width: 58%" /></div>
                          <b>58%</b>
                        </div>
                        <div class="lp-meter">
                          <span>/var/pg</span>
                          <div class="lp-bar"><i style="width: 44%" /></div>
                          <b>44%</b>
                        </div>
                      </div>
                      <div class="lp-hc-foot">
                        <span class="lp-chip-ok">PG 16 · Redis</span>
                        <span class="lp-chip-muted">UFW 已启用</span>
                        <button type="button" class="lp-chip-act" @click="activePreview = 'ssh'">
                          Web SSH
                        </button>
                      </div>
                    </div>
                  </div>
                </div>
              </div>

              <!-- TAB 2: AI ASSISTANT + LIVE PIP TERMINAL -->
              <div v-else-if="activePreview === 'claude'" class="lp-mock-claude">
                <div class="lp-claude-chat">
                  <div class="lp-claude-head">
                    <div class="lp-claude-head-left">
                      <span class="lp-spark" />
                      <strong>AI 运维助手</strong>
                      <span class="lp-badge-green">Claude / DeepSeek / OpenAI / Ollama</span>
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
                      <span class="lp-trace-meta">sg-app-01 · 0.42s · 实时输出</span>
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
                        <span>✓ 已通过审批并重启 billing-worker（Up 2s），已写入操作记录。</span>
                        <button type="button" class="lp-reset-link" @click="approvalState = 'pending'">
                          重演
                        </button>
                      </div>
                      <div v-else class="lp-approval-result denied">
                        <span>已拒绝该操作，容器状态保持不变并记入操作记录。</span>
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

<span class="t-green">✓ 排查完成 · 耗时 420ms · 已写入操作记录</span></pre>
                </div>
              </div>

              <!-- TAB 3: WEB SSH TERMINAL -->
              <div v-else-if="activePreview === 'ssh'" class="lp-mock-ssh">
                <div class="lp-ssh-topbar">
                  <div class="lp-ssh-tags">
                    <span class="lp-badge-green">● 已连接 · root@hk-edge-01:22</span>
                    <span class="lp-badge-slate">Ed25519 密钥登录</span>
                    <span class="lp-badge-slate">@xterm/xterm</span>
                  </div>
                  <span class="lp-ssh-rtt">RTT 12ms</span>
                </div>
                <pre v-pre class="lp-term-code lp-term-lg"><span class="t-green">root@hk-edge-01</span>:<span class="t-blue">~</span># docker ps --format "table {{.Names}}\t{{.Status}}\t{{.Ports}}"
NAMES           STATUS                   PORTS
edge-nginx      <span class="t-green">Up 18 days (healthy)</span>     0.0.0.0:80->80/tcp, 0.0.0.0:443->443/tcp
billing-api     <span class="t-green">Up 18 days (healthy)</span>     127.0.0.1:8080->8080/tcp
redis-cache     <span class="t-green">Up 18 days (healthy)</span>     127.0.0.1:6379->6379/tcp

<span class="t-green">root@hk-edge-01</span>:<span class="t-blue">~</span># df -h / /data
Filesystem      Size  Used Avail Use% Mounted on
/dev/vda1        40G   12G   26G  31% /
/dev/vdb1       100G   38G   57G  40% /data

<span class="t-green">root@hk-edge-01</span>:<span class="t-blue">~</span># nginx -t &amp;&amp; systemctl reload nginx
<span class="t-cyan">nginx: the configuration file /etc/nginx/nginx.conf syntax is ok</span>
<span class="t-green">nginx: configuration file /etc/nginx/nginx.conf test is successful</span>
<span class="t-green">root@hk-edge-01</span>:<span class="t-blue">~</span># <span class="lp-cursor" /></pre>
              </div>

              <!-- TAB 4: MULTI-ACCOUNT DNS & SERVICE TOPOLOGY -->
              <div v-else class="lp-mock-topo">
                <div class="lp-topo-flow">
                  <div class="lp-topo-col">
                    <div class="lp-topo-label">多账号 DNS 管理</div>
                    <div class="lp-topo-box">
                      <div class="lp-topo-row">
                        <strong>api.demo-ops.dev</strong>
                        <span class="lp-badge-amber">Cloudflare 小黄云</span>
                      </div>
                      <div class="lp-topo-sub">已开启 CDN 代理 · 源站 IP 未暴露 · SSL 剩余 78 天</div>
                    </div>
                    <div class="lp-topo-box">
                      <div class="lp-topo-row">
                        <strong>app.cloud-site.cn</strong>
                        <span class="lp-badge-blue">阿里云 DNS</span>
                      </div>
                      <div class="lp-topo-sub">多账号加密托管 · 在线编辑 A/CNAME/TXT · 一键切代理</div>
                    </div>
                  </div>

                  <div class="lp-topo-arrow" aria-hidden="true">→</div>

                  <div class="lp-topo-col">
                    <div class="lp-topo-label">业务服务与站点</div>
                    <div class="lp-topo-box active">
                      <div class="lp-topo-row">
                        <strong>Edge Gateway</strong>
                        <span class="lp-badge-green">健康 2/2</span>
                      </div>
                      <div class="lp-topo-sub">跨机汇总 Docker Compose 与 systemd 运行状态</div>
                    </div>
                    <div class="lp-topo-box">
                      <div class="lp-topo-row">
                        <strong>宝塔 + Docker 混布</strong>
                        <span class="lp-badge-slate">按机桥接</span>
                      </div>
                      <div class="lp-topo-sub">同机上的宝塔站点与 Docker 容器同屏查看与跳转</div>
                    </div>
                  </div>

                  <div class="lp-topo-arrow" aria-hidden="true">→</div>

                  <div class="lp-topo-col">
                    <div class="lp-topo-label">目标主机与 Nginx</div>
                    <div class="lp-topo-box">
                      <div class="lp-topo-row">
                        <strong>edge-nginx</strong>
                        <span class="lp-badge-slate">hk-edge-01</span>
                      </div>
                      <div class="lp-topo-sub">从域名直跳主机 Nginx 站点，改完自动 <code>nginx -t</code> 重载</div>
                    </div>
                    <div class="lp-topo-box">
                      <div class="lp-topo-row">
                        <strong>gateway-worker.service</strong>
                        <span class="lp-badge-slate">sg-app-01</span>
                      </div>
                      <div class="lp-topo-sub">systemd 单元 · 日志查看与重启直达单机详情</div>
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

    <!-- ==================== KEY HIGHLIGHTS STRIP ==================== -->
    <section class="lp-strip">
      <div class="lp-container">
        <div class="lp-strip-grid">
          <div class="lp-stat">
            <div class="lp-stat-num">多机统一视图</div>
            <div class="lp-stat-desc">CPU、内存、真实磁盘与容器状态一屏巡检</div>
          </div>
          <div class="lp-stat">
            <div class="lp-stat-num">浏览器 Web SSH</div>
            <div class="lp-stat-desc">打开网页直连终端，免装本地 SSH 客户端</div>
          </div>
          <div class="lp-stat">
            <div class="lp-stat-num">多模型 AI 排障</div>
            <div class="lp-stat-desc">Claude / OpenAI / DeepSeek / Ollama 均可接入</div>
          </div>
          <div class="lp-stat">
            <div class="lp-stat-num">10 模块按需开关</div>
            <div class="lp-stat-desc">用不到的功能随时隐藏，不删历史数据</div>
          </div>
        </div>
      </div>
    </section>

    <!-- ==================== ASYMMETRIC SWISS HAIRLINE BENTO GRID ==================== -->
    <section class="lp-section">
      <div class="lp-container">
        <div class="lp-sec-header">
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
              原生支持 <strong>Anthropic Claude、OpenAI、DeepSeek、Gemini、Qwen、API 中转站与本地 Ollama</strong>；内置 19 个运维工具（查磁盘 Top 15、悬空镜像、日志、安全 SSH、Compose Diff 审批、拉起 Web SSH），执行命令实时投屏到悬浮终端，写操作经你审批后才运行。
            </p>

            <!-- Interactive Thinking Effort Selector -->
            <div class="lp-bento-widget">
              <div class="lp-widget-head">
                <span>5 档思考强度（可点选体验）</span>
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
                  <span>19 个运维工具</span>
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
                <span class="lp-badge-green">config 校验通过</span>
              </div>
              <div class="lp-diff-body">
                <div class="lp-diff-line del">- mem_limit: 512m</div>
                <div class="lp-diff-line add">+ mem_limit: 1024m</div>
                <div class="lp-diff-line add">+ restart: unless-stopped</div>
              </div>
              <div class="lp-diff-foot">
                <span>自动备份 · 一键回滚</span>
                <span>@xterm/xterm Web SSH</span>
              </div>
            </div>
          </div>

          <!-- BENTO 3 (Span 5): Multi-Account Cloudflare & Aliyun DNS -->
          <div class="lp-card span-5">
            <div class="lp-card-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <circle cx="12" cy="12" r="9" />
                <path d="M3.6 9h16.8M3.6 15h16.8M12 3a14.5 14.5 0 0 0 0 18M12 3a14.5 14.5 0 0 1 0 18" />
              </svg>
              <span>域名资产 · 多云解析</span>
            </div>
            <h3>多账号 Cloudflare &amp; 阿里云 DNS 统一管</h3>
            <p>
              在线增删改解析记录，自动识别 Cloudflare 小黄云 CDN 代理与源站 IP 暴露风险，支持一键切换代理、查看 SSL 到期并直跳对应主机 Nginx。
            </p>

            <div class="lp-dns-list">
              <div class="lp-dns-row">
                <div>
                  <strong>api.demo-ops.dev</strong>
                  <span>Cloudflare · SSL 剩余 78 天</span>
                </div>
                <span class="lp-badge-amber">小黄云已代理</span>
              </div>
              <div class="lp-dns-row">
                <div>
                  <strong>origin.demo-ops.dev</strong>
                  <span>仅 DNS · 提示源站 IP 暴露</span>
                </div>
                <span class="lp-badge-blue">一键开代理</span>
              </div>
            </div>
            <div class="lp-chain-strip">
              <span>域名解析</span>
              <i>→</i>
              <span>Edge Gateway</span>
              <i>→</i>
              <span>主机 Nginx 配置</span>
            </div>
          </div>

          <!-- BENTO 4 (Span 7): Single-Host Daily Ops -->
          <div class="lp-card span-7">
            <div class="lp-card-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <rect x="2" y="3" width="20" height="14" rx="2" />
                <path d="M8 21h8m-4-4v4" />
              </svg>
              <span>单机高频治理</span>
            </div>
            <h3>单机高频治理，常用工具一屏全搞定</h3>
            <p>
              点进任意服务器，4 组清晰的折叠导航把日常排障和维护归置妥当，从磁盘、进程到 Nginx、防火墙和宝塔桥接都能直接操作。
            </p>

            <div class="lp-gov-groups">
              <div class="lp-gov-group">
                <span class="lp-gov-title">磁盘与终端</span>
                <div class="lp-gov-chips">
                  <span>去重真实磁盘</span>
                  <span>Web SSH 终端</span>
                </div>
              </div>
              <div class="lp-gov-group">
                <span class="lp-gov-title">进程与服务</span>
                <div class="lp-gov-chips">
                  <span>进程与端口归属</span>
                  <span>Docker &amp; Compose</span>
                  <span>systemd 日志</span>
                </div>
              </div>
              <div class="lp-gov-group">
                <span class="lp-gov-title">站点与网络</span>
                <div class="lp-gov-chips">
                  <span>Nginx（nginx -t 重载）</span>
                  <span>UFW 防火墙</span>
                  <span>SSH 公钥管理</span>
                </div>
              </div>
              <div class="lp-gov-group">
                <span class="lp-gov-title">扩展与策略</span>
                <div class="lp-gov-chips">
                  <span>宝塔面板按机桥接</span>
                  <span>AI 4 档主机权限</span>
                </div>
              </div>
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

            <div class="lp-dual-paths">
              <div class="lp-path-box read">
                <div class="lp-path-title">
                  <span>状态采集（只读）</span>
                  <span class="lp-badge-green">被管机免开端口</span>
                </div>
                <code>ohp-probe ──每 15s 出站上报──▶ 主控 :19114</code>
              </div>
              <div class="lp-path-box write">
                <div class="lp-path-title">
                  <span>主动运维与 Web SSH</span>
                  <span class="lp-badge-blue">Ed25519 + 操作记录</span>
                </div>
                <code>ohp-api ──二次确认 + 审计记录──▶ 目标机 SSH :22</code>
              </div>
            </div>
          </div>

          <!-- BENTO 6 (Span 6): 10 Toggleable Modules + Dual Themes -->
          <div class="lp-card span-6">
            <div class="lp-card-tag">
              <svg class="lp-ico-xs" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <rect x="2" y="7" width="20" height="10" rx="5" />
                <circle cx="16" cy="12" r="3" />
              </svg>
              <span>10 个可开关内置插件 + 1 个原生内置核心 Claude AI</span>
            </div>
            <h3>10 个功能模块按需开关，支持双外观</h3>
            <p>
              在「插件与设置 → 插件中心」可随时关闭用不到的模块，让界面保持清爽，不会删除已有数据或影响服务器上的服务。默认提供 Vercel Geist 日/夜间主题，也可一键启用 Looseleaf 纸墨手绘外观。
            </p>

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

    <!-- ==================== REAL WORKFLOWS + COMPACT DEPLOYMENT OVERVIEW ==================== -->
    <section class="lp-section lp-section-alt">
      <div class="lp-container">
        <div class="lp-sec-header">
          <span class="lp-eyebrow">REAL WORKFLOWS</span>
          <h2>真实运维场景示例</h2>
          <p>切换下方 4 个常见场景，直接看日常用 OH Pilot 处理线上任务有多顺手。</p>
        </div>

        <div class="lp-flow-tabs" role="tablist" aria-label="真实运维场景">
          <button
            v-for="sc in scenarios"
            :key="sc.id"
            type="button"
            role="tab"
            :aria-selected="activeScenario === sc.id"
            class="lp-ftab"
            :class="{ active: activeScenario === sc.id }"
            @click="activeScenario = sc.id"
          >
            {{ sc.tab }}
          </button>
        </div>

        <div class="lp-scenario-box">
          <div class="lp-scenario-info">
            <span class="lp-badge-slate">{{ currentScenario.badge }}</span>
            <h3>{{ currentScenario.title }}</h3>
            <p>{{ currentScenario.desc }}</p>
            <ol class="lp-step-list">
              <li v-for="(step, idx) in currentScenario.steps" :key="idx" class="lp-step-item">
                <span class="lp-step-num">{{ idx + 1 }}</span>
                <span>{{ step }}</span>
              </li>
            </ol>
          </div>

          <div class="lp-scenario-panel">
            <div class="lp-scenario-panel-head">
              <span class="lp-status-indicator" />
              <span>{{ currentScenario.codeTitle }}</span>
            </div>
            <pre class="lp-scenario-code"><code>{{ currentScenario.code }}</code></pre>
          </div>
        </div>

        <!-- Compact 4-container overview -->
        <div class="lp-mini-arch">
          <div class="lp-mini-arch-head">
            <span>精简部署结构</span>
            <span>4 个 Docker 容器各司其职，数据库与 AI 容器均不对外暴露端口</span>
          </div>
          <div class="lp-mini-arch-grid">
            <div v-for="c in compactContainers" :key="c.name" class="lp-mini-node">
              <div class="lp-mini-node-top">
                <strong>{{ c.name }}</strong>
                <span class="lp-badge-slate">{{ c.port }}</span>
              </div>
              <p>{{ c.desc }}</p>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- ==================== DEPLOYMENT SWITCHER ==================== -->
    <section class="lp-section">
      <div class="lp-container">
        <div class="lp-sec-header">
          <span class="lp-eyebrow">QUICK START</span>
          <h2>1–2 分钟快速部署</h2>
          <p>推荐使用 <code>Docker Compose</code> 拉取预构建镜像启动；本地开发也可以直接用源码运行。</p>
        </div>

        <div class="lp-deploy-card">
          <div class="lp-deploy-head">
            <div class="lp-deploy-tabs">
              <button
                type="button"
                class="lp-dtab"
                :class="{ active: activeInstall === 'docker' }"
                @click="activeInstall = 'docker'"
              >
                Docker Compose（推荐）
              </button>
              <button
                type="button"
                class="lp-dtab"
                :class="{ active: activeInstall === 'source' }"
                @click="activeInstall = 'source'"
              >
                源码直接运行
              </button>
            </div>

            <button
              type="button"
              class="lp-copy-btn lp-copy-btn-dark"
              :class="{ copied: installCopied }"
              @click="copyText(installCommands[activeInstall].code, 'install')"
            >
              <span>{{ installCopied ? '已复制 ✓' : '复制命令' }}</span>
            </button>
          </div>

          <div class="lp-deploy-sub">{{ installCommands[activeInstall].subtitle }}</div>
          <pre class="lp-deploy-code"><code>{{ installCommands[activeInstall].code }}</code></pre>
          <div class="lp-deploy-note">
            <strong>提醒：</strong>通过公网 IP 或自定义域名访问面板时，请将该地址加入 <code>.env</code> 的 <code>OHP_CORS_ORIGINS</code>（例如 <code>http://你的IP:5173,https://ops.example.com</code>），然后重新执行 <code>docker compose --env-file .env up -d</code>。
          </div>
        </div>

        <!-- 4 Guide Quick-Links -->
        <div class="lp-guide-grid">
          <a class="lp-guide-card" :href="withBase('/guide/quick-start.html')">
            <span class="lp-gstep">01</span>
            <strong>快速安装与首次登录</strong>
            <p>完整 .env 示例、CORS 配置与首次启动检查</p>
          </a>
          <a class="lp-guide-card" :href="withBase('/guide/onboarding-hosts.html')">
            <span class="lp-gstep">02</span>
            <strong>接入宿主机与远端节点</strong>
            <p>复制主控 SSH 公钥、接入本机与远端探针安装</p>
          </a>
          <a class="lp-guide-card" :href="withBase('/guide/claude-ai.html')">
            <span class="lp-gstep">03</span>
            <strong>配置多模型 AI 助手</strong>
            <p>接入 Claude / DeepSeek / OpenAI / Ollama、主机权限与 MCP</p>
          </a>
          <a class="lp-guide-card" :href="withBase('/guide/security-and-troubleshooting.html')">
            <span class="lp-gstep">04</span>
            <strong>反代、备份与排错手册</strong>
            <p>HTTPS 反向代理、PostgreSQL 备份恢复与常见报错处理</p>
          </a>
        </div>
      </div>
    </section>

    <!-- ==================== FINAL CTA BANNER ==================== -->
    <section class="lp-section lp-cta-sec">
      <div class="lp-container">
        <div class="lp-cta-banner">
          <span class="lp-crosshair tl" aria-hidden="true" />
          <span class="lp-crosshair tr" aria-hidden="true" />
          <span class="lp-crosshair bl" aria-hidden="true" />
          <span class="lp-crosshair br" aria-hidden="true" />
          <h2>现在就可以在自己的服务器上跑起来</h2>
          <p>
            所有监控状态、加密凭据与操作记录全部留在你自己的 PostgreSQL 中，无外部遥测。<br />
            仅限个人学习、研究与非商业自用，未经授权禁止任何形式的商业用途。
          </p>
          <div class="lp-hero-actions">
            <a class="lp-btn lp-btn-primary" :href="withBase('/guide/quick-start.html')">
              <span>阅读快速开始</span>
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
  font-family: var(--vp-font-family-base);
}

.ohp-lp button:focus-visible,
.ohp-lp a:focus-visible {
  outline: none;
  box-shadow: var(--lp-focus-ring);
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
  background-size: 48px 48px;
  mask-image: linear-gradient(to bottom, #000 0%, #000 62%, transparent 100%);
  -webkit-mask-image: linear-gradient(to bottom, #000 0%, #000 62%, transparent 100%);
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
  padding: 5px 14px;
  border-radius: 999px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  font-size: 0.78rem;
  font-weight: 500;
  color: var(--lp-muted);
  text-decoration: none;
  transition: border-color 0.16s ease, color 0.16s ease, background 0.16s ease;
}

.lp-pill-badge:hover {
  border-color: var(--lp-border-strong);
  background: var(--lp-surface-hover);
  color: var(--lp-text);
}

.lp-status-indicator {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  background: #46a758;
  flex-shrink: 0;
}

.lp-status-indicator.blue {
  background: var(--lp-accent);
}

.lp-hero-title {
  margin: 24px 0 0;
  font-size: clamp(2.35rem, 5.1vw, 4.15rem);
  font-weight: 700;
  line-height: 1.1;
  letter-spacing: -0.045em;
  color: var(--lp-text);
}

.lp-hero-emphasis {
  color: var(--lp-text);
}

.lp-hero-sub {
  margin: 20px 0 0;
  max-width: 660px;
  font-size: clamp(0.98rem, 1.45vw, 1.1rem);
  line-height: 1.72;
  color: var(--lp-muted);
}

.lp-hero-actions {
  margin-top: 30px;
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 10px;
}

.lp-btn {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  height: 42px;
  padding: 0 18px;
  border-radius: 8px;
  font-size: 0.9rem;
  font-weight: 550;
  letter-spacing: -0.01em;
  text-decoration: none;
  transition: border-color 0.16s ease, background 0.16s ease, color 0.16s ease;
}

.lp-btn-primary {
  background: var(--lp-btn-primary-bg);
  color: var(--lp-btn-primary-fg) !important;
  border: 1px solid var(--lp-btn-primary-bg);
}

.lp-btn-primary:hover {
  background: var(--lp-btn-primary-hover);
  border-color: var(--lp-btn-primary-hover);
}

.lp-btn-demo {
  border: 1px solid var(--lp-border-strong);
  background: var(--lp-surface);
  color: var(--lp-text) !important;
}

.lp-btn-demo:hover {
  background: var(--lp-surface-2);
  border-color: var(--lp-text);
}

.lp-demo-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  background: #46a758;
}

.lp-btn-ghost {
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  color: var(--lp-muted) !important;
}

.lp-btn-ghost:hover {
  border-color: var(--lp-border-strong);
  background: var(--lp-surface-2);
  color: var(--lp-text) !important;
}

/* 1-line Copyable Command Pill (Geist Mono) */
.lp-cmd-pill {
  margin-top: 22px;
  max-width: 100%;
  display: inline-flex;
  align-items: center;
  gap: 10px;
  padding: 6px 6px 6px 14px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  font-family: var(--vp-font-family-mono);
  font-size: 0.78rem;
}

.lp-cmd-prompt {
  color: var(--lp-dim);
  font-weight: 600;
  user-select: none;
}

.lp-cmd-text {
  color: var(--lp-text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: min(640px, 64vw);
  background: transparent !important;
  border: none !important;
  padding: 0 !important;
}

.lp-copy-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 5px 10px;
  border-radius: 6px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  color: var(--lp-text);
  font-family: var(--vp-font-family-base);
  font-size: 0.74rem;
  font-weight: 550;
  cursor: pointer;
  transition: border-color 0.15s ease, background 0.15s ease, color 0.15s ease;
}

.lp-copy-btn:hover {
  border-color: var(--lp-border-strong);
  background: var(--lp-surface-2);
}

.lp-copy-btn.copied {
  border-color: var(--lp-badge-green-border);
  background: var(--lp-badge-green-bg);
  color: var(--lp-badge-green-fg);
}

.lp-copy-btn-dark {
  border-color: rgba(255, 255, 255, 0.14);
  background: #141414;
  color: #ededed;
}

.lp-copy-btn-dark:hover {
  border-color: rgba(255, 255, 255, 0.28);
  background: #1f1f1f;
}

.lp-copy-btn-dark.copied {
  border-color: rgba(98, 192, 115, 0.36);
  background: rgba(70, 167, 88, 0.14);
  color: #62c073;
}

/* ==================== HERO PRODUCT SHOWCASE WINDOW (GEIST DARK CONSOLE) ==================== */
.lp-showcase-outer {
  position: relative;
  width: 100%;
  max-width: 1080px;
  margin-top: 44px;
  text-align: left;
}

.lp-window {
  --lp-badge-green-bg: rgba(70, 167, 88, 0.14);
  --lp-badge-green-fg: #62c073;
  --lp-badge-green-border: rgba(98, 192, 115, 0.28);
  --lp-badge-blue-bg: rgba(82, 168, 255, 0.14);
  --lp-badge-blue-fg: #52a8ff;
  --lp-badge-blue-border: rgba(82, 168, 255, 0.28);
  --lp-badge-amber-bg: rgba(255, 178, 36, 0.14);
  --lp-badge-amber-fg: #ffb224;
  --lp-badge-amber-border: rgba(255, 178, 36, 0.28);
  --lp-badge-red-bg: rgba(255, 97, 102, 0.14);
  --lp-badge-red-fg: #ff6166;
  --lp-badge-red-border: rgba(255, 97, 102, 0.28);
  --lp-badge-slate-bg: rgba(255, 255, 255, 0.06);
  --lp-badge-slate-fg: #a1a1a1;
  --lp-badge-slate-border: rgba(255, 255, 255, 0.12);
  border-radius: 12px;
  border: 1px solid var(--lp-window-border);
  background: #131316;
  box-shadow: var(--lp-shadow-xl);
  overflow: hidden;
  color: #ededed;
}

.lp-window-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 16px;
  background: #18181b;
  border-bottom: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-window-dots {
  display: flex;
  gap: 6px;
}

.lp-window-dots span {
  width: 9px;
  height: 9px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.16);
}

.lp-preview-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 3px;
  padding: 3px;
  border-radius: 8px;
  background: #131316;
  border: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-ptab {
  padding: 4px 11px;
  border-radius: 6px;
  border: 1px solid transparent;
  background: transparent;
  color: #a1a1a1;
  font-size: 0.76rem;
  font-weight: 500;
  cursor: pointer;
  transition: background 0.14s ease, color 0.14s ease, border-color 0.14s ease;
}

.lp-ptab:hover {
  color: #ededed;
}

.lp-ptab.active {
  background: #ededed;
  color: #141417;
  font-weight: 600;
}

.lp-window-addr {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  color: #737373;
}

.lp-window-body {
  min-height: 368px;
  padding: 16px;
  background: #131316;
}

/* Mock Tab 1: Overview (Geist Same-Polarity Left Rail + Hairline Cards) */
.lp-mock-shell {
  display: grid;
  grid-template-columns: 168px 1fr;
  gap: 14px;
}

.lp-mock-sidebar {
  display: flex;
  flex-direction: column;
  padding: 12px;
  border-radius: 8px;
  background: #18181b;
  border: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-mock-brand {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 0.84rem;
  font-weight: 650;
  letter-spacing: -0.02em;
  color: #ededed;
  padding-bottom: 10px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.1);
}

.lp-mock-logo-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  border-radius: 4px;
  background: #ededed;
  color: #141417;
  flex-shrink: 0;
}

.lp-mock-logo-mark svg {
  width: 13px;
  height: 13px;
  display: block;
}

.lp-mock-nav {
  margin-top: 10px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  flex: 1;
}

.lp-mock-nav-item {
  position: relative;
  padding: 6px 10px;
  border-radius: 6px;
  font-size: 0.77rem;
  color: #a1a1a1;
  cursor: pointer;
  transition: background 0.14s ease, color 0.14s ease;
}

.lp-mock-nav-item:hover {
  background: rgba(255, 255, 255, 0.05);
  color: #ededed;
}

.lp-mock-nav-item.active {
  background: #1a1a1a;
  color: #ededed;
  font-weight: 550;
}

.lp-mock-nav-item.active::before {
  content: '';
  position: absolute;
  left: 0;
  top: 6px;
  bottom: 6px;
  width: 2px;
  border-radius: 2px;
  background: #ededed;
}

.lp-mock-claude-btn {
  margin-top: 12px;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 7px 10px;
  border-radius: 6px;
  border: 1px solid rgba(255, 255, 255, 0.16);
  background: #141414;
  color: #ededed;
  font-size: 0.75rem;
  font-weight: 550;
  cursor: pointer;
  transition: border-color 0.14s ease, background 0.14s ease;
}

.lp-mock-claude-btn:hover {
  border-color: rgba(255, 255, 255, 0.3);
  background: #1f1f1f;
}

.lp-spark {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #ededed;
  flex-shrink: 0;
}

.lp-mini-tag {
  margin-left: auto;
  padding: 1px 5px;
  border-radius: 4px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.64rem;
  background: rgba(255, 255, 255, 0.08);
  color: #a1a1a1;
  border: 1px solid rgba(255, 255, 255, 0.1);
}

.lp-mock-main {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.lp-mock-kpi-bar {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 1px;
  border-radius: 8px;
  overflow: hidden;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(255, 255, 255, 0.12);
}

.lp-kpi {
  padding: 10px 12px;
  background: #18181b;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.lp-kpi-label {
  font-size: 0.69rem;
  color: #737373;
}

.lp-kpi-val {
  font-family: var(--vp-font-family-mono);
  font-variant-numeric: tabular-nums;
  font-size: 1rem;
  font-weight: 650;
  color: #ededed;
}

.lp-kpi-val small {
  font-size: 0.69rem;
  font-weight: 450;
  color: #a1a1a1;
}

.lp-host-cards {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}

.lp-host-card {
  padding: 13px;
  border-radius: 8px;
  background: #18181b;
  border: 1px solid rgba(255, 255, 255, 0.12);
  display: flex;
  flex-direction: column;
  gap: 9px;
}

.lp-host-card.warn {
  border-color: rgba(255, 178, 36, 0.38);
}

.lp-host-card.offline {
  border-color: rgba(255, 97, 102, 0.34);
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
  font-size: 0.84rem;
  color: #ededed;
}

.lp-status-dot {
  width: 7px;
  height: 7px;
  border-radius: 999px;
  flex-shrink: 0;
}

.lp-status-dot.green { background: #46a758; }
.lp-status-dot.red { background: #e5484d; }

.lp-hc-tier {
  font-family: var(--vp-font-family-mono);
  font-size: 0.65rem;
  padding: 2px 6px;
  border-radius: 4px;
  border: 1px solid transparent;
}

.tier-full {
  background: rgba(70, 167, 88, 0.12);
  color: #62c073;
  border-color: rgba(98, 192, 115, 0.24);
}

.tier-confirm {
  background: rgba(82, 168, 255, 0.12);
  color: #52a8ff;
  border-color: rgba(82, 168, 255, 0.24);
}

.tier-ro {
  background: rgba(255, 255, 255, 0.06);
  color: #a1a1a1;
  border-color: rgba(255, 255, 255, 0.12);
}

.lp-hc-meta {
  font-family: var(--vp-font-family-mono);
  font-size: 0.68rem;
  color: #737373;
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
  font-size: 0.7rem;
  color: #a1a1a1;
}

.lp-meter b {
  font-family: var(--vp-font-family-mono);
  font-variant-numeric: tabular-nums;
  text-align: right;
  font-weight: 550;
  color: #ededed;
}

.lp-bar {
  height: 4px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.1);
  overflow: hidden;
}

.lp-bar i {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: #ededed;
}

.lp-bar.warn i { background: #ffb224; }
.lp-bar.muted i { background: #525252; }
.lp-bar.danger i { background: #ff6166; }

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
  font-size: 0.67rem;
  padding: 3px 8px;
  border-radius: 5px;
  border: 1px solid transparent;
}

.lp-chip-ok {
  background: rgba(70, 167, 88, 0.12);
  color: #62c073;
  border-color: rgba(98, 192, 115, 0.24);
}

.lp-chip-act {
  background: #1a1a1a;
  color: #ededed;
  border-color: rgba(255, 255, 255, 0.16);
  cursor: pointer;
}

.lp-chip-act:hover {
  background: #262626;
  border-color: rgba(255, 255, 255, 0.3);
}

.lp-chip-danger {
  background: rgba(255, 97, 102, 0.12);
  color: #ff6166;
  border-color: rgba(255, 97, 102, 0.26);
}

.lp-chip-muted {
  background: rgba(255, 255, 255, 0.06);
  color: #a1a1a1;
  border-color: rgba(255, 255, 255, 0.12);
}

.lp-anomaly-pill {
  width: 100%;
  text-align: left;
  background: rgba(255, 178, 36, 0.12);
  color: #ffb224;
  border-color: rgba(255, 178, 36, 0.34);
  cursor: pointer;
  font-weight: 550;
  transition: background 0.14s ease, border-color 0.14s ease;
}

.lp-anomaly-pill:hover {
  background: rgba(255, 178, 36, 0.2);
  border-color: rgba(255, 178, 36, 0.5);
}

/* Mock Tab 2: Claude AI + PiP */
.lp-mock-claude {
  display: grid;
  grid-template-columns: 1.15fr 0.85fr;
  gap: 14px;
  align-items: stretch;
}

.lp-claude-chat {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 14px;
  border-radius: 8px;
  background: #18181b;
  border: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-claude-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-bottom: 10px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.1);
  font-size: 0.8rem;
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
  font-size: 0.68rem;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.14);
}

.lp-ctx-pill {
  background: rgba(255, 255, 255, 0.05);
  color: #a1a1a1;
}

.lp-effort-pill {
  background: #1a1a1a;
  color: #ededed;
}

.lp-chat-user {
  align-self: flex-end;
  padding: 9px 13px;
  border-radius: 8px;
  background: #ededed;
  color: #141417;
  font-size: 0.81rem;
  font-weight: 500;
  line-height: 1.5;
}

.lp-chat-assistant {
  display: flex;
  flex-direction: column;
  gap: 10px;
  font-size: 0.81rem;
  line-height: 1.65;
  color: #d4d4d4;
}

.lp-chat-assistant p {
  margin: 0;
}

.lp-chat-assistant code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.75rem;
  padding: 1px 5px;
  border-radius: 4px;
  background: #1a1a1a;
  border: 1px solid rgba(255, 255, 255, 0.1);
  color: #ededed;
}

.lp-tool-trace {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 5px 10px;
  border-radius: 6px;
  background: rgba(70, 167, 88, 0.08);
  border: 1px solid rgba(98, 192, 115, 0.24);
  font-size: 0.73rem;
}

.lp-trace-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #46a758;
}

.lp-trace-meta {
  color: #a1a1a1;
  font-size: 0.7rem;
}

.lp-approval-card {
  padding: 12px;
  border-radius: 8px;
  border: 1px solid rgba(255, 178, 36, 0.34);
  background: rgba(255, 178, 36, 0.06);
}

.lp-approval-card.approved {
  border-color: rgba(98, 192, 115, 0.34);
  background: rgba(70, 167, 88, 0.08);
}

.lp-approval-card.rejected {
  border-color: rgba(255, 255, 255, 0.16);
  background: rgba(255, 255, 255, 0.04);
}

.lp-approval-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  font-size: 0.75rem;
  font-weight: 600;
  color: #ffb224;
  margin-bottom: 9px;
}

.lp-approval-actions {
  display: flex;
  gap: 8px;
}

.lp-app-btn {
  padding: 5px 12px;
  border-radius: 6px;
  border: 1px solid transparent;
  font-size: 0.75rem;
  font-weight: 550;
  cursor: pointer;
  transition: background 0.14s ease, border-color 0.14s ease;
}

.lp-app-btn.approve {
  background: #ededed;
  color: #141417;
}

.lp-app-btn.approve:hover {
  background: #ffffff;
}

.lp-app-btn.reject {
  background: #141414;
  border-color: rgba(255, 255, 255, 0.16);
  color: #ededed;
}

.lp-app-btn.reject:hover {
  background: #1f1f1f;
  border-color: rgba(255, 255, 255, 0.3);
}

.lp-approval-result {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  font-size: 0.75rem;
}

.lp-approval-result.ok { color: #62c073; }
.lp-approval-result.denied { color: #a1a1a1; }

.lp-reset-link {
  border: none;
  background: transparent;
  color: #52a8ff;
  text-decoration: underline;
  font-size: 0.72rem;
  cursor: pointer;
}

.lp-pip-terminal {
  display: flex;
  flex-direction: column;
  border-radius: 8px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: #131316;
  overflow: hidden;
}

.lp-pip-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 9px 12px;
  background: #18181b;
  border-bottom: 1px solid rgba(255, 255, 255, 0.12);
  font-family: var(--vp-font-family-mono);
  font-size: 0.71rem;
  color: #a1a1a1;
}

.lp-live-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: #62c073;
  font-weight: 600;
}

.lp-live-pill i {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #46a758;
}

.lp-term-code {
  margin: 0;
  padding: 14px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  line-height: 1.65;
  color: #d4d4d4;
  overflow-x: auto;
}

.lp-term-lg {
  font-size: 0.79rem;
  padding: 16px;
}

.t-dim { color: #737373; }
.t-cyan { color: #52a8ff; }
.t-green { color: #62c073; }
.t-amber { color: #ffb224; }
.t-red { color: #ff6166; }
.t-blue { color: #52a8ff; }

/* Mock Tab 3: Web SSH */
.lp-mock-ssh {
  border-radius: 8px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: #131316;
  overflow: hidden;
}

.lp-ssh-topbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 14px;
  background: #18181b;
  border-bottom: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-ssh-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.lp-ssh-rtt {
  font-family: var(--vp-font-family-mono);
  font-variant-numeric: tabular-nums;
  font-size: 0.71rem;
  color: #62c073;
}

.lp-cursor {
  display: inline-block;
  width: 7px;
  height: 13px;
  background: #ededed;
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
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
  font-weight: 600;
  letter-spacing: 0.04em;
  color: #737373;
  text-transform: uppercase;
}

.lp-topo-box {
  padding: 13px;
  border-radius: 8px;
  background: #18181b;
  border: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-topo-box.active {
  border-color: rgba(255, 255, 255, 0.34);
  background: #141414;
}

.lp-topo-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 0.83rem;
  color: #ededed;
  margin-bottom: 6px;
}

.lp-topo-sub {
  font-size: 0.73rem;
  line-height: 1.55;
  color: #a1a1a1;
}

.lp-topo-sub code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  padding: 1px 4px;
  border-radius: 4px;
  background: #1a1a1a;
  color: #ededed;
}

.lp-topo-arrow {
  font-size: 1.1rem;
  color: #737373;
  font-weight: 500;
}

.lp-window-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 16px;
  background: #18181b;
  border-top: 1px solid rgba(255, 255, 255, 0.12);
  font-size: 0.76rem;
  color: #a1a1a1;
}

.lp-foot-cta {
  color: #ededed !important;
  font-weight: 550;
  text-decoration: none;
}

.lp-foot-cta:hover {
  text-decoration: underline;
}

/* ==================== METRICS STRIP (SWISS HAIRLINE GRID) ==================== */
.lp-strip {
  border-top: 1px solid var(--lp-border);
  border-bottom: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
}

.lp-strip-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  border-left: 1px solid var(--lp-border);
  border-right: 1px solid var(--lp-border);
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
  font-family: var(--vp-font-family-base);
  font-size: 1.16rem;
  font-weight: 700;
  letter-spacing: -0.025em;
  color: var(--lp-text);
}

.lp-stat-desc {
  margin-top: 4px;
  font-size: 0.81rem;
  color: var(--lp-muted);
}

/* ==================== SECTIONS & SWISS STRUCTURAL BENTO GRID ==================== */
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

.lp-sec-header code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.85em;
  padding: 2px 6px;
  border-radius: 5px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface-2);
  color: var(--lp-text);
}

/* Signature Vercel Geist 1px Hairline Structural Bento Grid */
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
  position: relative;
  background: var(--lp-surface);
  padding: 28px;
  display: flex;
  flex-direction: column;
  gap: 12px;
  transition: background 0.16s ease;
}

.lp-card:hover {
  background: var(--lp-surface-hover);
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
  color: var(--lp-text);
}

.lp-card p {
  margin: 0;
  font-size: 0.87rem;
  line-height: 1.68;
  color: var(--lp-muted);
}

.lp-card code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.8em;
  padding: 1px 6px;
  border-radius: 5px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface-2);
  color: var(--lp-text);
}

/* Bento 1: Interactive Thinking Widget */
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

/* Bento 2: Compose Diff & Web SSH Preview */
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

.lp-diff-body {
  padding: 9px 12px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  line-height: 1.55;
}

.lp-diff-line {
  padding: 2px 6px;
  border-radius: 4px;
}

.lp-diff-line.del {
  background: var(--lp-badge-red-bg);
  color: var(--lp-badge-red-fg);
}

.lp-diff-line.add {
  background: var(--lp-badge-green-bg);
  color: var(--lp-badge-green-fg);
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

/* Bento 3: Multi-Account DNS Rows */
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
}

.lp-dns-row strong {
  display: block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.79rem;
  font-weight: 600;
  color: var(--lp-text);
}

.lp-dns-row span {
  font-size: 0.72rem;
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
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
}

.lp-path-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 0.79rem;
  font-weight: 600;
  color: var(--lp-text);
  margin-bottom: 7px;
}

.lp-path-box code {
  display: block;
  font-size: 0.74rem;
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
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
}

.lp-gov-title {
  display: block;
  font-family: var(--vp-font-family-mono);
  font-size: 0.71rem;
  font-weight: 600;
  color: var(--lp-muted);
  margin-bottom: 7px;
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

/* Bento 5: Chain strip */
.lp-chain-strip {
  margin-top: auto;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 12px 14px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  font-family: var(--vp-font-family-mono);
  font-size: 0.77rem;
  font-weight: 550;
  color: var(--lp-text);
}

.lp-chain-strip i {
  font-style: normal;
  color: var(--lp-dim);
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
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  text-align: left;
  cursor: pointer;
  transition: border-color 0.14s ease, background 0.14s ease;
}

.lp-plugin-row:hover {
  border-color: var(--lp-border-strong);
  background: var(--lp-surface-2);
}

.lp-plugin-info strong {
  display: block;
  font-size: 0.79rem;
  font-weight: 600;
  color: var(--lp-text);
}

.lp-plugin-info span {
  font-size: 0.7rem;
  color: var(--lp-muted);
}

.lp-switch {
  width: 34px;
  height: 20px;
  border-radius: 999px;
  background: var(--lp-border-strong);
  padding: 2px;
  display: inline-flex;
  align-items: center;
  transition: background 0.16s ease;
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

/* ==================== REAL WORKFLOWS + COMPACT ARCHITECTURE ==================== */
.lp-flow-tabs {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-bottom: 22px;
}

.lp-ftab {
  padding: 6px 14px;
  border-radius: 999px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  color: var(--lp-muted);
  font-size: 0.81rem;
  font-weight: 550;
  cursor: pointer;
  transition: border-color 0.14s ease, background 0.14s ease, color 0.14s ease;
}

.lp-ftab:hover {
  border-color: var(--lp-border-strong);
  color: var(--lp-text);
}

.lp-ftab.active {
  border-color: var(--lp-btn-primary-bg);
  background: var(--lp-btn-primary-bg);
  color: var(--lp-btn-primary-fg);
}

.lp-scenario-box {
  display: grid;
  grid-template-columns: 1.02fr 0.98fr;
  gap: 20px;
  padding: 24px;
  border-radius: 12px;
  border: 1px solid var(--lp-border);
  background: var(--lp-surface);
  align-items: stretch;
}

.lp-scenario-info {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 10px;
}

.lp-scenario-info h3 {
  margin: 0 !important;
  font-size: 1.18rem;
  font-weight: 650;
  letter-spacing: -0.025em;
  color: var(--lp-text);
}

.lp-scenario-info p {
  margin: 0;
  font-size: 0.87rem;
  line-height: 1.68;
  color: var(--lp-muted);
}

.lp-step-list {
  margin: 6px 0 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: 100%;
}

.lp-step-item {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  font-size: 0.82rem;
  line-height: 1.58;
  color: var(--lp-text);
}

.lp-step-num {
  flex-shrink: 0;
  width: 20px;
  height: 20px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-family: var(--vp-font-family-mono);
  font-size: 0.71rem;
  font-weight: 650;
  background: var(--lp-surface);
  border: 1px solid var(--lp-border-strong);
  color: var(--lp-text);
  margin-top: 1px;
}

.lp-scenario-panel {
  display: flex;
  flex-direction: column;
  border-radius: 8px;
  border: 1px solid var(--lp-window-border);
  background: #131316;
  overflow: hidden;
}

.lp-scenario-panel-head {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 14px;
  background: #18181b;
  border-bottom: 1px solid rgba(255, 255, 255, 0.1);
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  color: #a1a1a1;
}

.lp-scenario-code {
  margin: 0;
  padding: 16px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.77rem;
  line-height: 1.72;
  color: #e4e4e7;
  overflow-x: auto;
  flex: 1;
}

.lp-mini-arch {
  margin-top: 20px;
  border: 1px solid var(--lp-border);
  border-radius: 12px;
  background: var(--lp-surface);
  overflow: hidden;
}

.lp-mini-arch-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 12px 18px;
  border-bottom: 1px solid var(--lp-border);
  background: var(--lp-bg-alt);
  font-size: 0.79rem;
  color: var(--lp-muted);
}

.lp-mini-arch-head span:first-child {
  font-family: var(--vp-font-family-mono);
  font-weight: 600;
  color: var(--lp-text);
}

.lp-mini-arch-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 1px;
  background: var(--lp-border);
}

.lp-mini-node {
  padding: 14px 16px;
  background: var(--lp-surface);
}

.lp-mini-node-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  margin-bottom: 6px;
}

.lp-mini-node-top strong {
  font-family: var(--vp-font-family-mono);
  font-size: 0.84rem;
  font-weight: 650;
  color: var(--lp-text);
}

.lp-mini-node p {
  margin: 0;
  font-size: 0.77rem;
  line-height: 1.58;
  color: var(--lp-muted);
}

/* ==================== DEPLOYMENT TERMINAL ==================== */
.lp-deploy-card {
  max-width: 920px;
  margin: 0 auto;
  border-radius: 12px;
  border: 1px solid var(--lp-window-border);
  background: #131316;
  color: #ededed;
  overflow: hidden;
  box-shadow: var(--lp-shadow-xl);
}

.lp-deploy-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 16px;
  background: #18181b;
  border-bottom: 1px solid rgba(255, 255, 255, 0.12);
}

.lp-deploy-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.lp-dtab {
  padding: 5px 12px;
  border-radius: 6px;
  border: 1px solid transparent;
  background: transparent;
  color: #a1a1a1;
  font-size: 0.79rem;
  font-weight: 550;
  cursor: pointer;
  transition: background 0.14s ease, color 0.14s ease;
}

.lp-dtab:hover {
  color: #ededed;
}

.lp-dtab.active {
  background: #ededed;
  color: #141417;
  font-weight: 600;
}

.lp-deploy-sub {
  padding: 12px 18px 0;
  font-size: 0.79rem;
  color: #a1a1a1;
}

.lp-deploy-code {
  margin: 0;
  padding: 14px 18px 18px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.81rem;
  line-height: 1.75;
  color: #ededed;
  overflow-x: auto;
}

.lp-deploy-note {
  padding: 11px 18px;
  border-top: 1px solid rgba(255, 255, 255, 0.1);
  background: #18181b;
  font-size: 0.78rem;
  line-height: 1.62;
  color: #a1a1aa;
}

.lp-deploy-note strong {
  color: #e4e4e7;
}

.lp-deploy-note code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.75rem;
  padding: 1px 5px;
  border-radius: 4px;
  background: #27272a;
  color: #f4f4f5;
}

.lp-guide-grid {
  margin-top: 28px;
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 1px;
  background: var(--lp-border);
  border: 1px solid var(--lp-border);
  border-radius: 12px;
  overflow: hidden;
}

.lp-guide-card {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 20px;
  background: var(--lp-surface);
  text-decoration: none;
  transition: background 0.15s ease;
}

.lp-guide-card:hover {
  background: var(--lp-surface-hover);
}

.lp-gstep {
  font-family: var(--vp-font-family-mono);
  font-size: 0.71rem;
  font-weight: 650;
  color: var(--lp-dim);
}

.lp-guide-card strong {
  font-size: 0.93rem;
  font-weight: 650;
  letter-spacing: -0.015em;
  color: var(--lp-text);
}

.lp-guide-card p {
  margin: 0;
  font-size: 0.8rem;
  line-height: 1.58;
  color: var(--lp-muted);
}

/* ==================== FINAL CTA (SWISS ARCHITECTURAL FRAME) ==================== */
.lp-cta-sec {
  padding-top: 16px;
  padding-bottom: 92px;
}

.lp-cta-banner {
  position: relative;
  text-align: center;
  padding: 60px 28px;
  border: 1px solid var(--lp-border);
  background-color: var(--lp-bg-alt);
  background-image:
    linear-gradient(to right, var(--lp-grid-line) 1px, transparent 1px),
    linear-gradient(to bottom, var(--lp-grid-line) 1px, transparent 1px);
  background-size: 40px 40px;
}

.lp-crosshair {
  position: absolute;
  width: 11px;
  height: 11px;
  pointer-events: none;
}

.lp-crosshair::before,
.lp-crosshair::after {
  content: '';
  position: absolute;
  background: var(--lp-crosshair);
}

.lp-crosshair::before {
  left: 5px;
  top: 0;
  width: 1px;
  height: 11px;
}

.lp-crosshair::after {
  top: 5px;
  left: 0;
  width: 11px;
  height: 1px;
}

.lp-crosshair.tl { top: -6px; left: -6px; }
.lp-crosshair.tr { top: -6px; right: -6px; }
.lp-crosshair.bl { bottom: -6px; left: -6px; }
.lp-crosshair.br { bottom: -6px; right: -6px; }

.lp-cta-banner h2 {
  position: relative;
  margin: 0 !important;
  padding: 0 !important;
  border: none !important;
  font-size: clamp(1.55rem, 3vw, 2.2rem);
  font-weight: 700;
  letter-spacing: -0.035em;
  color: var(--lp-text);
}

.lp-cta-banner p {
  position: relative;
  margin: 14px auto 0;
  max-width: 560px;
  font-size: 0.93rem;
  line-height: 1.72;
  color: var(--lp-muted);
}

/* ==================== SHARED GEIST BADGES ==================== */
.lp-badge-green,
.lp-badge-blue,
.lp-badge-amber,
.lp-badge-red,
.lp-badge-slate {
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

.lp-badge-red {
  background: var(--lp-badge-red-bg);
  color: var(--lp-badge-red-fg);
  border-color: var(--lp-badge-red-border);
}

.lp-badge-slate {
  background: var(--lp-badge-slate-bg);
  color: var(--lp-badge-slate-fg);
  border-color: var(--lp-badge-slate-border);
}

.text-amber { color: #ffb224 !important; }
.text-green { color: #62c073 !important; }
.text-red { color: #ff6166 !important; }
.text-muted { color: #a1a1a1 !important; }

/* ==================== RESPONSIVE ==================== */
@media (max-width: 1024px) {
  .lp-mock-shell { grid-template-columns: 1fr; }
  .lp-mock-sidebar { display: none; }
  .lp-host-cards { grid-template-columns: 1fr; }
  .lp-mock-claude { grid-template-columns: 1fr; }
  .lp-topo-flow { grid-template-columns: 1fr; }
  .lp-topo-arrow { transform: rotate(90deg); justify-self: center; }
  .lp-scenario-box { grid-template-columns: 1fr; }
  .lp-mini-arch-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .lp-guide-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .span-7, .span-6, .span-5 { grid-column: span 12; }
}

@media (max-width: 640px) {
  .lp-hero { padding: 48px 0 60px; }
  .lp-window-addr { display: none; }
  .lp-mock-kpi-bar { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .lp-strip-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .lp-stat { border-right: none; border-bottom: 1px solid var(--lp-border); }
  .lp-mini-arch-grid { grid-template-columns: 1fr; }
  .lp-guide-grid { grid-template-columns: 1fr; }
  .lp-gov-groups, .lp-plugin-list { grid-template-columns: 1fr; }
}
</style>
