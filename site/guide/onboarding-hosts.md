# 接入第一台服务器

预计耗时 **约 2 分钟**。被管机只需运行非 root 的只读探针 `ohp-probe`（单向出站上报给主控 `:19114`，无需开放任何额外监控端口），再写入主控 Ed25519 公钥即可解锁全部 SSH 运维与 Web 终端能力。

如果你在执行 `bootstrap.sh` 时已经顺手装好了本机只读探针，可直接按下面 4 步添加远端 Linux 服务器，或直接跳到 [面板日常运维](./host-operations.md)。

---

## 4 步接入一台服务器（推荐）

只要主控能通过 SSH 连上目标机，直接走面板一键安装最省事，一次把监控探针、SSH 运维和 Web 终端全部配齐：

### 第 1 步：点击「添加主机」填写主机与 SSH 地址

1. 打开 **服务器总览**，点击右上角 **添加主机**。
2. 填写基础信息后点击 **创建主机并生成接入命令**：
   - **主机名称 / 主机 ID**：如 `hk-edge-01`（ID 会自动生成如 `host-hk-edge-01`）
   - **主机 / SSH IP**：远端机填可达 IP 或域名（如 `198.51.100.20`）；接入**主控宿主机自身**时填 `host.docker.internal`
   - **主控上报地址**：远端机保留默认预填的 `http://<主控IP>:19114`（或 HTTPS 探针域名）；接入**主控宿主机自身**时请改为 `http://127.0.0.1:19114`

![添加主机弹窗](/images/guide/add-host.png)

### 第 2 步：在目标机写入主控 SSH 公钥

在弹窗「方式 2」点击 **复制公钥命令**（也可随时在 **插件与设置** 顶栏点击 **复制主控 SSH 公钥**，或在单机 **主机设置 → 主控 SSH 运维接入** 复制），登录目标服务器执行一次：

```bash
# 粘贴面板复制出的完整命令在目标服务器执行（示例）
mkdir -p /root/.ssh && chmod 700 /root/.ssh
grep -qxF "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI... ohp-master" /root/.ssh/authorized_keys 2>/dev/null \
  || printf '\n%s\n' "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI... ohp-master" >> /root/.ssh/authorized_keys
chmod 600 /root/.ssh/authorized_keys
```

### 第 3 步：测试 SSH 连接并一键远程安装探针

