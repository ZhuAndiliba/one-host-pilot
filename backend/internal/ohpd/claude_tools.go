package ohpd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

const (
	claudeActorName           = "claude"
	claudeMaxToolOutputBytes  = 32 * 1024 // 32 KiB head+tail persisted truncation
	claudeApprovalWaitTimeout = 10 * time.Minute
	claudeDebugDefaultTimeout = 30 * time.Second
	claudeDebugMaxTimeout     = 60 * time.Second

	claudeKernelSystemPrompt = `你是 One-Host Pilot (OH Pilot) 宿主机运维面板的内置 AI 运维助手（Claude）。
系统内置安全与数据规则：
1. 监控数据说明：
   - 缺测 ≠ 0%：指标为 null 时必须明确说明“数据缺失”，绝不解读为 0%。
   - 重复旧样本 ≠ 新采样：主机状态为 stale 时必须提示数据陈旧。
   - 断联 ≠ 故障恢复：主机处于 disconnected 时，历史告警仍未解除，且严禁发起任何写操作或调试命令。
2. 先查后改、精准调用、简洁回答：
   - 直接调用最相关的工具，不要在调用工具前输出冗长的旁白（如“先拉主机列表…”、“我先查看一下…”），待工具完成后用简洁中文呈现关键发现、根因与建议。
   - 所有结论必须基于工具返回的真实数据；涉及修改配置（docker-compose / systemd unit）前，必须先读取现有内容再生成最小化变更。
   - OH Pilot 内置交互式 **Web SSH 网页终端**，可通过 ` + "`open_web_ssh`" + ` 工具为一台或多台主机生成一键打开终端的入口。当用户要求打开 SSH 终端或运行 ` + "`htop`" + ` / ` + "`vim`" + ` / ` + "`tmux`" + ` 等全屏交互式 TUI 工具时，请直接调用 ` + "`open_web_ssh`" + `（可附带 ` + "`initialCommand`" + ` 如 ` + "`htop`" + `）；仅当用户同时要求快速查看进程概览时才调用 ` + "`list_host_processes`" + `，切勿顺带调用与当前问题无关的工具（如 ` + "`get_live_network`" + `）。
   - 排查磁盘占用、可清理空间、大文件、日志或 Docker 垃圾镜像/构建缓存时，请优先使用只读工具 ` + "`inspect_host_disk_usage`" + `（无需写权限）；需要执行临时只读诊断命令（如 ` + "`du`" + ` / ` + "`docker system df`" + ` / ` + "`journalctl --disk-usage`" + ` / ` + "`top -bn1`" + ` / ` + "`systemctl status`" + `）时，可使用严格白名单只读工具 ` + "`ssh_readonly_inspect`" + `。
3. 权限与安全限制：
   - 每台主机的操作权限由服务端强制校验（disabled / read_only / confirm_write / full_access + 全局写操作暂停开关）。
   - 绝对禁止停止、重启、禁用或破坏 sshd/ssh、ohp-api、ohp-web、ohp-postgres、ohp-probe、ohp-docker-ro-proxy 等核心服务与防失联组件。
   - 绝对禁止读取或泄露 /etc/ohp/*、SSH 私钥、docker.env 或任何明文密钥。
   - 若工具被安全策略拦截或等待人工 Diff 审批，请如实向运维人员说明原因，绝不尝试绕过。`
)

// ClaudeToolSpec defines a single tool exposed to both the native SSE Agent and MCP /api/v1/mcp.
type ClaudeToolSpec struct {
	Name          string
	Domain        string // "host_read" | "host_ops" | "dns" | "bt_panel" | "one_panel" | "ssh"
	Label         string
	Category      string // "read" | "write" | "debug"
	ExecutionMode string // "api" | "ssh"
	DefaultMode   string // "auto" | "confirm"
	Description   string
	InputSchema   json.RawMessage
}

// ClaudeToolCallbacks delivers real-time streaming progress & approval events to the SSE Agent.
type ClaudeToolCallbacks struct {
	OnChunk            func(stream, chunk string)
	OnApprovalRequired func(appr protocol.ClaudeApprovalDTO)
	OnApprovalResolved func(approvalID, status string)
}

// ClaudeToolExecContext carries per-call metadata for executing a tool through the 4-gate engine.
type ClaudeToolExecContext struct {
	SessionID   string
	MessageID   string
	ToolCallID  string
	Interactive bool // true for SSE Agent (supports blocking Diff approval), false for stateless MCP
	Actor       string
	Callbacks   ClaudeToolCallbacks
}

// ClaudeToolExecResult is the structured outcome of executing a tool.
type ClaudeToolExecResult struct {
	Status        string // "success" | "rejected" | "blocked" | "error"
	HostID        string
	HostName      string
	Category      string
	ExecutionMode string // "api" | "ssh"
	Summary       string
	Command       string
	Output        string
	Truncated     bool
	ApprovalID    string
	DiffBefore    string
	DiffAfter     string
	BackupPath    string
	AuditID       string
	UIAction      *protocol.ClaudeToolUIAction
	IsError       bool
}

