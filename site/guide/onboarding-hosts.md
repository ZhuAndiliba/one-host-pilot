# 接入宿主机与远端节点

在 Docker 容器部署下，`ohp-api` 不挂载宿主机 `/var/run/docker.sock`，也不会在容器内越权操作宿主机。因此，**主控宿主机自身**与**任何远端 Linux 服务器**采用同一套简单透明的接入流程：

1. **只读监控通道**：被管机运行非 root 的 `ohp-probe`（如果装有 Docker 会附带只读代理 `ohp-docker-ro-proxy`），单向出站上报给主控 `:19114`，**被管机不用开放任何额外监控端口**。
2. **主动运维与 Web SSH 通道**：被管机把主控专属 Ed25519 公钥写入 `authorized_keys`，由 `ohp-api` 通过 SSH 执行远程运维操作和打开浏览器终端。

::: tip 首次登录可直接走 4 步初始化引导（`/onboarding`）
全新部署首次登录后，面板会自动进入 **首次初始化引导页（`/onboarding`）**，在一套向导内完成探针上报地址确认、可选自定义管理密钥、接入第一台主机（支持一键接入当前宿主机探针与 SSH 连通测试），以及按需配置 DNS 云商账号与 AI 模型密钥；之后可随时在 **插件与设置 → 系统设置 → 常规与外观** 中重新打开向导（详见 [快速开始](./quick-start.md)）。日常新增更多主机时按以下流程操作即可。
:::

---

## 最省心流程：面板「添加主机 → 一键远程安装」（推荐）

只要主控能通过 SSH 连上目标服务器，直接走面板一键安装最省事——一次把探针、SSH 运维和 Web SSH 全配齐：

### 第 1 步：在面板登记主机

1. 打开 **服务器总览**，点击右上角 **添加主机**。
2. 填写基础信息：
   - **主机名称**：例如 `hk-edge-01` 或 `主控宿主机`
   - **主机 ID**：唯一标识，例如 `host-hk-edge-01`（输入名称时会自动生成，也可手动调整）
   - **主机 / SSH IP**：远端机填可达 IP 或域名（如 `198.51.100.20`）；**如果接入的是主控宿主机自身，这里填 `host.docker.internal`**
   - **地域标签 / 角色备注**（可选）：方便在首页筛选
   - **主控上报地址**：远端机保留默认预填的 `http://<主控IP>:19114`（或 `https://probe.example.com`）；**接入主控宿主机自身时请改为 `http://127.0.0.1:19114`**（详见下方专题）
3. 点击 **创建主机并生成接入命令**。

### 第 2 步：在目标机添加主控 SSH 公钥

在弹窗的「方式 2」里点击 **复制公钥命令**，或者随时在 **插件与设置** 顶栏点击 **`复制主控 SSH 公钥`**（任意主机的 **主机设置 → 主控 SSH 运维接入** 里也能复制），登录目标机执行一次：

```bash
# 粘贴面板复制出的完整命令在目标服务器执行（示例）
mkdir -p /root/.ssh && chmod 700 /root/.ssh
grep -qxF "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI... ohp-master" /root/.ssh/authorized_keys 2>/dev/null \
  || printf '\n%s\n' "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI... ohp-master" >> /root/.ssh/authorized_keys
chmod 600 /root/.ssh/authorized_keys
```

### 第 3 步：测试 SSH 并一键远程安装探针

1. 在弹窗底部点击 **前往「主机设置」测通 SSH 并一键远程安装**（或进入该主机的 **主机详情 → 主机设置**）。
2. 在 **主控 SSH 运维接入** 核对 SSH 主机、端口（默认 `22`）与登录用户（默认 `root`），勾选「已在目标主机添加主控 SSH 公钥」，先点 **保存配置**，再点 **测试 SSH 连通**。
   - 首次连通时，`ohp-api` 会以 **TOFU（首次信任）** 方式把目标机指纹记入主控 `known_hosts`；之后如果指纹突变会自动拒绝连接以防中间人攻击。
