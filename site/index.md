---
layout: home

hero:
  name: OH Pilot
  text: 一台主控，统管多台 Linux 服务器
  tagline: 4 容器物理隔离、非 root 只读探针、交互式 Web SSH、四层服务拓扑、多账号 DNS 与原生 Claude Code 运维中枢。
  image:
    src: /logo.svg
    alt: OH Pilot
  actions:
    - theme: brand
      text: 快速开始
      link: /guide/quick-start
    - theme: alt
      text: 在线体验 Demo
      link: /demo/
      target: _self
    - theme: alt
      text: GitHub
      link: https://github.com/ZhuAndiliba/one-host-pilot

features:
  - icon: 🧩
    title: 微内核 + 内置可开关插件
    details: 主机身份、探针鉴权、高危确认闸门、审计流水与原生 Claude AI 收敛于内核；监控、Docker、systemd、Nginx、网络防火墙、SSH、Web SSH、宝塔桥接、域名资产与纸墨主题均可按需开关，停用不删数据、不停宿主机服务。
  - icon: 🧱
    title: 4 容器物理隔离架构
    details: PostgreSQL 18 与 Claude Code 均不暴露宿主机端口；API 双端口分离（127.0.0.1:18090 管理面 + 0.0.0.0:19114 纯探针上报，管理路由恒返回 404）；Nginx 前端只读根文件系统，默认零 docker.sock 挂载。
  - icon: 🖥️
    title: 全链路单机运维 + Web SSH
    details: 高密度服务器总览一屏扫过多台节点，异常胶囊点击直达目标挂载点、容器或服务并高亮。内置折叠分组导航，集成进程端口归属、Docker Compose、systemd、Nginx、UFW 与浏览器交互式 Web SSH。
  - icon: 🌐
    title: 四层服务拓扑与多账号 DNS
    details: 按「项目 → 服务 → 部署实例 → 服务器」刻画跨机混布，同名进程绝不盲目归并；支持同时托管多个 Cloudflare 与阿里云账号，权威 NS 校验与「域名 ↔ 服务 ↔ Nginx」互跳闭环。
  - icon: 🤖
    title: 原生 Claude Code 独立容器与直播终端
    details: 官方 Claude Code CLI 独立运行于 ohp-claude 容器（无私钥、无 DB 密钥），通过短生命周期 X-OHP-Run-Token 调用 MCP；支持双引擎切换、5 档星光思考滑块、悬浮终端实时直播（PiP）、Diff 审批流与原生 --resume /compact。
  - icon: 🛡️
    title: 三条语义铁律与可审计护栏
    details: 严格践行「缺测 ≠ 0%」「重复旧样本 ≠ 新采样」「断联 ≠ 故障恢复」。被管机探针纯出站只读零端口；所有主动变更与 AI 写操作均经 SSH Ed25519 + 主机四档权限 + 全局急停 + 审计留痕。
---

<div class="ohp-home-wrap">

<section class="ohp-section">
  <div class="ohp-section-head">
    <h2>30 秒免拉代码上手</h2>
    <p class="ohp-section-sub">无需克隆源码、无需本机安装 Go 或 Node.js，仅需 Docker Engine + Compose v2。</p>
  </div>

```bash
curl -fsSL https://raw.githubusercontent.com/ZhuAndiliba/one-host-pilot/main/deploy/bootstrap.sh | bash
```

  <p class="ohp-section-sub">
    脚本会自动下载 <code>docker-compose.ghcr.yml</code>、生成权限为 <code>0600</code> 的随机密钥 <code>.env</code>（已存在则绝不覆盖），拉取 GHCR 预构建镜像并拉起 4 容器控制面；首次启动时 <code>ohp-api</code> 会自动生成主控专属 Ed25519 SSH 密钥与 <code>known_hosts</code>。支持 <code>--dir</code>、<code>--port</code>、<code>--probe-url</code>、<code>--tag</code> 参数，详见 <a href="./guide/quick-start.html">快速开始</a>。
  </p>
</section>