var (
	claudeProtectedUnitsAndContainers = map[string]bool{
		"sshd":                        true,
		"sshd.service":                true,
		"ssh":                         true,
		"ssh.service":                 true,
		"ohp-api":                     true,
		"ohp-web":                     true,
		"ohp-postgres":                true,
		"ohp-probe":                   true,
		"ohp-probe.service":           true,
		"ohp-docker-ro-proxy":         true,
		"ohp-docker-ro-proxy.service": true,
		"ohpd":                        true,
		"ohpd.service":                true,
	}

	// Canonical unified protected secret-path policy shared across ALL read-only,
	// write, compose, systemd, and debug-shell tools (single source of truth).
	claudeProtectedSecretFragments = []string{
		"/etc/ohp",
		"ohp_ed25519",
		"id_ed25519",
		"id_rsa",
		"docker.env",
		"probe.env",
		"ohpd.env",
		"/root/.ssh",
		"/.ssh/",
		"authorized_keys",
		"/etc/shadow",
		"/etc/gshadow",
		"/www/server/panel/config/api.json",
		"api.json",
		".env",
		".key",
		".pem",
	}

	// Safe read-only roots allowed for file-reading commands (cat/head/tail/grep/awk/sed)
	// in ssh_readonly_inspect (always combined with checkSecretPathViolation denylist).
	claudeReadOnlyAllowedRoots = []string{
		"/var/log",
		"/proc",
		"/sys",
		"/tmp",
		"/run",
		"/opt",
		"/srv",
		"/home",
		"/www",
		"/usr/local",
		"/etc/nginx",
		"/etc/systemd",
		"/etc/caddy",
		"/etc/docker",
		"/etc/fail2ban",
		"/etc/ufw",
		"/etc/ssh/sshd_config",
		"/etc/ssh/sshd_config.d",
		"/etc/sysctl.conf",
		"/etc/sysctl.d",
		"/etc/cron.d",
		"/etc/crontab",
		"/etc/logrotate.d",
		"/etc/logrotate.conf",
		"/etc/fstab",
		"/etc/resolv.conf",
		"/etc/hosts",
		"/etc/hostname",
		"/etc/os-release",
		"/etc/apt",
		"/etc/netplan",
		"/etc/security/limits.conf",
		"/etc/security/limits.d",
	}

	claudeDangerousDebugPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f[a-z]*\s+/(\s|$|\*)`),
		regexp.MustCompile(`(?i)\brm\s+-[a-z]*f[a-z]*r[a-z]*\s+/(\s|$|\*)`),
		regexp.MustCompile(`(?i)\brm\s+--no-preserve-root\b`),
		regexp.MustCompile(`(?i)\bmkfs(\.[a-z0-9]+)?\b`),
		regexp.MustCompile(`(?i)\bdd\b[^\n]*\bof=/dev/`),
		regexp.MustCompile(`:\s*\(\s*\)\s*\{`),
		regexp.MustCompile(`(?i)\b(shutdown|reboot|poweroff|halt|telinit\s+[06]|init\s+[06])\b`),
		regexp.MustCompile(`(?i)\bsystemctl\s+(stop|disable|mask|kill|restart)\b[^\n]*\b(sshd|ssh|ohp-probe|ohp-docker-ro-proxy|ohpd)\b`),
		regexp.MustCompile(`(?i)\bdocker\s+(stop|rm|kill|restart|pause)\b[^\n]*\b(ohp-api|ohp-web|ohp-postgres)\b`),
		regexp.MustCompile(`(?i)\b(ufw\s+disable|iptables\s+-F|iptables\s+--flush)\b`),
	}
)

// claudeToolCatalog returns all 34 core tools across 6 capability domains, plus
// ssh_debug_exec (35 total) when includeDebug is true.
func claudeToolCatalog(includeDebug bool) []ClaudeToolSpec {
	tools := []ClaudeToolSpec{
		// Domain 1: host_read (15 tools, default auto)
		{
			Name:          "list_hosts",
			Domain:        "host_read",
			Label:         "列出宿主机",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "列出所有已纳管宿主机及其在线状态、CPU/内存/磁盘指标、异常摘要与 AI 授权级别。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		},
		{
			Name:          "get_host_detail",
			Domain:        "host_read",
			Label:         "查看宿主机详情",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "获取指定宿主机的完整实时快照（指标、磁盘挂载、Docker 容器、systemd 服务、Nginx 站点、监听端口、防火墙与活跃异常）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID，如 host-ubuntu-main"}},"required":["hostId"]}`),
		},
		{
			Name:          "list_services",
			Domain:        "host_read",
			Label:         "列出业务服务",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "列出所有业务项目与服务实例及其运行状态和宿主机分布。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		},
		{
			Name:          "list_domains",
			Domain:        "host_read",
			Label:         "列出域名资产",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "列出已纳管的域名资产、DNS 解析记录数量、NS 委托与域名端点健康状态。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		},
		{
			Name:          "list_certificates",
			Domain:        "host_read",
			Label:         "列出托管证书",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "只读列出控制面托管证书的状态、覆盖域名、颁发者、到期时间与剩余天数、自动续期配置、各部署目标健康/待补发状态及脱敏失败摘要（不含任何私钥、ACME 密钥、EAB 或自定义 Shell 命令）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		},
		{
			Name:          "read_docker_logs",
			Domain:        "host_read",
			Label:         "读取容器日志",
			Category:      "read",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "读取指定宿主机上某个 Docker 容器的最新日志。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"},"container":{"type":"string","description":"Docker 容器名"},"tail":{"type":"integer","description":"返回末尾行数，默认 100，最大 500"}},"required":["hostId","container"]}`),
		},
		{
			Name:          "inspect_docker",
			Domain:        "host_read",
			Label:         "检查容器配置",
			Category:      "read",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "查看指定 Docker 容器的配置摘要（镜像、重启策略、端口映射、挂载卷、网络与脱敏后的环境变量键名）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"},"container":{"type":"string"}},"required":["hostId","container"]}`),
		},
		{
			Name:          "read_compose_file",
			Domain:        "host_read",
			Label:         "读取 Compose 编排",
			Category:      "read",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "读取指定宿主机上 Docker Compose 项目的编排文件内容（修改前必须先读取）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"},"project":{"type":"string","description":"Compose 项目名"}},"required":["hostId","project"]}`),
		},
		{
			Name:          "read_systemd_unit",
			Domain:        "host_read",
			Label:         "读取 systemd 单元",
			Category:      "read",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "读取指定宿主机上 systemd 服务单元文件内容（修改前必须先读取）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"},"unit":{"type":"string","description":"systemd 单元名，如 nginx.service"}},"required":["hostId","unit"]}`),
		},
		{
			Name:          "read_journalctl",
			Domain:        "host_read",
			Label:         "读取系统服务日志",
			Category:      "read",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "通过 SSH 实时查看指定宿主机上某个 systemd 服务的 journalctl 最近日志。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"},"unit":{"type":"string","description":"systemd 单元名，如 nginx.service"},"lines":{"type":"integer","description":"日志行数，默认 80，最大 300"}},"required":["hostId","unit"]}`),
		},
		{
			Name:          "list_host_processes",
			Domain:        "host_read",
			Label:         "查询实时进程",
			Category:      "read",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "实时获取指定宿主机的进程列表（CPU/内存/RSS/监听端口）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"}},"required":["hostId"]}`),
		},
		{
			Name:          "get_live_network",
			Domain:        "host_read",
			Label:         "查询端口与防火墙",
			Category:      "read",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "实时获取指定宿主机的监听端口列表与 UFW 防火墙规则。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"}},"required":["hostId"]}`),
		},
		{
			Name:          "nginx_test",
			Domain:        "host_read",
			Label:         "检测 Nginx 配置",
			Category:      "read",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "在指定宿主机上执行只读 nginx -t 配置语法检测。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"}},"required":["hostId"]}`),
		},
		{
			Name:          "open_web_ssh",
			Domain:        "host_read",
			Label:         "打开 Web SSH 终端",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "为指定一台或多台主机生成一键打开面板内交互式 Web SSH 终端的入口（适用于用户要求打开 SSH 终端或运行 htop/vim/tmux 等全屏交互命令时）",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"单个宿主机 ID（可选）"},"hostIds":{"type":"array","items":{"type":"string"},"description":"多个宿主机 ID 列表（可选；若 hostId 与 hostIds 均为空，则默认选择所有在线且未禁用 AI 的主机）"},"initialCommand":{"type":"string","description":"打开终端后供用户一键运行的建议命令，如 htop（可选，单行，最多 120 字符）"},"reason":{"type":"string","description":"打开终端的目的说明（可选）"}}}`),
		},
		{
			Name:          "inspect_host_disk_usage",
			Domain:        "host_read",
			Label:         "深度巡检磁盘空间",
			Category:      "read",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "只读深度巡检指定宿主机的磁盘空间占用与可清理空间（df -hT、docker system df 与悬空镜像、journalctl 日志体积、常见目录 du 汇总、>20MB 大文件 Top 15 及可选额外目录），在 read_only 模式下即可直接执行。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"paths":{"type":"array","items":{"type":"string"},"description":"可选额外要统计的绝对目录路径列表（最多 6 个，禁止敏感目录）"}},"required":["hostId"]}`),
		},

		// Domain 2: host_ops (3 tools, default confirm)
		{
			Name:          "run_host_action",
			Domain:        "host_ops",
			Label:         "执行白名单运维动作",
			Category:      "write",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "在指定宿主机上执行白名单运维操作（docker_restart/start/stop/update、docker_compose_restart/update、systemd_restart/reload/start/stop、nginx_reload、ufw_allow/deny/limit/delete/reload、process_hup/term/kill）。受主机权限等级与安全策略约束。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"},"actionCode":{"type":"string","description":"白名单动作码，如 docker_restart / systemd_restart / nginx_reload"},"targetObjectId":{"type":"string","description":"目标容器名/服务名/PID/端口"},"targetLabel":{"type":"string"},"params":{"type":"object","additionalProperties":{"type":"string"}}},"required":["hostId","actionCode","targetObjectId"]}`),
		},
		{
			Name:          "write_compose_file",
			Domain:        "host_ops",
			Label:         "更新 Compose 编排",
			Category:      "write",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "更新指定宿主机上 Docker Compose 编排文件（自动校验语法、自动备份并在失败时回滚）。请先使用 read_compose_file 读取原始内容。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"},"project":{"type":"string"},"content":{"type":"string","description":"完整的 YAML 文件内容"},"applyUp":{"type":"boolean","description":"写入后是否执行 docker compose up -d"},"reason":{"type":"string","description":"变更原因"}},"required":["hostId","project","content"]}`),
		},
		{
			Name:          "write_systemd_unit",
			Domain:        "host_ops",
			Label:         "更新 systemd 单元",
			Category:      "write",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "更新指定宿主机上 systemd 单元文件（自动备份、可选 daemon-reload 与重启）。请先使用 read_systemd_unit 读取原始内容。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"},"unit":{"type":"string"},"content":{"type":"string","description":"完整的 systemd unit 文件内容"},"daemonReload":{"type":"boolean"},"restartUnit":{"type":"boolean"},"reason":{"type":"string"}},"required":["hostId","unit","content"]}`),
		},

		// Domain 3: dns (5 tools)
		{
			Name:          "list_dns_records",
			Domain:        "dns",
			Label:         "查询 DNS 解析记录",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "按域名 ID 或域名名称查询已同步/权威 DNS 解析记录（id、type、name、value、ttl、proxied）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"domainId":{"type":"string","description":"已纳管域名 ID（可选）"},"domain":{"type":"string","description":"主域名名称，如 example.com（与 domainId 二选一）"}}}`),
		},
		{
			Name:          "probe_endpoint",
			Domain:        "dns",
			Label:         "公网站点探测",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "对指定公网 FQDN 或已纳管端点执行实时 DNS、TLS 证书与 HTTP 可达性探测。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"fqdn":{"type":"string","description":"要探测的公网域名，如 app.example.com（与 endpointId 二选一）"},"endpointId":{"type":"string","description":"已纳管端点 ID（可选）"}}}`),
		},
		{
			Name:          "create_dns_record",
			Domain:        "dns",
			Label:         "新增 DNS 记录",
			Category:      "write",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "在已绑定的 Cloudflare / 阿里云 / 腾讯云 DNS 托管区域中新增解析记录并同步到本地快照。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"domain":{"type":"string","description":"主域名名称，如 example.com"},"domainId":{"type":"string","description":"已纳管域名 ID（可选）"},"type":{"type":"string","enum":["A","AAAA","CNAME","TXT","MX","NS"],"description":"记录类型"},"name":{"type":"string","description":"主机记录（如 @、www、api）"},"value":{"type":"string","description":"记录值（IP、目标域名或 TXT 内容）"},"ttl":{"type":"integer","description":"TTL 秒数（可选）"},"proxied":{"type":"boolean","description":"Cloudflare 代理状态（可选）"},"priority":{"type":"integer","description":"MX 优先级（可选）"},"line":{"type":"string","description":"解析线路（可选）"},"reason":{"type":"string","description":"变更原因（可选）"}},"required":["domain","type","name","value"]}`),
		},
		{
			Name:          "update_dns_record",
			Domain:        "dns",
			Label:         "修改 DNS 记录",
			Category:      "write",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "修改已托管域名下的指定 DNS 解析记录并同步最新结果。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"domain":{"type":"string","description":"主域名名称"},"domainId":{"type":"string"},"recordId":{"type":"string","description":"来自 list_dns_records 的记录 ID"},"type":{"type":"string","description":"记录类型"},"name":{"type":"string","description":"主机记录"},"value":{"type":"string","description":"新的记录值"},"ttl":{"type":"integer"},"proxied":{"type":"boolean"},"priority":{"type":"integer"},"line":{"type":"string"},"reason":{"type":"string"}},"required":["domain","recordId","type","name","value"]}`),
		},
		{
			Name:          "delete_dns_record",
			Domain:        "dns",
			Label:         "删除 DNS 记录",
			Category:      "write",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "删除已托管域名下的指定 DNS 解析记录并写入审计日志。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"domain":{"type":"string","description":"主域名名称"},"domainId":{"type":"string"},"recordId":{"type":"string","description":"来自 list_dns_records 的记录 ID"},"reason":{"type":"string"}},"required":["domain","recordId"]}`),
		},

		// Domain 4: bt_panel (3 tools)
		{
			Name:          "bt_list_sites",
			Domain:        "bt_panel",
			Label:         "查询宝塔网站",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "查询指定宿主机已绑定宝塔面板中的网站列表与 SSL 证书摘要（绝不暴露宝塔 API Key）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"}},"required":["hostId"]}`),
		},
		{
			Name:          "bt_create_reverse_proxy_site",
			Domain:        "bt_panel",
			Label:         "宝塔新建反代网站",
			Category:      "write",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "通过宝塔官方 API 在指定宿主机创建纯静态站点并配置反向代理规则。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"domain":{"type":"string","description":"站点绑定域名（FQDN）"},"proxyUrl":{"type":"string","description":"后端反代目标 URL，如 http://127.0.0.1:19113"},"proxyName":{"type":"string","description":"可选代理规则名称"},"note":{"type":"string","description":"站点备注（可选）"},"enableWs":{"type":"boolean","description":"是否保持 WebSocket 友好配置"},"disableCache":{"type":"boolean","description":"是否关闭代理缓存（推荐用于动态应用与 SSE）"},"reason":{"type":"string","description":"变更原因（可选）"}},"required":["hostId","domain","proxyUrl"]}`),
		},
		{
			Name:          "bt_set_site_ssl",
			Domain:        "bt_panel",
			Label:         "宝塔配置 SSL 证书",
			Category:      "write",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "为指定宿主机的宝塔网站部署 SSL 证书并可选开启强制 HTTPS；支持通过 copyFromSite 在服务端直接复用同机已有站点（如泛域名）证书，私钥绝不进入模型上下文。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"siteName":{"type":"string","description":"目标宝塔站点域名"},"copyFromSite":{"type":"string","description":"可选：从同机已有宝塔站点直接复用证书与私钥（推荐，零私钥暴露）"},"certPem":{"type":"string","description":"可选：PEM 证书内容（未使用 copyFromSite 时提供）"},"keyPem":{"type":"string","description":"可选：PEM 私钥内容（未使用 copyFromSite 时提供）"},"forceHttps":{"type":"boolean","description":"是否同步开启强制 HTTPS"},"reason":{"type":"string","description":"变更原因（可选）"}},"required":["hostId","siteName"]}`),
		},

		// Domain 5: one_panel (7 tools)
		{
			Name:          "onepanel_list_overview",
			Domain:        "one_panel",
			Label:         "查询 1Panel 资产概览",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "通过 1Panel 官方 API 查询指定宿主机的应用、网站、防火墙规则、计划任务与数据库列表（绝不暴露 1Panel API 密钥）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"scope":{"type":"string","enum":["all","apps","websites","firewall","cronjobs","databases"],"description":"查询范围，默认 all"},"engine":{"type":"string","description":"可选数据库引擎过滤（mysql/mariadb/postgresql）"},"instance":{"type":"string","description":"可选数据库实例名"},"page":{"type":"integer","description":"页码，默认 1"}},"required":["hostId"]}`),
		},
		{
			Name:          "onepanel_read_logs",
			Domain:        "one_panel",
			Label:         "读取 1Panel 站点/任务日志",
			Category:      "read",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "读取指定宿主机 1Panel 网站的访问/错误日志（自动截断与脱敏）或计划任务执行记录。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"targetType":{"type":"string","enum":["website","cronjob"],"description":"目标类型：website 或 cronjob"},"id":{"type":"integer","description":"1Panel 网站 ID 或计划任务 ID"},"logKind":{"type":"string","enum":["access","error"],"description":"网站日志类型（access/error，默认 error）"},"page":{"type":"integer","description":"页码，默认 1"}},"required":["hostId","targetType","id"]}`),
		},
		{
			Name:          "onepanel_operate_app",
			Domain:        "one_panel",
			Label:         "1Panel 启停/重启应用",
			Category:      "write",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "通过 1Panel 官方 API 对已安装应用执行启动、停止或重启操作（经写保护锁、主机在线与绑定校验）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"id":{"type":"integer","description":"1Panel 已安装应用 ID"},"name":{"type":"string","description":"应用名称"},"action":{"type":"string","enum":["start","stop","restart"],"description":"操作类型"},"reason":{"type":"string","description":"变更原因（可选）"}},"required":["hostId","id","name","action"]}`),
		},
		{
			Name:          "onepanel_toggle_website",
			Domain:        "one_panel",
			Label:         "1Panel 启停网站",
			Category:      "write",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "通过 1Panel 官方 API 启用或停用指定网站。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"id":{"type":"integer","description":"1Panel 网站 ID"},"name":{"type":"string","description":"网站主域名或别名"},"enabled":{"type":"boolean","description":"true 为启用，false 为停用"},"reason":{"type":"string","description":"变更原因（可选）"}},"required":["hostId","id","name","enabled"]}`),
		},
		{
			Name:          "onepanel_operate_cronjob",
			Domain:        "one_panel",
			Label:         "1Panel 管理/执行计划任务",
			Category:      "write",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "通过 1Panel 官方 API 启用、停用或立即执行指定计划任务。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"id":{"type":"integer","description":"1Panel 计划任务 ID"},"name":{"type":"string","description":"计划任务名称"},"action":{"type":"string","enum":["enable","disable","run"],"description":"操作类型"},"reason":{"type":"string","description":"变更原因（可选）"}},"required":["hostId","id","name","action"]}`),
		},
		{
			Name:          "onepanel_manage_firewall",
			Domain:        "one_panel",
			Label:         "1Panel 管理防火墙规则",
			Category:      "write",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "通过 1Panel 官方 API 放行防火墙端口或删除指定防火墙规则。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"action":{"type":"string","enum":["allow","delete"],"description":"操作类型：allow 或 delete"},"port":{"type":"integer","description":"放行端口号（action=allow 时必填）"},"protocol":{"type":"string","enum":["tcp","udp","tcp/udp"],"description":"协议（默认 tcp）"},"source":{"type":"string","description":"允许来源 IP/CIDR（可选）"},"ruleId":{"type":"string","description":"防火墙规则 ID（action=delete 时必填）"},"reason":{"type":"string","description":"变更原因（可选）"}},"required":["hostId","action"]}`),
		},
		{
			Name:          "onepanel_backup_database",
			Domain:        "one_panel",
			Label:         "1Panel 备份数据库",
			Category:      "write",
			ExecutionMode: "api",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "通过 1Panel 官方 API 触发指定 MySQL / MariaDB / PostgreSQL 数据库备份并核实备份记录。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"engine":{"type":"string","enum":["mysql","mariadb","postgresql"],"description":"数据库引擎"},"instance":{"type":"string","description":"数据库实例名"},"id":{"type":"integer","description":"数据库 ID"},"name":{"type":"string","description":"数据库名"},"reason":{"type":"string","description":"备份原因（可选）"}},"required":["hostId","engine","instance","id","name"]}`),
		},

		// Domain 6: ssh (2 tools)
		{
			Name:          "ssh_readonly_inspect",
			Domain:        "ssh",
			Label:         "白名单 SSH 命令",
			Category:      "read",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeAuto,
			Description:   "通过动态白名单校验的 SSH 排查命令工具（支持内置只读命令、用户自定义命令白名单、动态可读目录及安全管道 |，禁止写重定向与安全红线命令）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string","description":"宿主机 ID"},"command":{"type":"string","description":"要执行的白名单 SSH 命令（支持安全管道 |，禁止重定向/高危命令）"},"timeoutSec":{"type":"integer","description":"超时秒数（5~45，默认 20）"}},"required":["hostId","command"]}`),
		},
	}

	if includeDebug {
		tools = append(tools, ClaudeToolSpec{
			Name:          "ssh_debug_exec",
			Domain:        "ssh",
			Label:         "临时 SSH 调试通道",
			Category:      "debug",
			ExecutionMode: "ssh",
			DefaultMode:   ClaudeToolModeConfirm,
			Description:   "【临时 SSH 调试通道】仅在目标主机已开启且未过期的临时调试窗口内可用。通过 SSH 执行只读或排查命令（严禁破坏性命令、停止 sshd/ohp-* 或读取 /etc/ohp/* 密钥）。",
			InputSchema:   json.RawMessage(`{"type":"object","properties":{"hostId":{"type":"string"},"command":{"type":"string","description":"要执行的 Linux 排查命令"},"timeoutSec":{"type":"integer","description":"超时秒数（5~60，默认 30）"}},"required":["hostId","command"]}`),
		})
	}
	return tools
}

func findClaudeToolSpec(name string) (ClaudeToolSpec, bool) {
	for _, spec := range claudeToolCatalog(true) {
		if spec.Name == name {
			return spec, true
		}
	}
	return ClaudeToolSpec{}, false
}

// claudeToolExecutionMode returns the canonical backend execution mode ("api" or "ssh") for a tool.
func claudeToolExecutionMode(name string) string {
	if spec, ok := findClaudeToolSpec(name); ok && spec.ExecutionMode != "" {
		return spec.ExecutionMode
	}
	return "api"
}

// resolveToolCommandHeader derives a single clean human-readable `$ ...` command header
// for SSH execution tools so the PiP live terminal banner and tool_start command match 1:1.
func resolveToolCommandHeader(name string, rawArgs json.RawMessage) string {
	switch name {
	case "read_docker_logs":
		var a struct {
			Container string `json:"container"`
			Tail      int    `json:"tail"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		tail := a.Tail
		if tail <= 0 {
			tail = 100
		}
		if tail > 500 {
			tail = 500
		}
		ctr := strings.TrimSpace(a.Container)
		if ctr != "" {
			return fmt.Sprintf("docker logs --tail %d %s", tail, ctr)
		}
		return fmt.Sprintf("docker logs --tail %d", tail)
	case "inspect_docker":
		var a struct {
			Container string `json:"container"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if ctr := strings.TrimSpace(a.Container); ctr != "" {
			return "docker inspect " + ctr
		}
		return "docker inspect"
	case "read_compose_file":
		var a struct {
			Project string `json:"project"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if proj := strings.TrimSpace(a.Project); proj != "" {
			return fmt.Sprintf("cat docker-compose (%s)", proj)
		}
		return "read_compose_file"
	case "read_systemd_unit":
		var a struct {
			Unit string `json:"unit"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if unit := strings.TrimSpace(a.Unit); unit != "" {
			return "systemctl cat " + unit
		}
		return "systemctl cat"
	case "read_journalctl":
		var a struct {
			Unit  string `json:"unit"`
			Lines int    `json:"lines"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		lines := a.Lines
		if lines <= 0 {
			lines = 80
		}
		if lines > 300 {
			lines = 300
		}
		if unit := strings.TrimSpace(a.Unit); unit != "" {
			return fmt.Sprintf("journalctl -u %s -n %d --no-pager", unit, lines)
		}
		return fmt.Sprintf("journalctl -n %d --no-pager", lines)
	case "list_host_processes":
		return "ps aux --sort=-%cpu,-rss | head -n 20"
	case "get_live_network":
		return "ss -tulnp && ufw status"
	case "nginx_test":
		return "nginx -t"
	case "inspect_host_disk_usage":
		var a struct {
			Paths []string `json:"paths"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		base := "inspect_host_disk_usage (df / docker system df / journalctl / du / find >20M)"
		if len(a.Paths) > 0 {
			extra := strings.Join(a.Paths, ", ")
			return fmt.Sprintf("%s [%s]", base, truncateString(extra, 80))
		}
		return base
	case "ssh_readonly_inspect", "ssh_debug_exec":
		var a struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if cmd := strings.TrimSpace(a.Command); cmd != "" {
			return cmd
		}
		return name
	case "run_host_action":
		var a struct {
			ActionCode     string `json:"actionCode"`
			TargetObjectID string `json:"targetObjectId"`
			TargetLabel    string `json:"targetLabel"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		act := normalizeActionCode(a.ActionCode)
		tgt := strings.TrimSpace(a.TargetObjectID)
		if tgt == "" {
			tgt = strings.TrimSpace(a.TargetLabel)
		}
		if act != "" {
			return strings.TrimSpace(act + " " + tgt)
		}
		return "run_host_action"
	case "write_compose_file":
		var a struct {
			Project string `json:"project"`
			ApplyUp bool   `json:"applyUp"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		return fmt.Sprintf("write_compose_file %s (applyUp=%t)", strings.TrimSpace(a.Project), a.ApplyUp)
	case "write_systemd_unit":
		var a struct {
			Unit         string `json:"unit"`
			DaemonReload bool   `json:"daemonReload"`
			RestartUnit  bool   `json:"restartUnit"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		return fmt.Sprintf("write_systemd_unit %s (reload=%t, restart=%t)", strings.TrimSpace(a.Unit), a.DaemonReload, a.RestartUnit)
	default:
		return name
	}
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// truncateHeadTail keeps output bounded to maxBytes preserving both head and tail context
// on valid UTF-8 rune boundaries (never splitting multi-byte UTF-8 sequences).
func truncateHeadTail(text string, maxBytes int) (string, bool) {
	if maxBytes <= 0 || len(text) <= maxBytes {
		return text, false
	}
	headLen := maxBytes / 2
	for headLen > 0 && !utf8.RuneStart(text[headLen]) {
		headLen--
	}
	tailLen := maxBytes - headLen - 64
	if tailLen < 0 {
		tailLen = 0
	}
	tailStart := len(text) - tailLen
	if tailStart < headLen {
		tailStart = headLen
	}
	for tailStart < len(text) && !utf8.RuneStart(text[tailStart]) {
		tailStart++
	}
	omitted := tailStart - headLen
	if omitted < 0 {
		omitted = 0
	}
	marker := fmt.Sprintf("\n... [已截断 %d 字节输出] ...\n", omitted)
	return text[:headLen] + marker + text[tailStart:], true
}

func checkProtectedTarget(target string) string {
	norm := strings.ToLower(strings.TrimSpace(target))
	if norm == "" {
		return ""
	}
	if claudeProtectedUnitsAndContainers[norm] {
		return fmt.Sprintf("安全策略拦截：目标 %q 属于受保护的核心服务或防失联组件，禁止由 AI 修改或停止。", target)
	}
	return ""
}

func checkSecretPathViolation(text string) string {
	lower := strings.ToLower(text)
	for _, frag := range claudeProtectedSecretFragments {
		if strings.Contains(lower, frag) {
			return fmt.Sprintf("安全策略拦截：禁止读取或修改敏感密钥或服务配置路径（命中 %q）。", frag)
		}
	}
	return ""
}

// checkSensitiveGlobViolation rejects shell glob wildcards (*, ?, [) that target
// sensitive roots (/etc, /root, /var/lib/ohp) or attempt wildcard bypasses like /e*c/shadow or /etc/o?p/docker.env.
func checkSensitiveGlobViolation(tok string) string {
	if !strings.ContainsAny(tok, "*?[") {
		return ""
	}
	lower := strings.ToLower(strings.TrimSpace(tok))
	// Check explicit sensitive prefixes and partial-glob bypasses (e.g. /etc/o?p, /e*c/..., /r*t/..., /var/lib/ohp/*).
	for _, root := range []string{"/etc", "/root", "/var/lib/ohp"} {
		if lower == root || strings.HasPrefix(lower, root+"/") || strings.HasPrefix(lower, root+"*") || strings.HasPrefix(lower, root+"?") || strings.HasPrefix(lower, root+"[") {
			// Allow non-sensitive explicit subtrees under /etc/nginx/* or /etc/systemd/* if no secret fragments.
			if strings.HasPrefix(lower, "/etc/nginx/") || strings.HasPrefix(lower, "/etc/systemd/") {
				continue
			}
			return fmt.Sprintf("安全策略拦截：禁止对敏感目录使用通配符 %q。", tok)
		}
	}
	// Reject top-level root globs targeting /e*, /r*, /* that could expand to /etc or /root.
	if strings.HasPrefix(lower, "/") {
		trimmed := strings.TrimPrefix(lower, "/")
		firstSeg := trimmed
		if idx := strings.IndexByte(trimmed, '/'); idx >= 0 {
			firstSeg = trimmed[:idx]
		}
		if strings.ContainsAny(firstSeg, "*?[") {
			return fmt.Sprintf("安全策略拦截：禁止对根路径段使用通配符 %q。", tok)
		}
	}
	// Reject relative or deep globs targeting .ssh, ohp, shadow, or env/key/pem files.
	for _, kw := range []string{".ssh", "ohp", "shadow", ".env", ".key", ".pem", "authorized_keys"} {
		if strings.Contains(lower, kw) {
			return fmt.Sprintf("安全策略拦截：禁止对敏感路径模式使用通配符 %q。", tok)
		}
	}
	return ""
}

// tokenizeShellWords performs POSIX quote- and backslash-escape-aware word splitting
// across a shell command line so quoted/escaped bypasses (e.g. /etc/o'h'p/docker.env)
// are normalized to their effective unquoted tokens before guardrail validation.
func tokenizeShellWords(raw string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	hasToken := false
	inSingle := false
	inDouble := false
	flush := func() {
		if hasToken {
			tokens = append(tokens, cur.String())
			cur.Reset()
			hasToken = false
		}
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		switch {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
			hasToken = true
		case ch == '"' && !inSingle:
			inDouble = !inDouble
			hasToken = true
		case ch == '\\' && !inSingle && i+1 < len(raw):
			i++
			cur.WriteByte(raw[i])
			hasToken = true
		case !inSingle && !inDouble && (ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n'):
			flush()
		case !inSingle && !inDouble && (ch == ';' || ch == '|' || ch == '&' || ch == '>' || ch == '<'):
			flush()
		default:
			cur.WriteByte(ch)
			hasToken = true
		}
	}
	if inSingle || inDouble {
		return nil, errors.New("命令存在未闭合的引号")
	}
	flush()
	return tokens, nil
}

func validateDebugShellCommand(command string) string {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return "调试命令不能为空"
	}
	if len(cmd) > 4096 {
		return "调试命令长度超过 4096 字节上限"
	}
	if msg := checkSecretPathViolation(cmd); msg != "" {
		return msg
	}
	tokens, err := tokenizeShellWords(cmd)
	if err != nil {
		return "调试命令语法拒绝：" + err.Error()
	}
	for _, tok := range tokens {
		if msg := checkSecretPathViolation(tok); msg != "" {
			return msg
		}
		if msg := checkSensitiveGlobViolation(tok); msg != "" {
			return msg
		}
	}
	unquotedJoined := strings.Join(tokens, " ")
	for _, pat := range claudeDangerousDebugPatterns {
		if pat.MatchString(cmd) || pat.MatchString(unquotedJoined) {
			return "安全策略拦截：检测到高危破坏性命令或核心服务/防失联保护目标，已拒绝执行。"
		}
	}
	return ""
}

var (
	claudeReadOnlySimpleBins = map[string]bool{
		"df": true, "du": true, "ls": true, "stat": true, "file": true,
		"wc": true, "uniq": true, "cut": true, "tr": true, "nl": true, "column": true, "paste": true,
		"echo": true, "printf": true, "realpath": true, "readlink": true, "basename": true, "dirname": true,
		"uptime": true, "free": true, "vmstat": true, "iostat": true, "mpstat": true, "pidstat": true, "sar": true,
		"ps": true, "ss": true, "netstat": true, "lsof": true, "lsblk": true, "lscpu": true, "lsusb": true, "lspci": true, "lsmod": true,
		"blkid": true, "mount": true, "findmnt": true, "swapon": true, "dmesg": true, "sensors": true, "ethtool": true,
		"dig": true, "nslookup": true, "host": true, "whois": true, "traceroute": true, "tracepath": true, "route": true, "arp": true,
		"uname": true, "hostname": true, "hostnamectl": true, "timedatectl": true, "date": true, "nproc": true, "arch": true,
		"whoami": true, "id": true, "w": true, "who": true, "last": true, "lastb": true, "getent": true, "ipcs": true, "locale": true, "lsb_release": true,
	}

	claudeReadOnlySafePathRe = regexp.MustCompile(`^/[a-zA-Z0-9._/@+-]+$`)
)

func isAllowedReadOnlyFilePath(raw string) bool {
	p := strings.TrimSpace(raw)
	if p == "" || p == "-" {
		return true
	}
	if strings.Contains(p, "..") || !strings.HasPrefix(p, "/") {
		return false
	}
	cleaned := path.Clean(p)
	for _, root := range claudeReadOnlyAllowedRoots {
		if cleaned == root || strings.HasPrefix(cleaned, root+"/") {
			return true
		}
	}
	return false
}

func validateReadOnlyInspectPath(raw string) (string, string) {
	p := strings.TrimSpace(raw)
	if p == "" || len(p) > 256 || !claudeReadOnlySafePathRe.MatchString(p) || strings.Contains(p, "..") {
		return "", fmt.Sprintf("路径 %q 非法（仅允许安全绝对路径）", raw)
	}
	if msg := checkSecretPathViolation(p); msg != "" {
		return "", msg
	}
	return p, ""
}

// splitPipelineRespectingQuotes splits command on unquoted '|' characters.
func splitPipelineRespectingQuotes(cmd string) ([]string, error) {
	var segments []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		switch {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
			cur.WriteByte(ch)
		case ch == '"' && !inSingle:
			inDouble = !inDouble
			cur.WriteByte(ch)
		case ch == '\\' && !inSingle && i+1 < len(cmd):
			cur.WriteByte(ch)
			i++
			cur.WriteByte(cmd[i])
		case ch == '|' && !inSingle && !inDouble:
			seg := strings.TrimSpace(cur.String())
			if seg == "" {
				return nil, errors.New("命令包含空管道段或非法 || 运算符")
			}
			segments = append(segments, seg)
			cur.Reset()
		default:
			cur.WriteByte(ch)
		}
	}
	if inSingle || inDouble {
		return nil, errors.New("命令存在未闭合的引号")
	}
	last := strings.TrimSpace(cur.String())
	if last == "" {
		return nil, errors.New("命令末尾存在空管道段")
	}
	segments = append(segments, last)
	return segments, nil
}

// tokenizeShellSegment performs simple POSIX quote-aware word splitting.
func tokenizeShellSegment(seg string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	hasToken := false
	inSingle := false
	inDouble := false
	for i := 0; i < len(seg); i++ {
		ch := seg[i]
		switch {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
			hasToken = true
		case ch == '"' && !inSingle:
			inDouble = !inDouble
			hasToken = true
		case ch == '\\' && !inSingle && i+1 < len(seg):
			i++
			cur.WriteByte(seg[i])
			hasToken = true
		case (ch == ' ' || ch == '\t') && !inSingle && !inDouble:
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
		default:
			cur.WriteByte(ch)
			hasToken = true
		}
	}
	if inSingle || inDouble {
		return nil, errors.New("命令存在未闭合的引号")
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

func resolveAllowedBinaryName(raw string) (string, bool) {
	bin := strings.TrimSpace(raw)
	if bin == "" {
		return "", false
	}
	if strings.Contains(bin, "/") {
		for _, prefix := range []string{"/usr/bin/", "/bin/", "/usr/sbin/", "/sbin/", "/www/server/nginx/sbin/"} {
			if strings.HasPrefix(bin, prefix) {
				rest := strings.TrimPrefix(bin, prefix)
				if rest != "" && !strings.Contains(rest, "/") {
					return rest, true
				}
			}
		}
		return "", false
	}
	return bin, true
}

// stripSafeStderrRedirects strips exact harmless stderr redirections (`2>/dev/null`,
// `2> /dev/null`, `2>&1`) outside quotes so read-only commands like
// `find /var/log -size +20M 2>/dev/null` or `nginx -t 2>&1` pass cleanly while
// ALL other file redirections remain strictly blocked.
func stripSafeStderrRedirects(cmd string) string {
	var out strings.Builder
	out.Grow(len(cmd))
	inSingle := false
	inDouble := false
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			out.WriteByte(ch)
			continue
		}
		if inDouble {
			if ch == '\\' && i+1 < len(cmd) {
				out.WriteByte(ch)
				i++
				out.WriteByte(cmd[i])
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			out.WriteByte(ch)
			continue
		}
		if ch == '\\' && i+1 < len(cmd) {
			out.WriteByte(ch)
			i++
			out.WriteByte(cmd[i])
			continue
		}
		if ch == '\'' {
			inSingle = true
			out.WriteByte(ch)
			continue
		}
		if ch == '"' {
			inDouble = true
			out.WriteByte(ch)
			continue
		}
		// Match `2>&1` or `2>/dev/null` or `2> /dev/null` only at token boundary.
		if ch == '2' && i+1 < len(cmd) && cmd[i+1] == '>' && (i == 0 || cmd[i-1] == ' ' || cmd[i-1] == '\t' || cmd[i-1] == '|' || cmd[i-1] == ';' || cmd[i-1] == '&') {
			rest := cmd[i+2:]
			if strings.HasPrefix(rest, "&1") && (len(rest) == 2 || rest[2] == ' ' || rest[2] == '\t' || rest[2] == '|' || rest[2] == ';' || rest[2] == '&') {
				out.WriteByte(' ')
				i += 3
				continue
			}
			trimmedRest := strings.TrimLeft(rest, " \t")
			spaces := len(rest) - len(trimmedRest)
			if strings.HasPrefix(trimmedRest, "/dev/null") && (len(trimmedRest) == len("/dev/null") || trimmedRest[len("/dev/null")] == ' ' || trimmedRest[len("/dev/null")] == '\t' || trimmedRest[len("/dev/null")] == '|' || trimmedRest[len("/dev/null")] == ';' || trimmedRest[len("/dev/null")] == '&') {
				out.WriteByte(' ')
				i += 1 + spaces + len("/dev/null")
				continue
			}
		}
		out.WriteByte(ch)
	}
	return out.String()
}

// splitChainedClausesRespectingQuotes splits a command on unquoted `;` and `&&`
// so chained read-only commands (e.g. `uptime && free -h && df -h`) are validated
// clause-by-clause through the full read-only allowlist.
func splitChainedClausesRespectingQuotes(cmd string) ([]string, error) {
	var clauses []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			cur.WriteByte(ch)
			continue
		}
		if inDouble {
			if ch == '\\' && i+1 < len(cmd) {
				cur.WriteByte(ch)
				i++
				cur.WriteByte(cmd[i])
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '\\' && i+1 < len(cmd) {
			cur.WriteByte(ch)
			i++
			cur.WriteByte(cmd[i])
			continue
		}
		if ch == '\'' {
			inSingle = true
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' {
			inDouble = true
			cur.WriteByte(ch)
			continue
		}
		if ch == ';' {
			seg := strings.TrimSpace(cur.String())
			if seg != "" {
				clauses = append(clauses, seg)
			}
			cur.Reset()
			continue
		}
		if ch == '&' && i+1 < len(cmd) && cmd[i+1] == '&' {
			seg := strings.TrimSpace(cur.String())
			if seg == "" {
				return nil, errors.New("命令包含空 && 子句")
			}
			clauses = append(clauses, seg)
			cur.Reset()
			i++
			continue
		}
		cur.WriteByte(ch)
	}
	if inSingle || inDouble {
		return nil, errors.New("命令存在未闭合的引号")
	}
	if last := strings.TrimSpace(cur.String()); last != "" {
		clauses = append(clauses, last)
	}
	if len(clauses) == 0 {
		return nil, errors.New("命令为空")
	}
	return clauses, nil
}

// findForbiddenShellOperator scans a raw command string (after stripping safe
// `2>/dev/null` / `2>&1` redirects) respecting POSIX single and double quotes.
// Shell file redirection, subshells, backgrounding (`&`), `||`, and command
// substitution are rejected outside quotes; `$(` and backticks are also rejected
// inside double quotes. Chaining via `;` and `&&` is allowed ONLY so each clause
// is independently validated against the read-only allowlist.
func findForbiddenShellOperator(cmd string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '\\' && i+1 < len(cmd) {
				i++
				continue
			}
			if ch == '"' {
				inDouble = false
				continue
			}
			if ch == '`' {
				return "`"
			}
			if ch == '$' && i+1 < len(cmd) && cmd[i+1] == '(' {
				return "$("
			}
			continue
		}
		// Unquoted shell context
		if ch == '\\' && i+1 < len(cmd) {
			i++
			continue
		}
		if ch == '\'' {
			inSingle = true
			continue
		}
		if ch == '"' {
			inDouble = true
			continue
		}
		switch ch {
		case '>':
			return ">"
		case '`':
			return "`"
		case '&':
			if i+1 < len(cmd) && cmd[i+1] == '&' {
				i++ // allow `&&` chaining; each clause is validated independently
				continue
			}
			return "&"
		case '(':
			return "("
		case ')':
			return ")"
		case '$':
			if i+1 < len(cmd) && cmd[i+1] == '(' {
				return "$("
			}
		case '<':
			if i+1 < len(cmd) && (cmd[i+1] == '(' || cmd[i+1] == '<') {
				return cmd[i : i+2]
			}
		case '|':
			if i+1 < len(cmd) && cmd[i+1] == '|' {
				return "||"
			}
		}
	}
	return ""
}

// validateAwkReadOnlyProgram validates an inline awk program so safe read-only
// relational comparisons (e.g. `n>0 && n<7{print;n++}`, `$3+0 >= 50 || $4+0 > 10`)
// are allowed while ALL file-writing redirections (`print ... > file`, `>>`),
// command pipes (`|`, `|&`), external execution (`system`, `getline`, `close`),
// and gawk `@load`/`@include` directives remain strictly blocked.
func validateAwkReadOnlyProgram(prog string) string {
	lower := strings.ToLower(prog)
	for _, kw := range []string{"system", "getline", "close(", "@load", "@include"} {
		if strings.Contains(lower, kw) {
			return fmt.Sprintf("只读命令拒绝：awk 仅允许纯只读字段处理，禁止包含 %q。", kw)
		}
	}

	inStr := false
	inRegex := false
	inPrintStmt := false
	prevSig := byte(0) // last significant non-space byte outside strings/regex to disambiguate regex `/` vs division

	isIdentByte := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
	}

	for i := 0; i < len(prog); i++ {
		ch := prog[i]
		if inStr {
			if ch == '\\' && i+1 < len(prog) {
				i++
				continue
			}
			if ch == '"' {
				inStr = false
				prevSig = '"'
			}
			continue
		}
		if inRegex {
			if ch == '\\' && i+1 < len(prog) {
				i++
				continue
			}
			if ch == '/' {
				inRegex = false
				prevSig = '/'
			}
			continue
		}

		if ch == ' ' || ch == '\t' {
			continue
		}
		if ch == '"' {
			inStr = true
			continue
		}
		if ch == '/' {
			// In awk, `/` starts a regex when it does not follow an operand (ident, digit, `)`, `]`, `"`).
			if prevSig == 0 || (!isIdentByte(prevSig) && prevSig != ')' && prevSig != ']' && prevSig != '"') {
				inRegex = true
				continue
			}
			prevSig = '/'
			continue
		}

		if ch == ';' || ch == '}' || ch == '\n' {
			inPrintStmt = false
			prevSig = ch
			continue
		}

		// Always forbid append redirection `>>` and coprocess `|&` or single pipe `|` (allow logical `||`).
		if ch == '>' && i+1 < len(prog) && prog[i+1] == '>' {
			return "只读命令拒绝：awk 禁止使用 >> 追加写入文件。"
		}
		if ch == '|' {
			if i+1 < len(prog) && prog[i+1] == '|' {
				i++
				prevSig = '|'
				continue
			}
			return "只读命令拒绝：awk 禁止使用内部管道执行外部命令。"
		}
		if ch == '>' && inPrintStmt {
			return "只读命令拒绝：awk 禁止在 print/printf 语句中使用 > 重定向写入文件。"
		}

		if isIdentByte(ch) {
			start := i
			for i+1 < len(prog) && isIdentByte(prog[i+1]) {
				i++
			}
			word := strings.ToLower(prog[start : i+1])
			if word == "print" || word == "printf" {
				inPrintStmt = true
			}
			prevSig = prog[i]
			continue
		}

		prevSig = ch
	}
	return ""
}

