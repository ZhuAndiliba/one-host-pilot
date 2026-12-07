# 源码运行与外部 MCP 接入

面向本地二次开发、无 Docker 环境源码部署，以及希望把 OH Pilot 接入 Cursor / Claude Desktop / Claude Code CLI 的进阶用户。  
日常生产环境推荐直接按 [快速安装与首次登录](./quick-start.md) 使用 Docker Compose 一键部署。

---

## 源码直接运行（本地开发 / 无 Docker）

### 环境要求

| 组件 | 要求 |
| :--- | :--- |
| **Go** | `1.24+`（编译运行主控 `ohpd`） |
| **Bun** | `1.1+`（或 Node.js `20+`，运行与构建前端） |
| **PostgreSQL** | `16+`（推荐 `18`，启动时自动执行内置 SQL 迁移） |
| **Claude Code CLI（可选）** | Node.js `22+` + `@anthropic-ai/claude-code`；不安装也可直接使用 Go 内置 `direct-api` 直连引擎 |

### 第 1 步：克隆仓库并准备数据库与 SSH 密钥

```bash
git clone https://github.com/ZhuAndiliba/one-host-pilot.git
cd one-host-pilot

# 1. 创建 PostgreSQL 用户与数据库（请替换密码）
sudo -u postgres psql -c "CREATE USER ohp WITH PASSWORD 'replace_strong_password';"
sudo -u postgres psql -c "CREATE DATABASE ohp OWNER ohp;"

# 2. 生成主控专用 Ed25519 SSH 密钥与 known_hosts
mkdir -p ~/.ohp/ssh && chmod 700 ~/.ohp/ssh
ssh-keygen -t ed25519 -N "" -C "ohp-master" -f ~/.ohp/ssh/ohp_ed25519
touch ~/.ohp/ssh/known_hosts && chmod 600 ~/.ohp/ssh/known_hosts
```

### 第 2 步：启动后端控制面（`ohpd`）

在**仓库根目录**设置环境变量后再进入 `backend` 启动。务必留意下面两个关键变量：

- **`OHP_LISTEN_ADDR="127.0.0.1:18090"`**：`backend/internal/ohpd/config.go` 代码默认监听 `127.0.0.1:18080`，而前端 `vite.config.ts` 的代理目标是 `127.0.0.1:18090`，因此源码启动时务必显式设为 `127.0.0.1:18090`。
- **`OHP_INSTALL_SCRIPT_PATH="$(pwd)/deploy/install-probe.sh"`**：显式指向当前克隆目录中的安装脚本，确保无论仓库克隆在哪个路径，`/install/probe.sh` 与面板远程安装探针都能正常读取脚本。

```bash
# 在仓库根目录执行（让 $(pwd) 指向仓库根路径）
export OHP_DATABASE_URL="postgres://ohp:replace_strong_password@127.0.0.1:5432/ohp?sslmode=disable"
export OHP_SECRET_KEY="$(openssl rand -hex 32)"
export OHP_ADMIN_KEY="ohp_$(openssl rand -hex 16)"
export OHP_LISTEN_ADDR="127.0.0.1:18090"
export OHP_PROBE_LISTEN_ADDR="0.0.0.0:19114"
export OHP_INSTALL_SCRIPT_PATH="$(pwd)/deploy/install-probe.sh"
export OHP_MASTER_SSH_KEY_PATH="$HOME/.ohp/ssh/ohp_ed25519"
export OHP_MASTER_SSH_PUBKEY_PATH="$HOME/.ohp/ssh/ohp_ed25519.pub"
export OHP_MASTER_SSH_KNOWN_HOSTS="$HOME/.ohp/ssh/known_hosts"
export OHP_DEFAULT_PROBE_SERVER_URL="http://203.0.113.10:19114"
export OHP_CORS_ORIGINS="http://localhost:5173,http://127.0.0.1:5173"

cd backend
go run ./cmd/ohpd serve
```

> 后端启动时会自动建表并幂等完成全部迁移。如需长期后台运行，可先编译单二进制 `go build -o /usr/local/bin/ohpd ./cmd/ohpd`，并参考 `deploy/systemd/ohpd.service` 托管。

### 第 3 步：启动前端面板

另开一个终端，在仓库根目录执行：

```bash
bun install
bun run dev
```

Vite 本地开发服务器默认监听 `0.0.0.0:5173`（与 Docker 生产部署默认端口 `19113` 错开，同一台机器上开发与线上容器互不冲突），会自动把 `/api`（含 Web SSH WebSocket 与 AI SSE 流）和 `/install` 反向代理到 `127.0.0.1:18090`。生产静态构建可执行 `bun run build`（输出至 `dist/`，配合 Nginx 托管）。

### 第 4 步（可选）：启用本地 Claude Code CLI Runner

- **只想接入 API 模型（零额外进程）**：直接跳过此步。登录面板后在 **插件与设置 → 系统设置 → Claude AI 与权限** 里将 AI 执行引擎设为 **直连 API（`direct-api`）**，填入 Anthropic / OpenAI / DeepSeek / Qwen / 中转站或本地 Ollama 的地址和 Key 即可。
- **想使用官方 Claude Code CLI 引擎**：全局安装 `@anthropic-ai/claude-code` 后启动 Runner，并在第 2 步为 `ohpd` 补充 `OHP_CLAUDE_RUNNER_URL="http://127.0.0.1:18095"` 与相同的 `OHP_CLAUDE_RUNNER_SECRET`：

```bash
npm install -g @anthropic-ai/claude-code
export OHP_CLAUDE_RUNNER_SECRET="replace_with_64_hex_secret"
PORT=18095 node deploy/claude-runner/server.mjs
```

---

## 外部 MCP 客户端接入指南

OH Pilot 在管理面提供了标准 **MCP Streamable HTTP** 端点（JSON-RPC 2.0，协议版本 `2025-03-26`），可以把本机或云端的 Claude Code CLI、Cursor、Claude Desktop 直接连到 OH Pilot 巡检和操作服务器：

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

::: tip 外部 MCP 同样受权限矩阵与安全护栏约束
外部 MCP 与面板内置 AI 共用同一套主机权限档位、能力权限矩阵、L0 红线、全局急停开关与审计流水，被设为 `禁用` 或未启用的插件工具会自动从 `tools/list` 隐藏。由于无状态 MCP 请求不支持网页审批弹窗，目标主机为 `confirm_write` 或工具处于 `审批` 态时写操作会被安全拦截，详见 [配置 AI 运维助手](./claude-ai.md)。
:::

---

## 下一步

- 了解 35 项 AI 工具、四档主机权限与动态白名单配置？前往 [配置 AI 运维助手](./claude-ai.md)。
- 想深入查看 4 容器隔离拓扑与安全边界？查看 [工作原理与安全架构](./introduction.md)。
- 需要为公网 MCP / 面板配置 HTTPS 反向代理？查看 [HTTPS 反向代理与环境变量](./docker-architecture.md)。
