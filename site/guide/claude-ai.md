# 原生 Claude AI 运维中枢

Claude AI 是 OH Pilot 的**原生系统核心能力**（位于 `插件与设置` 顶部独立卡片，不可通过插件开关关闭），让你可以在不牺牲最小权限与审计边界的前提下，用自然语言完成多主机巡检、根因定位、受控修复与配置变更。

---

## 架构与隔离原理

OH Pilot 采用**双引擎**设计，默认推荐运行独立的官方 Claude Code 容器 **`ohp-claude`**：

```text
浏览器 (SSE + PiP 直播终端)
   │
   ▼
ohp-api (持有 SSH 密钥 / DB / 主机权限策略 / 审计)
   │  1. 通过 OHP_CLAUDE_RUNNER_SECRET 发起本轮运行
   │  2. 签发一次性短生命周期 X-OHP-Run-Token（仅限 POST /api/v1/mcp）
   ▼
ohp-claude (node:22-slim + 官方 @anthropic-ai/claude-code)
   │  · 0 宿主机端口（仅内部 ohp-net:18095）
   │  · 非 root uid=1000 · CapDrop: ALL · 无 SSH 私钥 · 无 docker.sock · 无 DB/管理密钥
   │  · 仅通过 X-OHP-Run-Token 回调 ohp-api MCP 工具，实时回传流式输出与 Diff 审批
   ▼
ohp-api 经四档权限闸门 + 内核硬护栏执行并返回结果
```

### 双引擎对比

在 **插件与设置 → Claude AI 配置** 顶部的「运行引擎」卡片中可一键热切换：

| 特性 | Claude Code 容器（`claude-code`，推荐） | 轻量直连 API（`direct-api`） |
| :--- | :--- | :--- |
| **底层实现** | 独立 `ohp-claude` 容器内运行官方 `@anthropic-ai/claude-code` CLI（内置零端口本地 OpenAI 协议桥） | `ohp-api` 使用 Go 标准库直连 Anthropic `/v1/messages` 或 OpenAI 兼容 `/v1/chat/completions` 接口 |
| **接口协议支持** | 同时支持 **Anthropic** 与 **OpenAI 兼容**（GPT / DeepSeek / Gemini / Qwen / Ollama），OpenAI 协议自动走容器内回环桥，全部 MCP 工具与审批流 100% 保留 | 同时支持 **Anthropic** 与 **OpenAI 兼容**（含流式 `tool_calls` 与 `reasoning_content` 思考过程透传） |
| **原生 `--resume` 持久化** | 支持（会话状态持久存于 `ohp-claude-data` 卷，多轮追问无需重复拉上下文） | 按历史消息列表重放 |
| **原生 `/compact` 上下文压缩** | 支持（聊天栏实时显示 `<N> ctx`，点击 **压缩** 一键瘦身并反馈压缩前后 Token 数） | — |
| **实时直播终端 PiP & Diff 审批** | 完整支持（通过绑定活跃运行态的 `X-OHP-Run-Token` 实时推送） | 完整支持 |
| **适用场景** | 日常主力排障、长会话深度运维 | 极低内存环境或仅需轻量 API 直连时 |

---

## 接口协议、模型与 5 档星光思考

点击 **插件与设置 → 配置 Claude AI** 打开滑出设置面板：

1. **接口协议（Anthropic / OpenAI 兼容）、Base URL 与鉴权模式**
   - **`Anthropic`（`/v1/messages`）**：默认支持官方 `https://api.anthropic.com` 以及各类 Anthropic 格式中转站（如 `https://relay.example.com`），默认鉴权头为 `x-api-key`（也可按需切为 `Bearer`）。
   - **`OpenAI 兼容`（`/v1/chat/completions`）**：支持 OpenAI、DeepSeek、Gemini、Qwen、Ollama 及各类聚合中转网关（切换时自动将默认鉴权头调整为 `Bearer`，默认占位地址切换为 `https://api.openai.com/v1`）。
     - 在 **Claude Code 容器** 模式下，`ohp-claude` 会自动激活容器内零宿主机端口的本地 Anthropic ↔ OpenAI 协议桥，让 OpenAI 兼容模型同样原生享受 MCP 工具调用、实时直播终端、Diff 写前审批、会话 `--resume` 与 `/compact` 压缩。
     - 在 **轻量直连 API** 模式下，`ohp-api` 原生以 Go 标准库直连 `/v1/chat/completions` 并流式解析 `tool_calls` 与 `reasoning_content` 推理内容。
   - API Key 使用 `OHP_SECRET_KEY` 经 AES-256-GCM 加密存储，界面永不回显明文。
2. **实时拉取 `/v1/models` 与连通测试**
   - 填写 Base URL 与 API Key 后，点击 **拉取模型列表** 即可实时请求上游 `/v1/models`，支持搜索过滤并一键加入常用模型快捷选项。
   - 点击 **测试连通性** 可即刻验证鉴权、模型可用性与首包延迟（ms）。
3. **5 档星光思考滑块（Thinking Effort）**
   在全局配置或聊天抽屉中可随时调节推理深度，并控制是否在回复中折叠/展示思考过程：

   | 档位 | 标识 | 思考预算 | 适用场景 |
   | :--- | :--- | :--- | :--- |
   | 关闭 | `off` | `0 tokens` | 极速直答与简单状态查询 |
   | 轻量 | `low` | `2k tokens` | 常规容器/磁盘巡检 |
   | 标准（推荐） | `medium` | `6k tokens` | 兼顾速度与分析深度的默认档位 |
   | 深度 | `high` | `16k tokens` | 复杂根因排查与多步骤修复 |
   | 极高 | `max` | `32k tokens` | 全链路疑难故障深度推理 |