// validateReadOnlyInspectCommand enforces a strict, defense-in-depth read-only
// command allowlist for ssh_readonly_inspect (zero write/chain/secret bypass).
func validateReadOnlyInspectCommand(command string) string {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return "只读排查命令不能为空"
	}
	if len(cmd) > 2048 {
		return "只读排查命令超过 2048 字节上限"
	}
	if strings.ContainsAny(cmd, "\r\n\x00") {
		return "只读排查命令禁止包含换行或控制字符"
	}
	// Unconditional sensitive secret path denylist across the raw command string.
	if msg := checkSecretPathViolation(cmd); msg != "" {
		return msg
	}
	// Strip only harmless `2>/dev/null` and `2>&1` redirects before operator & pipeline checks.
	sanitized := stripSafeStderrRedirects(cmd)
	// Reject write redirection, subshell, command substitution, backgrounding, or `||`
	// in shell context (respecting single quotes and blocking $( / ` inside double quotes).
	if forbidden := findForbiddenShellOperator(sanitized); forbidden != "" {
		return fmt.Sprintf("只读命令拦截：禁止包含写重定向、子 Shell 或危险控制符 %q（仅允许只读命令、安全管道 |、&& / ; 串联与 2>/dev/null）。", forbidden)
	}

	clauses, err := splitChainedClausesRespectingQuotes(sanitized)
	if err != nil {
		return "只读命令语法拒绝：" + err.Error()
	}
	if len(clauses) > 6 {
		return "只读命令串联子句数超过上限（最多 6 条）"
	}

	var segments []string
	for _, clause := range clauses {
		segs, serr := splitPipelineRespectingQuotes(clause)
		if serr != nil {
			return "只读命令语法拒绝：" + serr.Error()
		}
		segments = append(segments, segs...)
	}
	if len(segments) > 12 {
		return "只读命令总管道段数超过上限（最多 12 段）"
	}

	for _, seg := range segments {
		tokens, err := tokenizeShellSegment(seg)
		if err != nil || len(tokens) == 0 {
			return "只读命令分词失败"
		}
		// Validate every unquoted token against the unified secret-path & glob policy.
		for _, tok := range tokens {
			if msg := checkSecretPathViolation(tok); msg != "" {
				return msg
			}
			if msg := checkSensitiveGlobViolation(tok); msg != "" {
				return msg
			}
		}

		bin, ok := resolveAllowedBinaryName(tokens[0])
		if !ok {
			return fmt.Sprintf("只读命令拒绝：非法的可执行文件路径 %q。", tokens[0])
		}
		if reason := validateReadOnlySegmentWithPolicy(bin, tokens[1:], nil, claudeReadOnlyAllowedRoots); reason != "" {
			return reason
		}
	}

	return ""
}

