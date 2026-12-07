# 内置 AI 运维助手（Claude & 多模型兼容）

OH Pilot 的 AI 运维助手是原生核心能力，不受插件开关控制。统一配置与权限入口位于 **`插件与设置 → 系统设置 → Claude AI 与权限`**（支持 `/plugins?tab=settings&section=ai` 深链直达，或点击任意页面右上角 AI 抽屉顶栏的 **权限速览胶囊** 一键跳转）。

它不仅支持 Anthropic 官方 Claude，也完整兼容 OpenAI、DeepSeek、Gemini、通义千问 Qwen 以及宿主机本地 Ollama；所有巡检与修改都运行在按主机划分的权限边界内，改配置前先给红绿 Diff 等你拍板。

---

## 隔离架构与双运行引擎

默认部署会拉起独立的 `ohp-claude` 容器运行官方 Claude Code CLI，与控制面关键凭据彻底隔离：

```text
浏览器（SSE 实时对话 + 右下角悬浮直播终端）
   │
   ▼
ohp-api（持有 SSH 密钥 / 数据库 / 主机权限策略 / 审计日志）
   │  1. 通过内部共享密钥 OHP_CLAUDE_RUNNER_SECRET 发起本轮运行
   │  2. 签发一次性短令牌 X-OHP-Run-Token（仅限回调 POST /api/v1/mcp，结束即吊销）
   ▼
ohp-claude（node:22-slim + 官方 @anthropic-ai/claude-code）
   │  · 零宿主机端口（仅内网 ohp-net:18095）
   │  · 非 root 运行 · 无 SSH 私钥 · 无 docker.sock · 无数据库与管理密钥
   ▼
ohp-api 经过主机权限校验与底层安全检查后执行，并实时回传输出与审批卡片
```

### 双运行引擎怎么选

打开 **`插件与设置 → 系统设置 → Claude AI 与权限`**，点击右上角 **配置模型与接口**，顶部可以随时热切换两种引擎：

| 对比项 | Claude Code 容器（`claude-code`，推荐） | 轻量直连 API（`direct-api`） |
| :--- | :--- | :--- |
| **工作方式** | 在 `ohp-claude` 容器内运行官方 Claude Code CLI，内置容器内零端口本地协议桥 | `ohp-api` 直接调用 Anthropic `/v1/messages` 或 OpenAI 兼容 `/v1/chat/completions` |
| **多模型支持** | 同时支持 **Anthropic** 与 **OpenAI 兼容**；切 OpenAI 协议时自动走容器内回环桥，全部 34 项工具、实时终端与 Diff 审批完整保留 | 同时支持 **Anthropic** 与 **OpenAI 兼容**（含流式工具调用与推理过程展示） |
| **长会话体验** | 支持原生会话续聊（`--resume`，数据持久化在 `./data/claude` 目录）和一键上下文压缩（`/compact`） | 按历史消息列表重放 |
| **内存占用** | 建议主控宿主机 2 GB+ 内存 | 极低，适合 1 GB 小内存主机（可停掉 `ohp-claude` 容器） |

---

## 模型服务商配置速查表

进入 **`插件与设置 → 系统设置 → Claude AI 与权限 → 配置模型与接口`**，按你使用的接口对照下表填写即可：