<section class="ohp-section">
  <div class="ohp-section-head">
    <h2>4 容器架构与安全边界一眼看懂</h2>
    <p class="ohp-section-sub">读写物理分离 · 最小权限原则 · 零特权容器</p>
  </div>

  <div class="ohp-arch-panel">
    <div class="ohp-arch-lane-label">
      <span class="ohp-dot"></span>
      <span>主控端 Docker Compose（内部桥接网络 ohp-net）</span>
    </div>

    <div class="ohp-arch-grid">
      <div class="ohp-node-card">
        <div class="ohp-node-head">
          <span class="ohp-node-name">ohp-web</span>
          <span class="ohp-pill ohp-pill-blue">:5173 → 80</span>
        </div>
        <div class="ohp-node-role">只读根文件系统 Nginx 面板</div>
        <p class="ohp-node-desc">托管静态前端资源，反向代理 <code>/api</code>（含 Web SSH WebSocket 与 Claude SSE 零缓冲长连接）。</p>
      </div>

      <div class="ohp-node-card">
        <div class="ohp-node-head">
          <span class="ohp-node-name">ohp-api</span>
          <span class="ohp-pill ohp-pill-amber">:18090 / :19114</span>
        </div>
        <div class="ohp-node-role">Go 微内核控制面（ohpd）</div>
        <p class="ohp-node-desc">管理面仅监听 <code>127.0.0.1:18090</code>；对外 <code>:19114</code> 仅开放探针上报与安装分发（内置 amd64/arm64 产物），管理接口全返回 404。</p>
      </div>

      <div class="ohp-node-card">
        <div class="ohp-node-head">
          <span class="ohp-node-name">ohp-postgres</span>
          <span class="ohp-pill ohp-pill-slate">0 宿主机端口</span>
        </div>
        <div class="ohp-node-role">PostgreSQL 18 状态与审计库</div>
        <p class="ohp-node-desc">仅在 <code>ohp-net:5432</code> 可达，使用命名卷 <code>ohp-pgdata</code> 持久化快照、凭据哈希、AES-256-GCM 密文与只追加审计流水。</p>
      </div>

      <div class="ohp-node-card">
        <div class="ohp-node-head">
          <span class="ohp-node-name">ohp-claude</span>
          <span class="ohp-pill ohp-pill-green">0 宿主机端口</span>
        </div>
        <div class="ohp-node-role">独立官方 Claude Code 容器</div>
        <p class="ohp-node-desc">非 root <code>uid=1000</code> + <code>CapDrop: ALL</code>，无 SSH 私钥、无 DB/管理密钥；仅凭短生命周期 <code>X-OHP-Run-Token</code> 访问 <code>POST /api/v1/mcp</code>。</p>
      </div>
    </div>

    <div class="ohp-arch-bridge">
      <div class="ohp-bridge-item">
        <div class="ohp-bridge-title">
          <span>只读遥测通道（被管机 → 主控 :19114）</span>
          <span class="ohp-pill ohp-pill-green">0 监听端口</span>
        </div>
        <p>每台主机运行非 root <code>ohp-probe</code>（+ 可选只读 <code>ohp-docker-ro-proxy</code>），每 15s 纯出站上报快照；不具备任何远程命令执行能力。</p>
      </div>

      <div class="ohp-bridge-item">
        <div class="ohp-bridge-title">
          <span>受控写操作与终端通道（ohp-api → 被管机 SSH）</span>
          <span class="ohp-pill ohp-pill-blue">Ed25519 + TOFU</span>
        </div>
        <p>重启容器、重载 Nginx、Web SSH 与 AI 运维均通过主控专用 Ed25519 密钥与 <code>known_hosts</code> 校验，强制经过二次确认闸门并写入审计流水。</p>
      </div>
    </div>
  </div>
</section>

<section class="ohp-section">
  <div class="ohp-section-head">
    <h2>三条语义铁律</h2>
    <p class="ohp-section-sub">宁可显式标注未知，绝不用伪造的“正常数字”误导运维判断。</p>
  </div>

  <div class="ohp-rules-grid">
    <div class="ohp-rule-card">
      <div class="ohp-rule-title">1. 缺测 ≠ 0%</div>
      <p>权限不足或采集失败的指标保持 <code>null</code>，面板明确渲染为「缺测」或 <code>—</code>，绝不以 <code>0%</code> 冒充零负载或空磁盘。</p>
    </div>
    <div class="ohp-rule-card">
      <div class="ohp-rule-title">2. 重复旧样本 ≠ 新采样</div>
      <p>区分心跳到达时间与样本实质变更时间；超过 <code>120s</code> 无新内容变更即标记为 <code>stale</code> 陈旧样本，避免把卡死的采集当成实时健康。</p>
    </div>
    <div class="ohp-rule-card">
      <div class="ohp-rule-title">3. 断联 ≠ 故障恢复</div>
      <p>探针失联超过 <code>180s</code> 转入 <code>disconnected</code>：冻结最后快照并保留全部未解除异常，同时自动阻断全部写操作（<code>409</code>）并记入审计。</p>
    </div>
  </div>
</section>

<section class="ohp-section">
  <div class="ohp-section-head">
    <h2>从部署到日常运维</h2>
    <p class="ohp-section-sub">按场景直达中文手册，或先进入 <a href="/one-host-pilot/demo/" target="_self">在线互动 Demo</a> 无门槛体验完整界面。</p>
  </div>

  <div class="ohp-path-grid">
    <a class="ohp-path-card" href="./guide/quick-start.html">
      <span class="ohp-path-step">STEP 01</span>
      <span class="ohp-path-title">快速部署控制面</span>
      <span class="ohp-path-desc">一键脚本、GHCR 3 步部署与源码构建，以及首次登录后的健康自检清单。</span>
    </a>
    <a class="ohp-path-card" href="./guide/onboarding-hosts.html">
      <span class="ohp-path-step">STEP 02</span>
      <span class="ohp-path-title">接入宿主机与远端节点</span>
      <span class="ohp-path-desc">通过 <code>host.docker.internal</code> 纳管宿主机自身，配置 Ed25519 公钥与只读探针。</span>
    </a>
    <a class="ohp-path-card" href="./guide/claude-ai.html">
      <span class="ohp-path-step">STEP 03</span>
      <span class="ohp-path-title">配置原生 Claude AI</span>
      <span class="ohp-path-desc">双引擎选择、中转站拉取模型、四档主机权限、直播终端 PiP 与外部 MCP 接入。</span>
    </a>
    <a class="ohp-path-card" href="./guide/security-and-troubleshooting.html">
      <span class="ohp-path-step">STEP 04</span>
      <span class="ohp-path-title">安全红线与排错指南</span>
      <span class="ohp-path-desc">HTTPS 反代、PostgreSQL 备份恢复、版本升级与高频故障排查 FAQ。</span>
    </a>
  </div>
</section>

</div>