// validateReadOnlySegmentWithPolicy validates a single parsed command segment against
// the built-in read-only rules, respecting disabled built-in commands and dynamic allowed roots.
func validateReadOnlySegmentWithPolicy(bin string, args []string, disabledBuiltins map[string]bool, allowedRoots []string) string {
	if disabledBuiltins != nil && disabledBuiltins[bin] {
		return fmt.Sprintf("只读命令拒绝：内置命令 %q 已在权限中心被停用。", bin)
	}
	if claudeReadOnlySimpleBins[bin] {
		return ""
	}

	switch bin {
	case "cat":
		if len(args) == 0 {
			return ""
		}
		for _, a := range args {
			if strings.HasPrefix(a, "-") && a != "-" {
				continue
			}
			if !isAllowedReadOnlyFilePathWithRoots(a, allowedRoots) {
				return fmt.Sprintf("只读命令拒绝：cat 仅允许读取安全只读目录文件，拒绝 %q。", a)
			}
		}

	case "head", "tail":
		for i := 0; i < len(args); i++ {
			a := args[i]
			if a == "-n" || a == "-c" || a == "--lines" || a == "--bytes" {
				i++ // skip numeric value
				continue
			}
			if strings.HasPrefix(a, "-") {
				continue
			}
			if !isAllowedReadOnlyFilePathWithRoots(a, allowedRoots) {
				return fmt.Sprintf("只读命令拒绝：%s 仅允许读取安全只读目录文件，拒绝 %q。", bin, a)
			}
		}

	case "grep", "egrep", "fgrep":
		hasExplicitPattern := false
		positionalIdx := 0
		for i := 0; i < len(args); i++ {
			a := args[i]
			switch {
			case a == "-e" || a == "--regexp":
				hasExplicitPattern = true
				i++
				continue
			case strings.HasPrefix(a, "--regexp="):
				hasExplicitPattern = true
				continue
			case a == "-f" || a == "--file":
				if i+1 >= len(args) || !isAllowedReadOnlyFilePathWithRoots(args[i+1], allowedRoots) {
					return "只读命令拒绝：grep -f 仅允许读取安全只读目录文件。"
				}
				hasExplicitPattern = true
				i++
				continue
			case strings.HasPrefix(a, "--file="):
				if !isAllowedReadOnlyFilePathWithRoots(strings.TrimPrefix(a, "--file="), allowedRoots) {
					return "只读命令拒绝：grep --file 仅允许读取安全只读目录文件。"
				}
				hasExplicitPattern = true
				continue
			case a == "-m" || a == "-A" || a == "-B" || a == "-C":
				i++
				continue
			case strings.HasPrefix(a, "-"):
				continue
			}
			// First positional argument is the pattern unless -e/-f was provided.
			if !hasExplicitPattern && positionalIdx == 0 {
				positionalIdx++
				continue
			}
			positionalIdx++
			if !isAllowedReadOnlyFilePathWithRoots(a, allowedRoots) {
				return fmt.Sprintf("只读命令拒绝：%s 仅允许读取安全只读目录文件，拒绝 %q。", bin, a)
			}
		}

	case "sort":
		for _, a := range args {
			if a == "-o" || a == "--output" || strings.HasPrefix(a, "--output=") {
				return "只读命令拒绝：sort 禁止使用 -o/--output 写入文件。"
			}
		}

	case "awk":
		hasProgram := false
		for i := 0; i < len(args); i++ {
			a := args[i]
			la := strings.ToLower(a)
			switch {
			case a == "-f" || a == "--file" || strings.HasPrefix(a, "-f") || strings.HasPrefix(la, "--file="):
				return "只读命令拒绝：awk 禁止使用 -f/--file 加载外部脚本文件。"
			case a == "-i" || a == "--include" || strings.HasPrefix(a, "-i") || strings.HasPrefix(la, "--include="):
				return "只读命令拒绝：awk 禁止使用 -i/--include（含 inplace 写文件扩展）。"
			case a == "-l" || a == "--load" || strings.HasPrefix(a, "-l") || strings.HasPrefix(la, "--load="):
				return "只读命令拒绝：awk 禁止使用 -l/--load 加载动态扩展。"
			case a == "-F" || a == "-v":
				i++ // skip field separator or variable assignment value
				continue
			case strings.HasPrefix(a, "-F") || strings.HasPrefix(a, "-v"):
				continue
			case a == "-e" || a == "--source":
				if i+1 >= len(args) {
					return "只读命令拒绝：awk -e 缺少脚本文本。"
				}
				i++
				hasProgram = true
				if reason := validateAwkReadOnlyProgram(args[i]); reason != "" {
					return reason
				}
				continue
			case strings.HasPrefix(a, "-"):
				continue
			}
			if !hasProgram {
				hasProgram = true
				if reason := validateAwkReadOnlyProgram(a); reason != "" {
					return reason
				}
				continue
			}
			if !isAllowedReadOnlyFilePathWithRoots(a, allowedRoots) {
				return fmt.Sprintf("只读命令拒绝：awk 仅允许读取安全只读目录文件，拒绝 %q。", a)
			}
		}

	case "find":
		for _, a := range args {
			la := strings.ToLower(a)
			switch la {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls":
				return fmt.Sprintf("只读命令拒绝：find 禁止使用 %s 参数。", a)
			}
		}

	case "top":
		hasBatch := false
		for _, a := range args {
			if a == "-b" || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsRune(a[1:], 'b')) {
				hasBatch = true
				break
			}
		}
		if !hasBatch {
			return "只读命令拒绝：top 必须携带 -b 批处理参数（如 top -bn1），防止交互阻塞。"
		}

	case "ip":
		for _, a := range args {
			switch strings.ToLower(a) {
			case "add", "del", "delete", "set", "change", "replace", "flush", "monitor", "netns", "tuntap", "xfrm":
				return fmt.Sprintf("只读命令拒绝：ip 禁止执行变更子命令 %q。", a)
			}
		}

	case "systemctl":
		sub := ""
		for _, a := range args {
			if strings.HasPrefix(a, "-") {
				continue
			}
			sub = strings.ToLower(a)
			break
		}
		switch sub {
		case "status", "is-active", "is-enabled", "list-units", "list-unit-files", "list-timers", "cat", "show":
		default:
			return fmt.Sprintf("只读命令拒绝：systemctl 仅允许只读子命令（status/is-active/list-units/cat/show 等），拒绝 %q。", sub)
		}

	case "journalctl":
		for _, a := range args {
			la := strings.ToLower(a)
			if strings.HasPrefix(la, "--vacuum") || la == "--rotate" || la == "--flush" || la == "--relinquish-var" || la == "--sync" || la == "--update-catalog" {
				return fmt.Sprintf("只读命令拒绝：journalctl 禁止使用变更参数 %q。", a)
			}
		}

	case "docker":
		if len(args) == 0 {
			return "只读命令拒绝：docker 缺少只读子命令。"
		}
		sub := strings.ToLower(args[0])
		switch sub {
		case "ps", "images", "logs":
		case "inspect":
			return "只读命令拒绝：请使用专用的脱敏工具 inspect_docker 查看容器配置（禁止原始 docker inspect 以防泄露环境变量密钥）。"
		case "system":
			if len(args) < 2 || strings.ToLower(args[1]) != "df" {
				return "只读命令拒绝：docker system 仅允许 df。"
			}
		case "volume", "network":
			if len(args) < 2 || strings.ToLower(args[1]) != "ls" {
				return fmt.Sprintf("只读命令拒绝：docker %s 仅允许 ls。", sub)
			}
		case "compose":
			if len(args) < 2 || (strings.ToLower(args[1]) != "ps" && strings.ToLower(args[1]) != "ls") {
				return "只读命令拒绝：docker compose 仅允许 ps / ls。"
			}
		case "stats":
			hasNoStream := false
			for _, a := range args[1:] {
				if a == "--no-stream" {
					hasNoStream = true
					break
				}
			}
			if !hasNoStream {
				return "只读命令拒绝：docker stats 必须携带 --no-stream 参数。"
			}
		default:
			return fmt.Sprintf("只读命令拒绝：docker 禁止子命令 %q。", sub)
		}

	case "nginx":
		if len(args) == 0 {
			return "只读命令拒绝：nginx 仅允许 -t / -T / -v / -V。"
		}
		for _, a := range args {
			switch a {
			case "-t", "-T", "-v", "-V":
			default:
				return fmt.Sprintf("只读命令拒绝：nginx 禁止参数 %q。", a)
			}
		}

	case "sed":
		hasExpr := false
		for i := 0; i < len(args); i++ {
			a := args[i]
			la := strings.ToLower(a)
			switch {
			case a == "-i" || strings.HasPrefix(a, "-i") || a == "--in-place" || strings.HasPrefix(la, "--in-place="):
				return "只读命令拒绝：sed 禁止使用 -i/--in-place 原地修改文件。"
			case a == "-f" || a == "--file" || strings.HasPrefix(la, "--file="):
				return "只读命令拒绝：sed 禁止使用 -f/--file 加载外部脚本。"
			case a == "-e" || a == "--expression":
				if i+1 >= len(args) {
					return "只读命令拒绝：sed -e 缺少表达式。"
				}
				i++
				hasExpr = true
				expr := strings.ToLower(args[i])
				if strings.Contains(expr, "w ") || strings.Contains(expr, "w/") || strings.HasSuffix(expr, "e") || strings.Contains(expr, ";e") {
					return "只读命令拒绝：sed 禁止使用写文件或执行命令指令。"
				}
				continue
			case strings.HasPrefix(a, "-"):
				continue
			}
			if !hasExpr {
				hasExpr = true
				expr := strings.ToLower(a)
				if strings.Contains(expr, "w ") || strings.Contains(expr, "w/") || strings.HasSuffix(expr, "e") || strings.Contains(expr, ";e") {
					return "只读命令拒绝：sed 禁止使用写文件或执行命令指令。"
				}
				continue
			}
			if !isAllowedReadOnlyFilePathWithRoots(a, allowedRoots) {
				return fmt.Sprintf("只读命令拒绝：sed 仅允许读取安全只读目录文件，拒绝 %q。", a)
			}
		}

	case "ping", "ping6":
		hasCount := false
		for _, a := range args {
			if a == "-c" || (strings.HasPrefix(a, "-c") && len(a) > 2) {
				hasCount = true
				break
			}
		}
		if !hasCount {
			return "只读命令拒绝：ping 必须携带 -c 次数上限（如 ping -c 3），防止无限阻塞。"
		}

	case "iotop":
		hasBatch := false
		for _, a := range args {
			if a == "-b" || a == "--batch" || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsRune(a[1:], 'b')) {
				hasBatch = true
				break
			}
		}
		if !hasBatch {
			return "只读命令拒绝：iotop 必须携带 -b 批处理参数，防止交互阻塞。"
		}

	case "mtr":
		hasReport := false
		for _, a := range args {
			if a == "-r" || a == "--report" || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsRune(a[1:], 'r')) {
				hasReport = true
				break
			}
		}
		if !hasReport {
			return "只读命令拒绝：mtr 必须携带 -r/--report 非交互参数。"
		}

	case "crontab":
		hasList := false
		for i := 0; i < len(args); i++ {
			a := args[i]
			switch a {
			case "-l":
				hasList = true
			case "-u":
				i++ // allow viewing specific user's crontab
			default:
				return fmt.Sprintf("只读命令拒绝：crontab 仅允许 -l 只读查看，拒绝 %q。", a)
			}
		}
		if !hasList {
			return "只读命令拒绝：crontab 仅允许 -l 只读查看。"
		}

	case "openssl":
		if len(args) == 0 {
			return "只读命令拒绝：openssl 缺少只读子命令。"
		}
		switch strings.ToLower(args[0]) {
		case "x509", "s_client", "version", "ciphers", "verify":
			for _, a := range args[1:] {
				if a == "-out" || a == "-keyout" || strings.HasPrefix(a, "-out=") {
					return "只读命令拒绝：openssl 禁止写入输出文件。"
				}
			}
		default:
			return fmt.Sprintf("只读命令拒绝：openssl 仅允许 x509/s_client/version/ciphers/verify 只读排查，拒绝 %q。", args[0])
		}

	case "sysctl":
		for _, a := range args {
			la := strings.ToLower(a)
			if la == "-w" || la == "--write" || la == "-p" || la == "--load" || la == "--system" || strings.Contains(a, "=") {
				return fmt.Sprintf("只读命令拒绝：sysctl 仅允许只读查询，拒绝修改参数 %q。", a)
			}
		}

	case "fail2ban-client":
		if len(args) == 0 {
			return "只读命令拒绝：fail2ban-client 缺少只读子命令。"
		}
		switch strings.ToLower(args[0]) {
		case "status", "get", "version", "ping":
		default:
			return fmt.Sprintf("只读命令拒绝：fail2ban-client 仅允许 status/get/version/ping，拒绝 %q。", args[0])
		}

	case "dpkg":
		if len(args) == 0 {
			return "只读命令拒绝：dpkg 缺少只读查询参数。"
		}
		allowedDpkg := false
		for _, a := range args {
			switch a {
			case "-l", "--list", "-s", "--status", "-L", "--listfiles", "-S", "--search", "--print-architecture":
				allowedDpkg = true
			case "-i", "--install", "-r", "--remove", "-P", "--purge", "--configure", "--unpack":
				return fmt.Sprintf("只读命令拒绝：dpkg 禁止变更参数 %q。", a)
			}
		}
		if !allowedDpkg {
			return "只读命令拒绝：dpkg 仅允许 -l/-s/-L/-S 只读查询。"
		}

	case "apt", "apt-cache":
		if len(args) == 0 {
			return fmt.Sprintf("只读命令拒绝：%s 缺少只读子命令。", bin)
		}
		switch strings.ToLower(args[0]) {
		case "list", "show", "policy", "search", "depends", "rdepends", "stats":
		default:
			return fmt.Sprintf("只读命令拒绝：%s 仅允许 list/show/policy/search 等只读子命令，拒绝 %q。", bin, args[0])
		}

	case "ufw":
		if len(args) == 0 || strings.ToLower(args[0]) != "status" {
			return "只读命令拒绝：ufw 仅允许 status。"
		}
		for _, a := range args[1:] {
			switch strings.ToLower(a) {
			case "verbose", "numbered":
			default:
				return fmt.Sprintf("只读命令拒绝：ufw status 禁止参数 %q。", a)
			}
		}

	case "curl":
		for i := 0; i < len(args); i++ {
			a := args[i]
			la := strings.ToLower(a)
			switch {
			case a == "-X" || a == "--request":
				if i+1 >= len(args) {
					return "只读命令拒绝：curl -X 缺少方法参数。"
				}
				method := strings.ToUpper(args[i+1])
				if method != "GET" && method != "HEAD" {
					return fmt.Sprintf("只读命令拒绝：curl 禁止使用写方法 %s。", method)
				}
				i++
			case strings.HasPrefix(la, "--request="):
				method := strings.ToUpper(strings.TrimPrefix(a, "--request="))
				if method != "GET" && method != "HEAD" {
					return fmt.Sprintf("只读命令拒绝：curl 禁止使用写方法 %s。", method)
				}
			case a == "-d" || strings.HasPrefix(la, "--data") || a == "-F" || strings.HasPrefix(la, "--form") || a == "-T" || la == "--upload-file" || a == "-O" || la == "--remote-name" || a == "-K" || la == "--config":
				return fmt.Sprintf("只读命令拒绝：curl 禁止使用上传/写文件参数 %q。", a)
			case a == "-o" || a == "--output":
				if i+1 >= len(args) || args[i+1] != "/dev/null" {
					return "只读命令拒绝：curl -o 仅允许输出到 /dev/null。"
				}
				i++
			case strings.HasPrefix(a, "--output="):
				if strings.TrimPrefix(a, "--output=") != "/dev/null" {
					return "只读命令拒绝：curl --output 仅允许输出到 /dev/null。"
				}
			}
		}

	default:
		return fmt.Sprintf("只读命令拒绝：命令 %q 不在只读白名单中。", bin)
	}

	return ""
}

func (s *Server) isHostDebugShellActive(policy *ClaudeHostPolicyRecord, now time.Time) (active bool, remainingSec int) {
	if policy == nil {
		return false, 0
	}
	if policy.PermissionTier == "full_access" {
		return true, 0
	}
	if !policy.DebugShellEnabled || policy.DebugShellExpiresAt == nil {
		return false, 0
	}
	rem := int(policy.DebugShellExpiresAt.Sub(now).Seconds())
	if rem <= 0 {
		return false, 0
	}
	return true, rem
}

func (s *Server) anyHostDebugShellActive(ctx context.Context, now time.Time) bool {
	cfg, err := s.store.GetClaudeConfig(ctx)
	if err != nil || cfg.GlobalWriteKillSwitch {
		return false
	}
	policies, err := s.store.ListClaudeHostPolicies(ctx)
	if err != nil {
		return false
	}
	for _, p := range policies {
		pCopy := p
		if pCopy.PermissionTier != "disabled" {
			if active, _ := s.isHostDebugShellActive(&pCopy, now); active {
				return true
			}
		}
	}
	return false
}

func (s *Server) effectiveHostPolicy(ctx context.Context, hostID string) ClaudeHostPolicyRecord {
	p, err := s.store.GetClaudeHostPolicy(ctx, hostID)
	if err != nil || p == nil {
		return ClaudeHostPolicyRecord{
			HostID:         hostID,
			PermissionTier: "read_only",
		}
	}
	if strings.TrimSpace(p.PermissionTier) == "" {
		p.PermissionTier = "read_only"
	}
	return *p
}

// registerApprovalWaiter registers an in-memory channel for a pending approval ID.
func (s *Server) registerApprovalWaiter(approvalID string) chan string {
	ch := make(chan string, 1)
	s.claudeApprovalMu.Lock()
	if s.claudeApprovalWaiters == nil {
		s.claudeApprovalWaiters = make(map[string]chan string)
	}
	s.claudeApprovalWaiters[approvalID] = ch
	s.claudeApprovalMu.Unlock()
	return ch
}

func (s *Server) unregisterApprovalWaiter(approvalID string) {
	s.claudeApprovalMu.Lock()
	delete(s.claudeApprovalWaiters, approvalID)
	s.claudeApprovalMu.Unlock()
}

func (s *Server) hasApprovalWaiter(approvalID string) bool {
	s.claudeApprovalMu.Lock()
	_, ok := s.claudeApprovalWaiters[approvalID]
	s.claudeApprovalMu.Unlock()
	return ok
}

func (s *Server) notifyApprovalWaiter(approvalID, status string) {
	s.claudeApprovalMu.Lock()
	ch, ok := s.claudeApprovalWaiters[approvalID]
	s.claudeApprovalMu.Unlock()
	if ok {
		select {
		case ch <- status:
		default:
		}
	}
}

// runStreamingSSHCommand executes a remote shell command via the shared SSH transport
// (ssh_client.go), streaming stdout & stderr bytes live into onChunk while collecting bounded output.
func (s *Server) runStreamingSSHCommand(
	ctx context.Context,
	hostID string,
	remoteCmd string,
	timeout time.Duration,
	onChunk func(stream, chunk string),
) (string, error) {
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client, _, err := s.dialHostSSH(execCtx, hostID, terminalSSHDialTimeout)
	if err != nil {
		return "", err
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	defer session.Close()

	stdoutPipe, err := session.StdoutPipe()
	if err != nil {
		return "", err
	}
	stderrPipe, err := session.StderrPipe()
	if err != nil {
		return "", err
	}

	if err := session.Start(remoteCmd); err != nil {
		return "", fmt.Errorf("启动远程命令失败: %w", err)
	}

	var (
		outMu    sync.Mutex
		combined bytes.Buffer
		pipeWG   sync.WaitGroup
	)
	const maxCollectBytes = 256 * 1024
	readPipe := func(streamName string, rd io.Reader) {
		defer pipeWG.Done()
		buf := make([]byte, 4096)
		for {
			n, rerr := rd.Read(buf)
			if n > 0 {
				chunk := string(buf[:n])
				outMu.Lock()
				if combined.Len() < maxCollectBytes {
					remain := maxCollectBytes - combined.Len()
					if len(chunk) > remain {
						combined.WriteString(chunk[:remain])
					} else {
						combined.WriteString(chunk)
					}
				}
				outMu.Unlock()
				if onChunk != nil {
					onChunk(streamName, chunk)
				}
			}
			if rerr != nil {
				return
			}
		}
	}

	pipeWG.Add(2)
	go readPipe("stdout", stdoutPipe)
	go readPipe("stderr", stderrPipe)

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- session.Wait()
	}()

	var runErr error
	select {
	case runErr = <-waitDone:
	case <-execCtx.Done():
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
		_ = client.Close()
		<-waitDone
		runErr = execCtx.Err()
	}

	pipeWG.Wait()
	return combined.String(), runErr
}

