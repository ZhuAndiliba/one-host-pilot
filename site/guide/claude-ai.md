# 配置 AI 运维助手

可选功能，约 2 分钟配好。内置 AI 运维助手是原生核心能力（不受插件开关控制），同时支持 Anthropic 官方 Claude 与主流 OpenAI 兼容模型。
默认所有主机均处于 **只读排查** 档位，零误改风险；需要改配置或重启容器时，会先弹出红绿 Diff 审批卡片等你拍板。

---

## 3 步配好并开始对话

### 第 1 步：填写模型接口并测试连通

打开 **插件与设置 → 系统设置 → Claude AI 与权限**，点击右上角 **配置模型与接口**，对照下表填写即可：

| 服务商 | Base URL | 模型示例 |
| :--- | :--- | :--- |
| **Anthropic Claude**（`Anthropic` 协议） | `https://api.anthropic.com` | 点 **拉取模型** 选择最新 Claude Sonnet / Opus |
| **DeepSeek**（`OpenAI 兼容`） | `https://api.deepseek.com/v1` | `deepseek-chat`、`deepseek-reasoner` |
| **OpenAI**（`OpenAI 兼容`） | `https://api.openai.com/v1` | `gpt-4.1`、`gpt-5`、`o4-mini` |
| **OpenRouter**（`OpenAI 兼容`） | `https://openrouter.ai/api/v1` | `anthropic/claude-sonnet-4`、`openai/gpt-4.1`、`deepseek/deepseek-chat` |

1. 选择 **接口协议**，填入 **Base URL** 与 **API Key**（服务端加密存库，界面永不回显明文）。
2. 点击 **拉取模型** 获取上游可用模型并勾选固定到对话快捷栏；若接口关闭了模型列表，直接手动输入模型 ID 回车添加。
3. 点击 **测试连通** 验证通过后保存；按需调整 **5 档思考深度（Thinking Effort）** 与自定义系统提示词。

::: details 查看更多服务商与本地 Ollama 填法

| 服务商 / 场景 | 接口协议 | Base URL | 模型示例 |
| :--- | :--- | :--- | :--- |
| **Google Gemini** | `OpenAI 兼容` | `https://generativelanguage.googleapis.com/v1beta/openai` | `gemini-2.5-pro`、`gemini-2.5-flash` |
| **通义千问 Qwen（百炼）** | `OpenAI 兼容` | `https://dashscope.aliyuncs.com/compatible-mode/v1` | `qwen-max`、`qwen-plus`、`qwen3-coder-plus` |
| **自建中转（Anthropic / OpenAI）** | 按中转协议选择 | `https://relay.example.com`（Anthropic 通常不含 `/v1/messages`；OpenAI 兼容一般以 `/v1` 结尾） | 点 **拉取模型** 获取，或手动输入中转模型别名 |
| **宿主机本地 Ollama** | `OpenAI 兼容` | `http://host.docker.internal:11434/v1`（API Key 填 `ollama` 等任意非空值） | `qwen2.5:14b`、`llama3.3` 等支持工具调用的模型 |

**Docker 部署连接宿主机 Ollama**：`ohp-api` 与 `ohp-claude` 运行在容器内，Base URL 必须填 `http://host.docker.internal:11434/v1`，不能填 `127.0.0.1`。同时需确保宿主机 Ollama 允许来自 Docker 网桥的访问（例如设置 `OLLAMA_HOST=0.0.0.0:11434`，并用 UFW 仅放行 Docker 网桥子网访问 `11434/tcp`）。

:::

### 第 2 步：打开 AI 抽屉

按 **`Ctrl+J`**（macOS 按 **`Cmd+J`**）或点击页面右上角的 **AI 助手** 按钮，即可在右侧滑出对话抽屉；点击抽屉顶栏的 **权限速览胶囊** 可随时一键跳回权限设置。

![内置 AI 运维助手抽屉](/images/guide/claude-ai.png)

### 第 3 步：直接照抄这 4 个提问上手

1. **磁盘爆满排查（只读模式即可完成）**
   - 提问：「`sg-app-01` 根目录快满了，帮我查一下主要是谁占的空间，哪些可以安全清理？」
   - 效果：AI 自动巡检磁盘，在右下角悬浮终端实时展示空间分布与大文件 Top 15 并给出清理建议；只读权限下绝不擅自删文件。