| 服务商 / 场景 | 接口协议 | Base URL | 鉴权请求头 | 推荐模型 ID 示例 |
| :--- | :--- | :--- | :--- | :--- |
| **Anthropic 官方** | `Anthropic` | `https://api.anthropic.com` | `x-api-key` | 点击 **拉取模型** 选择最新 Claude Sonnet / Opus |
| **Anthropic 中转站** | `Anthropic` | `https://relay.example.com`（按中转站说明，通常不含 `/v1/messages`） | `x-api-key` 或 `Bearer`（按中转站要求切换） | 点击 **拉取模型** 获取，或手动输入中转模型别名 |
| **OpenAI 官方** | `OpenAI 兼容` | `https://api.openai.com/v1` | `Bearer` | `gpt-4.1`、`gpt-5`、`o4-mini` |
| **DeepSeek** | `OpenAI 兼容` | `https://api.deepseek.com/v1` | `Bearer` | `deepseek-chat`、`deepseek-reasoner` |
| **Google Gemini** | `OpenAI 兼容` | `https://generativelanguage.googleapis.com/v1beta/openai` | `Bearer` | `gemini-2.5-pro`、`gemini-2.5-flash` |
| **通义千问 Qwen（百炼）** | `OpenAI 兼容` | `https://dashscope.aliyuncs.com/compatible-mode/v1` | `Bearer` | `qwen-max`、`qwen-plus`、`qwen3-coder-plus` |
| **宿主机本地 Ollama** | `OpenAI 兼容` | `http://host.docker.internal:11434/v1` | `Bearer`（API Key 填 `ollama` 等任意非空值） | `qwen2.5:14b`、`llama3.3` 等支持工具调用的本地模型 |

### 配置步骤

1. 选择 **接口协议**（切换为 `OpenAI 兼容` 时会自动把鉴权头设为 `Bearer`），填入 **Base URL** 与 **API Key**（保存后经 `OHP_SECRET_KEY` 加密存库，界面永不回显明文）。
2. 点击 **拉取模型**（或模型列表右上角 **在线获取模型**）从上游 `/v1/models` 实时获取模型并勾选固定到对话快捷栏；若中转站关闭了 `/v1/models`，可直接在下方输入框手动填模型 ID 回车添加。
3. 点击 **测试连通** 验证鉴权与响应延迟，确认通过后保存。
4. 按需调整 **5 档思考深度（Thinking Effort）** 滑块（`关闭 0` / `轻量 2k` / `标准 6k` / `深度 16k` / `极高 32k`），以及选择或追加团队自定义系统提示词。

::: tip Docker 部署连接宿主机 Ollama 的注意事项
因为 `ohp-api` 和 `ohp-claude` 运行在容器内，Base URL 必须填 **`http://host.docker.internal:11434/v1`**，不能填 `127.0.0.1`。同时需确保宿主机 Ollama 允许来自 Docker 网桥的访问（例如配置环境变量 `OLLAMA_HOST=0.0.0.0:11434`，并用 UFW 仅放行 Docker 网桥子网访问 `11434/tcp`）。
:::

---

## AI 实际能帮你做什么（34 项内置与官方 API 工具）

内置 AI 共接入 **34 项运维与官方 API 工具**，按职责归类为 **6 大能力域**（在「能力权限矩阵」中可按域一键批量管控或逐项微调）：

| 能力域 | 工具数 | 涵盖工具与典型能力 |
| :--- | :---: | :--- |
| **服务与配置运维** | `3` | `run_host_action`（白名单容器/Compose/systemd/Nginx/UFW/进程操作）、`write_compose_file`、`write_systemd_unit`（先读后写，红绿 Diff 审批 + 自动备份与校验失败回滚） |
| **域名与 DNS** | `5` | `list_dns_records`、`probe_endpoint`（只读查询与实时探活）；`create_dns_record`、`update_dns_record`、`delete_dns_record`（通过官方 API 管理 Cloudflare / 阿里云 / 腾讯云 / DNSPod 解析，写操作默认弹窗审批并写入审计日志） |
| **宝塔面板联动** | `3` | `bt_list_sites`（查询托管站点列表）；`bt_create_reverse_proxy_site`（调用宝塔官方 `AddSite` + `CreateProxy` 创建反向代理站点）；`bt_set_site_ssl`（调用宝塔官方 `SetSSL` 与可选强制 HTTPS，支持 `copyFromSite` 服务端零泄露复用证书） |
| **1Panel 面板联动** | `7` | 只读（默认自动）：`onepanel_list_overview`（查应用/网站/防火墙/计划任务/数据库）、`onepanel_read_logs`（读网站访问与错误日志 / 任务运行记录）；写入（默认审批确认）：`onepanel_operate_app`（启停/重启应用）、`onepanel_toggle_website`（启停网站）、`onepanel_operate_cronjob`（启停/触发计划任务）、`onepanel_manage_firewall`（放行/删除防火墙规则）、`onepanel_backup_database`（备份数据库） |
| **SSH 命令通道** | `2` | `ssh_readonly_inspect`（受动态命令与目录白名单约束的只读排查）、`ssh_debug_exec`（限时自由调试窗口或 `full_access` 通道，仍受 L0 红线与自定义黑名单强约束） |
| **主机与服务巡检** | `14` | 全局资产与单机快照查询、磁盘 Top 15 大文件与 Docker 空间深度巡检、容器/systemd/Nginx 日志与配置文件只读查看、实时进程/端口/UFW 查询，以及 `open_web_ssh` 一键拉起交互终端 |

