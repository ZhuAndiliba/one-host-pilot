# 接入宿主机与远端节点

在容器化控制面下，`ohp-api` 默认启用 `OHP_LOCAL_HOST_ID=none`，不挂载宿主机 `/var/run/docker.sock`、也不做容器内越权执行。因此，**Docker 宿主机自身**与**任何远端 Linux 服务器**采用完全一致的标准接入链路：

1. **只读上报通道**：被管机运行非 root `ohp-probe`（+ 可选只读 `ohp-docker-ro-proxy`），单向出站上报至主控 `:19114`。
2. **受控写与终端通道**：被管机信任主控专属 Ed25519 公钥，由 `ohp-api` 通过 SSH 执行受控操作与 Web SSH。

---

## 第一步：在面板中注册节点

1. 打开 **服务器总览**，点击右上角 **新增服务器**。
2. 填写：
   - **显示名称**：如 `hk-edge-01` 或 `master-host`
   - **节点 ID**：唯一标识，如 `host-hk-edge-01`
   - **区域 / 服务商 / 角色**（可选）：便于首页筛选与归类
3. 提交后，面板会生成该主机专属的**一次性探针凭据**（`credId` 与高熵 `token`，控制面仅保存 SHA-256 哈希，刷新页面后无法再次查看明文）以及完整的一键安装命令。

---

## 第二步：配置主控 SSH 免密授权

无论接入宿主机还是远端机器，先将主控专属公钥写入目标机的 `/root/.ssh/authorized_keys`（或你规划的具备运维权限的 SSH 账号）。

### 获取主控公钥一键写入命令

进入 **插件与设置** 顶部的「微内核状态」卡片，或任意主机的 **主机设置 → 主控 SSH 接入**，点击 **复制公钥授权命令**，在目标服务器上执行即可：

```bash
# 示例：将面板中复制的完整命令粘贴到目标服务器执行
mkdir -p /root/.ssh && chmod 700 /root/.ssh
grep -qxF "ssh-ed25519 AAAA... ohp-master" /root/.ssh/authorized_keys 2>/dev/null \
  || printf '\n%s\n' "ssh-ed25519 AAAA... ohp-master" >> /root/.ssh/authorized_keys
chmod 600 /root/.ssh/authorized_keys
```

### 在「主机设置」中填写 SSH 参数并测试连通

打开新注册主机的 **主机详情 → 主机设置 → 主控 SSH 接入**，根据节点类型填写：

| 节点类型 | SSH 主机 | 端口 | 用户名 | 探针上报地址示例 |
| :--- | :--- | :--- | :--- | :--- |
| **Docker 宿主机自身** | `host.docker.internal` | `22` | `root` | `http://127.0.0.1:19114` |
| **远端 Linux 服务器** | `198.51.100.20`（可达 IP） | `22`（或自定义端口） | `root` | `http://203.0.113.10:19114` 或 `https://probe.example.com` |

::: tip 接入 Docker 宿主机自身的两个要点
1. `docker-compose.ghcr.yml` 与源码版 `docker-compose.yml` 均已为 `ohp-api` 预置 `extra_hosts: ["host.docker.internal:host-gateway"]`，容器内可直接通过 `host.docker.internal` 访问宿主机 `sshd`。
2. 若宿主机同时运行宝塔面板，绑定宝塔面板地址时同样需填写 `http://host.docker.internal:8888`，切勿填写 `127.0.0.1`（容器内 `127.0.0.1` 指向 `ohp-api` 容器自身）。
:::

点击 **保存并测试 SSH 连通**。首次连通时，`ohp-api` 会以 **TOFU（首次信任）** 方式将目标机指纹写入 `/etc/ohp/ssh/known_hosts`；后续连接若检测到主机指纹突变将直接拒绝连接以防中间人攻击。

---

## 第三步：安装只读探针 `ohp-probe`

### 方式 A：面板一键远程安装（推荐）

当目标机的 SSH 连通测试通过后，在 **主机设置 → 远程安装只读探针** 中确认上报地址与是否启用只读 Docker 代理，直接点击 **一键远程安装**：控制面会自动下发凭据并完成探针与 systemd 服务部署。