// executeClaudeTool runs any tool in the ToolRegistry through the 4-gate authorization
// engine, unconditional kernel guardrails, optional Diff approval workflow, audit logging,
// and the single unified backend terminal stream wrapper for "ssh" executionMode tools.
func (s *Server) executeClaudeTool(
	ctx context.Context,
	toolName string,
	rawArgs json.RawMessage,
	execCtx ClaudeToolExecContext,
) ClaudeToolExecResult {
	startedAt := s.now().UTC()
	mode := claudeToolExecutionMode(toolName)
	outerOnChunk := execCtx.Callbacks.OnChunk

	if mode != "ssh" {
		// Internal control-plane DB/UI tools ("api") NEVER emit terminal chunks.
		execCtx.Callbacks.OnChunk = nil
		res := s.executeClaudeToolInner(ctx, toolName, rawArgs, execCtx)
		res.ExecutionMode = mode
		return res
	}

	cmdHeader := resolveToolCommandHeader(toolName, rawArgs)
	if outerOnChunk == nil {
		res := s.executeClaudeToolInner(ctx, toolName, rawArgs, execCtx)
		res.ExecutionMode = mode
		if strings.TrimSpace(res.Command) == "" {
			res.Command = cmdHeader
		}
		return res
	}

	// Resolve host label ONCE at entry for the unified terminal timeline.
	hostLabel := "ohpd"
	if len(rawArgs) > 0 {
		var argMap map[string]any
		if json.Unmarshal(rawArgs, &argMap) == nil {
			if rawHID, ok := argMap["hostId"].(string); ok {
				hid := strings.TrimSpace(rawHID)
				if hid != "" {
					hostLabel = hid
					if h, herr := s.store.GetHost(ctx, hid, startedAt); herr == nil && h != nil && strings.TrimSpace(h.Name) != "" {
						hostLabel = h.Name
					}
				}
			}
		}
	}
	outerOnChunk("banner", fmt.Sprintf("\r\n\x1b[1;36m$ [%s] %s\x1b[0m\r\n", hostLabel, cmdHeader))

	var streamedBodyBytes atomic.Int64
	var lastByteWasNewline atomic.Bool
	lastByteWasNewline.Store(true)

	execCtx.Callbacks.OnChunk = func(stream, chunk string) {
		if (stream == "stdout" || stream == "stderr") && len(chunk) > 0 {
			if len(strings.TrimSpace(chunk)) > 0 {
				streamedBodyBytes.Add(int64(len(chunk)))
			}
			lastByteWasNewline.Store(chunk[len(chunk)-1] == '\n')
		}
		outerOnChunk(stream, chunk)
	}

	outerOnApprovalRequired := execCtx.Callbacks.OnApprovalRequired
	execCtx.Callbacks.OnApprovalRequired = func(appr protocol.ClaudeApprovalDTO) {
		label := strings.TrimSpace(appr.Summary)
		if label == "" {
			label = appr.ToolName
		}
		outerOnChunk("meta", fmt.Sprintf("\x1b[33m⏳ 等待管理员审批写操作：%s\x1b[0m\r\n", label))
		if outerOnApprovalRequired != nil {
			outerOnApprovalRequired(appr)
		}
	}

	res := s.executeClaudeToolInner(ctx, toolName, rawArgs, execCtx)
	res.ExecutionMode = mode
	if strings.TrimSpace(res.Command) == "" {
		res.Command = cmdHeader
	}

	// Unified exit: if 0 body bytes were streamed live (non-streaming executor RPC,
	// guardrail block, approval rejection, or early SSH connect error), emit bounded output ONCE.
	if streamedBodyBytes.Load() == 0 {
		body := strings.TrimSpace(res.Output)
		if body == "" {
			body = strings.TrimSpace(res.Summary)
		}
		if body != "" {
			const maxFallbackBytes = 4096
			if len(body) > maxFallbackBytes {
				body = truncateUTF8Bytes(body, maxFallbackBytes) + "\n... [更多输出已省略]"
			}
			streamName := "stdout"
			if res.Status == "error" || res.Status == "blocked" || res.Status == "rejected" {
				streamName = "stderr"
			}
			outerOnChunk(streamName, body+"\r\n")
			lastByteWasNewline.Store(true)
		}
	}

	durMs := s.now().UTC().Sub(startedAt).Milliseconds()
	if durMs < 0 {
		durMs = 0
	}
	prefix := ""
	if streamedBodyBytes.Load() > 0 && !lastByteWasNewline.Load() {
		prefix = "\r\n"
	}
	var statusLine string
	switch res.Status {
	case "success":
		statusLine = fmt.Sprintf("%s\x1b[32m✓ 完成 (%dms)\x1b[0m\r\n", prefix, durMs)
	case "rejected":
		statusLine = fmt.Sprintf("%s\x1b[33m⊘ 已由管理员拒绝 (%dms)\x1b[0m\r\n", prefix, durMs)
	default:
		statusLabel := res.Status
		if statusLabel == "" {
			statusLabel = "error"
		}
		statusLine = fmt.Sprintf("%s\x1b[31m✗ %s (%dms)\x1b[0m\r\n", prefix, statusLabel, durMs)
	}
	outerOnChunk("banner", statusLine)

	return res
}