2. **容器反复退出并审批重启**
   - 提问：「`hk-edge-01` 上的 `api-gateway` 刚刚挂了，帮我查下退出原因，确认没大问题就重启一下。」
   - 效果：AI 读取最近日志与容器配置，定位到内存耗尽被系统终止（退出码 `137`）；弹出重启审批卡片，经你点击 **批准执行** 后重启并确认恢复。
3. **修改 Compose 限制日志大小（红绿 Diff 审批）**
   - 提问：「帮我给 `hk-edge-01` 的 `blog` Compose 项目加上日志轮转，单文件上限 20m、最多留 3 个文件，先只改文件不要重启。」
   - 效果：AI 先读原文再弹出 **红绿 Diff 审批卡片**；批准后自动备份原文件至 `/var/lib/ohp/backups/compose/` 并跑 `docker compose config` 校验，报错即自动回滚。
4. **线上 502 定位 Nginx 配置错误**
   - 提问：「`api.example.com` 访问报 502，帮我查一下哪儿出问题了。」
   - 效果：AI 核对域名解析、`nginx -t` 与监听端口，定位到反代上游端口写错；你可直接从悬浮终端点 **跳转 Web SSH** 修正配置，再让 AI 校验并重载 Nginx。

---

## 安全放心用：AI 权限与白名单中心

进入 **插件与设置 → 系统设置 → Claude AI 与权限**（或点击 AI 抽屉顶栏的 **权限速览胶囊**），即可在 3 个子页签中精细控制边界，所有策略均由控制面后端强制执行。

### 4 档主机独立权限 + 全局急停

每台纳管主机可以单独设档（也可在单机 **主机设置** 中同步修改）：

| 权限级别 | 允许做什么 |
| :--- | :--- |
| **禁止接入** | 阻止 AI 对该主机发起任何读、写或调试调用 |
| **只读排查** | **默认级别**。允许只读快照、日志、磁盘巡检与白名单内只读 SSH 命令；禁止任何写操作 |
| **审批写入** | SSH 排查走命令/目录白名单；容器、配置、DNS、宝塔与 1Panel 写入默认弹出 **10 分钟有效的审批卡片（带 Diff 预览）**，点 **批准执行** 才下发 |
| **全授权 / 完全托管** | 默认免弹窗执行写入并常开 SSH 调试通道；**若某工具在「能力权限矩阵」中被显式设为 `审批`，仍强制弹窗确认；且始终受全局急停、内置安全红线与自定义黑名单约束** |

- **全局写操作急停开关（Kill Switch）**：位于权限中心与主机策略卡片顶部；一旦按下，全站所有主机（含全授权档位与 15 / 30 / 60 分钟限时调试窗口）的 AI 写操作与调试通道立刻熔断，全部回退为只读状态。

如需按工具进一步收紧范围，可在 **能力权限矩阵** 中将 6 大能力域的 35 项工具按域或单工具设为 `自动`、`审批` 或 `禁用`，且所有外部平台 API 密钥仅在服务端解密调用，绝不暴露给大模型。

::: details 按工具精细管控与凭据零泄露说明

#### 6 大能力域 / 35 项工具按需管控（`自动` / `审批` / `禁用`）

在 **能力权限矩阵** 页签中，35 项工具分为 6 个可折叠分组（`服务与配置运维`、`域名与 DNS`、`宝塔面板联动`、`1Panel 面板联动`、`SSH 命令通道`、`主机与服务巡检`），顶部支持搜索与 3 态快捷筛选（`全部` / `仅写操作与调试` / `已自定义`）：

- **按域一键批量切换**：每个能力域标题栏右侧提供 **全自动 / 全审批 / 全禁用** 快捷按钮（`主机与服务巡检` 15 项只读工具默认折叠为单行汇总）。
- **单工具 3 态控制**：
  - **`自动`**：按主机档位执行（只读工具自动放行；写工具在全授权档位自动执行、在审批写入档位弹窗审批）。
  - **`审批`**：**强制要求弹窗审批**，即使目标主机处于全授权档位也必须经人工确认。
  - **`禁用`**：彻底关闭该工具并**自动从 MCP `tools/list` 中剔除**，内置 AI 与外部 MCP 客户端均不可见、不可调用。

#### 零凭据泄露与插件感知隐藏