4. **自定义系统提示词**
   内置「保守巡检优先」「Docker & Nginx 专家」「简洁结论导向」3 套快捷模板，支持追加团队运维规范（内核安全红线提示词始终置顶且不可覆盖）。

---

## 主机 4 档权限、临时调试窗口与全局急停

每一台纳管主机都拥有独立的 AI 权限级别（可在 **Claude AI 配置页** 或单机 **主机设置** 中随时修改）：

| 权限级别 | 标识 | 允许的能力边界 |
| :--- | :--- | :--- |
| **禁止接入** | `disabled` | 阻断 AI 对该主机的全部读、写与调试工具调用 |
| **只读排查** | `read_only` | 默认安全级别。允许读取快照、容器/systemd 日志、Compose/Unit 原文、`nginx -t`、`inspect_host_disk_usage`（磁盘/Docker/日志大文件深度巡检）与严格白名单只读命令 `ssh_readonly_inspect`；**禁止任何写操作** |
| **审批写入** | `confirm_write` | 具备只读排查能力；触发写操作（容器/服务启停、修改 Compose/Unit、UFW 变更等）时，强制弹出 **Diff / 变更预览审批卡**，需运维人员在 10 分钟内点击 **批准执行** 后才会下发 |
| **全授权** | `full_access` | 免审批自动执行白名单运维工具并常开自由 SSH 调试通道；**仍无条件受全局急停开关、断联写保护（`409`）、自动备份回滚与内核硬护栏约束** |

### 临时自由调试通道（方案 2：`ssh_debug_exec`）

对于处于 `read_only` 或 `confirm_write` 级别的主机，排查疑难问题需要执行白名单之外的排查命令时，无需直接将其改为 `full_access`：

- 在单机 **主机设置 → Claude AI 权限策略** 中点击开启 **临时自由调试通道**，选择有效期 **15 / 30 / 60 分钟**。
- 开启后显示实时倒计时，AI 仅在窗口期内获得该主机的 `ssh_debug_exec` 工具，到期自动关闭，也可随时一键提前撤销。

### 全局写操作急停开关（Kill Switch）

在 **Claude AI 配置页** 与 **主机策略卡片** 均提供醒目的 **全局写操作急停开关**：一旦开启，全平台所有主机（包括 `full_access` 与活跃临时调试窗口）的 AI 写操作与调试命令**瞬间熔断**，仅保留只读查询能力。

---

## 实时悬浮终端直播（PiP）与 Diff 审批流

- **悬浮直播终端（PiP）**：每当 AI 调用 SSH 排查、运维或调试工具时，页面右下角会自动弹出基于 `@xterm/xterm` 的只读观察浮窗，逐行实时流式呈现正在执行的命令与 `stdout`/`stderr` 输出。浮窗支持拖拽、缩放、最小化、切换静音模式，并提供 **一键跳转 Web SSH 亲自接管**。
- **Diff 审批与自动备份回滚**：AI 修改 Docker Compose 文件（`write_compose_file`）或 systemd 单元（`write_systemd_unit`）前，内核要求先读取原文；审批卡片会清晰展示变更前后 Diff；执行写入时自动在原路径生成带时间戳备份，语法校验或启动失败时自动回滚。
- **一键唤起交互终端（`open_web_ssh`）**：当你让 AI “帮我打开 `hk-edge-01` 终端跑 `htop`”时，AI 会直接返回可点击的 Web SSH 快捷入口按钮（附带推荐命令），无缝衔接全屏交互式 TUI 工具。
- **作用域防串台**：每个会话在创建时锁定作用域（全局 / 单机 / 服务 / 域名），切页浏览其他机器再回到历史会话时绝不会把命令误发到错误节点；支持一键 `/compact` 压缩与按时间/主机/勾选批量清理会话。

---

## 外部 MCP 客户端接入指南

OH Pilot 在管理面原生暴露了标准 **MCP Streamable HTTP** 端点（JSON-RPC 2.0，协议版本 `2025-03-26`），你可以将本机或云端的 Claude Desktop、Claude Code CLI、Cursor 等 MCP 客户端直接接入你的多主机控制面：

- **端点地址**：`POST https://ops.example.com/api/v1/mcp`（或同机回环 `http://127.0.0.1:18090/api/v1/mcp`）
- **鉴权方式**：在请求头携带 `X-OHP-Admin-Key: <你的 OHP_ADMIN_KEY>` 或 `Authorization: Bearer <你的 OHP_ADMIN_KEY>`
- **端口隔离保障**：`:19114` 纯探针端口**永远不挂载 `/api/v1/mcp`**（访问恒返回 `404`）

### MCP 客户端配置示例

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

::: tip 外部 MCP 同样受全套安全护栏约束
外部 MCP 客户端调用的 `tools/list` 与 `tools/call` 与面板内置 AI 共享同一套四档主机权限、全局急停开关、断联拦截、密钥路径黑名单与审计流水。注意外部无状态 MCP 调用不经过网页交互式审批弹窗，若目标主机为 `confirm_write`，写工具会被安全拦截并提示原因。
:::