3. 测试显示绿色的「已连通」后，直接在下方 **一键通过 SSH 远程安装探针** 核对：
   - **主控上报地址**（远端机用公网/内网主控地址，主控宿主机自身务必改为 `http://127.0.0.1:19114`）
   - 勾选 **同时安装 Docker 只读代理**（如果目标机跑了 Docker）
4. 点击 **通过 SSH 一键安装 / 重装探针** 并确认。面板会自动签发独立凭据、推送安装脚本并实时回显安装日志，约 **10–15 秒**后主机亮绿灯上线。

---

## 备选流程：手动 CLI 安装探针（暂不配 SSH / 仅监控 / 位于 NAT 后）

如果某台机器暂时不想给主控开 SSH，或者机器位于家用宽带 / NAT 内网后面、主控无法主动 SSH 连过去，可以直接用手动命令行装探针：

1. 在 **服务器总览 → 添加主机** 创建主机后，复制弹窗 **「方式 1（直接装探针）」** 里的完整命令。
2. 到目标服务器执行：

```bash
curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- \
  --server "http://203.0.113.10:19114" \
  --host-id "host-hk-edge-01" \
  --cred-id "cred_8f3a9c12e4b0" \
  --token "<一次性高熵令牌>"
```

::: info 凭据只展示一次
注册时签发的明文 `token` 只会在当前弹窗显示一次，控制面只存它的 SHA-256 哈希。如果关掉了弹窗还没来得及复制，无需删主机重来，直接进该主机的 **主机设置 → 探针凭据管理** 重新轮换签发，或者改用上面的 SSH 一键安装即可。
:::

### 正常安装时的终端输出示例

脚本会自动识别 CPU 架构（`amd64` / `arm64`）、直接从主控下载二进制并做 SHA-256 校验、创建非 root 系统用户 `ohp-probe` 并启动 systemd 服务：

```text
[ohp-install] Detected architecture: amd64 (x86_64)
[ohp-install] Downloading checksum manifest from http://203.0.113.10:19114/install/bin/sha256sums.txt ...
[ohp-install] Downloading ohp-probe-linux-amd64 ...
[ohp-install] SHA-256 verified for ohp-probe-linux-amd64
[ohp-install] Created dedicated non-root system user: ohp-probe
[ohp-install] Wrote /etc/ohp/probe.env (0640 root:ohp-probe)
[ohp-install] Downloading ohp-docker-ro-proxy-linux-amd64 ...
[ohp-install] SHA-256 verified for ohp-docker-ro-proxy-linux-amd64
[ohp-install] Installed read-only Docker Unix socket proxy unit (/etc/systemd/system/ohp-docker-ro-proxy.service)
[ohp-install] Installed hardened probe unit (/etc/systemd/system/ohp-probe.service)
[ohp-install] Applying best-effort read-only ACLs for UFW / Nginx / SSH public keys ...

========================================================================
 One-Host Pilot (OH Pilot) Probe 安装完成 / Installation Complete
========================================================================
  Host ID          : host-hk-edge-01
  Credential ID    : cred_8f3a9c12e4b0
  Control Plane    : http://203.0.113.10:19114
  Binary Version   : ohp-probe 0.2.0
  Architecture     : linux/amd64
  Report Interval  : 15s
  ohp-probe        : active (User=ohp-probe, Read-Only, 0 listening ports)
  docker-ro-proxy  : active (GET-only Unix socket, no TCP/UDP ports)

Security Summary / 安全基线:
  - Outbound-only HTTPS/HTTP POST (不监听任何 TCP/UDP 端口)
  - Non-root user `ohp-probe` with NoNewPrivileges=true, ProtectSystem=strict, ReadOnlyPaths=/
  - Token written strictly to /etc/ohp/probe.env (0640 root:ohp-probe), never printed.

Useful Commands / 常用命令:
  systemctl status ohp-probe --no-pager
  journalctl -u ohp-probe -n 30 -f
========================================================================
```

安装完成后生成的 `/etc/ohp/probe.env`（权限固定为 `0640 root:ohp-probe`）格式如下（以下令牌已脱敏）：

```ini
OHP_SERVER=http://203.0.113.10:19114
OHP_HOST_ID=host-hk-edge-01
OHP_CRED_ID=cred_8f3a9c12e4b0
OHP_TOKEN=ohp_tok_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
OHP_INTERVAL=15s
```