1. 点击弹窗底部 **前往「主机设置」测通 SSH 并一键远程安装**（或进入 **主机详情 → 主机设置 → 主控 SSH 运维接入**）。
2. 核对 SSH 主机、端口（默认 `22`）与登录用户（默认 `root`），勾选「已在目标主机添加主控 SSH 公钥」，先点 **保存配置**，再点 **测试 SSH 连通**。首次连通会自动记住目标机指纹以防劫持；若后续重装系统报错，见 [FAQ Q4](./faq.md#q4-ssh-fingerprint)。
3. 显示绿色「已连通」后，在下方 **一键通过 SSH 远程安装探针** 核对上报地址、按需勾选 **同时安装 Docker 只读代理**，点击 **通过 SSH 一键安装 / 重装探针** 并确认。面板会自动签发独立凭据并实时回显日志，约 **10–15 秒** 后主机亮绿灯上线。

### 第 4 步：上线后点击「一键服务发现」

主机亮绿灯后，进入左侧 **服务总览**（或单机 **部署项目** 页签），点击右上角 **发现并同步资产**，系统会自动扫描该机的 Docker、systemd、本机 Nginx 及已绑定的宝塔 / 1Panel 资产，并把反代域名关联到 **域名资产**。

---

## 特殊网络、权限与探针维护

::: details 接入 Docker 主控宿主机自身（必看：127.0.0.1:19114 与 UFW 放行）

在 Docker 部署下，`ohp-api` 不挂载宿主机 `/var/run/docker.sock`，主控宿主机自身同样通过探针 + SSH 纳管，填写时注意以下 3 点：

| 填写项 | 接入主控宿主机自身时 | 接入普通远端服务器时 |
| :--- | :--- | :--- |
| **SSH 主机 / IP** | `host.docker.internal` | `198.51.100.20`（可达 IP 或内网 IP） |
| **SSH 端口 / 用户** | `22`（或自定义端口）/ `root` | `22`（或自定义端口）/ `root` |
| **探针上报地址** | **`http://127.0.0.1:19114`** | `http://203.0.113.10:19114` 或 `https://probe.example.com` |
| **宝塔 / 1Panel 面板地址（可选）** | `http://host.docker.internal:<端口>` | `http(s)://198.51.100.20:<端口>` |

1. **上报地址务必改为 `http://127.0.0.1:19114`**：阿里云、腾讯云、AWS、Oracle Cloud 等云厂商通常不支持本机访问自身公网 EIP 回环（Hairpin NAT），继续填公网 IP 会导致宿主机探针连不上自己；走 `127.0.0.1:19114` 既稳定又不绕外部防火墙。
2. **宿主机开启了 UFW 时，放行 Docker 网桥访问宿主机 SSH 端口**：`docker-compose.yml` 与 `docker-compose.ghcr.yml` 已为 `ohp-api` 注入 `host.docker.internal:host-gateway`，但默认拒绝入站的 UFW 会拦住容器到宿主机 `22` 端口的 SSH 流量。在主控宿主机执行：

```bash
# 1. 查询 one-host-pilot_ohp-net 网桥子网（通常为 172.18.0.0/16 等）
SUBNET=$(docker network inspect one-host-pilot_ohp-net -f '{{(index .IPAM.Config 0).Subnet}}')
echo "ohp-net subnet: $SUBNET"

# 2. 仅允许该 Docker 网桥连接宿主机 SSH 端口（若改了 SSH 端口，请把 22 换成实际端口）
sudo ufw allow from "$SUBNET" to any port 22 proto tcp comment "OH Pilot container SSH to host"
sudo ufw reload
```

3. **确认 `sshd` 监听地址与面板白名单**：确保宿主机 `/etc/ssh/sshd_config` 未将 `ListenAddress` 写死成仅监听公网 IP（默认监听 `0.0.0.0` 即可）。若宿主机装有宝塔或 1Panel，绑定地址同样需填 `http(s)://host.docker.internal:<端口>`（容器里的 `127.0.0.1` 是容器自身），并将 `one-host-pilot_ohp-net` 网桥网关 IP 加入对应面板 API 白名单。

:::

::: details 暂不配置 SSH / 仅监控 / 位于 NAT 后？手动 CLI 安装探针

如果某台机器暂不开放 SSH，或位于家用宽带 / NAT 内网后主控无法主动连过去，可在 **添加主机** 后复制弹窗 **「方式 1（直接装探针）」** 中的完整命令，在目标机执行：

```bash
curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- \
  --server "http://203.0.113.10:19114" \
  --host-id "host-hk-edge-01" \
  --cred-id "cred_8f3a9c12e4b0" \
  --token "<一次性高熵令牌>"
```

> **提示**：注册签发的明文 `token` 只在弹窗展示一次，控制面仅存其 SHA-256 哈希。若误关弹窗未复制，无需删主机重来，直接进 **主机设置 → 探针凭据管理** 重新轮换签发，或改用 SSH 一键安装即可。

#### `install-probe.sh` 全部参数说明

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

#### 正常安装输出与 `/etc/ohp/probe.env` 示例

脚本会自动识别架构（`amd64` / `arm64`）、下载并做 SHA-256 校验、创建非 root 系统用户 `ohp-probe` 并启动 systemd 服务：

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

生成的 `/etc/ohp/probe.env`（权限固定 `0640 root:ohp-probe`，以下令牌已脱敏）：

```ini
OHP_SERVER=http://203.0.113.10:19114
OHP_HOST_ID=host-hk-edge-01
OHP_CRED_ID=cred_8f3a9c12e4b0
OHP_TOKEN=ohp_tok_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
OHP_INTERVAL=15s
```

:::

::: details NAT 内网机、Tailscale 与 WireGuard 组网示例

- **场景 A：被管机在家庭宽带 / 公司 NAT 内网后面（无公网 IP）**
  - 直接用「方式 1」手动 CLI 安装探针即可。探针只发起出站 HTTP/HTTPS 上报，只要内网机能连到主控 `19114`（或 `https://probe.example.com`），所有 CPU、内存、磁盘、Docker、systemd 监控都能正常上线。
  - 若还希望使用 Web SSH 与远程运维操作，推荐在主控和内网机之间部署 Tailscale 或 WireGuard。
- **场景 B：主控与所有服务器组成 Tailscale / WireGuard 虚拟内网（强烈推荐，零公网端口暴露）**
  假设主控的 Tailscale IP 是 `100.64.0.10`，香港节点是 `100.64.0.21`：
  1. 主控 `.env` 设置 `OHP_DEFAULT_PROBE_SERVER_URL=http://100.64.0.10:19114`（防火墙**无需**对公网开放 `19114`）。
  2. 面板「添加主机」时，香港节点的 **SSH 主机 / IP** 填 `100.64.0.21`，**主控上报地址** 填 `http://100.64.0.10:19114`。
  3. 走标准 SSH 公钥授权与一键远程安装即可。全部流量加密跑在隧道内，公网防火墙无需暴露 `19114` 或 `22`。

:::

::: details 非 root SSH 账号权限与 ohp-docker-ro-proxy 只读代理说明

#### 使用非 root SSH 账号（如 `ops`）的权限差异

- **无需免密 `sudo` 即可使用**：全部探针监控数据（由独立 `ohp-probe` 服务采集）、浏览器 **Web SSH** 交互终端（进去后可手工输 `sudo` 密码）、查看该用户本身可读的文件与目录。
- **需要 `root` 或免密 `sudo`（`NOPASSWD`）**：非 root 账号执行提权操作时，`ohp-api` 会自动在命令前加非交互 `sudo -n`。因此**一键远程安装探针、启停/编辑 systemd、重载 Nginx（`nginx -t && systemctl reload nginx`）、修改 UFW 规则、读写 root 拥有的 Docker Compose 文件或 `/root/.ssh/authorized_keys`** 均需免密 `sudo`。

可在目标机创建 `/etc/sudoers.d/ohp-ops`（执行 `sudo visudo -f /etc/sudoers.d/ohp-ops` 校验语法）：

```text
# 按需赋予 ops 用户免密执行运维命令的权限（如只做 Docker/Nginx 运维，可进一步收窄命令白名单）
ops ALL=(ALL) NOPASSWD: ALL
```

并确保主控 SSH 公钥写入 `/home/ops/.ssh/authorized_keys`（属主 `ops:ops`，目录 `0700`，文件 `0600`）。

#### `ohp-docker-ro-proxy` 只读代理说明

把监控进程直接加进 `docker` 用户组等同于授予宿主机 `root` 权限。为最小化被管机权限：
- `ohp-probe` **永远不会被加入 `docker` 用户组**。
- 目标机装有 Docker 时，安装脚本会自动启用 `ohp-docker-ro-proxy.service`，监听本机 Unix Socket `/run/ohp/docker-ro.sock`。
- 该代理**只放行 `GET` 类只读请求**（列出容器、状态、元信息与资源统计），直接拒绝所有 `POST` / `PUT` / `DELETE` 创建容器、exec 或挂载宿主机的请求。

:::

::: details 探针升级、凭据轮换、运行状态检查与干净卸载

#### 1. 无损升级探针或切换上报地址

主控升级后，在已有节点执行 `--upgrade-only` 会自动保留 `/etc/ohp/probe.env` 原有凭据，仅替换二进制并重启（也可在面板 **插件与设置 → 系统设置 → 版本与系统** 批量升级）：

```bash
curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- --upgrade-only
```

需要从明文 IP 迁移到 HTTPS 探针域名时，顺手加上 `--server`：

```bash
curl -fsSL "https://probe.example.com/install/probe.sh" | sudo bash -s -- \
  --upgrade-only \
  --server "https://probe.example.com"
```

#### 2. 探针凭据轮换与吊销

若怀疑 `/etc/ohp/probe.env` 泄露，进入 **主机设置 → 探针凭据管理**，点击 **轮换凭据**（默认勾选「轮换后吊销旧凭据」）签发新凭据并重装探针，也可单独点击旧凭据旁的 **吊销** 使其立即失效。

#### 3. 检查探针运行状态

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

#### 4. 干净卸载被管机探针

下线节点时可停用并清理探针服务、二进制与 `/etc/ohp` 目录，再到 **主机设置** 删除该主机记录；完整卸载步骤见 [常见问题（FAQ）Q8](./faq.md#q8-uninstall)。

:::

---

## 下一步

- 节点上线后，进入 [面板日常运维](./host-operations.md) 上手 Docker Compose 安全编辑与回滚、Web SSH、站点与防火墙管理。
- 想梳理跨机服务拓扑或接入多云 DNS 账号？前往 [配置域名 DNS 与服务监测](./services-and-domains.md)。