::: tip 零凭据泄露与插件感知隐藏（DNS、宝塔 & 1Panel 官方 API）
- 所有 DNS 服务商 Token、宝塔 API 密钥与 1Panel v1/v2 API 密钥均仅由 Go 控制面（`ohp-api`）在服务端解密调用，**永远不会传给大模型或 `ohp-claude` 容器**；1Panel 写操作完整复用单机并发写锁与绑定修订校验，并逐条记入操作审计。
- 使用 `bt_set_site_ssl` 部署 HTTPS 时，推荐传入 **`copyFromSite`** 参数直接复用同机/同根域已有站点的通配符证书——证书与私钥由 `ohp-api` 在服务端内部读取并直接提交给宝塔官方 API，**PEM 私钥永不进入大模型上下文**，审批卡片中涉及 `keyPem`/`certPem` 字段亦自动脱敏显示。
- **插件感知按需下发（零额外 Token 开销）**：`1Panel` 属于默认关闭的内置插件。当在「插件中心」关闭 `one-panel` 时，全部 7 项 `onepanel_*` 工具会**自动从 MCP `tools/list` 与内置对话工具清单中隐藏**，绝不浪费模型上下文 Token；启用插件后自动生效。
:::

---

## 4 个真实运维对话示例

### 示例 1：排查磁盘爆满（只读模式即可完成）

- **你发给 AI**：「`sg-app-01` 根目录快满了，帮我查一下主要是谁占的空间，哪些可以安全清理？」
- **AI 的排查过程**：自动触发单机磁盘空间深度巡检，页面右下角自动弹出 **悬浮直播终端（PiP）**，实时滚动展示 `df -hT`、`docker system df`、`journalctl --disk-usage`、常见目录汇总及超过 20 MB 的大文件 Top 15。
- **返回结果**：AI 直接给出清晰清单（例如 Docker 构建缓存占 `9.4 GB`、`/var/log/nginx/access.log` 占 `6.1 GB` 未做轮转），并按风险从低到高给出建议命令。处于 **只读排查** 权限时，AI 不会擅自删任何文件。

### 示例 2：排查容器反复退出并审批重启

- **你发给 AI**：「`hk-edge-01` 上的 `api-gateway` 刚刚挂了，帮我查下退出原因，确认没大问题就重启一下。」
- **AI 的排查过程**：依次读取 `api-gateway` 最近 100 行日志并查看容器配置摘要，PiP 浮窗实时显示命令输出，定位到退出码 `137`（`OOMKilled: true`），且 Compose 里内存上限只配了 `256m`。
- **审批与结果**：如果 `hk-edge-01` 处于 **审批写入** 级别，对话流里会弹出审批卡片（写明目标主机、目标容器与动作「重启容器 `api-gateway`」）。你点 **批准执行** 后，AI 执行重启并回查容器已恢复 `Up`，同时建议你把内存限额调到 `512m` 以上。