### `install-probe.sh` 全部参数说明

| 参数 | 适用场景 | 说明 |
| :--- | :--- | :--- |
| `--server <URL>` | 首次安装 / 更换主控地址 | 控制面纯探针地址，如 `http://203.0.113.10:19114` 或 `https://probe.example.com` |
| `--host-id <ID>` | 首次安装必填 | 在面板注册的主机 ID |
| `--cred-id <CRED_ID>` | 首次安装必填 | 主机探针凭据 ID |
| `--token <TOKEN>` | 首次安装必填 | 主机探针 Bearer 令牌（安装过程绝不会打印到终端或日志） |
| `--upgrade-only` | 已有节点升级 | 自动读取并保留 `/etc/ohp/probe.env` 原有凭据，仅更新二进制与 systemd 配置 |
| `--interval <DUR>` | 可选 | 上报周期，默认 `15s` |
| `--no-docker-ro` | 可选 | 即使目标机安装了 Docker，也跳过安装 `ohp-docker-ro-proxy` |
| `--insecure` | 可选 | 主控使用自签名 HTTPS 证书时为 `curl` 透传 `-k` |

---

## 特别注意：接入 Docker 宿主机自身

把运行 OH Pilot 的**主控宿主机本身**也纳管进来，只需要记住下面 3 个要点：

| 填写项 | 接入主控宿主机自身时 | 接入普通远端服务器时 |
| :--- | :--- | :--- |
| **SSH 主机 / IP** | `host.docker.internal` | `198.51.100.20`（可达 IP 或内网 IP） |
| **SSH 端口 / 用户** | `22`（或自定义端口）/ `root` | `22`（或自定义端口）/ `root` |
| **探针上报地址** | **`http://127.0.0.1:19114`** | `http://203.0.113.10:19114` 或 `https://probe.example.com` |
| **宝塔 / 1Panel 面板地址（可选）** | `http://host.docker.internal:<端口>` | `http(s)://198.51.100.20:<端口>` |

### 1. 探针上报地址务必改成 `http://127.0.0.1:19114`

::: warning 别让宿主机绕公网 IP 上报给自己
面板默认会自动预填你设定的公网 `OHP_DEFAULT_PROBE_SERVER_URL`（如 `http://203.0.113.10:19114`）。接入**主控宿主机自身**时，请务必手动把上报地址改成 **`http://127.0.0.1:19114`**！许多云服务器（阿里云、腾讯云、AWS、Oracle Cloud 等）不支持本机访问自己的公网 EIP 回环（Hairpin NAT），继续填公网 IP 会导致宿主机探针一直连不上自己；走 `127.0.0.1:19114` 既稳定又不经外部防火墙。
:::

### 2. 开启了 UFW 时，放行 Docker 网桥访问宿主机 SSH 端口

`docker-compose.yml` 与 `docker-compose.ghcr.yml` 已经为 `ohp-api` 注入了 `host.docker.internal:host-gateway`，让容器能找到宿主机网关。但如果宿主机开了 UFW（默认拒绝入站），容器发往宿主机 `22` 端口的 SSH 流量会被防火墙挡住。

在主控宿主机上执行下面两行命令，精确只放行 OH Pilot 所属 Docker 网桥：

```bash
# 1. 查询 one-host-pilot_ohp-net 网桥子网（通常为 172.18.0.0/16 等）
SUBNET=$(docker network inspect one-host-pilot_ohp-net -f '{{(index .IPAM.Config 0).Subnet}}')
echo "ohp-net subnet: $SUBNET"

# 2. 仅允许该 Docker 网桥连接宿主机 SSH 端口（若改了 SSH 端口，请把 22 换成实际端口）
sudo ufw allow from "$SUBNET" to any port 22 proto tcp comment "OH Pilot container SSH to host"
sudo ufw reload
```