func (s *Server) executeClaudeToolInner(
	ctx context.Context,
	toolName string,
	rawArgs json.RawMessage,
	execCtx ClaudeToolExecContext,
) ClaudeToolExecResult {
	spec, ok := findClaudeToolSpec(toolName)
	if !ok {
		return ClaudeToolExecResult{
			Status:   "error",
			Category: "read",
			Summary:  fmt.Sprintf("未知工具 %q", toolName),
			Output:   fmt.Sprintf("error: unknown tool %q", toolName),
			IsError:  true,
		}
	}

	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage(`{}`)
	}
	var argMap map[string]any
	_ = json.Unmarshal(rawArgs, &argMap)

	hostID := ""
	if toolName != "open_web_ssh" {
		if v, exists := argMap["hostId"]; exists {
			if str, ok := v.(string); ok {
				hostID = strings.TrimSpace(str)
			}
		}
	}

	now := s.now().UTC()
	cfg, err := s.store.GetClaudeConfig(ctx)
	if err != nil {
		return ClaudeToolExecResult{
			Status:   "error",
			Category: spec.Category,
			HostID:   hostID,
			Summary:  "读取 Claude 配置失败",
			Output:   err.Error(),
			IsError:  true,
		}
	}

	var host *protocol.ServerNode
	hostName := hostID
	if hostID != "" {
		h, err := s.store.GetHost(ctx, hostID, now)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return ClaudeToolExecResult{
					Status:   "error",
					Category: spec.Category,
					HostID:   hostID,
					Summary:  fmt.Sprintf("宿主机 %s 不存在", hostID),
					Output:   fmt.Sprintf("host %q not found", hostID),
					IsError:  true,
				}
			}
			return ClaudeToolExecResult{
				Status:   "error",
				Category: spec.Category,
				HostID:   hostID,
				Summary:  "加载宿主机失败",
				Output:   err.Error(),
				IsError:  true,
			}
		}
		host = h
		hostName = h.Name
	}

	recordAudit := func(action string, result protocol.AuditResult, detail string, viaConfirm bool) string {
		aid := NewID("aud")
		auditHostID := hostID
		if auditHostID == "" {
			auditHostID = "global"
		}
		targetLabel := hostName
		if targetLabel == "" {
			targetLabel = toolName
		} else {
			targetLabel = fmt.Sprintf("%s (%s)", hostName, toolName)
		}
		auditCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = s.store.AppendAuditLog(auditCtx, AuditLogInput{
			ID:              aid,
			CreatedAt:       s.now().UTC(),
			Actor:           claudeActorName,
			HostID:          auditHostID,
			TargetType:      "host",
			TargetLabel:     targetLabel,
			Action:          action,
			Result:          result,
			Detail:          truncateString(detail, 500),
			ViaConfirmation: viaConfirm,
		})
		return aid
	}

	// =========================================================================
	// 4-GATE AUTHORIZATION + PERMISSION MATRIX + HARD KERNEL GUARDRAILS
	// =========================================================================

	// Gate 0: DB-backed Capability Permission Matrix (deny / confirm / auto).
	effectiveMode, policyOverridden := s.resolveEffectiveToolPolicy(ctx, spec)
	if effectiveMode == ClaudeToolModeDeny {
		label := spec.Label
		if label == "" {
			label = toolName
		}
		msg := fmt.Sprintf("工具「%s」(%s) 已在「插件与设置 → Claude AI 与权限 → 能力权限矩阵」中被设为禁用，本次调用已拦截。", label, toolName)
		aid := recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false)
		return ClaudeToolExecResult{
			Status:   "blocked",
			Category: spec.Category,
			HostID:   hostID,
			HostName: hostName,
			Summary:  fmt.Sprintf("%s（权限矩阵已禁用）", toolName),
			Output:   msg,
			AuditID:  aid,
			IsError:  true,
		}
	}

	// Gate 1: Global Write Kill Switch blocks ALL write & debug tools unconditionally.
	if (spec.Category == "write" || spec.Category == "debug") && cfg.GlobalWriteKillSwitch {
		msg := "全局 AI 写权限急停开关已开启，已拦截所有写操作与临时调试命令。"
		aid := recordAudit("claude_tool_exec", protocol.AuditResultBlocked, fmt.Sprintf("拦截 %s：%s", toolName, msg), false)
		return ClaudeToolExecResult{
			Status:   "blocked",
			Category: spec.Category,
			HostID:   hostID,
			HostName: hostName,
			Summary:  fmt.Sprintf("%s（全局急停已拦截）", toolName),
			Output:   msg,
			AuditID:  aid,
			IsError:  true,
		}
	}

	// Gate 2 & Gate 3: Per-host policy + Disconnected Iron Rule #3.
	var policy ClaudeHostPolicyRecord
	if hostID != "" {
		policy = s.effectiveHostPolicy(ctx, hostID)
		if policy.PermissionTier == "disabled" {
			msg := fmt.Sprintf("宿主机「%s」已禁用 AI 访问，无法调用工具 %s。", hostName, toolName)
			aid := recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false)
			return ClaudeToolExecResult{
				Status:   "blocked",
				Category: spec.Category,
				HostID:   hostID,
				HostName: hostName,
				Summary:  fmt.Sprintf("%s（主机已禁用 AI）", toolName),
				Output:   msg,
				AuditID:  aid,
				IsError:  true,
			}
		}

		// Gate 3: Disconnected host blocks ALL live SSH tools (read/write/debug — Iron Rule #3).
		if spec.ExecutionMode == "ssh" && host != nil && host.ProbeStatus == protocol.ProbeStatusDisconnected {
			msg := fmt.Sprintf("宿主机「%s」当前已断联，已阻止实时主机/SSH 工具 %s。", hostName, toolName)
			aid := recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false)
			return ClaudeToolExecResult{
				Status:   "blocked",
				Category: spec.Category,
				HostID:   hostID,
				HostName: hostName,
				Summary:  fmt.Sprintf("%s（主机断联拦截）", toolName),
				Output:   msg,
				AuditID:  aid,
				IsError:  true,
			}
		}

		// Gate 2b: Permission tier for write tools.
		if spec.Category == "write" && policy.PermissionTier == "read_only" {
			msg := fmt.Sprintf("宿主机「%s」当前 AI 授权级别为只读（read_only），禁止执行写工具 %s。请在主机设置中调整为 confirm_write 或 full_access。", hostName, toolName)
			aid := recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false)
			return ClaudeToolExecResult{
				Status:   "blocked",
				Category: spec.Category,
				HostID:   hostID,
				HostName: hostName,
				Summary:  fmt.Sprintf("%s（只读策略拦截）", toolName),
				Output:   msg,
				AuditID:  aid,
				IsError:  true,
			}
		}

		// Gate 2c: Plan 2 ssh_debug_exec requires active unexpired debug shell TTL!
		if spec.Category == "debug" {
			active, _ := s.isHostDebugShellActive(&policy, now)
			if !active {
				msg := fmt.Sprintf("宿主机「%s」未开启临时 SSH 调试通道或授权已过期，已阻止执行调试命令。", hostName)
				aid := recordAudit("claude_debug_exec", protocol.AuditResultBlocked, msg, false)
				return ClaudeToolExecResult{
					Status:   "blocked",
					Category: spec.Category,
					HostID:   hostID,
					HostName: hostName,
					Summary:  "ssh_debug_exec（调试通道未开启或已过期）",
					Output:   msg,
					AuditID:  aid,
					IsError:  true,
				}
			}
		}
	}

	// Gate 0b: Read tool explicitly configured as "confirm" in permission matrix
	// requires approval before running (even on full_access hosts).
	if spec.Category == "read" && effectiveMode == ClaudeToolModeConfirm {
		approvalHostName := hostName
		if approvalHostName == "" {
			if spec.Domain == "dns" {
				approvalHostName = "全局域名管理"
			} else {
				approvalHostName = "全局控制面"
			}
		}
		summary := fmt.Sprintf("执行「%s」(%s)", spec.Label, toolName)
		if _, blockedRes := s.maybeAwaitWriteApproval(
			ctx, policy, execCtx, hostID, approvalHostName, toolName, summary,
			sanitizeApprovalArgsJSON(toolName, rawArgs), "", string(rawArgs), true, recordAudit,
		); blockedRes != nil {
			return *blockedRes
		}
	}

	// =========================================================================
	// EXECUTE BY TOOL
	// =========================================================================
	if dnsBtRes, handled := s.executeClaudeDNSAndBaotaTool(ctx, spec, effectiveMode, policy, hostID, hostName, rawArgs, execCtx, now, recordAudit); handled {
		return dnsBtRes
	}
	if opRes, handled := s.executeClaudeOnePanelTool(ctx, spec, effectiveMode, policy, hostID, hostName, rawArgs, execCtx, recordAudit); handled {
		return opRes
	}

	forceWriteConfirm := effectiveMode == ClaudeToolModeConfirm && policyOverridden

	switch toolName {
	case "list_hosts":
		hosts, err := s.store.ListHosts(ctx, now)
		if err != nil {
			return claudeToolErr(spec.Category, "", "", "获取宿主机列表失败", err)
		}
		policies, _ := s.store.ListClaudeHostPolicies(ctx)
		type hostView struct {
			ID               string   `json:"id"`
			Name             string   `json:"name"`
			Region           string   `json:"region"`
			IP               string   `json:"ip"`
			OS               string   `json:"os"`
			ProbeStatus      string   `json:"probeStatus"`
			CPUPct           *float64 `json:"cpuPct"`
			MemUsedGB        *float64 `json:"memUsedGb"`
			MemTotalGB       *float64 `json:"memTotalGb"`
			DiskMaxPct       *float64 `json:"diskMaxPct"`
			ActiveAnomalies  int      `json:"activeAnomalies"`
			PermissionTier   string   `json:"permissionTier"`
			DebugShellActive bool     `json:"debugShellActive"`
		}
		items := make([]hostView, 0, len(hosts))
		for _, h := range hosts {
			p := policies[h.ID]
			tier := p.PermissionTier
			if tier == "" {
				tier = "read_only"
			}
			dbgActive, _ := s.isHostDebugShellActive(&p, now)
			items = append(items, hostView{
				ID:               h.ID,
				Name:             h.Name,
				Region:           h.Region,
				IP:               h.IP,
				OS:               h.OS,
				ProbeStatus:      string(h.ProbeStatus),
				CPUPct:           h.Metrics.CPUPct,
				MemUsedGB:        h.Metrics.MemUsedGB,
				MemTotalGB:       h.Metrics.MemTotalGB,
				DiskMaxPct:       h.Metrics.DiskMaxPct,
				ActiveAnomalies:  len(h.Anomalies),
				PermissionTier:   tier,
				DebugShellActive: dbgActive,
			})
		}
		return claudeToolJSON(spec.Category, "", "", fmt.Sprintf("列出 %d 台宿主机", len(items)), items)

	case "get_host_detail":
		detail, err := s.store.GetHostDetail(ctx, hostID, now, 12)
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "读取宿主机详情失败", err)
		}
		// Compact, high-signal summary (~3-5KB) so LLM sees every anomaly, disk,
		// non-running container, failed systemd unit, nginx site & public port without truncation!
		runningCtrNames := make([]string, 0, 15)
		abnormalCtrs := make([]map[string]any, 0)
		runningCtrCount := 0
		for _, c := range detail.DockerContainers {
			st := strings.ToLower(strings.TrimSpace(c.State))
			hl := strings.ToLower(strings.TrimSpace(c.Health))
			if st == "running" && hl != "unhealthy" {
				runningCtrCount++
				if len(runningCtrNames) < 15 {
					runningCtrNames = append(runningCtrNames, c.Name)
				}
			} else {
				abnormalCtrs = append(abnormalCtrs, map[string]any{
					"name":     c.Name,
					"image":    c.Image,
					"state":    c.State,
					"health":   c.Health,
					"restarts": c.Restarts,
				})
			}
		}

		activeUnits := 0
		failedOrInactiveUnits := make([]map[string]any, 0)
		for _, u := range detail.SystemdUnits {
			st := strings.ToLower(strings.TrimSpace(u.ActiveState))
			sub := strings.ToLower(strings.TrimSpace(u.SubState))
			if st == "active" && sub != "failed" {
				activeUnits++
			} else {
				failedOrInactiveUnits = append(failedOrInactiveUnits, map[string]any{
					"name":        u.Name,
					"activeState": u.ActiveState,
					"subState":    u.SubState,
					"enabled":     u.Enabled,
				})
			}
		}

		nginxSummary := make([]map[string]any, 0, len(detail.NginxSites))
		for _, n := range detail.NginxSites {
			nginxSummary = append(nginxSummary, map[string]any{
				"name":          n.Name,
				"serverNames":   n.ServerNames,
				"status":        n.Status,
				"tlsDaysLeft":   n.TLSDaysLeft,
				"httpCheckCode": n.HTTPCheckCode,
			})
		}

		publicPorts := make([]map[string]any, 0, 25)
		for _, lp := range detail.ListeningPorts {
			if lp.Exposure != "loopback" && len(publicPorts) < 25 {
				publicPorts = append(publicPorts, map[string]any{
					"proto":          lp.Proto,
					"bindAddr":       lp.BindAddr,
					"port":           lp.Port,
					"processName":    lp.ProcessName,
					"containerName":  lp.ContainerName,
					"firewallAction": lp.FirewallAction,
				})
			}
		}

		compact := map[string]any{
			"host":              detail.Host,
			"disks":             detail.Disks,
			"collectorStatuses": detail.CollectorStatuses,
			"docker": map[string]any{
				"total":             len(detail.DockerContainers),
				"running":           runningCtrCount,
				"abnormal":          abnormalCtrs,
				"runningSampleTop15": runningCtrNames,
			},
			"systemd": map[string]any{
				"total":            len(detail.SystemdUnits),
				"active":           activeUnits,
				"failedOrInactive": failedOrInactiveUnits,
			},
			"nginxSites": nginxSummary,
			"network": map[string]any{
				"totalListeningPorts": len(detail.ListeningPorts),
				"publicPorts":         publicPorts,
				"firewallRulesCount":  len(detail.FirewallRules),
			},
			"sshPolicy": detail.SSHPolicy,
			"drillDownHint": "可使用 list_host_processes / read_docker_logs / inspect_host_disk_usage / get_live_network 获取明细",
		}
		return claudeToolJSON(spec.Category, hostID, hostName, fmt.Sprintf("读取宿主机「%s」紧凑详情摘要", hostName), compact)

	case "list_services":
		payload, err := s.store.ListServices(ctx)
		if err != nil {
			return claudeToolErr(spec.Category, "", "", "获取业务服务列表失败", err)
		}
		compactProjects := make([]map[string]any, 0, len(payload.Projects))
		for _, p := range payload.Projects {
			compactProjects = append(compactProjects, map[string]any{
				"id":          p.ID,
				"name":        p.Name,
				"code":        p.Code,
				"environment": p.Environment,
			})
		}
		compactServices := make([]map[string]any, 0, len(payload.Services))
		for _, svc := range payload.Services {
			insts := make([]map[string]any, 0, len(svc.Instances))
			for _, inst := range svc.Instances {
				item := map[string]any{
					"id":             inst.ID,
					"hostId":         inst.HostID,
					"runtimeType":    inst.RuntimeType,
					"targetObjectId": inst.TargetObjectID,
					"status":         inst.Status,
					"port":           inst.Port,
				}
				if inst.ManagedBy != "" {
					item["managedBy"] = inst.ManagedBy
				}
				if inst.ProcessName != "" {
					item["processName"] = inst.ProcessName
				}
				insts = append(insts, item)
			}
			svcEntry := map[string]any{
				"id":                  svc.ID,
				"projectId":           svc.ProjectID,
				"name":                svc.Name,
				"tier":                svc.Tier,
				"runtimeRollupStatus": svc.RuntimeRollupStatus,
				"instances":           insts,
			}
			if svc.EntryCheck.URL != "" {
				svcEntry["entryUrl"] = svc.EntryCheck.URL
				svcEntry["entryStatus"] = svc.EntryCheck.Status
			}
			compactServices = append(compactServices, svcEntry)
		}
		return claudeToolJSON(spec.Category, "", "", fmt.Sprintf("列出 %d 个项目、%d 个业务服务", len(payload.Projects), len(payload.Services)), map[string]any{
			"projects": compactProjects,
			"services": compactServices,
		})

	case "list_domains":
		payload, err := s.store.ListDomains(ctx, now)
		if err != nil {
			return claudeToolErr(spec.Category, "", "", "获取域名资产失败", err)
		}
		return claudeToolJSON(spec.Category, "", "", fmt.Sprintf("列出 %d 个域名、%d 个端点", len(payload.Domains), len(payload.Endpoints)), payload)

	case "list_certificates":
		return s.executeClaudeListCertificates(ctx, spec, now)

	case "read_docker_logs":
		var a struct {
			HostID    string `json:"hostId"`
			Container string `json:"container"`
			Tail      int    `json:"tail"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if a.Tail <= 0 {
			a.Tail = 100
		}
		if a.Tail > 500 {
			a.Tail = 500
		}
		res, err := s.executor.ReadDockerLogs(ctx, hostID, strings.TrimSpace(a.Container), a.Tail)
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, fmt.Sprintf("读取容器 %s 日志失败", a.Container), err)
		}
		joinedLogs := strings.Join(res.Lines, "\n")
		cmdHeader := fmt.Sprintf("docker logs --tail %d %s", a.Tail, a.Container)
		out, trunc := truncateHeadTail(joinedLogs, claudeMaxToolOutputBytes)
		return ClaudeToolExecResult{
			Status:    "success",
			Category:  spec.Category,
			HostID:    hostID,
			HostName:  hostName,
			Summary:   fmt.Sprintf("读取容器 %s 最近 %d 行日志", a.Container, a.Tail),
			Command:   cmdHeader,
			Output:    out,
			Truncated: trunc,
		}

	case "inspect_docker":
		var a struct {
			HostID    string `json:"hostId"`
			Container string `json:"container"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		res, err := s.executor.InspectDockerContainer(ctx, hostID, strings.TrimSpace(a.Container))
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, fmt.Sprintf("检查容器 %s 失败", a.Container), err)
		}
		return claudeToolJSON(spec.Category, hostID, hostName, fmt.Sprintf("检查容器 %s 配置摘要", a.Container), res)

	case "read_compose_file":
		var a struct {
			HostID  string `json:"hostId"`
			Project string `json:"project"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if msg := checkSecretPathViolation(a.Project); msg != "" {
			return claudeToolBlocked(spec.Category, hostID, hostName, "read_compose_file", msg, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false))
		}
		res, err := s.executor.ReadComposeFile(ctx, hostID, strings.TrimSpace(a.Project))
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, fmt.Sprintf("读取 Compose 项目 %s 失败", a.Project), err)
		}
		if msg := checkSecretPathViolation(res.Path); msg != "" {
			return claudeToolBlocked(spec.Category, hostID, hostName, "read_compose_file", msg, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false))
		}
		return claudeToolPrettyJSON(spec.Category, hostID, hostName, fmt.Sprintf("读取 Compose 文件 %s", res.Path), res)

	case "read_systemd_unit":
		var a struct {
			HostID string `json:"hostId"`
			Unit   string `json:"unit"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if msg := checkSecretPathViolation(a.Unit); msg != "" {
			return claudeToolBlocked(spec.Category, hostID, hostName, "read_systemd_unit", msg, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false))
		}
		res, err := s.executor.ReadSystemdUnitFile(ctx, hostID, strings.TrimSpace(a.Unit))
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, fmt.Sprintf("读取 systemd 单元 %s 失败", a.Unit), err)
		}
		return claudeToolPrettyJSON(spec.Category, hostID, hostName, fmt.Sprintf("读取 systemd 单元 %s", res.Unit), res)

	case "read_journalctl":
		var a struct {
			HostID string `json:"hostId"`
			Unit   string `json:"unit"`
			Lines  int    `json:"lines"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		unit := strings.TrimSpace(a.Unit)
		if err := ValidateSystemdUnitName(unit); err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "非法的 systemd 单元名", err)
		}
		lines := a.Lines
		if lines <= 0 {
			lines = 80
		}
		if lines > 300 {
			lines = 300
		}
		cmd := fmt.Sprintf("journalctl -u %s -n %d --no-pager", ShellQuote(unit), lines)
		out, err := s.runStreamingSSHCommand(ctx, hostID, cmd, 20*time.Second, execCtx.Callbacks.OnChunk)
		if err != nil && strings.TrimSpace(out) == "" {
			return claudeToolErr(spec.Category, hostID, hostName, fmt.Sprintf("读取 %s journalctl 日志失败", unit), err)
		}
		trimmed, trunc := truncateHeadTail(out, claudeMaxToolOutputBytes)
		return ClaudeToolExecResult{
			Status:    "success",
			Category:  spec.Category,
			HostID:    hostID,
			HostName:  hostName,
			Summary:   fmt.Sprintf("读取 %s 最近 %d 行 journalctl 日志", unit, lines),
			Command:   cmd,
			Output:    trimmed,
			Truncated: trunc,
		}

	case "list_host_processes":
		res, err := s.executor.ListHostProcesses(ctx, hostID)
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "获取实时进程列表失败", err)
		}
		// Return top 60 processes to stay token-efficient.
		if len(res.Processes) > 60 {
			res.Processes = res.Processes[:60]
		}
		return claudeToolJSON(spec.Category, hostID, hostName, fmt.Sprintf("获取「%s」实时进程（共 %d 个）", hostName, res.TotalCount), res)

	case "get_live_network":
		res, err := s.executor.ReadLiveNetworkState(ctx, hostID)
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "获取实时端口与防火墙状态失败", err)
		}
		return claudeToolJSON(spec.Category, hostID, hostName, fmt.Sprintf("获取「%s」监听端口（%d）与防火墙规则（%d）", hostName, len(res.ListeningPorts), len(res.FirewallRules)), res)

	case "nginx_test":
		cmd := `NGINX_BIN=$(command -v nginx 2>/dev/null || ([ -x /www/server/nginx/sbin/nginx ] && echo /www/server/nginx/sbin/nginx) || echo nginx); "$NGINX_BIN" -t 2>&1`
		out, err := s.runStreamingSSHCommand(ctx, hostID, cmd, 15*time.Second, execCtx.Callbacks.OnChunk)
		trimmed, trunc := truncateHeadTail(out, claudeMaxToolOutputBytes)
		if err != nil {
			return ClaudeToolExecResult{
				Status:    "error",
				Category:  spec.Category,
				HostID:    hostID,
				HostName:  hostName,
				Summary:   "nginx -t 语法检测未通过",
				Command:   "nginx -t",
				Output:    trimmed + "\n" + err.Error(),
				Truncated: trunc,
				IsError:   true,
			}
		}
		return ClaudeToolExecResult{
			Status:    "success",
			Category:  spec.Category,
			HostID:    hostID,
			HostName:  hostName,
			Summary:   "nginx -t 语法检测通过",
			Command:   "nginx -t",
			Output:    trimmed,
			Truncated: trunc,
		}

	case "inspect_host_disk_usage":
		var a struct {
			HostID string   `json:"hostId"`
			Paths  []string `json:"paths"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if len(a.Paths) > 6 {
			a.Paths = a.Paths[:6]
		}
		extraPaths := make([]string, 0, len(a.Paths))
		for _, rawP := range a.Paths {
			p, reason := validateReadOnlyInspectPath(rawP)
			if reason != "" {
				return claudeToolBlocked(spec.Category, hostID, hostName, "inspect_host_disk_usage", reason, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, reason, false))
			}
			extraPaths = append(extraPaths, p)
		}

		var script strings.Builder
		script.WriteString(`echo "=== 1. 文件系统使用率 (df -hT) ===" && df -hT -x tmpfs -x devtmpfs -x overlay -x squashfs 2>/dev/null || df -h 2>/dev/null || true; `)
		script.WriteString(`echo ""; echo "=== 2. Docker 空间占用与悬空镜像 (docker system df) ===" && (command -v docker >/dev/null 2>&1 && (docker system df 2>/dev/null || true; echo "--- Dangling images ---"; docker images -f dangling=true --format '{{.Repository}}:{{.Tag}}\t{{.ID}}\t{{.Size}}' 2>/dev/null | head -n 20 || true) || echo "(未安装 Docker)"); `)
		script.WriteString(`echo ""; echo "=== 3. systemd 日志占用 (journalctl --disk-usage) ===" && (journalctl --disk-usage 2>/dev/null || echo "(不可用)"); `)
		script.WriteString(`echo ""; echo "=== 4. 常见目录占用汇总 ===" && (du -sh /var/log /var/cache/apt /tmp /var/tmp /www/backup /www/wwwlogs /root /opt 2>/dev/null | sort -hr || true); `)
		script.WriteString(`echo ""; echo "=== 5. >20MB 大文件 Top 15 ===" && (find /var/log /tmp /www/wwwlogs /www/backup /root -xdev -type f -size +20M -printf '%s\t%p\n' 2>/dev/null | sort -nr | head -n 15 | awk -F'\t' '{sz=$1; if(sz>=1073741824) printf "%.2f GB\t%s\n", sz/1073741824, $2; else printf "%.1f MB\t%s\n", sz/1048576, $2}' || true)`)
		for _, ep := range extraPaths {
			script.WriteString(fmt.Sprintf(`; echo ""; echo "=== 额外目录: %s ===" && (du -xhd 1 %s 2>/dev/null | sort -hr | head -n 15 || true)`, ep, ShellQuote(ep)))
		}

		rawOut, err := s.runStreamingSSHCommand(ctx, hostID, script.String(), 25*time.Second, execCtx.Callbacks.OnChunk)
		trimmed, trunc := truncateHeadTail(rawOut, claudeMaxToolOutputBytes)
		if err != nil && strings.TrimSpace(trimmed) == "" {
			aid := recordAudit("claude_tool_exec", protocol.AuditResultFailed, fmt.Sprintf("宿主机「%s」只读磁盘巡检失败：%v", hostName, err), false)
			return ClaudeToolExecResult{
				Status:   "error",
				Category: spec.Category,
				HostID:   hostID,
				HostName: hostName,
				Summary:  fmt.Sprintf("宿主机「%s」磁盘深度巡检失败", hostName),
				Command:  "inspect_host_disk_usage",
				Output:   err.Error(),
				AuditID:  aid,
				IsError:  true,
			}
		}
		aid := recordAudit("claude_tool_exec", protocol.AuditResultSuccess, fmt.Sprintf("已完成宿主机「%s」只读磁盘与可清理空间深度巡检（额外目录=%d）。", hostName, len(extraPaths)), false)
		return ClaudeToolExecResult{
			Status:    "success",
			Category:  spec.Category,
			HostID:    hostID,
			HostName:  hostName,
			Summary:   fmt.Sprintf("已完成「%s」磁盘与可清理空间深度巡检", hostName),
			Command:   "df -hT / docker system df / journalctl --disk-usage / du / find >20M",
			Output:    trimmed,
			Truncated: trunc,
			AuditID:   aid,
		}

	case "ssh_readonly_inspect":
		var a struct {
			HostID     string `json:"hostId"`
			Command    string `json:"command"`
			TimeoutSec int    `json:"timeoutSec"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		cmd := strings.TrimSpace(a.Command)
		rules, _ := s.store.ListClaudeCommandRules(ctx)

		// On full_access hosts (when global write kill switch is OFF), enforce L0 redlines
		// AND enabled custom_deny rules; otherwise evaluate full dynamic SSH rule engine
		// (L0 redlines -> custom_deny -> built-in overrides & dynamic roots -> custom_allow_cmd).
		useFullAccessGuard := policy.PermissionTier == "full_access" && !cfg.GlobalWriteKillSwitch
		var approvedID string
		if useFullAccessGuard {
			blockReason := validateDebugShellCommand(cmd)
			if blockReason == "" {
				_, _, _, customDenies := deriveDynamicSSHPolicy(rules)
				if len(customDenies) > 0 {
					var segToks [][]string
					if toks, err := tokenizeShellWords(cmd); err == nil && len(toks) > 0 {
						segToks = [][]string{toks}
					}
					if denyRule, matched := matchCustomDenyRules(cmd, segToks, customDenies); matched {
						blockReason = fmt.Sprintf("命中自定义禁止规则 %q，已拦截执行。", denyRule.Pattern)
					}
				}
			}
			if blockReason != "" {
				aid := recordAudit("claude_tool_exec", protocol.AuditResultBlocked, fmt.Sprintf("安全策略拦截命令（%s）：%s", truncateString(cmd, 120), blockReason), false)
				return ClaudeToolExecResult{
					Status:   "blocked",
					Category: spec.Category,
					HostID:   hostID,
					HostName: hostName,
					Summary:  "ssh_readonly_inspect（安全策略拦截）",
					Command:  cmd,
					Output:   blockReason,
					AuditID:  aid,
					IsError:  true,
				}
			}
		} else {
			evalRes := evaluateSSHCommandRule(cmd, rules)
			switch evalRes.Decision {
			case "blocked":
				aid := recordAudit("claude_tool_exec", protocol.AuditResultBlocked, fmt.Sprintf("命令规则拦截（%s，source=%s）：%s", truncateString(cmd, 120), evalRes.MatchedSource, evalRes.Reason), false)
				return ClaudeToolExecResult{
					Status:   "blocked",
					Category: spec.Category,
					HostID:   hostID,
					HostName: hostName,
					Summary:  "ssh_readonly_inspect（命令白名单拦截）",
					Command:  cmd,
					Output:   evalRes.Reason,
					AuditID:  aid,
					IsError:  true,
				}
			case ClaudeRuleActionRequireConfirm:
				if cfg.GlobalWriteKillSwitch {
					msg := "全局 AI 写权限急停开关已开启，已拦截需审批的自定义 SSH 命令。"
					aid := recordAudit("claude_tool_exec", protocol.AuditResultBlocked, fmt.Sprintf("全局急停拦截自定义命令（%s）：%s", truncateString(cmd, 120), msg), false)
					return ClaudeToolExecResult{
						Status:   "blocked",
						Category: spec.Category,
						HostID:   hostID,
						HostName: hostName,
						Summary:  "ssh_readonly_inspect（全局急停已拦截）",
						Command:  cmd,
						Output:   msg,
						AuditID:  aid,
						IsError:  true,
					}
				}
				summary := fmt.Sprintf("执行自定义审批命令：%s", truncateString(cmd, 80))
				diffAfter := fmt.Sprintf("宿主机: %s (%s)\n匹配规则: %s\n命令: %s", hostName, hostID, evalRes.MatchedRule, cmd)
				var blockedRes *ClaudeToolExecResult
				approvedID, blockedRes = s.maybeAwaitWriteApproval(
					ctx, policy, execCtx, hostID, hostName, toolName, summary,
					string(rawArgs), "", diffAfter, true, recordAudit,
				)
				if blockedRes != nil {
					return *blockedRes
				}
			}
		}

		timeout := 20 * time.Second
		if a.TimeoutSec >= 5 && a.TimeoutSec <= 45 {
			timeout = time.Duration(a.TimeoutSec) * time.Second
		} else if a.TimeoutSec > 45 {
			timeout = 45 * time.Second
		}

		rawOut, err := s.runStreamingSSHCommand(ctx, hostID, cmd, timeout, execCtx.Callbacks.OnChunk)
		trimmed, trunc := truncateHeadTail(rawOut, claudeMaxToolOutputBytes)
		if err != nil {
			aid := recordAudit("claude_tool_exec", protocol.AuditResultFailed, fmt.Sprintf("在「%s」执行只读命令失败：%s（%v）", hostName, truncateString(cmd, 160), err), approvedID != "")
			return ClaudeToolExecResult{
				Status:     "error",
				Category:   spec.Category,
				HostID:     hostID,
				HostName:   hostName,
				Summary:    fmt.Sprintf("只读排查命令退出异常：%s", truncateString(cmd, 60)),
				Command:    cmd,
				Output:     strings.TrimSpace(trimmed + "\n" + err.Error()),
				Truncated:  trunc,
				ApprovalID: approvedID,
				AuditID:    aid,
				IsError:    true,
			}
		}
		aid := recordAudit("claude_tool_exec", protocol.AuditResultSuccess, fmt.Sprintf("在「%s」执行只读排查命令：%s", hostName, truncateString(cmd, 200)), approvedID != "")
		return ClaudeToolExecResult{
			Status:     "success",
			Category:   spec.Category,
			HostID:     hostID,
			HostName:   hostName,
			Summary:    fmt.Sprintf("只读排查：%s", truncateString(cmd, 60)),
			Command:    cmd,
			Output:     trimmed,
			Truncated:  trunc,
			ApprovalID: approvedID,
			AuditID:    aid,
		}

	case "open_web_ssh":
		var a struct {
			HostID         string   `json:"hostId"`
			HostIDs        []string `json:"hostIds"`
			InitialCommand string   `json:"initialCommand"`
			Reason         string   `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)

		initCmd := strings.ReplaceAll(strings.ReplaceAll(a.InitialCommand, "\r", " "), "\n", " ")
		initCmd = strings.TrimSpace(initCmd)
		if runes := []rune(initCmd); len(runes) > 120 {
			initCmd = string(runes[:120])
		}

		webSSHEnabled, _ := s.store.IsPluginEnabled(ctx, webSSHPluginID)
		_, keyErr := s.loadMasterSSHSigner()
		keyReady := keyErr == nil

		// Build deduplicated target host ID list.
		reqIDs := make([]string, 0, len(a.HostIDs)+1)
		seenIDs := make(map[string]struct{})
		addID := func(id string) {
			id = strings.TrimSpace(id)
			if id == "" {
				return
			}
			if _, ok := seenIDs[id]; ok {
				return
			}
			seenIDs[id] = struct{}{}
			reqIDs = append(reqIDs, id)
		}
		addID(a.HostID)
		for _, id := range a.HostIDs {
			addID(id)
		}

		allHosts, _ := s.store.ListHosts(ctx, now)
		hostByID := make(map[string]protocol.ServerNode, len(allHosts))
		for _, h := range allHosts {
			hostByID[h.ID] = h
		}
		if len(reqIDs) == 0 {
			for _, h := range allHosts {
				if h.ProbeStatus == protocol.ProbeStatusDisconnected {
					continue
				}
				pol := s.effectiveHostPolicy(ctx, h.ID)
				if pol.PermissionTier == "disabled" {
					continue
				}
				addID(h.ID)
			}
		}

		targets := make([]protocol.ClaudeOpenWebSshTarget, 0, len(reqIDs))
		readyCount := 0
		primaryHostID := ""
		primaryHostName := ""
		for _, hid := range reqIDs {
			h, exists := hostByID[hid]
			if !exists {
				targets = append(targets, protocol.ClaudeOpenWebSshTarget{
					HostID:      hid,
					HostName:    hid,
					HostStatus:  "unknown",
					Ready:       false,
					RoutePath:   fmt.Sprintf("/hosts/%s?tab=terminal", hid),
					Reason:      "host_not_found",
					ReasonLabel: formatOpenWebSSHReasonLabel("host_not_found"),
				})
				continue
			}
			if primaryHostID == "" {
				primaryHostID = h.ID
				primaryHostName = h.Name
			}
			pol := s.effectiveHostPolicy(ctx, h.ID)
			sshHost, sshPort, sshUser, configured, _ := s.resolveHostTerminalTarget(ctx, h.ID)
			sshTargetStr := ""
			if configured {
				sshTargetStr = fmt.Sprintf("%s@%s:%d", sshUser, sshHost, sshPort)
			}
			t := protocol.ClaudeOpenWebSshTarget{
				HostID:     h.ID,
				HostName:   h.Name,
				HostStatus: string(h.ProbeStatus),
				Ready:      true,
				SSHTarget:  sshTargetStr,
				RoutePath:  fmt.Sprintf("/hosts/%s?tab=terminal", h.ID),
				Reason:     "",
			}
			switch {
			case pol.PermissionTier == "disabled":
				t.Ready = false
				t.Reason = "ai_disabled"
			case !webSSHEnabled:
				t.Ready = false
				t.Reason = "plugin_disabled"
			case h.ProbeStatus == protocol.ProbeStatusDisconnected:
				t.Ready = false
				t.Reason = "host_disconnected"
			case !configured:
				t.Ready = false
				t.Reason = "ssh_not_configured"
			case !keyReady:
				t.Ready = false
				t.Reason = "master_key_missing"
			default:
				readyCount++
			}
			if t.Reason != "" {
				t.ReasonLabel = formatOpenWebSSHReasonLabel(t.Reason)
			}
			targets = append(targets, t)
		}

		uiAction := &protocol.ClaudeToolUIAction{
			Type:                "open_web_ssh",
			WebSSHPluginEnabled: webSSHEnabled,
			InitialCommand:      initCmd,
			Targets:             targets,
		}
		summary := fmt.Sprintf("已生成 %d 台主机的 Web SSH 终端入口（%d 台就绪）", len(targets), readyCount)
		if initCmd != "" {
			summary = fmt.Sprintf("%s · 建议命令：%s", summary, initCmd)
		}
		if len(targets) > 1 {
			primaryHostID = ""
			primaryHostName = ""
		}
		res := claudeToolJSON(spec.Category, primaryHostID, primaryHostName, summary, uiAction)
		res.UIAction = uiAction
		return res

	case "run_host_action":
		var a struct {
			HostID         string            `json:"hostId"`
			ActionCode     string            `json:"actionCode"`
			TargetObjectID string            `json:"targetObjectId"`
			TargetLabel    string            `json:"targetLabel"`
			Params         map[string]string `json:"params"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		normAction := normalizeActionCode(a.ActionCode)
		target := strings.TrimSpace(a.TargetObjectID)
		if target == "" {
			target = strings.TrimSpace(a.TargetLabel)
		}
		// Gate 4: Hard guardrail on protected units/containers & ufw_disable!
		if normAction == "ufw_disable" {
			msg := "安全策略拦截：禁止由 AI 停用宿主机 UFW 防火墙。"
			return claudeToolBlocked(spec.Category, hostID, hostName, "run_host_action", msg, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false))
		}
		if msg := checkProtectedTarget(target); msg != "" {
			return claudeToolBlocked(spec.Category, hostID, hostName, "run_host_action", msg, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false))
		}

		summary := fmt.Sprintf("执行 %s → %s", normAction, target)
		diffBefore := fmt.Sprintf("宿主机: %s (%s)\n动作: %s\n目标: %s", hostName, hostID, normAction, target)
		diffAfter := fmt.Sprintf("将在宿主机 %s 上执行 %s（目标：%s，参数：%s）", hostName, normAction, target, string(rawArgs))

		approvedID, blockedRes := s.maybeAwaitWriteApproval(ctx, policy, execCtx, hostID, hostName, toolName, summary, string(rawArgs), diffBefore, diffAfter, forceWriteConfirm, recordAudit)
		if blockedRes != nil {
			return *blockedRes
		}

		req := protocol.HostActionRequest{
			Actor:           claudeActorName,
			TargetType:      "host",
			TargetObjectID:  target,
			TargetLabel:     target,
			ActionCode:      normAction,
			Params:          a.Params,
			ViaConfirmation: true,
		}
		execRes, err := s.executor.RunHostAction(ctx, hostID, req)
		cmdHeader := fmt.Sprintf("%s %s", normAction, target)
		if err != nil {
			errBody := strings.TrimSpace(execRes.Output + "\n" + err.Error())
			aid := recordAudit("claude_tool_exec", protocol.AuditResultFailed, fmt.Sprintf("%s 失败：%v", summary, err), approvedID != "")
			out, trunc := truncateHeadTail(errBody, claudeMaxToolOutputBytes)
			return ClaudeToolExecResult{
				Status:     "error",
				Category:   spec.Category,
				HostID:     hostID,
				HostName:   hostName,
				Summary:    summary + "（执行失败）",
				Command:    cmdHeader,
				Output:     out,
				Truncated:  trunc,
				ApprovalID: approvedID,
				DiffBefore: diffBefore,
				DiffAfter:  diffAfter,
				AuditID:    aid,
				IsError:    true,
			}
		}
		aid := recordAudit("claude_tool_exec", protocol.AuditResultSuccess, fmt.Sprintf("%s 成功。", summary), approvedID != "")
		out, trunc := truncateHeadTail(execRes.Output, claudeMaxToolOutputBytes)
		if strings.TrimSpace(out) == "" {
			out = "操作已成功执行。"
		}
		return ClaudeToolExecResult{
			Status:     "success",
			Category:   spec.Category,
			HostID:     hostID,
			HostName:   hostName,
			Summary:    summary,
			Command:    cmdHeader,
			Output:     out,
			Truncated:  trunc,
			ApprovalID: approvedID,
			DiffBefore: diffBefore,
			DiffAfter:  diffAfter,
			BackupPath: execRes.BackupPath,
			AuditID:    aid,
		}

	case "write_compose_file":
		var a struct {
			HostID  string `json:"hostId"`
			Project string `json:"project"`
			Content string `json:"content"`
			ApplyUp bool   `json:"applyUp"`
			Reason  string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		project := strings.TrimSpace(a.Project)
		if msg := checkProtectedTarget(project); msg != "" {
			return claudeToolBlocked(spec.Category, hostID, hostName, "write_compose_file", msg, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false))
		}
		if msg := checkSecretPathViolation(project); msg != "" {
			return claudeToolBlocked(spec.Category, hostID, hostName, "write_compose_file", msg, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false))
		}

		// Read existing compose file to generate real Diff!
		diffBefore := ""
		if cur, err := s.executor.ReadComposeFile(ctx, hostID, project); err == nil {
			if msg := checkSecretPathViolation(cur.Path); msg != "" {
				return claudeToolBlocked(spec.Category, hostID, hostName, "write_compose_file", msg, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false))
			}
			diffBefore = cur.Content
		}
		summary := fmt.Sprintf("修改 Compose 编排文件 %s（applyUp=%t）", project, a.ApplyUp)
		approvedID, blockedRes := s.maybeAwaitWriteApproval(ctx, policy, execCtx, hostID, hostName, toolName, summary, string(rawArgs), diffBefore, a.Content, forceWriteConfirm, recordAudit)
		if blockedRes != nil {
			return *blockedRes
		}

		wres, err := s.executor.WriteComposeFile(ctx, hostID, project, protocol.UpdateComposeFileRequest{
			Content:         a.Content,
			ApplyUp:         a.ApplyUp,
			Reason:          a.Reason,
			Actor:           claudeActorName,
			ViaConfirmation: true,
		})
		cmdHeader := fmt.Sprintf("write_compose_file %s (applyUp=%t)", project, a.ApplyUp)
		if err != nil {
			errOut := strings.TrimSpace(wres.Output + "\n" + err.Error())
			aid := recordAudit("claude_tool_exec", protocol.AuditResultFailed, fmt.Sprintf("%s 失败：%v", summary, err), approvedID != "")
			return ClaudeToolExecResult{
				Status:     "error",
				Category:   spec.Category,
				HostID:     hostID,
				HostName:   hostName,
				Summary:    summary + "（失败）",
				Command:    cmdHeader,
				Output:     errOut,
				ApprovalID: approvedID,
				DiffBefore: diffBefore,
				DiffAfter:  a.Content,
				BackupPath: wres.BackupPath,
				AuditID:    aid,
				IsError:    true,
			}
		}
		aid := recordAudit("claude_tool_exec", protocol.AuditResultSuccess, fmt.Sprintf("已更新 Compose %s（路径=%s，备份=%s，applyUp=%t）。", project, wres.Path, wres.BackupPath, wres.Applied), approvedID != "")
		rawMsg := fmt.Sprintf("已写入 %s（备份: %s，applyUp=%t）\n%s", wres.Path, wres.BackupPath, wres.Applied, wres.Output)
		out, trunc := truncateHeadTail(rawMsg, claudeMaxToolOutputBytes)
		return ClaudeToolExecResult{
			Status:     "success",
			Category:   spec.Category,
			HostID:     hostID,
			HostName:   hostName,
			Summary:    summary,
			Command:    cmdHeader,
			Output:     out,
			Truncated:  trunc,
			ApprovalID: approvedID,
			DiffBefore: diffBefore,
			DiffAfter:  a.Content,
			BackupPath: wres.BackupPath,
			AuditID:    aid,
		}

	case "write_systemd_unit":
		var a struct {
			HostID       string `json:"hostId"`
			Unit         string `json:"unit"`
			Content      string `json:"content"`
			DaemonReload bool   `json:"daemonReload"`
			RestartUnit  bool   `json:"restartUnit"`
			Reason       string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		unit := strings.TrimSpace(a.Unit)
		if msg := checkProtectedTarget(unit); msg != "" {
			return claudeToolBlocked(spec.Category, hostID, hostName, "write_systemd_unit", msg, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false))
		}
		if msg := checkSecretPathViolation(unit); msg != "" {
			return claudeToolBlocked(spec.Category, hostID, hostName, "write_systemd_unit", msg, recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false))
		}

		diffBefore := ""
		if cur, err := s.executor.ReadSystemdUnitFile(ctx, hostID, unit); err == nil {
			diffBefore = cur.Content
		}
		summary := fmt.Sprintf("修改 systemd 单元 %s（reload=%t, restart=%t）", unit, a.DaemonReload, a.RestartUnit)
		approvedID, blockedRes := s.maybeAwaitWriteApproval(ctx, policy, execCtx, hostID, hostName, toolName, summary, string(rawArgs), diffBefore, a.Content, forceWriteConfirm, recordAudit)
		if blockedRes != nil {
			return *blockedRes
		}

		wres, err := s.executor.WriteSystemdUnitFile(ctx, hostID, unit, protocol.UpdateSystemdUnitFileRequest{
			Content:         a.Content,
			DaemonReload:    a.DaemonReload,
			RestartUnit:     a.RestartUnit,
			Reason:          a.Reason,
			Actor:           claudeActorName,
			ViaConfirmation: true,
		})
		cmdHeader := fmt.Sprintf("write_systemd_unit %s (reload=%t, restart=%t)", unit, a.DaemonReload, a.RestartUnit)
		if err != nil {
			errOut := strings.TrimSpace(wres.Output + "\n" + err.Error())
			aid := recordAudit("claude_tool_exec", protocol.AuditResultFailed, fmt.Sprintf("%s 失败：%v", summary, err), approvedID != "")
			return ClaudeToolExecResult{
				Status:     "error",
				Category:   spec.Category,
				HostID:     hostID,
				HostName:   hostName,
				Summary:    summary + "（失败）",
				Command:    cmdHeader,
				Output:     errOut,
				ApprovalID: approvedID,
				DiffBefore: diffBefore,
				DiffAfter:  a.Content,
				BackupPath: wres.BackupPath,
				AuditID:    aid,
				IsError:    true,
			}
		}
		aid := recordAudit("claude_tool_exec", protocol.AuditResultSuccess, fmt.Sprintf("已更新 systemd 单元 %s（路径=%s，备份=%s）。", unit, wres.Path, wres.BackupPath), approvedID != "")
		rawMsg := fmt.Sprintf("已写入 %s（备份: %s，reloaded=%t，restarted=%t）\n%s", wres.Path, wres.BackupPath, wres.Reloaded, wres.Restarted, wres.Output)
		out, trunc := truncateHeadTail(rawMsg, claudeMaxToolOutputBytes)
		return ClaudeToolExecResult{
			Status:     "success",
			Category:   spec.Category,
			HostID:     hostID,
			HostName:   hostName,
			Summary:    summary,
			Command:    cmdHeader,
			Output:     out,
			Truncated:  trunc,
			ApprovalID: approvedID,
			DiffBefore: diffBefore,
			DiffAfter:  a.Content,
			BackupPath: wres.BackupPath,
			AuditID:    aid,
		}

	case "ssh_debug_exec":
		var a struct {
			HostID     string `json:"hostId"`
			Command    string `json:"command"`
			TimeoutSec int    `json:"timeoutSec"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		cmd := strings.TrimSpace(a.Command)
		if msg := validateDebugShellCommand(cmd); msg != "" {
			aid := recordAudit("claude_debug_exec", protocol.AuditResultBlocked, fmt.Sprintf("拦截调试命令（%s）：%s", truncateString(cmd, 120), msg), false)
			return ClaudeToolExecResult{
				Status:   "blocked",
				Category: spec.Category,
				HostID:   hostID,
				HostName: hostName,
				Summary:  "ssh_debug_exec（已被安全策略拦截）",
				Command:  cmd,
				Output:   msg,
				AuditID:  aid,
				IsError:  true,
			}
		}

		// Enforce enabled custom_deny rules on ssh_debug_exec too (even on full_access hosts).
		if rules, rerr := s.store.ListClaudeCommandRules(ctx); rerr == nil && len(rules) > 0 {
			_, _, _, customDenies := deriveDynamicSSHPolicy(rules)
			if len(customDenies) > 0 {
				var segToks [][]string
				if toks, err := tokenizeShellWords(cmd); err == nil && len(toks) > 0 {
					segToks = [][]string{toks}
				}
				if denyRule, matched := matchCustomDenyRules(cmd, segToks, customDenies); matched {
					msg := fmt.Sprintf("命中自定义禁止规则 %q，已拦截执行。", denyRule.Pattern)
					aid := recordAudit("claude_debug_exec", protocol.AuditResultBlocked, fmt.Sprintf("拦截调试命令（%s）：%s", truncateString(cmd, 120), msg), false)
					return ClaudeToolExecResult{
						Status:   "blocked",
						Category: spec.Category,
						HostID:   hostID,
						HostName: hostName,
						Summary:  "ssh_debug_exec（自定义黑名单拦截）",
						Command:  cmd,
						Output:   msg,
						AuditID:  aid,
						IsError:  true,
					}
				}
			}
		}

		var dbgApprovedID string
		if forceWriteConfirm {
			summary := fmt.Sprintf("执行临时 SSH 调试命令：%s", truncateString(cmd, 60))
			diffAfter := fmt.Sprintf("宿主机: %s (%s)\n调试命令: %s", hostName, hostID, cmd)
			var blockedRes *ClaudeToolExecResult
			dbgApprovedID, blockedRes = s.maybeAwaitWriteApproval(
				ctx, policy, execCtx, hostID, hostName, toolName, summary,
				string(rawArgs), "", diffAfter, true, recordAudit,
			)
			if blockedRes != nil {
				return *blockedRes
			}
		}

		timeout := claudeDebugDefaultTimeout
		if a.TimeoutSec >= 5 && a.TimeoutSec <= 60 {
			timeout = time.Duration(a.TimeoutSec) * time.Second
		} else if a.TimeoutSec > 60 {
			timeout = claudeDebugMaxTimeout
		}

		rawOut, err := s.runStreamingSSHCommand(ctx, hostID, cmd, timeout, execCtx.Callbacks.OnChunk)
		trimmed, trunc := truncateHeadTail(rawOut, claudeMaxToolOutputBytes)
		if err != nil {
			aid := recordAudit("claude_debug_exec", protocol.AuditResultFailed, fmt.Sprintf("执行调试命令失败：%s（%v）", truncateString(cmd, 160), err), dbgApprovedID != "")
			return ClaudeToolExecResult{
				Status:     "error",
				Category:   spec.Category,
				HostID:     hostID,
				HostName:   hostName,
				Summary:    fmt.Sprintf("调试命令退出异常：%s", truncateString(cmd, 60)),
				Command:    cmd,
				Output:     strings.TrimSpace(trimmed + "\n" + err.Error()),
				Truncated:  trunc,
				ApprovalID: dbgApprovedID,
				AuditID:    aid,
				IsError:    true,
			}
		}
		aid := recordAudit("claude_debug_exec", protocol.AuditResultSuccess, fmt.Sprintf("在「%s」执行临时调试命令：%s", hostName, truncateString(cmd, 200)), dbgApprovedID != "")
		return ClaudeToolExecResult{
			Status:     "success",
			Category:   spec.Category,
			HostID:     hostID,
			HostName:   hostName,
			Summary:    fmt.Sprintf("执行临时调试命令：%s", truncateString(cmd, 60)),
			Command:    cmd,
			Output:     trimmed,
			Truncated:  trunc,
			ApprovalID: dbgApprovedID,
			AuditID:    aid,
		}
	}

	return ClaudeToolExecResult{
		Status:   "error",
		Category: spec.Category,
		Summary:  "未实现的工具",
		Output:   fmt.Sprintf("unimplemented tool %q", toolName),
		IsError:  true,
	}
}