### 示例 3：修改 Docker Compose 限制日志大小（红绿 Diff 审批）

- **你发给 AI**：「帮我给 `hk-edge-01` 的 `blog` Compose 项目加上 json-file 日志轮转，单文件上限 20m、最多留 3 个文件，先只改文件不要重启。」
- **AI 的操作过程**：先读取该项目的 `docker-compose.yml` 原文，仅追加最小化的 `logging` 配置块，然后发起变更申请。
- **审批与结果**：聊天窗口弹出 **红绿 Diff 审批卡片**，逐行标出新增的 `logging` 配置和 `applyUp: false`。你核对无误点击 **批准执行** 后，控制面自动将原文件备份到 `/var/lib/ohp/backups/compose/`、写入新文件并执行 `docker compose config` 语法校验通过；若语法报错会自动回滚原文件。

### 示例 4：排查线上站点 `502` 并定位 Nginx 配置错误

- **你发给 AI**：「`api.example.com` 访问报 502，帮我查一下哪儿出问题了。」
- **AI 的排查过程**：先查询域名资产确认公网解析正常且归属 `hk-edge-01`，接着对该主机执行 `nginx -t` 并通过只读 SSH 检查对应 Nginx 站点配置和本机监听端口，发现配置里 `proxy_pass` 写成了 `http://127.0.0.1:8081`，而后端服务实际监听在 `127.0.0.1:8080`。
- **结果与接管**：AI 直接指出具体配置文件路径、错误行与正确端口。你可以点 PiP 浮窗上的 **跳转 Web SSH** 直接进去改好配置，再让 AI 跑一遍 `nginx -t` 并重载生效。

---

## 可视化 AI 权限与白名单中心

进入 **`插件与设置 → 系统设置 → Claude AI 与权限`**（或直接点击 AI 抽屉顶栏的 **权限速览胶囊**），即可在 **AI 权限与白名单中心** 的 3 个子页签中精细化管控 AI 行为，所有策略持久化存储于数据库并由 `ohp-api` 后端强制执行：

### 1. 概览与主机档位（4 档独立权限 + 全局急停）

每台纳管主机可以单独设置 AI 权限（也可在单机 **主机设置** 中同步修改）：

| 权限级别 | 标识 | 允许做什么 |
| :--- | :--- | :--- |
| **禁止接入** | `disabled` | 阻止 AI 对这台主机发起任何读、写或调试调用 |
| **只读排查** | `read_only` | **默认级别**。允许只读快照、日志、磁盘巡检与白名单内只读 SSH 命令；禁止任何写操作 |
| **审批写入** | `confirm_write` | SSH 排查走命令/目录白名单；容器、配置、DNS、宝塔与 1Panel 写入默认弹出 **10 分钟有效的审批卡片（带 Diff 预览）**，你点击 **批准执行** 才下发 |
| **全授权 / 完全托管** | `full_access` | 默认免弹窗执行写入并常开 SSH 调试通道；**若某工具在「能力权限矩阵」中被显式设为 `审批`，仍强制弹窗确认；且始终受全局急停、L0 安全红线与自定义黑名单约束** |

- **限时自由调试窗口**：针对 `read_only` / `confirm_write` 主机，可在单机 **主机设置 → Claude AI 权限策略** 临时开启 **15 / 30 / 60 分钟** 自由调试窗口（实时倒计时，到期自动关闭或一键撤销）。
- **全局写操作急停开关（Kill Switch）**：位于权限中心与主机策略卡片顶部；一旦按下，全站所有主机（包括 `full_access` 与倒计时调试窗口）的 AI 写操作与调试通道立即熔断，全部回退为只读状态。

### 2. 能力权限矩阵（按能力域批量 + 单工具 3 态控制）