### 方式 B：在目标机手动执行安装脚本

在目标服务器（含 Docker 宿主机）直接执行面板生成的命令：

```bash
curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- \
  --server "http://203.0.113.10:19114" \
  --host-id "host-hk-edge-01" \
  --cred-id "cred_xxxxxxxx" \
  --token "<一次性高熵令牌>"
```

安装脚本会自动识别目标机架构（`linux/amd64` 或 `linux/arm64`），从主控 `/install/bin/` 下载二进制文件并强制核验 `sha256sums.txt`，创建独立系统用户 `ohp-probe`，生成权限 `0600` 的 `/etc/ohp/probe.env`，并启用 hardened systemd 单元。

### `install-probe.sh` 全部参数说明

| 参数 | 适用场景 | 说明 |
| :--- | :--- | :--- |
| `--server <URL>` | 首次安装 / 改址升级 | 控制面纯探针地址，如 `http://203.0.113.10:19114` 或 `https://probe.example.com` |
| `--host-id <ID>` | 首次安装必填 | 在面板注册的主机 ID |
| `--cred-id <CRED_ID>` | 首次安装必填 | 主机探针凭据 ID |
| `--token <TOKEN>` | 首次安装必填 | 主机探针 Bearer 令牌（脚本绝不打印或写入日志） |
| `--upgrade-only` | 已有节点升级 | 从 `/etc/ohp/probe.env` 安全读取并保留既有凭据，仅更新二进制与服务单元 |
| `--interval <DUR>` | 可选 | 上报周期，默认 `15s` |
| `--no-docker-ro` | 可选 | 即使目标机安装了 Docker，也跳过安装 `ohp-docker-ro-proxy` |
| `--insecure` | 可选 | 为自签名 HTTPS 证书透传 `curl -k` |

---

## `ohp-docker-ro-proxy` 只读 Docker 代理原理

将采集进程直接加入 `docker` 用户组等同于授予目标机 `root` 权限。为坚守最小权限原则，OH Pilot 专门设计了轻量只读代理 **`ohp-docker-ro-proxy`**：

- `ohp-probe` **永远不被加入 `docker` 用户组**。
- 当目标机存在 Docker 时，安装脚本会自动启用 `ohp-docker-ro-proxy.service`，监听受限 Unix Socket `/run/ohp/docker-ro.sock`。
- 该代理仅允许 `GET` 类只读 API（容器列表、状态、基础元信息与资源统计），严格拒绝任何 `POST` / `PUT` / `DELETE` 容器创建、启动、exec 或宿主机挂载请求。

---

## 探针无损升级与凭据轮换

### 无损升级探针二进制

控制面升级后，在已接入的宿主机或远端节点上只需运行 `--upgrade-only`，即可保留 `/etc/ohp/probe.env` 中原有凭据并完成二进制更新与重启：

```bash
curl -fsSL "http://203.0.113.10:19114/install/probe.sh" | sudo bash -s -- --upgrade-only
```

若同时需要迁移探针上报地址（例如从明文 IP 切换为 HTTPS 域名），只需追加 `--server`：

```bash
curl -fsSL "https://probe.example.com/install/probe.sh" | sudo bash -s -- \
  --upgrade-only \
  --server "https://probe.example.com"
```

### 探针凭据轮换与吊销

若怀疑某台节点的 `/etc/ohp/probe.env` 泄露：

1. 进入该主机的 **主机设置 → 探针凭据管理**。
2. 点击 **轮换凭据**（默认勾选「轮换后吊销旧凭据」），系统会签发新 `credId` / `token` 并生成更新命令。
3. 在目标机重新执行安装命令覆盖凭据，或单独点击某条旧凭据右侧的 **吊销** 按钮立即使其失效。

### 目标机探针状态核验

```bash
# 查看探针服务状态（应为 active (running)）
sudo systemctl status ohp-probe.service --no-pager

# 若安装了 Docker，查看只读代理状态
sudo systemctl status ohp-docker-ro-proxy.service --no-pager

# 确认零监听端口（应无任何 ohp-probe 监听套接字）
sudo ss -tulnp | grep ohp-probe || echo "确认零监听端口"
```