// maybeAwaitWriteApproval enforces interactive approval when permissionTier == "confirm_write"
// or when forceConfirm is true (explicit permission matrix "confirm", DNS/Baota writes, or
// custom_allow_cmd with action="require_confirm").
// Returns (approvalID, nil) when authorized to proceed, or ("", blockedOrRejectedResult) when stopped.
func (s *Server) maybeAwaitWriteApproval(
	ctx context.Context,
	policy ClaudeHostPolicyRecord,
	execCtx ClaudeToolExecContext,
	hostID, hostName, toolName, summary, argsJSON, diffBefore, diffAfter string,
	forceConfirm bool,
	recordAudit func(action string, result protocol.AuditResult, detail string, viaConfirm bool) string,
) (string, *ClaudeToolExecResult) {
	if !forceConfirm && policy.PermissionTier == "full_access" {
		return "", nil
	}
	displayTarget := strings.TrimSpace(hostName)
	if displayTarget == "" {
		displayTarget = "全局控制面"
	}
	if !execCtx.Interactive {
		msg := fmt.Sprintf("目标「%s」的操作「%s」需要人工审批确认，无状态 MCP 调用无法跳过审批。请前往 OH Pilot Web 面板通过 Diff 审批卡片执行，或在「Claude AI 与权限」中调整策略。", displayTarget, summary)
		aid := recordAudit("claude_tool_exec", protocol.AuditResultBlocked, msg, false)
		res := ClaudeToolExecResult{
			Status:     "blocked",
			Category:   "write",
			HostID:     hostID,
			HostName:   displayTarget,
			Summary:    summary + "（需要面板 Diff 审批）",
			Output:     msg,
			DiffBefore: diffBefore,
			DiffAfter:  diffAfter,
			AuditID:    aid,
			IsError:    true,
		}
		return "", &res
	}

	apprID := NewID("appr")
	appr := protocol.ClaudeApprovalDTO{
		ID:         apprID,
		SessionID:  execCtx.SessionID,
		MessageID:  execCtx.MessageID,
		ToolCallID: execCtx.ToolCallID,
		HostID:     hostID,
		HostName:   displayTarget,
		ToolName:   toolName,
		Summary:    summary,
		ArgsJSON:   argsJSON,
		DiffBefore: diffBefore,
		DiffAfter:  diffAfter,
		Status:     "pending",
	}
	savedAppr, err := s.store.CreateClaudeApproval(ctx, appr, s.now().UTC())
	if err != nil {
		res := ClaudeToolExecResult{
			Status:   "error",
			Category: "write",
			HostID:   hostID,
			HostName: hostName,
			Summary:  summary + "（创建审批单失败）",
			Output:   err.Error(),
			IsError:  true,
		}
		return "", &res
	}

	waitCh := s.registerApprovalWaiter(apprID)
	defer s.unregisterApprovalWaiter(apprID)

	if execCtx.Callbacks.OnApprovalRequired != nil {
		execCtx.Callbacks.OnApprovalRequired(*savedAppr)
	}

	timer := time.NewTimer(claudeApprovalWaitTimeout)
	defer timer.Stop()

	var finalStatus string
	select {
	case decision := <-waitCh:
		finalStatus = decision
	case <-ctx.Done():
		finalStatus = "expired"
		bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, _ = s.store.DecideClaudeApproval(bgCtx, apprID, "expired", s.now().UTC())
		cancel()
	case <-timer.C:
		finalStatus = "expired"
		bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, _ = s.store.DecideClaudeApproval(bgCtx, apprID, "expired", s.now().UTC())
		cancel()
	}

	if execCtx.Callbacks.OnApprovalResolved != nil {
		execCtx.Callbacks.OnApprovalResolved(apprID, finalStatus)
	}

	if finalStatus == "approved" {
		return apprID, nil
	}

	statusOut := "rejected"
	msg := "运维人员已拒绝此次变更审批，操作未执行。"
	if finalStatus == "expired" {
		statusOut = "blocked"
		msg = "变更审批已超时或会话已中断，操作未执行。"
	}
	aid := recordAudit("claude_approval_decision", protocol.AuditResultBlocked, fmt.Sprintf("审批单 %s（%s）结果：%s。", apprID, summary, finalStatus), false)
	res := ClaudeToolExecResult{
		Status:     statusOut,
		Category:   "write",
		HostID:     hostID,
		HostName:   hostName,
		Summary:    summary,
		Output:     msg,
		ApprovalID: apprID,
		DiffBefore: diffBefore,
		DiffAfter:  diffAfter,
		AuditID:    aid,
		IsError:    true,
	}
	return "", &res
}