在 **能力权限矩阵** 页签中，34 项工具按关注度分为 6 个可折叠分组（`服务与配置运维` → `域名与 DNS` → `宝塔面板联动` → `1Panel 面板联动` → `SSH 命令通道` → `主机与服务巡检`；其中 `主机与服务巡检` 14 项只读工具默认折叠为单行汇总，`1Panel 面板联动` 在未启用 `one-panel` 插件时自动折叠并标记 **「插件未启用」**，仍可随时展开预配权限），顶部支持搜索与 3 态快捷筛选（`全部` / `仅写操作与调试` / `已自定义`）：

- **按域一键批量切换**：每个能力域标题栏右侧提供 **全自动 / 全审批 / 全禁用** 快捷按钮。
- **单工具 3 态控制（`自动` / `审批` / `禁用`）**：
  - **`自动`**：按主机档位策略执行（只读工具自动放行；写工具在 `full_access` 下自动执行、在 `confirm_write` 下审批）。
  - **`审批`**：**强制要求弹窗审批**，即使目标主机处于 `full_access` 档位也必须经人工点击确认。
  - **`禁用`**：彻底关闭该工具并**自动从 MCP `tools/list` 中剔除**，无论是内置 AI 还是外部 MCP 客户端都不可见、不可调用。

### 3. 命令与目录白名单 + 实时规则测试器

在 **命令与目录白名单** 页签中，你可以动态调整 SSH 排查边界并即时验证：

- **可开关内置只读命令**：按分组（文件与文本、磁盘与系统、网络与诊断等）逐项启停默认只读命令。
- **自定义命令白名单（`custom_allow_cmd`）**：添加团队常用命令模式（如 `pm2 list`、`nginx -s reload`），并逐条选择 **`免审批自动放行`** 或 **`需弹窗审批`**。
- **自定义可读目录根路径（`readonly_root`）**：增删允许 `cat` / `head` / `tail` / `grep` 读取的安全目录前缀（不可添加敏感密钥目录）。
- **不可绕过的 L0 安全红线 + 自定义黑名单（`custom_deny`）**：除系统内置 L0 红线外，还可追加自定义禁令规则（例如禁止特定命令或参数模式）。
- **实时规则测试器（`POST /api/v1/claude/permissions/rules/test`）**：输入任意命令（如 `pm2 list`、`df -h`、`cat /etc/shadow`），立即返回实际判定结果（自动放行 / 需审批 / 命中黑名单拦截）及命中的具体规则来源。

::: info 白名单与黑名单的生效范围说明
- **命令与目录白名单**：生效于 `read_only`、`confirm_write` 主机，以及**全局写急停开启时**的只读排查。
- **`full_access` 主机**：跳过命令/目录白名单以便自由排障，但**仍严格强制执行 L0 安全红线与自定义黑名单（`custom_deny`）**（包括 `ssh_debug_exec` 自由调试通道）。
:::

### 4. 悬浮直播终端（PiP）与会话防串台

- **右下角悬浮直播终端**：只要 AI 在目标机上通过 SSH 执行排查或修改，右下角就会自动弹出只读直播窗，逐行流式展示正在执行的命令和 `stdout`/`stderr` 输出。支持拖拽、调整大小、最小化、静音，也可一键跳到该主机的 **Web SSH** 亲自接管。
- **会话作用域锁定**：新建对话时会锁定当前上下文（全局 / 某台主机 / 某个服务 / 某个域名），之后切去别的页面再回来续聊，不会把命令发错机器。使用 `claude-code` 引擎时，聊天栏会实时显示上下文长度，支持一键 **压缩（`/compact`）** 节省 Token。

### 5. 不可绕过的 L0 底层安全红线

无论主机权限设到哪一档（哪怕是 `full_access` 或开了临时调试窗口），控制面后端始终强拦截以下高危操作：

