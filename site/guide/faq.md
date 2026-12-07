# 常见问题（FAQ）

排查登录跨域、宿主机 SSH 连通、探针掉线、Web SSH / AI 断流、容器 OOM、重置管理密码与干净卸载时，按下方症状表直达对应解法。

| 常见症状 | 快速跳转 |
| :--- | :--- |
| 公网 IP / 域名登录报 CORS 跨域或点登录无响应 | [Q1：CORS 跨域错误](#q1-cors) |
| 接入主控宿主机自身时 SSH 连不上 | [Q2：宿主机 `host.docker.internal:22` 连不上](#q2-host-ssh) |
| 探针日志报 `401` 或面板一直显示断联 | [Q3：探针 `401` 断联排查](#q3-probe-401) |
| 被管机重装系统后 SSH 报错指纹不匹配 | [Q4：SSH 主机指纹不匹配（`knownhosts: key mismatch`）](#q4-ssh-fingerprint) |
| Web SSH 空闲断线，或 AI 回复断流 / 整段卡顿 | [Q5：Web SSH / AI 流式断流与超时](#q5-ws-sse-timeout) |
| `ohp-claude` 容器 `Exited (137)` 或显示离线 | [Q6：`ohp-claude` OOM 137 与小内存方案](#q6-claude-oom) |
| 忘记 `OHP_ADMIN_KEY` 或自定义面板密码 | [Q7：忘记管理员密码重置（情况 A / B）](#q7-reset-admin-key) |
| 需要彻底卸载被管机探针或主控端容器 | [Q8：干净卸载主控端与被管机探针](#q8-uninstall) |

---

### Q1：用公网 IP 或域名打开面板登录，报跨域错误（CORS）？ {#q1-cors}

- **症状**：浏览器控制台出现 `Access to fetch at 'http://203.0.113.10:19113/api/v1/auth/login' from origin 'http://203.0.113.10:19113' has been blocked by CORS policy`（或输入密钥点击登录无响应 / 接口被拦）。
- **原因**：`.env` 中的 `OHP_CORS_ORIGINS` 默认只放行 `http://localhost:19113` 和 `http://127.0.0.1:19113`。
- **解决步骤**：把浏览器地址栏当前的**完整协议 + 域名或 IP + 端口（末尾不要加 `/`）**写入 `.env` 的 `OHP_CORS_ORIGINS`（多个来源用英文逗号分隔），再重建 `ohp-api`：

```bash
cd /opt/one-host-pilot
# 例如同时允许域名和公网 IP 访问：
# OHP_CORS_ORIGINS=https://ops.example.com,http://203.0.113.10:19113
nano .env

# 重建 ohp-api 使其读取新环境变量
docker compose --env-file .env up -d --force-recreate ohp-api
```

---

### Q2：接入主控宿主机自身时，`host.docker.internal:22` 连不上？ {#q2-host-ssh}

- **症状**：
  - 填了 `127.0.0.1`：`dial tcp 127.0.0.1:22: connect: connection refused`
  - 填了 `host.docker.internal` 但被防火墙拦截：`dial tcp 172.18.0.1:22: i/o timeout` 或 `connection refused`
- **原因**：容器内 `127.0.0.1` 指向容器自身而非宿主机；或者宿主机防火墙（如 UFW）拦截了来自 Docker 网桥子网的 SSH 流量，抑或 `sshd` 仅监听了 `127.0.0.1`。
- **解决步骤**：
  1. 在该主机的 **主机设置** 中确认 SSH 地址填写的是 **`host.docker.internal`**（不要填 `127.0.0.1`）。
  2. 如果宿主机开启了 UFW，仅放行来自 OH Pilot Docker 网桥子网的 22 端口（若改过 SSH 端口请替换 `22`）：
     ```bash
     # 查看 ohp-net 实际分配的子网（例如 172.18.0.0/16）
     OHP_SUBNET=$(docker network inspect one-host-pilot_ohp-net -f '{{(index .IPAM.Config 0).Subnet}}')
     echo "OHP Docker 子网: ${OHP_SUBNET}"

     # 仅放行该 Docker 内网子网访问宿主机 SSH 端口
     sudo ufw allow in from "${OHP_SUBNET}" to any port 22 proto tcp comment 'ohp-api ssh to host'
     ```
  3. 确认宿主机 `sshd` 未被限制成只监听 `127.0.0.1`：
     ```bash
     sudo ss -tlnp | grep ':22'
     # 正常应能看到 0.0.0.0:22 或 *:22
     ```

---

### Q3：探针日志报 `401`（`invalid or revoked probe credential`）或一直显示断联？ {#q3-probe-401}

- **症状**（在被管机 `journalctl` 日志中）：
  - 凭据不匹配：`report failed: server returned HTTP 401: {"error":"invalid or revoked probe credential"}`
  - 网络不通：`report failed: Post "http://203.0.113.10:19114/api/v1/probe/report": dial tcp ...: i/o timeout`
- **原因**：该主机探针凭据在面板中被轮换/吊销、`/etc/ohp/probe.env` 参数填错，或主控云安全组与宿主机防火墙未放行 `19114/tcp`。
- **解决步骤**：
  1. 在被管机查看探针最新日志：
     ```bash
     sudo journalctl -u ohp-probe.service -n 50 --no-pager
     ```
  2. **日志为 `HTTP 401`**：在面板进入该主机的 **主机设置**，重新轮换生成新凭据，复制最新安装命令在被管机直接覆盖重跑即可。
  3. **日志为超时或 `connection refused`**：在被管机直接测试主控 `:19114` 健康接口，并确认主控云安全组与宿主机防火墙已对被管机放行 `19114/tcp`：
     ```bash
     curl -fsS http://203.0.113.10:19114/api/v1/health
     ```

---

### Q4：被管机重装系统后，SSH 报错主机指纹不匹配（`knownhosts: key mismatch`）？ {#q4-ssh-fingerprint}

- **症状**：面板提示 `SSH 主机指纹与 known_hosts 不匹配（198.51.100.20:22），可能存在中间人攻击或主机已重装，已拒绝连接`（底层报错 `ssh: handshake failed: knownhosts: key mismatch`）。
- **原因**：主控 `known_hosts` 仍缓存着被管机重装前的旧主机公钥指纹，OH Pilot 出于防中间人劫持默认拒绝连接。
- **解决步骤**：先确认该机器确实是你主动重装（而非中间人劫持），再从主控 `known_hosts` 移除旧指纹（若目标机是非 22 端口如 `2222`，把 IP 换成 `"[198.51.100.20]:2222"`）：

```bash
# 容器内直接清理（GHCR 版与本地源码版通用）
docker exec ohp-api ssh-keygen -f /etc/ohp/ssh/known_hosts -R 198.51.100.20

# 或在宿主机直接操作绑定目录 ./data/ssh
sudo ssh-keygen -f /opt/one-host-pilot/data/ssh/known_hosts -R 198.51.100.20
```

清理后回到该主机的 **主机设置** 点击 **测试 SSH 连通**，系统会自动信任并记录新指纹。

---

### Q5：Web SSH 空闲一会儿就断，或者 AI 回复到一半断流 / 卡住最后一起弹出？ {#q5-ws-sse-timeout}

- **症状**：
  - 终端突然打印 `[连接已断开 (1006)]`；
  - AI 思考或等待审批接近 100 秒时连接中断（套 Cloudflare 时报 `524 A Timeout Occurred`），或者文字不是逐字流出而是卡半天最后整段弹出。
- **原因**：反向代理未关闭 SSE 缓冲、未透传 WebSocket 升级头、读写超时过短，或套了 Cloudflare Free / Pro 代理（强制 100 秒超时）。
- **解决步骤**：
  1. **核对反向代理配置**：
     - Web SSH（`/api/v1/hosts/{id}/terminal/ws`）需透传 `Upgrade` / `Connection` 升级头、关闭缓冲并将超时设为 ≥ `3600s`。
     - AI 流式响应（`/api/v1/claude/sessions/{id}/messages`）需关闭代理缓冲（Nginx `proxy_buffering off` / Caddy `flush_interval -1`）并将超时设为 ≥ `3600s`。
     - 完整 Nginx / Caddy 参考配置见 [HTTPS 反向代理与环境变量](./docker-architecture.md)。
  2. **排查 Cloudflare 小黄云**：将面板域名切为 **仅 DNS（灰云）**，或改走 Tailscale / WireGuard 内网隧道。

---

### Q6：`ohp-claude` 容器 OOM 退出（Exit 137）或显示「容器离线」？ {#q6-claude-oom}

- **症状**：执行 `docker ps -a` 看到 `ohp-claude` 状态为 `Exited (137)`，或面板设置页提示 `ohp-claude` 容器离线。
- **原因**：小内存主控机（如 1 GB VPS）在运行 Node.js 版 Claude Code CLI 时触发容器内存上限或宿主机 OOM Killer；也可能因 `.env` 中的 `OHP_CLAUDE_RUNNER_SECRET` 缺失或不一致导致启动失败。
- **解决步骤**：先排查退出原因：

```bash
# 1. 确认是否是内存耗尽（OOMKilled=true 即确认 OOM）
docker inspect ohp-claude --format 'OOMKilled={{.State.OOMKilled}} ExitCode={{.State.ExitCode}}'

# 2. 查看容器退出前日志
cd /opt/one-host-pilot
docker compose --env-file .env logs -n 80 ohp-claude
```

- **确认是小内存 OOM**：
  - **推荐做法**：进入 **插件与设置 → 系统设置 → Claude AI 与权限** 点击 **配置模型与接口**，把运行引擎切换为 **轻量直连 API（`direct-api`）**（同样支持 Anthropic 与 OpenAI 兼容模型、35 项内置工具、实时直播终端和 Diff 审批），然后停掉 `ohp-claude` 容器释放内存：
    ```bash
    docker compose --env-file .env stop ohp-claude
    ```
  - 如需继续保留 `claude-code` 容器，可给宿主机补充 `1–2 GB` Swap，并在长对话时及时点击聊天栏的 **压缩（`/compact`）**。
- **非 OOM 而是启动报错**：核对 `.env` 中 `OHP_CLAUDE_RUNNER_SECRET` 非空且未被删改，然后重建容器：
  ```bash
  docker compose --env-file .env up -d --force-recreate ohp-api ohp-claude
  ```

---

### Q7：忘记 `OHP_ADMIN_KEY` 登录密码怎么重置？ {#q7-reset-admin-key}

- **症状**：忘记面板登录密钥，无法进入控制台。
- **原因与解决步骤**：重置密码无需重装，也不会影响已有数据。根据是否曾在面板自定义过管理密钥，分两种情况处理：

#### 情况 A：一直使用 `.env` 初始管理密钥（未在面板自定义修改）

直接更新主控 `.env` 中的 `OHP_ADMIN_KEY` 并重建 `ohp-api` 即可：

```bash
cd /opt/one-host-pilot

# 1. 生成新密钥并打印保存
NEW_KEY="ohp_$(openssl rand -hex 16)"
echo "新的 OHP_ADMIN_KEY: ${NEW_KEY}"

# 2. 写回 .env（也可以直接 nano .env 手动改）
sed -i "s|^OHP_ADMIN_KEY=.*|OHP_ADMIN_KEY=${NEW_KEY}|" .env

# 3. 重建 ohp-api 使新密钥生效（所有旧登录 Cookie 会同时失效）
docker compose --env-file .env up -d --force-recreate ohp-api
```

#### 情况 B：曾在面板里自定义过管理密钥（数据库哈希已覆盖 `.env`）

当你在面板里自定义过密码时，单独改 `.env` 中的 `OHP_ADMIN_KEY` 不会覆盖它。可以通过环境变量 **`OHP_FORCE_ENV_ADMIN_KEY=true`** 应急回退至 `.env` 密钥恢复登录：

```bash
cd /opt/one-host-pilot

# 1. 查看或更新 .env 中你已知的 OHP_ADMIN_KEY，并开启应急回退开关
grep -q '^OHP_FORCE_ENV_ADMIN_KEY=' .env \
  && sed -i 's|^OHP_FORCE_ENV_ADMIN_KEY=.*|OHP_FORCE_ENV_ADMIN_KEY=true|' .env \
  || echo 'OHP_FORCE_ENV_ADMIN_KEY=true' >> .env

# 2. 重建 ohp-api，立即生效（此时忽略数据库密钥，改为校验 .env 中的 OHP_ADMIN_KEY）
docker compose --env-file .env up -d --force-recreate ohp-api
```

应急登录后：
1. 进入 **插件与设置 → 系统设置 → 安全与凭据**（`/plugins?tab=settings&section=security`），重新设置新的自定义管理密钥（或确认继续使用 `.env` 密钥）。
2. 如需恢复由数据库接管密钥，删除 `.env` 中的 `OHP_FORCE_ENV_ADMIN_KEY=true`（或改为 `false`）并再次执行 `docker compose --env-file .env up -d --force-recreate ohp-api`。

> 若外部配置过 MCP 客户端（Cursor / Claude Desktop / Claude Code CLI），重置密钥后记得同步更新其中的 `X-OHP-Admin-Key`。

---

### Q8：如何干净卸载主控端与被管机探针？ {#q8-uninstall}

- **适用场景**：下线某台被管节点，或需要停止 / 彻底清理主控端安装目录。
- **解决步骤**：

#### 1. 卸载被管机探针

在每台安装了探针的被管机上执行（不会影响机器上任何业务容器或服务）：

```bash
sudo systemctl disable --now ohp-probe.service ohp-docker-ro-proxy.service 2>/dev/null || true
sudo rm -f /etc/systemd/system/ohp-probe.service /etc/systemd/system/ohp-docker-ro-proxy.service
sudo systemctl daemon-reload
sudo rm -f /usr/local/bin/ohp-probe /usr/local/bin/ohp-docker-ro-proxy
sudo rm -rf /etc/ohp /run/ohp
sudo userdel ohp-probe 2>/dev/null || true
```

如需一并撤销主控机的 SSH 登录信任，编辑 `~/.ssh/authorized_keys`，删掉末尾注释为 `ohp-master` 的那一行公钥即可。

#### 2. 卸载主控端

```bash
cd /opt/one-host-pilot

# 方案 A：仅停止并删除容器（./data/ 与 .env 完整保留，日后可原地重启恢复）
docker compose --env-file .env down

# 方案 B：彻底清空容器与整个安装/数据目录（包含 ./data/{postgres,ssh,claude} 与 .env，操作不可逆！）
docker compose --env-file .env down
cd / && sudo rm -rf /opt/one-host-pilot
```

---

::: info 顺带一提：访问 `:19114/api/v1/hosts` 或 `:19114/api/v1/mcp` 返回 `404` 正常吗？
**完全正常。** `:19114` 是纯探针端口，只开放探针健康检查、上报与安装包下载 4 个端点，任何面板管理或 MCP 请求在 `:19114` 上都会直接返回 `404`。请通过面板端口（默认 `19113`）或已配好的 HTTPS 域名访问管理界面与 MCP。
:::