- 所有 DNS 服务商 Token、宝塔 API 密钥与 1Panel v1/v2 API 密钥均仅由 Go 控制面（`ohp-api`）在服务端解密调用，**永远不会传给大模型或 `ohp-claude` 容器**；1Panel 写操作完整复用单机并发写锁与绑定修订校验，并逐条记入操作审计。
- 使用 `bt_set_site_ssl` 部署 HTTPS 时，推荐传入 **`copyFromSite`** 直接复用同机/同根域已有站点的通配符证书，证书与私钥由 `ohp-api` 在服务端内部读取并直接提交给宝塔官方 API，**PEM 私钥永不进入大模型上下文**，审批卡片中的 `keyPem`/`certPem` 字段亦自动脱敏显示。
- **插件感知按需下发（零额外 Token 开销）**：`1Panel` 默认关闭；在「插件中心」关闭 `one-panel` 时，全部 7 项 `onepanel_*` 工具会**自动从内置对话与 MCP `tools/list` 中隐藏**，权限矩阵中折叠并标记「插件未启用」（仍可展开预配权限）；启用插件后自动生效。

:::

---

## 深入参考（按需展开）

::: details 双运行引擎怎么选（Claude Code 容器 vs 轻量直连 API）与容器隔离原理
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
   │  - 零宿主机端口（仅内网 ohp-net:18095）
   │  - 非 root 运行 / 无 SSH 私钥 / 无 docker.sock / 无数据库与管理密钥
   ▼