- **禁止读取或泄露敏感文件**：`/etc/ohp/*`、主控/用户 SSH 私钥（`ohp_ed25519` / `id_ed25519` / `id_rsa`）、`authorized_keys`、`/etc/shadow`、宝塔 `api.json` 以及任意 `.env` / `.key` / `.pem` 文件。
- **禁止破坏防失联与控制面组件**：严禁停止、重启、禁用或销毁 `sshd`/`ssh`、`ohp-api`、`ohp-web`、`ohp-postgres`、`ohp-probe`、`ohp-docker-ro-proxy` 与 `ohpd`。
- **禁止高危破坏命令**：拦截 `rm -rf /`、`rm --no-preserve-root`、`mkfs`、`dd ... of=/dev/`、fork 炸弹、`shutdown`/`reboot`/`poweroff`/`halt`、`ufw disable` 和 `iptables -F`，并叠加拦截你在「自定义黑名单」中配置的全部规则。
- **断联主机自动禁写**：探针处于 `disconnected` 状态的主机，控制面自动拒绝所有写操作与 AI 写工具并返回 `409 Conflict`。

---

## 外部 MCP 客户端接入指南

OH Pilot 在管理面提供了标准 **MCP Streamable HTTP** 端点（JSON-RPC 2.0，协议版本 `2025-03-26`），你可以把本机或云端的 Claude Code CLI、Cursor、Claude Desktop 直接连到 OH Pilot 来查服务器：

- **端点地址**：`POST https://ops.example.com/api/v1/mcp`（主控本机回环可用 `http://127.0.0.1:18090/api/v1/mcp`）
- **鉴权方式**：请求头携带 `X-OHP-Admin-Key: <你的 OHP_ADMIN_KEY>` 或 `Authorization: Bearer <你的 OHP_ADMIN_KEY>`
- **端口隔离**：`:19114` 纯探针端口永远不挂载 `/api/v1/mcp`（访问返回 `404`）

### 方式一：Claude Code CLI 一行命令添加

```bash
claude mcp add --transport http one-host-pilot https://ops.example.com/api/v1/mcp \
  --header "X-OHP-Admin-Key: ohp_replace_with_your_admin_key"
```

### 方式二：Cursor / Claude Desktop JSON 配置

在 Cursor（`.cursor/mcp.json`）或 Claude Desktop 的 MCP 配置文件中加入：

```json
{
  "mcpServers": {
    "one-host-pilot": {
      "type": "http",
      "url": "https://ops.example.com/api/v1/mcp",
      "headers": {
        "X-OHP-Admin-Key": "ohp_replace_with_your_admin_key"
      }
    }
  }
}
```

### 方式三：使用 `curl` 快速测试连通性

```bash
# 1. 初始化握手（应返回 serverInfo.name = "one-host-pilot"）
curl -fsS -X POST https://ops.example.com/api/v1/mcp \
  -H "Content-Type: application/json" \
  -H "X-OHP-Admin-Key: ohp_replace_with_your_admin_key" \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}'

# 2. 获取当前可用工具列表
curl -fsS -X POST https://ops.example.com/api/v1/mcp \
  -H "Content-Type: application/json" \
  -H "X-OHP-Admin-Key: ohp_replace_with_your_admin_key" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}'
```

::: tip 外部 MCP 同样受权限矩阵、白名单与急停开关约束
外部 MCP 客户端调用的工具与面板内置 AI 共用同一套四档主机权限、34 工具能力权限矩阵、动态 SSH 命令/目录规则、全局急停开关、断联保护、敏感路径拦截和审计流水。在「能力权限矩阵」中被设为 **`禁用`** 的工具，以及在「插件中心」停用 `one-panel` 插件后的全部 7 项 `onepanel_*` 工具，都会自动从 `tools/list` 隐藏（零额外上下文 Token 消耗）；由于无状态 MCP 请求没有网页审批弹窗，若目标主机为 `confirm_write` 或对应工具被设为 `审批`，写工具会被安全拦截并提示原因。
:::