> 同时确保宿主机 `/etc/ssh/sshd_config` 没有把 `ListenAddress` 写死成只监听公网 IP（默认监听全部网卡 `0.0.0.0` 即可）。如果宿主机还装了宝塔或 1Panel 面板，绑定时面板地址同样要填 `http(s)://host.docker.internal:<端口>`（不能填 `127.0.0.1`，容器里的 `127.0.0.1` 是容器自己），并将 `one-host-pilot_ohp-net` 网桥网关 IP 加入对应面板的 API IP 白名单。

---

## NAT 内网机、Tailscale 与 WireGuard 接入示例

- **场景 A：被管机在家庭宽带 / 公司 NAT 内网后面（没有公网 IP）**
  - 直接用「方式 1」手动安装探针即可。探针只发起出站 HTTP/HTTPS 上报，只要内网机能访问到主控的 `19114`（或 `https://probe.example.com`），所有 CPU/内存/磁盘/Docker/systemd 监控都能正常上线。
  - 如果还需要用 Web SSH 或远程操作，推荐给主控和内网机装上 Tailscale 或 WireGuard。
- **场景 B：主控与所有服务器组成 Tailscale / WireGuard 虚拟内网（强烈推荐，零公网端口暴露）**
  假设主控的 Tailscale IP 是 `100.64.0.10`，香港节点的 Tailscale IP 是 `100.64.0.21`：
  1. 主控 `.env` 设置 `OHP_DEFAULT_PROBE_SERVER_URL=http://100.64.0.10:19114`（防火墙里**不需要**对公网开放 `19114`）。
  2. 面板「添加主机」时，香港节点的 **SSH 主机 / IP** 填 `100.64.0.21`，**主控上报地址** 填 `http://100.64.0.10:19114`。
  3. 走标准 SSH 公钥授权 + 一键远程安装即可。整套流量全部加密跑在 WireGuard/Tailscale 隧道内，两台机器的公网防火墙都不需要暴露 `19114` 或 `22`。

---

## 使用非 root SSH 账号时的权限说明

如果你出于安全规范不想开启 `PermitRootLogin`，可以用普通用户（例如 `ops`）作为主控 SSH 登录账号。需要了解两类功能的权限差别：

- **无需免密 `sudo` 即可正常使用**：
  - 全部探针监控数据（由独立的 `ohp-probe` systemd 服务采集，不走 SSH）
  - 浏览器 **Web SSH** 交互终端（登录进去后你可以像本地终端一样手工输入 `sudo` 密码）
  - 查看该用户本身有读取权限的文件与目录
- **需要 `root` 或配置免密 `sudo`（`NOPASSWD`）**：
  - 当 SSH 登录用户不是 `root` 时，`ohp-api` 在执行提权操作时会自动在命令前加上非交互的 `sudo -n`。
  - 因此，**一键远程安装探针、重启/编辑 systemd 单元、重载 Nginx（`nginx -t && systemctl reload nginx`）、修改 UFW 规则、读写 root 拥有的 Docker Compose 文件或 `/root/.ssh/authorized_keys`** 都需要免密 `sudo`。

如果希望用普通用户 `ops` 完成日常运维，可在目标机创建 `/etc/sudoers.d/ohp-ops`（执行 `sudo visudo -f /etc/sudoers.d/ohp-ops` 验证语法）：

```text
# 按需赋予 ops 用户免密执行运维命令的权限（如只做 Docker/Nginx 运维，可进一步收窄命令白名单）
ops ALL=(ALL) NOPASSWD: ALL
```

并确保把主控 SSH 公钥写入的是 `/home/ops/.ssh/authorized_keys`（属主为 `ops:ops`，目录 `0700`，文件 `0600`）。

---

## 上线后必做一步：一键服务发现

主机接入并亮绿灯（通常 15 秒内）后，建议立刻执行一次自动发现，把这台机器上现有的业务自动整理进面板：

1. 进入左侧 **服务总览**（或进入该主机的 **主机详情 → 部署项目** 页签）。
2. 点击右上角 **`发现并同步资产`**。
3. OH Pilot 会自动扫描该主机正在运行的 **Docker Compose 项目、工作池容器、systemd 服务、本机 Nginx 反向代理站点与宝塔项目**（启用 `bt-panel` 并绑定后），并把已配置的反代域名关联到 **域名资产**，无需手工一条条录入；如该机还运行着 **1Panel**，在启用 `one-panel` 插件并绑定连接后，可在单机 **1Panel** 与统一 **站点** 页签拉取管理应用、OpenResty 站点、防火墙、计划任务和数据库。