ohp-api 经过主机权限校验与底层安全检查后执行，并实时回传输出与审批卡片
```

打开 **`插件与设置 → 系统设置 → Claude AI 与权限 → 配置模型与接口`**，顶部可随时热切换两种引擎：

| 对比项 | Claude Code 容器（`claude-code`，推荐） | 轻量直连 API（`direct-api`） |
| :--- | :--- | :--- |
| **工作方式** | 在 `ohp-claude` 容器内运行官方 Claude Code CLI，内置容器内零端口本地协议桥 | `ohp-api` 直接调用 Anthropic `/v1/messages` 或 OpenAI 兼容 `/v1/chat/completions` |
| **多模型支持** | 同时支持 **Anthropic** 与 **OpenAI 兼容**；切 OpenAI 协议时自动走容器内回环桥，全部 35 项工具、实时终端与 Diff 审批完整保留 | 同时支持 **Anthropic** 与 **OpenAI 兼容**（含流式工具调用与推理过程展示） |
| **长会话体验** | 支持原生会话续聊（`--resume`，数据持久化在 `./data/claude` 目录）和一键上下文压缩（`/compact`） | 按历史消息列表重放 |
| **内存占用** | 建议主控宿主机 2 GB+ 内存 | 极低，适合 1 GB 小内存主机（可停掉 `ohp-claude` 容器） |
:::

::: details 查看全部 35 项内置与官方 API 工具清单（6 大能力域）
| 能力域 | 工具数 | 涵盖工具与典型能力 |
| :--- | :---: | :--- |
| **服务与配置运维** | `3` | `run_host_action`（白名单容器/Compose/systemd/Nginx/UFW/进程操作）、`write_compose_file`、`write_systemd_unit`（先读后写，红绿 Diff 审批 + 自动备份与校验失败回滚） |
| **域名与 DNS** | `5` | `list_dns_records`、`probe_endpoint`（只读查询与实时探活）；`create_dns_record`、`update_dns_record`、`delete_dns_record`（通过官方 API 管理 Cloudflare / 阿里云 / 腾讯云 / DNSPod 解析，写操作默认弹窗审批并写入审计日志） |
| **宝塔面板联动** | `3` | `bt_list_sites`（查询托管站点列表）；`bt_create_reverse_proxy_site`（调用宝塔官方 `AddSite` + `CreateProxy` 创建反向代理站点）；`bt_set_site_ssl`（调用宝塔官方 `SetSSL` 与可选强制 HTTPS，支持 `copyFromSite` 服务端零泄露复用证书） |
| **1Panel 面板联动** | `7` | 只读（默认自动）：`onepanel_list_overview`（查应用/网站/防火墙/计划任务/数据库）、`onepanel_read_logs`（读网站访问与错误日志 / 任务运行记录）；写入（默认审批确认）：`onepanel_operate_app`（启停/重启应用）、`onepanel_toggle_website`（启停网站）、`onepanel_operate_cronjob`（启停/触发计划任务）、`onepanel_manage_firewall`（放行/删除防火墙规则）、`onepanel_backup_database`（备份数据库） |
| **SSH 命令通道** | `2` | `ssh_readonly_inspect`（受动态命令与目录白名单约束的只读排查）、`ssh_debug_exec`（限时自由调试窗口或 `full_access` 通道，仍受 L0 红线与自定义黑名单强约束） |
| **主机与服务巡检** | `15` | 全局资产、单机快照与只读脱敏托管证书查询（`list_certificates`）、磁盘 Top 15 大文件与 Docker 空间深度巡检、容器/systemd/Nginx 日志与配置文件只读查看、实时进程/端口/UFW 查询，以及 `open_web_ssh` 一键拉起交互终端 |
:::

::: details 进阶：动态命令/目录白名单、实时测试器、悬浮直播终端（PiP）与 L0 红线
### 1. 命令与目录白名单 + 实时规则测试器

在权限中心的 **命令与目录白名单** 页签中，可动态调整 SSH 排查边界并即时验证：

- **可开关内置只读命令**：按分组（文件与文本、磁盘与系统、网络与诊断等）逐项启停默认只读命令。
- **自定义命令白名单（`custom_allow_cmd`）**：添加团队常用命令模式（如 `pm2 list`、`nginx -s reload`），并逐条选择 **免审批自动放行** 或 **需弹窗审批**。
- **自定义可读目录根路径（`readonly_root`）**：增删允许 `cat` / `head` / `tail` / `grep` 读取的安全目录前缀（不可添加敏感密钥目录）。
- **不可绕过的 L0 安全红线 + 自定义黑名单（`custom_deny`）**：除系统内置 L0 红线外，还可追加自定义禁令规则（例如禁止特定命令或参数模式）。
- **实时规则测试器（`POST /api/v1/claude/permissions/rules/test`）**：输入任意命令（如 `pm2 list`、`df -h`、`cat /etc/shadow`），立即返回实际判定结果（自动放行 / 需审批 / 命中黑名单拦截）及命中的具体规则来源。
- **生效范围说明**：命令与目录白名单生效于 `read_only`、`confirm_write` 主机以及**全局写急停开启时**的只读排查；`full_access` 主机跳过命令/目录白名单以便自由排障，但**仍严格强制执行 L0 安全红线与自定义黑名单（`custom_deny`）**（包括 `ssh_debug_exec` 自由调试通道）。

### 2. 悬浮直播终端（PiP）与会话防串台

- **右下角悬浮直播终端**：只要 AI 在目标机上通过 SSH 执行排查或修改，右下角会自动弹出只读直播窗，逐行流式展示正在执行的命令与 `stdout`/`stderr` 输出；支持拖拽、调整大小、最小化、静音，以及一键跳到该主机的 **Web SSH** 亲自接管。
- **会话作用域锁定**：新建对话时锁定当前上下文（全局 / 某台主机 / 某个服务 / 某个域名），切去其他页面再回来续聊不会把命令发错机器。使用 `claude-code` 引擎时，聊天栏实时显示上下文长度，支持一键 **压缩（`/compact`）** 节省 Token。

### 3. 不可绕过的 L0 底层安全红线

无论主机权限设到哪一档（包括 `full_access` 或临时调试窗口），控制面后端始终强拦截以下高危操作：

- **禁止读取或泄露敏感文件**：`/etc/ohp/*`、主控/用户 SSH 私钥（`ohp_ed25519` / `id_ed25519` / `id_rsa`）、`authorized_keys`、`/etc/shadow`、宝塔 `api.json` 以及任意 `.env` / `.key` / `.pem` 文件。
- **禁止破坏防失联与控制面组件**：严禁停止、重启、禁用或销毁 `sshd`/`ssh`、`ohp-api`、`ohp-web`、`ohp-postgres`、`ohp-probe`、`ohp-docker-ro-proxy` 与 `ohpd`。
- **禁止高危破坏命令**：拦截 `rm -rf /`、`rm --no-preserve-root`、`mkfs`、`dd ... of=/dev/`、fork 炸弹、`shutdown`/`reboot`/`poweroff`/`halt`、`ufw disable` 和 `iptables -F`，并叠加拦截你在「自定义黑名单」中配置的全部规则。
- **断联主机自动禁写**：探针处于 `disconnected` 状态的主机，控制面自动拒绝所有写操作与 AI 写工具并返回 `409 Conflict`。
:::

---

> 想在本地 Cursor、Claude Desktop 或 Claude Code CLI 中接入 OH Pilot？请查看 [源码运行与外部 MCP 接入](./development-and-mcp.md)。