func claudeToolJSON(category, hostID, hostName, summary string, payload any) ClaudeToolExecResult {
	b, _ := json.Marshal(payload)
	out, trunc := truncateHeadTail(string(b), claudeMaxToolOutputBytes)
	return ClaudeToolExecResult{
		Status:    "success",
		Category:  category,
		HostID:    hostID,
		HostName:  hostName,
		Summary:   summary,
		Output:    out,
		Truncated: trunc,
	}
}

func claudeToolPrettyJSON(category, hostID, hostName, summary string, payload any) ClaudeToolExecResult {
	b, _ := json.MarshalIndent(payload, "", "  ")
	out, trunc := truncateHeadTail(string(b), claudeMaxToolOutputBytes)
	return ClaudeToolExecResult{
		Status:    "success",
		Category:  category,
		HostID:    hostID,
		HostName:  hostName,
		Summary:   summary,
		Output:    out,
		Truncated: trunc,
	}
}

func claudeToolErr(category, hostID, hostName, summary string, err error) ClaudeToolExecResult {
	return ClaudeToolExecResult{
		Status:   "error",
		Category: category,
		HostID:   hostID,
		HostName: hostName,
		Summary:  summary,
		Output:   err.Error(),
		IsError:  true,
	}
}

func formatOpenWebSSHReasonLabel(reason string) string {
	switch strings.TrimSpace(reason) {
	case "ai_disabled":
		return "已禁用 AI 访问"
	case "plugin_disabled":
		return "Web SSH 插件未启用"
	case "host_disconnected":
		return "主机当前断联"
	case "ssh_not_configured":
		return "未配置 SSH 连接"
	case "master_key_missing":
		return "主控端 SSH 私钥缺失"
	case "host_not_found":
		return "宿主机不存在"
	default:
		return reason
	}
}

func claudeToolBlocked(category, hostID, hostName, toolName, msg, auditID string) ClaudeToolExecResult {
	return ClaudeToolExecResult{
		Status:   "blocked",
		Category: category,
		HostID:   hostID,
		HostName: hostName,
		Summary:  fmt.Sprintf("%s（已被安全策略拦截）", toolName),
		Output:   msg,
		AuditID:  auditID,
		IsError:  true,
	}
}

var (
	claudePEMPrivateKeyBlockRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	claudePEMPrivateKeyTailRe  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*$`)
	claudeInlineSecretAssignRe = regexp.MustCompile(`(?i)\b(authorization:\s*bearer\s+|bearer\s+|token[=:\s]+|password[=:\s]+|passwd[=:\s]+|secret[=:\s]+|api[_-]?key[=:\s]+|eab[_-]?hmac[_-]?key[=:\s]+|eab[=:\s]+)([^\s"'` + "`" + `,;]+)`)
)

func extractCustomShellSecretFragments(cmd string, skipSet map[string]struct{}) []string {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return nil
	}
	out := []string{trimmed}
	// Split on shell separators/whitespace while keeping tokens inspectable.
	fields := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == ';' || r == '|' || r == '&'
	})
	secretFlags := map[string]bool{
		"--auth":          true,
		"--authorization": true,
		"--token":         true,
		"--secret":        true,
		"--password":      true,
		"--passwd":        true,
		"--api-key":       true,
		"--apikey":        true,
		"--key":           true,
		"-h":              true,
		"-u":              true,
		"--user":          true,
		"bearer":          true,
		"basic":           true,
	}
	prevSecretFlag := false
	for _, rawTok := range fields {
		tok := strings.Trim(rawTok, `"'`+"`")
		if tok == "" {
			prevSecretFlag = false
			continue
		}
		lowerTok := strings.ToLower(tok)
		if _, skip := skipSet[lowerTok]; !skip {
			if eq := strings.IndexByte(tok, '='); eq > 0 && eq < len(tok)-1 {
				out = append(out, tok)
				val := strings.Trim(tok[eq+1:], `"'`+"`")
				if len(val) >= 4 {
					if _, skipVal := skipSet[strings.ToLower(val)]; !skipVal {
						out = append(out, val)
					}
				}
			} else if prevSecretFlag && len(tok) >= 4 {
				out = append(out, tok)
			} else if strings.HasPrefix(tok, "/") && len(tok) > 1 {
				out = append(out, tok)
				if base := path.Base(tok); len(base) >= 4 && base != "." && base != "/" {
					if _, skipBase := skipSet[strings.ToLower(base)]; !skipBase {
						out = append(out, base)
					}
				}
			} else if len(tok) >= 12 {
				out = append(out, tok)
			}
		}
		prevSecretFlag = secretFlags[lowerTok]
	}
	return out
}

func scrubClaudeCertificateText(text string, secrets []string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	cleaned := claudePEMPrivateKeyBlockRe.ReplaceAllString(text, "[REDACTED_PEM]")
	cleaned = claudePEMPrivateKeyTailRe.ReplaceAllString(cleaned, "[REDACTED_PEM]")
	for _, secret := range secrets {
		if secret != "" {
			cleaned = strings.ReplaceAll(cleaned, secret, "[REDACTED]")
		}
	}
	cleaned = claudeInlineSecretAssignRe.ReplaceAllString(cleaned, "${1}[REDACTED]")
	cleaned = scrubCertSecretText(cleaned)
	return cleaned
}

func (s *Server) collectClaudeCertificateSecretsToScrub(
	ctx context.Context,
	certs []ManagedCertificateRecord,
	targets []CertificateDeployTargetRecord,
	acmeMap map[string]ACMEAccountRecord,
	dnsMap map[string]DNSProviderAccountRecord,
	hostMap map[string]protocol.ServerNode,
) []string {
	skipSet := make(map[string]struct{}, len(certs)*2+len(hostMap)*2)
	for _, c := range certs {
		for _, d := range c.Domains {
			skipSet[strings.ToLower(strings.TrimSpace(d))] = struct{}{}
		}
	}
	for id, h := range hostMap {
		skipSet[strings.ToLower(strings.TrimSpace(id))] = struct{}{}
		skipSet[strings.ToLower(strings.TrimSpace(h.Name))] = struct{}{}
	}

	seen := make(map[string]struct{})
	addSecret := func(val string) {
		v := strings.TrimSpace(val)
		if v == "" {
			return
		}
		if _, exists := seen[v]; exists {
			return
		}
		seen[v] = struct{}{}
	}
	addPEMLines := func(pemText string) {
		if strings.TrimSpace(pemText) == "" {
			return
		}
		addSecret(pemText)
		for _, line := range strings.Split(pemText, "\n") {
			trimmed := strings.TrimSpace(line)
			if len(trimmed) >= 16 && !strings.HasPrefix(trimmed, "-----") {
				addSecret(trimmed)
			}
		}
	}

	if secKey, err := s.btSecretKey(); err == nil {
		for _, c := range certs {
			if strings.TrimSpace(c.PrivkeyPEMEnc) != "" {
				if pemText, dErr := btpanel.DecryptAPIKey(secKey, c.PrivkeyPEMEnc); dErr == nil {
					addPEMLines(pemText)
				}
			}
		}
		for _, a := range acmeMap {
			if strings.TrimSpace(a.AccountKeyEnc) != "" {
				if pemText, dErr := btpanel.DecryptAPIKey(secKey, a.AccountKeyEnc); dErr == nil {
					addPEMLines(pemText)
				}
			}
			if strings.TrimSpace(a.EABHMACKeyEnc) != "" {
				if eabVal, dErr := btpanel.DecryptAPIKey(secKey, a.EABHMACKeyEnc); dErr == nil {
					addSecret(eabVal)
				}
			}
		}
		for _, d := range dnsMap {
			for _, encVal := range d.SecretsEnc {
				if strings.TrimSpace(encVal) != "" {
					if plain, dErr := btpanel.DecryptAPIKey(secKey, encVal); dErr == nil {
						addSecret(plain)
					}
				}
			}
		}
		checkedHosts := make(map[string]struct{})
		for _, t := range targets {
			hid := strings.TrimSpace(t.HostID)
			if hid == "" {
				continue
			}
			if _, ok := checkedHosts[hid]; ok {
				continue
			}
			checkedHosts[hid] = struct{}{}
			if btRec, bErr := s.store.GetBtBinding(ctx, hid); bErr == nil && btRec != nil && strings.TrimSpace(btRec.APIKeyEnc) != "" {
				if plain, dErr := btpanel.DecryptAPIKey(secKey, btRec.APIKeyEnc); dErr == nil {
					addSecret(plain)
				}
			}
			if opRec, oErr := s.store.GetPluginSetting(ctx, onePanelPluginID, hid); oErr == nil && opRec != nil {
				for _, encVal := range opRec.SecretsEnc {
					if strings.TrimSpace(encVal) != "" {
						if plain, dErr := btpanel.DecryptAPIKey(secKey, encVal); dErr == nil {
							addSecret(plain)
						}
					}
				}
			}
		}
	}

	for _, t := range targets {
		if t.TargetType != protocol.CertDeployTargetTypeManagedHostFile || len(t.ConfigJSON) == 0 {
			continue
		}
		var cfg protocol.ManagedHostFileTargetConfig
		if err := json.Unmarshal(t.ConfigJSON, &cfg); err == nil && strings.TrimSpace(cfg.CustomShellCommand) != "" {
			for _, frag := range extractCustomShellSecretFragments(cfg.CustomShellCommand, skipSet) {
				addSecret(frag)
			}
		}
	}

	secrets := make([]string, 0, len(seen))
	for sVal := range seen {
		secrets = append(secrets, sVal)
	}
	sort.Slice(secrets, func(i, j int) bool {
		return len(secrets[i]) > len(secrets[j])
	})
	return secrets
}

func (s *Server) executeClaudeListCertificates(
	ctx context.Context,
	spec ClaudeToolSpec,
	now time.Time,
) ClaudeToolExecResult {
	enabled, err := s.store.IsPluginEnabled(ctx, certificatesPluginID)
	if err != nil {
		return claudeToolErr(spec.Category, "", "", "检查自动证书插件状态失败", err)
	}
	if !enabled {
		return claudeToolJSON(spec.Category, "", "", "自动证书（certificates）插件当前已停用", map[string]any{
			"pluginEnabled": false,
			"pluginId":      certificatesPluginID,
			"message":       "自动证书（certificates）插件当前已停用，无法查询托管证书列表。如需查询，请先在插件中心启用「自动证书」插件。",
		})
	}

	records, err := s.store.ListManagedCertificates(ctx)
	if err != nil {
		return claudeToolErr(spec.Category, "", "", "获取托管证书列表失败", err)
	}
	allTargets, err := s.store.ListAllCertificateDeployTargets(ctx)
	if err != nil {
		return claudeToolErr(spec.Category, "", "", "获取证书部署目标失败", err)
	}

	acmeMap, dnsMap := s.loadCertLookupMaps(ctx)
	hostMap := s.loadHostNodeMap(ctx, now)
	secretsToScrub := s.collectClaudeCertificateSecretsToScrub(ctx, records, allTargets, acmeMap, dnsMap, hostMap)

	targetsByCert := make(map[string][]CertificateDeployTargetRecord, len(records))
	for _, t := range allTargets {
		targetsByCert[t.ManagedCertificateID] = append(targetsByCert[t.ManagedCertificateID], t)
	}

	dtos := make([]protocol.ManagedCertificateDTO, 0, len(records))
	safeCerts := make([]map[string]any, 0, len(records))
	for i := range records {
		rec := &records[i]
		certTargets := targetsByCert[rec.ID]
		dto := s.buildManagedCertificateDTO(rec, acmeMap, dnsMap, now)
		dto.TargetSummary = summarizeCertTargets(certTargets, rec.CertFingerprint)
		dtos = append(dtos, dto)

		safeTargets := make([]map[string]any, 0, len(certTargets))
		for _, t := range certTargets {
			tDTO := buildCertificateDeployTargetDTO(t, hostMap, rec.CertFingerprint)
			needsCatchup := targetNeedsCatchup(t, rec)
			item := map[string]any{
				"id":             tDTO.ID,
				"name":           tDTO.Name,
				"targetType":     tDTO.TargetType,
				"hostId":         tDTO.HostID,
				"enabled":        tDTO.Enabled,
				"status":         tDTO.Status,
				"needsSync":      tDTO.NeedsSync,
				"needsCatchup":   needsCatchup,
				"pendingCatchup": needsCatchup,
			}
			if tDTO.HostName != "" {
				item["hostName"] = tDTO.HostName
			}
			if tDTO.HostProbeStatus != "" {
				item["hostProbeStatus"] = tDTO.HostProbeStatus
			}
			if tDTO.LastDeployedAt != "" {
				item["lastDeployedAt"] = tDTO.LastDeployedAt
			}
			if cleanedErr := scrubClaudeCertificateText(tDTO.LastError, secretsToScrub); cleanedErr != "" {
				item["lastError"] = cleanedErr
			}
			safeTargets = append(safeTargets, item)
		}

		certEntry := map[string]any{
			"id":                  dto.ID,
			"name":                dto.Name,
			"domains":             dto.Domains,
			"status":              dto.Status,
			"hasCertificate":      dto.HasCertificate,
			"keyAlgorithm":        dto.KeyAlgorithm,
			"validationMode":      dto.ValidationMode,
			"daysLeft":            dto.DaysLeft,
			"autoRenew":           dto.AutoRenew,
			"renewBeforeDays":     dto.RenewBeforeDays,
			"consecutiveFailures": dto.ConsecutiveFailures,
			"targetSummary":       dto.TargetSummary,
			"targets":             safeTargets,
		}
		if dto.ACMEAccountName != "" {
			certEntry["acmeAccountName"] = dto.ACMEAccountName
		}
		if dto.ACMECAProvider != "" {
			certEntry["acmeCaProvider"] = dto.ACMECAProvider
		}
		if dto.RegisteredDomainID != "" {
			certEntry["registeredDomainId"] = dto.RegisteredDomainID
		}
		if dto.HostnameEndpointID != "" {
			certEntry["hostnameEndpointId"] = dto.HostnameEndpointID
		}
		if dto.CertIssuer != "" {
			certEntry["issuer"] = dto.CertIssuer
		}
		if dto.CertSerial != "" {
			certEntry["certSerial"] = dto.CertSerial
		}
		if dto.CertFingerprint != "" {
			certEntry["certFingerprint"] = dto.CertFingerprint
		}
		if dto.CertNotBefore != "" {
			certEntry["notBefore"] = dto.CertNotBefore
		}
		if dto.CertNotAfter != "" {
			certEntry["notAfter"] = dto.CertNotAfter
		}
		if dto.LastIssuedAt != "" {
			certEntry["lastIssuedAt"] = dto.LastIssuedAt
		}
		if cleanedErr := scrubClaudeCertificateText(dto.LastError, secretsToScrub); cleanedErr != "" {
			certEntry["lastError"] = cleanedErr
		}
		if dto.NextRetryAt != "" {
			certEntry["nextRetryAt"] = dto.NextRetryAt
		}
		safeCerts = append(safeCerts, certEntry)
	}

	summary := summarizeManagedCertificates(dtos)
	summaryMsg := fmt.Sprintf(
		"列出 %d 张托管证书（已签发 %d，即将到期 %d，签发失败 %d，待补发目标 %d，下发失败目标 %d）",
		summary.Total,
		summary.Issued,
		summary.ExpiringSoon,
		summary.IssueFailed,
		summary.PendingCatchup,
		summary.DeployFailed,
	)
	return claudeToolJSON(spec.Category, "", "", summaryMsg, map[string]any{
		"pluginEnabled": true,
		"summary":       summary,
		"certificates":  safeCerts,
	})
}