---

## `ohp-docker-ro-proxy` 只读代理说明

把监控进程直接加进 `docker` 用户组，实际上等同于给了它宿主机 `root` 权限。为了最小化探针权限：

- `ohp-probe` **永远不会被加入 `docker` 用户组**。
- 当目标机装有 Docker 时，安装脚本会自动启用 `ohp-docker-ro-proxy.service`，监听本机 Unix Socket `/run/ohp/docker-ro.sock`。
- 这个轻量代理只放行 `GET` 类只读请求（列出容器、状态、元信息与资源统计），直接拒绝所有 `POST` / `PUT` / `DELETE` 创建容器、exec 或挂载宿主机的请求。

---

## 探针升级、凭据轮换、状态检查与卸载

### 1. 无损升级探针或切换上报地址

主控升级后，在已有节点上执行 `--upgrade-only`，会自动读取并保留 `/etc/ohp/probe.env` 里的原凭据，仅替换二进制并重启服务：

```bash
curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- --upgrade-only
```

如果要把上报地址从明文 IP 迁移到 HTTPS 域名，顺手加上 `--server` 即可：

```bash
curl -fsSL "https://probe.example.com/install/probe.sh" | sudo bash -s -- \
  --upgrade-only \
  --server "https://probe.example.com"
```

### 2. 探针凭据轮换与吊销

如果怀疑某台机器的 `/etc/ohp/probe.env` 泄露：

1. 进入该主机的 **主机设置 → 探针凭据管理**。
2. 点击 **轮换凭据**（默认勾选「轮换后吊销旧凭据」），系统会签发新的 `credId` / `token`。
3. 重新在目标机执行新命令（或直接点 **通过 SSH 一键安装 / 重装探针** 自动覆盖），也可单独点击某条旧凭据旁的 **吊销** 立即使其失效。

### 3. 检查探针运行状态

```bash
# 查看探针状态（应为 active (running)）
sudo systemctl status ohp-probe.service --no-pager

# 查看最近上报日志
sudo journalctl -u ohp-probe.service -n 30 --no-pager

# 如装有 Docker，确认只读代理正常运行
sudo systemctl status ohp-docker-ro-proxy.service --no-pager

# 确认探针不监听任何 TCP/UDP 端口
sudo ss -tulnp | grep ohp-probe || echo "确认零监听端口"
```

### 4. 干净卸载被管机探针

如果某台服务器不再需要纳管，在目标机执行以下命令即可彻底清理探针、只读代理、配置与专用系统用户：

```bash
# 1. 停止并禁用 systemd 服务
sudo systemctl disable --now ohp-probe.service ohp-docker-ro-proxy.service 2>/dev/null || true

# 2. 删除服务单元、二进制文件、配置与运行时目录
sudo rm -f /etc/systemd/system/ohp-probe.service /etc/systemd/system/ohp-docker-ro-proxy.service
sudo systemctl daemon-reload
sudo rm -f /usr/local/bin/ohp-probe /usr/local/bin/ohp-docker-ro-proxy
sudo rm -rf /etc/ohp /run/ohp

# 3. 删除专用系统用户（可选）
sudo userdel ohp-probe 2>/dev/null || true
```

清理完成后，再到 OH Pilot 面板的 **主机设置** 中删除该主机记录；如果也不再需要主控 SSH 接入，可以顺手从目标机 `~/.ssh/authorized_keys` 里删掉备注为 `ohp-master` 的那一行公钥。

---

## 下一步

- 节点上线后，查看 [单机日常运维与插件](./host-operations.md) 了解 Docker Compose 在线编辑与回滚、Web SSH、UFW、宝塔与 1Panel 桥接。
- 想梳理跨机服务拓扑或接入 Cloudflare / 阿里云 / 腾讯云 / DNSPod 多账号 DNS？前往 [服务拓扑与域名资产](./services-and-domains.md)。
