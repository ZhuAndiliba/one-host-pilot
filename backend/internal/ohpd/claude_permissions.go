package ohpd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	ClaudeToolModeAuto    = "auto"
	ClaudeToolModeConfirm = "confirm"
	ClaudeToolModeDeny    = "deny"

	ClaudeRuleTypeBuiltinCmdOverride = "builtin_cmd_override"
	ClaudeRuleTypeCustomAllowCmd     = "custom_allow_cmd"
	ClaudeRuleTypeReadonlyRoot       = "readonly_root"
	ClaudeRuleTypeCustomDeny         = "custom_deny"

	ClaudeRuleActionAllowAuto      = "allow_auto"
	ClaudeRuleActionRequireConfirm = "require_confirm"
	ClaudeRuleActionDeny           = "deny"
)

type claudeDomainMeta struct {
	ID          string
	Label       string
	Description string
}

var claudeDomainOrder = []claudeDomainMeta{
	{
		ID:          "host_read",
		Label:       "主机与服务巡检",
		Description: "只读查询宿主机状态、容器日志、配置文件、实时进程与网络快照",
	},
	{
		ID:          "host_ops",
		Label:       "服务与配置运维",
		Description: "执行白名单容器/服务重启、防火墙变更及 Compose / systemd 配置更新",
	},
	{
		ID:          "dns",
		Label:       "域名与 DNS",
		Description: "查询公网 DNS 记录与站点探测，或经审批增删改 Cloudflare / 阿里云 / 腾讯云解析",
	},
	{
		ID:          "bt_panel",
		Label:       "宝塔面板联动",
		Description: "查询宝塔网站列表、创建反向代理站点及配置/复用 SSL 证书",
	},
	{
		ID:          "one_panel",
		Label:       "1Panel 面板联动",
		Description: "通过 1Panel 官方 API 管理应用、网站、计划任务、防火墙与数据库备份",
	},
	{
		ID:          "ssh",
		Label:       "SSH 命令通道",
		Description: "通过白名单只读排查命令或临时 SSH 调试通道执行宿主机诊断",
	},
}

type claudeBuiltinCmdMeta struct {
	Name        string
	Group       string
	Description string
}

var claudeBuiltinCommandsCatalog = []claudeBuiltinCmdMeta{
	// 文件与文本
	{Name: "cat", Group: "文件与文本", Description: "读取白名单只读目录内的文件内容"},
	{Name: "head", Group: "文件与文本", Description: "查看白名单只读目录文件开头行"},
	{Name: "tail", Group: "文件与文本", Description: "查看白名单只读目录文件末尾行"},
	{Name: "grep", Group: "文件与文本", Description: "按模式检索日志与文本内容"},
	{Name: "egrep", Group: "文件与文本", Description: "扩展正则检索日志与文本"},
	{Name: "fgrep", Group: "文件与文本", Description: "固定字符串检索日志与文本"},
	{Name: "find", Group: "文件与文本", Description: "只读查找文件（禁止 -delete/-exec）"},
	{Name: "ls", Group: "文件与文本", Description: "列出目录内容与权限元数据"},
	{Name: "stat", Group: "文件与文本", Description: "查看文件大小、权限与时间戳"},
	{Name: "file", Group: "文件与文本", Description: "识别文件类型"},
	{Name: "wc", Group: "文件与文本", Description: "统计行数、词数与字节数"},
	{Name: "sort", Group: "文件与文本", Description: "对文本输出排序（禁止 -o 写文件）"},
	{Name: "uniq", Group: "文件与文本", Description: "过滤或统计相邻重复行"},
	{Name: "cut", Group: "文件与文本", Description: "按列或分隔符裁剪文本"},
	{Name: "tr", Group: "文件与文本", Description: "字符替换或压缩空白"},
	{Name: "awk", Group: "文件与文本", Description: "只读文本提取（禁止 system/写文件）"},
	{Name: "sed", Group: "文件与文本", Description: "只读文本过滤（禁止 -i 原地修改）"},
	{Name: "nl", Group: "文件与文本", Description: "为文本添加行号"},
	{Name: "column", Group: "文件与文本", Description: "表格化对齐列输出"},
	{Name: "paste", Group: "文件与文本", Description: "按列合并文本行"},
	{Name: "echo", Group: "文件与文本", Description: "输出文本或分隔标记"},
	{Name: "printf", Group: "文件与文本", Description: "格式化输出文本"},
	{Name: "realpath", Group: "文件与文本", Description: "解析规范绝对路径"},
	{Name: "readlink", Group: "文件与文本", Description: "查看符号链接目标"},
	{Name: "basename", Group: "文件与文本", Description: "提取路径文件名"},
	{Name: "dirname", Group: "文件与文本", Description: "提取路径父目录"},
	// 磁盘与系统
	{Name: "df", Group: "磁盘与系统", Description: "查看挂载点磁盘容量与使用率"},
	{Name: "du", Group: "磁盘与系统", Description: "统计目录与文件磁盘占用"},
	{Name: "uptime", Group: "磁盘与系统", Description: "查看运行时长与平均负载"},
	{Name: "free", Group: "磁盘与系统", Description: "查看内存与 Swap 使用情况"},
	{Name: "vmstat", Group: "磁盘与系统", Description: "查看虚拟内存与 CPU 调度统计"},
	{Name: "iostat", Group: "磁盘与系统", Description: "查看磁盘 I/O 吞吐与等待"},
	{Name: "mpstat", Group: "磁盘与系统", Description: "查看多核 CPU 使用统计"},
	{Name: "pidstat", Group: "磁盘与系统", Description: "查看按进程维度的资源统计"},
	{Name: "sar", Group: "磁盘与系统", Description: "查看系统活动历史统计"},
	{Name: "ps", Group: "磁盘与系统", Description: "列出进程状态与资源占用"},
	{Name: "top", Group: "磁盘与系统", Description: "批处理模式查看实时进程（需 -b）"},
	{Name: "iotop", Group: "磁盘与系统", Description: "批处理模式查看进程 I/O（需 -b）"},
	{Name: "lsblk", Group: "磁盘与系统", Description: "列出块设备与分区拓扑"},
	{Name: "lscpu", Group: "磁盘与系统", Description: "查看 CPU 架构与核心信息"},
	{Name: "lsusb", Group: "磁盘与系统", Description: "列出 USB 设备"},
	{Name: "lspci", Group: "磁盘与系统", Description: "列出 PCI 设备"},
	{Name: "lsmod", Group: "磁盘与系统", Description: "列出已加载内核模块"},
	{Name: "blkid", Group: "磁盘与系统", Description: "查看块设备 UUID 与文件系统"},
	{Name: "mount", Group: "磁盘与系统", Description: "查看当前挂载点"},
	{Name: "findmnt", Group: "磁盘与系统", Description: "树状查看挂载关系"},
	{Name: "swapon", Group: "磁盘与系统", Description: "查看 Swap 分区状态"},
	{Name: "dmesg", Group: "磁盘与系统", Description: "查看内核环形缓冲区日志"},
	{Name: "sensors", Group: "磁盘与系统", Description: "查看硬件温度传感器"},
	{Name: "uname", Group: "磁盘与系统", Description: "查看内核版本与架构"},
	{Name: "hostname", Group: "磁盘与系统", Description: "查看主机名"},
	{Name: "hostnamectl", Group: "磁盘与系统", Description: "查看主机与操作系统信息"},
	{Name: "timedatectl", Group: "磁盘与系统", Description: "查看时区与 NTP 同步状态"},
	{Name: "date", Group: "磁盘与系统", Description: "查看当前系统时间"},
	{Name: "nproc", Group: "磁盘与系统", Description: "查看可用 CPU 核心数"},
	{Name: "arch", Group: "磁盘与系统", Description: "查看机器硬件架构"},
	{Name: "whoami", Group: "磁盘与系统", Description: "查看当前 SSH 登录用户"},
	{Name: "id", Group: "磁盘与系统", Description: "查看用户 UID/GID 与所属组"},
	{Name: "w", Group: "磁盘与系统", Description: "查看在线会话与活动"},
	{Name: "who", Group: "磁盘与系统", Description: "查看当前登录用户"},
	{Name: "last", Group: "磁盘与系统", Description: "查看最近登录历史"},
	{Name: "lastb", Group: "磁盘与系统", Description: "查看失败登录记录"},
	{Name: "getent", Group: "磁盘与系统", Description: "查询系统名称服务数据库"},
	{Name: "ipcs", Group: "磁盘与系统", Description: "查看 IPC 共享内存与信号量"},
	{Name: "locale", Group: "磁盘与系统", Description: "查看区域与字符集配置"},
	{Name: "lsb_release", Group: "磁盘与系统", Description: "查看 Linux 发行版信息"},
	{Name: "sysctl", Group: "磁盘与系统", Description: "只读查询内核参数（禁止写入）"},
	// 网络与诊断
	{Name: "ss", Group: "网络与诊断", Description: "查看监听端口与 Socket 连接"},
	{Name: "netstat", Group: "网络与诊断", Description: "查看网络连接与路由表"},
	{Name: "lsof", Group: "网络与诊断", Description: "查看打开的文件与端口占用"},
	{Name: "ip", Group: "网络与诊断", Description: "只读查看网卡、地址与路由"},
	{Name: "ethtool", Group: "网络与诊断", Description: "查看网卡链路与速率状态"},
	{Name: "dig", Group: "网络与诊断", Description: "DNS 域名解析查询"},
	{Name: "nslookup", Group: "网络与诊断", Description: "DNS 域名查询"},
	{Name: "host", Group: "网络与诊断", Description: "轻量 DNS 查询"},
	{Name: "whois", Group: "网络与诊断", Description: "域名与 IP 归属信息查询"},
	{Name: "ping", Group: "网络与诊断", Description: "ICMP 连通性检测（需 -c 次数）"},
	{Name: "ping6", Group: "网络与诊断", Description: "IPv6 连通性检测（需 -c 次数）"},
	{Name: "traceroute", Group: "网络与诊断", Description: "路由跳数追踪"},
	{Name: "tracepath", Group: "网络与诊断", Description: "路径 MTU 与路由追踪"},
	{Name: "mtr", Group: "网络与诊断", Description: "非交互路由质量报告（需 -r）"},
	{Name: "route", Group: "网络与诊断", Description: "查看内核路由表"},
	{Name: "arp", Group: "网络与诊断", Description: "查看 ARP 邻居缓存"},
	{Name: "curl", Group: "网络与诊断", Description: "只读 GET/HEAD 探活（禁上传写盘）"},
	{Name: "openssl", Group: "网络与诊断", Description: "只读查看 TLS 证书与握手信息"},
	// 服务与容器
	{Name: "systemctl", Group: "服务与容器", Description: "只读查看 systemd 状态与单元"},
	{Name: "journalctl", Group: "服务与容器", Description: "只读查询系统与服务日志"},
	{Name: "docker", Group: "服务与容器", Description: "只读查看容器/镜像/日志/磁盘占用"},
	{Name: "nginx", Group: "服务与容器", Description: "仅允许 -t/-T/-v/-V 配置检测"},
	{Name: "ufw", Group: "服务与容器", Description: "仅允许 ufw status 查看规则"},
	{Name: "fail2ban-client", Group: "服务与容器", Description: "只读查看 fail2ban 封禁状态"},
	{Name: "crontab", Group: "服务与容器", Description: "仅允许 crontab -l 查看定时任务"},
	{Name: "dpkg", Group: "服务与容器", Description: "只读查询已安装软件包"},
	{Name: "apt", Group: "服务与容器", Description: "只读查询软件源与包版本"},
	{Name: "apt-cache", Group: "服务与容器", Description: "只读查询 APT 缓存信息"},
}

var claudeBuiltinCmdSet = func() map[string]bool {
	m := make(map[string]bool, len(claudeBuiltinCommandsCatalog))
	for _, c := range claudeBuiltinCommandsCatalog {
		m[c.Name] = true
	}
	return m
}()

var claudeBuiltinRootSet = func() map[string]bool {
	m := make(map[string]bool, len(claudeReadOnlyAllowedRoots))
	for _, r := range claudeReadOnlyAllowedRoots {
		m[r] = true
	}
	return m
}()

// claudeForbiddenAutoAllowBins lists high-risk binaries that MUST NEVER be added
// to custom_allow_cmd with action="allow_auto" (L0 redline).
var claudeForbiddenAutoAllowBins = map[string]bool{
	"rm":       true,
	"mkfs":     true,
	"dd":       true,
	"shutdown": true,
	"reboot":   true,
	"poweroff": true,
	"halt":     true,
	"chmod":    true,
	"chown":    true,
	"passwd":   true,
	"useradd":  true,
	"usermod":  true,
	"sh":       true,
	"bash":     true,
	"dash":     true,
	"zsh":      true,
	"python":   true,
	"python3":  true,
	"perl":     true,
	"ruby":     true,
	"node":     true,
	"nc":       true,
	"ncat":     true,
	"socat":    true,
	"iptables": true,
	"ufw":      true,
}

var claudeRedlineDangerousDescriptions = []string{
	"rm -rf / 及 --no-preserve-root 等破坏性删除",
	"mkfs.* / dd of=/dev/* 等磁盘与分区写入",
	"shutdown / reboot / poweroff / halt / init 0|6 关机重启",
	"Fork 炸弹 (:(){ :|:& };:) 与子 Shell / 写重定向注入",
	"停止/重启/破坏 sshd、ohp-api、ohp-web、ohp-postgres、ohp-probe、ohp-docker-ro-proxy",
	"ufw disable / iptables -F 清空防火墙防失联红线",
}

func allowedModesForTool(spec ClaudeToolSpec) []string {
	return []string{ClaudeToolModeAuto, ClaudeToolModeConfirm, ClaudeToolModeDeny}
}

func isValidToolMode(mode string) bool {
	switch mode {
	case ClaudeToolModeAuto, ClaudeToolModeConfirm, ClaudeToolModeDeny:
		return true
	default:
		return false
	}
}

func (s *Server) resolveEffectiveToolPolicy(ctx context.Context, spec ClaudeToolSpec) (effectiveMode string, overridden bool) {
	def := spec.DefaultMode
	if !isValidToolMode(def) {
		if spec.Category == "read" {
			def = ClaudeToolModeAuto
		} else {
			def = ClaudeToolModeConfirm
		}
	}
	policies, err := s.store.ListClaudeToolPolicies(ctx)
	if err != nil {
		return def, false
	}
	if rec, ok := policies[spec.Name]; ok && isValidToolMode(rec.Mode) {
		return rec.Mode, true
	}
	return def, false
}

// visibleClaudeToolCatalog returns the tool catalog filtered by effective DB policies
// and plugin availability:
//   - Omits any tool whose effective policy mode is "deny".
//   - Omits all "one_panel" domain tools whenever the "one-panel" plugin is disabled (zero wasted tokens).
func (s *Server) visibleClaudeToolCatalog(ctx context.Context, includeDebug bool) []ClaudeToolSpec {
	catalog := claudeToolCatalog(includeDebug)
	policies, _ := s.store.ListClaudeToolPolicies(ctx)
	onePanelEnabled := s.isOnePanelPluginEnabled(ctx)

	out := make([]ClaudeToolSpec, 0, len(catalog))
	for _, spec := range catalog {
		if spec.Domain == "one_panel" && !onePanelEnabled {
			continue
		}
		if rec, ok := policies[spec.Name]; ok && rec.Mode == ClaudeToolModeDeny {
			continue
		}
		out = append(out, spec)
	}
	return out
}

// isAllowedReadOnlyFilePathWithRoots validates a file path against dynamic allowed roots
// while always rejecting path traversal and relative paths.
func isAllowedReadOnlyFilePathWithRoots(raw string, allowedRoots []string) bool {
	p := strings.TrimSpace(raw)
	if p == "" || p == "-" {
		return true
	}
	if strings.Contains(p, "..") || !strings.HasPrefix(p, "/") {
		return false
	}
	cleaned := path.Clean(p)
	for _, root := range allowedRoots {
		if cleaned == root || strings.HasPrefix(cleaned, root+"/") {
			return true
		}
	}
	return false
}

func isForbiddenAutoAllowBinary(bin string) bool {
	lower := strings.ToLower(strings.TrimSpace(bin))
	if claudeForbiddenAutoAllowBins[lower] {
		return true
	}
	if strings.HasPrefix(lower, "mkfs.") {
		return true
	}
	return false
}

func validateAndNormalizeCommandRule(ruleType, rawPattern, rawAction string, enabled *bool, note string) (ClaudeCommandRuleRecord, error) {
	rt := strings.TrimSpace(ruleType)
	pat := strings.TrimSpace(rawPattern)
	act := strings.TrimSpace(rawAction)
	en := true
	if enabled != nil {
		en = *enabled
	}
	note = truncateString(strings.TrimSpace(note), 200)

	if pat == "" {
		return ClaudeCommandRuleRecord{}, errors.New("规则内容（pattern）不能为空")
	}
	if len(pat) > 256 {
		return ClaudeCommandRuleRecord{}, errors.New("规则内容长度不能超过 256 字符")
	}
	if strings.ContainsAny(pat, "\r\n\x00") {
		return ClaudeCommandRuleRecord{}, errors.New("规则内容禁止包含换行或控制字符")
	}

	switch rt {
	case ClaudeRuleTypeBuiltinCmdOverride:
		bin := strings.ToLower(pat)
		if !claudeBuiltinCmdSet[bin] {
			return ClaudeCommandRuleRecord{}, fmt.Errorf("未知的内置只读命令 %q", pat)
		}
		if act == "" {
			if en {
				act = ClaudeRuleActionAllowAuto
			} else {
				act = ClaudeRuleActionDeny
			}
		}
		if act != ClaudeRuleActionAllowAuto && act != ClaudeRuleActionDeny {
			return ClaudeCommandRuleRecord{}, errors.New("内置命令覆盖仅支持 allow_auto 或 deny")
		}
		return ClaudeCommandRuleRecord{
			RuleType: rt,
			Pattern:  bin,
			Action:   act,
			Enabled:  en,
			Note:     note,
		}, nil

	case ClaudeRuleTypeCustomAllowCmd:
		if act == "" {
			act = ClaudeRuleActionAllowAuto
		}
		if act != ClaudeRuleActionAllowAuto && act != ClaudeRuleActionRequireConfirm {
			return ClaudeCommandRuleRecord{}, errors.New("自定义放行命令的 action 必须为 allow_auto 或 require_confirm")
		}
		if strings.ContainsAny(pat, ";|&`><") || strings.Contains(pat, "$(") {
			return ClaudeCommandRuleRecord{}, errors.New("自定义命令白名单禁止包含 Shell 控制符（; && || | ` $( > <）")
		}
		if msg := checkSecretPathViolation(pat); msg != "" {
			return ClaudeCommandRuleRecord{}, errors.New(msg)
		}
		tokens, err := tokenizeShellSegment(pat)
		if err != nil || len(tokens) == 0 {
			return ClaudeCommandRuleRecord{}, errors.New("自定义命令格式无效，请输入干净的命令前缀（如 pm2 list、nginx -s reload）")
		}
		bin, ok := resolveAllowedBinaryName(tokens[0])
		if !ok {
			return ClaudeCommandRuleRecord{}, fmt.Errorf("非法的命令前缀 %q", tokens[0])
		}
		for _, tok := range tokens {
			if msg := checkSecretPathViolation(tok); msg != "" {
				return ClaudeCommandRuleRecord{}, errors.New(msg)
			}
			if msg := checkSensitiveGlobViolation(tok); msg != "" {
				return ClaudeCommandRuleRecord{}, errors.New(msg)
			}
		}
		joined := strings.Join(tokens, " ")
		for _, dp := range claudeDangerousDebugPatterns {
			if dp.MatchString(pat) || dp.MatchString(joined) {
				return ClaudeCommandRuleRecord{}, errors.New("该命令命中 L0 不可绕过安全红线，禁止添加到白名单")
			}
		}
		if act == ClaudeRuleActionAllowAuto && isForbiddenAutoAllowBinary(bin) {
			return ClaudeCommandRuleRecord{}, fmt.Errorf("高危或解释器命令 %q 禁止设为免审批自动放行（allow_auto），请改用「需弹窗审批（require_confirm）」或保持禁止", bin)
		}
		normTokens := append([]string{bin}, tokens[1:]...)
		return ClaudeCommandRuleRecord{
			RuleType: rt,
			Pattern:  strings.Join(normTokens, " "),
			Action:   act,
			Enabled:  en,
			Note:     note,
		}, nil

	case ClaudeRuleTypeReadonlyRoot:
		if !strings.HasPrefix(pat, "/") || strings.Contains(pat, "..") || !claudeReadOnlySafePathRe.MatchString(pat) {
			return ClaudeCommandRuleRecord{}, errors.New("可读目录必须为合法的绝对路径（以 / 开头，不能包含 .. 或特殊字符）")
		}
		cleaned := path.Clean(pat)
		if cleaned == "/" || cleaned == "/etc" || cleaned == "/root" {
			return ClaudeCommandRuleRecord{}, fmt.Errorf("出于安全保护，禁止将根目录或顶层敏感目录 %q 加入可读白名单，请指定更精确的子目录（如 /programs 或 /data）", cleaned)
		}
		if msg := checkSecretPathViolation(cleaned); msg != "" {
			return ClaudeCommandRuleRecord{}, errors.New(msg)
		}
		if strings.HasPrefix(cleaned, "/etc/ohp") || strings.HasPrefix(cleaned, "/root/.ssh") {
			return ClaudeCommandRuleRecord{}, fmt.Errorf("目录 %q 属于密钥红线范围，禁止加入可读白名单", cleaned)
		}
		if act == "" {
			act = ClaudeRuleActionAllowAuto
		}
		if act != ClaudeRuleActionAllowAuto && act != ClaudeRuleActionDeny {
			return ClaudeCommandRuleRecord{}, errors.New("可读目录规则的 action 必须为 allow_auto 或 deny")
		}
		return ClaudeCommandRuleRecord{
			RuleType: rt,
			Pattern:  cleaned,
			Action:   act,
			Enabled:  en,
			Note:     note,
		}, nil

	case ClaudeRuleTypeCustomDeny:
		return ClaudeCommandRuleRecord{
			RuleType: rt,
			Pattern:  pat,
			Action:   ClaudeRuleActionDeny,
			Enabled:  en,
			Note:     note,
		}, nil

	default:
		return ClaudeCommandRuleRecord{}, fmt.Errorf("不支持的规则类型 %q", ruleType)
	}
}

func deriveDynamicSSHPolicy(rules []ClaudeCommandRuleRecord) (disabledBuiltins map[string]bool, allowedRoots []string, customAllows []ClaudeCommandRuleRecord, customDenies []ClaudeCommandRuleRecord) {
	disabledBuiltins = make(map[string]bool)
	disabledRoots := make(map[string]bool)
	extraRoots := make([]string, 0)
	seenExtraRoot := make(map[string]bool)

	for _, r := range rules {
		switch r.RuleType {
		case ClaudeRuleTypeBuiltinCmdOverride:
			if !r.Enabled || r.Action == ClaudeRuleActionDeny {
				disabledBuiltins[strings.ToLower(strings.TrimSpace(r.Pattern))] = true
			}
		case ClaudeRuleTypeReadonlyRoot:
			p := path.Clean(strings.TrimSpace(r.Pattern))
			if claudeBuiltinRootSet[p] {
				if !r.Enabled || r.Action == ClaudeRuleActionDeny {
					disabledRoots[p] = true
				}
			} else if r.Enabled && r.Action != ClaudeRuleActionDeny && !seenExtraRoot[p] {
				seenExtraRoot[p] = true
				extraRoots = append(extraRoots, p)
			}
		case ClaudeRuleTypeCustomAllowCmd:
			if r.Enabled && (r.Action == ClaudeRuleActionAllowAuto || r.Action == ClaudeRuleActionRequireConfirm) {
				customAllows = append(customAllows, r)
			}
		case ClaudeRuleTypeCustomDeny:
			if r.Enabled {
				customDenies = append(customDenies, r)
			}
		}
	}

	allowedRoots = make([]string, 0, len(claudeReadOnlyAllowedRoots)+len(extraRoots))
	for _, root := range claudeReadOnlyAllowedRoots {
		if !disabledRoots[root] {
			allowedRoots = append(allowedRoots, root)
		}
	}
	allowedRoots = append(allowedRoots, extraRoots...)

	// Sort custom allow rules longest-prefix-first for deterministic specificity.
	sort.SliceStable(customAllows, func(i, j int) bool {
		ti, _ := tokenizeShellSegment(customAllows[i].Pattern)
		tj, _ := tokenizeShellSegment(customAllows[j].Pattern)
		if len(ti) != len(tj) {
			return len(ti) > len(tj)
		}
		return len(customAllows[i].Pattern) > len(customAllows[j].Pattern)
	})

	return disabledBuiltins, allowedRoots, customAllows, customDenies
}

func matchTokenPrefix(segTokens []string, segBin string, pattern string) bool {
	patTokens, err := tokenizeShellSegment(pattern)
	if err != nil || len(patTokens) == 0 || len(segTokens) < len(patTokens) {
		return false
	}
	patBin, ok := resolveAllowedBinaryName(patTokens[0])
	if !ok {
		return false
	}
	if !strings.EqualFold(segBin, patBin) {
		return false
	}
	for i := 1; i < len(patTokens); i++ {
		if segTokens[i] != patTokens[i] {
			return false
		}
	}
	return true
}

func matchCustomDenyRules(cmd string, allSegmentTokens [][]string, customDenies []ClaudeCommandRuleRecord) (ClaudeCommandRuleRecord, bool) {
	lowerCmd := strings.ToLower(cmd)
	for _, rule := range customDenies {
		pat := strings.TrimSpace(rule.Pattern)
		if pat == "" {
			continue
		}
		// 1. Check token prefix on each pipeline segment when pattern tokenizes cleanly.
		if patTokens, err := tokenizeShellSegment(pat); err == nil && len(patTokens) > 0 {
			for _, segToks := range allSegmentTokens {
				if len(segToks) == 0 {
					continue
				}
				segBin, ok := resolveAllowedBinaryName(segToks[0])
				if !ok {
					segBin = strings.ToLower(segToks[0])
				}
				if matchTokenPrefix(segToks, segBin, pat) {
					return rule, true
				}
			}
		}
		// 2. Also check case-insensitive substring against the raw command string.
		if strings.Contains(lowerCmd, strings.ToLower(pat)) {
			return rule, true
		}
	}
	return ClaudeCommandRuleRecord{}, false
}

// evaluateSSHCommandRule is the single source of truth used by BOTH ssh_readonly_inspect
// AND POST /api/v1/claude/permissions/rules/test.
func evaluateSSHCommandRule(command string, rules []ClaudeCommandRuleRecord) protocol.ClaudeCommandRuleTestResult {
	cmd := strings.TrimSpace(command)
	res := protocol.ClaudeCommandRuleTestResult{
		Command: cmd,
	}
	if cmd == "" {
		res.Decision = "blocked"
		res.MatchedSource = "redline"
		res.MatchedRule = "empty"
		res.Reason = "排查命令不能为空。"
		return res
	}
	if len(cmd) > 2048 {
		res.Decision = "blocked"
		res.MatchedSource = "redline"
		res.MatchedRule = "length_limit"
		res.Reason = "命令长度超过 2048 字节上限。"
		return res
	}
	if strings.ContainsAny(cmd, "\r\n\x00") {
		res.Decision = "blocked"
		res.MatchedSource = "redline"
		res.MatchedRule = "control_char"
		res.Reason = "命令禁止包含换行或控制字符。"
		return res
	}

	// L0 Step 1a: Immutable secret path denylist on raw command.
	if msg := checkSecretPathViolation(cmd); msg != "" {
		res.Decision = "blocked"
		res.MatchedSource = "redline"
		res.MatchedRule = "secret_path"
		res.Reason = msg
		return res
	}

	// L0 Step 1b: Immutable destructive & anti-lockout patterns.
	rawWords, wordErr := tokenizeShellWords(cmd)
	if wordErr == nil {
		for _, tok := range rawWords {
			if msg := checkSecretPathViolation(tok); msg != "" {
				res.Decision = "blocked"
				res.MatchedSource = "redline"
				res.MatchedRule = "secret_path"
				res.Reason = msg
				return res
			}
			if msg := checkSensitiveGlobViolation(tok); msg != "" {
				res.Decision = "blocked"
				res.MatchedSource = "redline"
				res.MatchedRule = "secret_path"
				res.Reason = msg
				return res
			}
		}
		unquotedJoined := strings.Join(rawWords, " ")
		for _, dp := range claudeDangerousDebugPatterns {
			if dp.MatchString(cmd) || dp.MatchString(unquotedJoined) {
				res.Decision = "blocked"
				res.MatchedSource = "redline"
				res.MatchedRule = "dangerous_command"
				res.Reason = "安全红线拦截：检测到高危破坏性命令或核心服务防失联目标，不可绕过。"
				return res
			}
		}
	}

	// L0 Step 1c: Forbidden shell operators (redirections, subshells, command substitution, ||).
	sanitized := stripSafeStderrRedirects(cmd)
	if forbidden := findForbiddenShellOperator(sanitized); forbidden != "" {
		res.Decision = "blocked"
		res.MatchedSource = "redline"
		res.MatchedRule = "shell_operator:" + forbidden
		res.Reason = fmt.Sprintf("安全红线拦截：禁止包含写重定向、子 Shell 或危险控制符 %q。", forbidden)
		return res
	}

	clauses, err := splitChainedClausesRespectingQuotes(sanitized)
	if err != nil {
		res.Decision = "blocked"
		res.MatchedSource = "redline"
		res.MatchedRule = "syntax"
		res.Reason = "命令语法拒绝：" + err.Error()
		return res
	}
	if len(clauses) > 6 {
		res.Decision = "blocked"
		res.MatchedSource = "redline"
		res.MatchedRule = "clause_limit"
		res.Reason = "命令串联子句数超过上限（最多 6 条）。"
		return res
	}

	var segments []string
	for _, clause := range clauses {
		segs, serr := splitPipelineRespectingQuotes(clause)
		if serr != nil {
			res.Decision = "blocked"
			res.MatchedSource = "redline"
			res.MatchedRule = "syntax"
			res.Reason = "命令语法拒绝：" + serr.Error()
			return res
		}
		segments = append(segments, segs...)
	}
	if len(segments) > 12 {
		res.Decision = "blocked"
		res.MatchedSource = "redline"
		res.MatchedRule = "segment_limit"
		res.Reason = "命令总管道段数超过上限（最多 12 段）。"
		return res
	}

	allSegTokens := make([][]string, 0, len(segments))
	for _, seg := range segments {
		toks, terr := tokenizeShellSegment(seg)
		if terr != nil || len(toks) == 0 {
			res.Decision = "blocked"
			res.MatchedSource = "redline"
			res.MatchedRule = "syntax"
			res.Reason = "命令分词失败。"
			return res
		}
		for _, tok := range toks {
			if msg := checkSecretPathViolation(tok); msg != "" {
				res.Decision = "blocked"
				res.MatchedSource = "redline"
				res.MatchedRule = "secret_path"
				res.Reason = msg
				return res
			}
			if msg := checkSensitiveGlobViolation(tok); msg != "" {
				res.Decision = "blocked"
				res.MatchedSource = "redline"
				res.MatchedRule = "secret_path"
				res.Reason = msg
				return res
			}
		}
		allSegTokens = append(allSegTokens, toks)
	}

	disabledBuiltins, allowedRoots, customAllows, customDenies := deriveDynamicSSHPolicy(rules)

	// Step 2: Enabled custom_deny rules always override allowlists.
	if denyRule, matched := matchCustomDenyRules(cmd, allSegTokens, customDenies); matched {
		res.Decision = "blocked"
		res.MatchedSource = "custom_deny"
		res.MatchedRule = denyRule.Pattern
		reason := fmt.Sprintf("命中自定义禁止规则 %q，已拦截执行。", denyRule.Pattern)
		if denyRule.Note != "" {
			reason += "（备注：" + denyRule.Note + "）"
		}
		res.Reason = reason
		return res
	}

	// Step 3: Evaluate every pipeline/clause segment against dynamic built-in allowlist + custom_allow_cmd.
	var (
		hasCustomConfirm bool
		confirmRulePat   string
		hasCustomAuto    bool
		autoCustomPat    string
		firstBuiltinBin  string
	)

	for _, toks := range allSegTokens {
		bin, ok := resolveAllowedBinaryName(toks[0])
		if !ok {
			res.Decision = "blocked"
			res.MatchedSource = "unmatched"
			res.MatchedRule = toks[0]
			res.Reason = fmt.Sprintf("拒绝非法的可执行文件路径 %q。", toks[0])
			return res
		}

		// Try built-in read-only validator (respecting disabled built-in commands & dynamic roots).
		builtinReason := validateReadOnlySegmentWithPolicy(bin, toks[1:], disabledBuiltins, allowedRoots)
		if builtinReason == "" {
			if firstBuiltinBin == "" {
				firstBuiltinBin = bin
			}
			continue
		}

		// Try enabled custom_allow_cmd rules (prefix token match).
		matchedCustom := false
		for _, cr := range customAllows {
			if matchTokenPrefix(toks, bin, cr.Pattern) {
				matchedCustom = true
				if cr.Action == ClaudeRuleActionRequireConfirm {
					hasCustomConfirm = true
					if confirmRulePat == "" {
						confirmRulePat = cr.Pattern
					}
				} else {
					hasCustomAuto = true
					if autoCustomPat == "" {
						autoCustomPat = cr.Pattern
					}
				}
				break
			}
		}

		if !matchedCustom {
			res.Decision = "blocked"
			res.MatchedSource = "unmatched"
			res.MatchedRule = bin
			res.Reason = builtinReason
			return res
		}
	}

	if hasCustomConfirm {
		res.Decision = ClaudeRuleActionRequireConfirm
		res.MatchedSource = "custom_allow"
		res.MatchedRule = confirmRulePat
		res.Reason = fmt.Sprintf("命中自定义命令规则 %q（需人工弹窗审批后执行）。", confirmRulePat)
		return res
	}
	if hasCustomAuto {
		res.Decision = ClaudeRuleActionAllowAuto
		res.MatchedSource = "custom_allow"
		res.MatchedRule = autoCustomPat
		res.Reason = fmt.Sprintf("命中自定义白名单规则 %q，可免审批自动执行。", autoCustomPat)
		return res
	}
	res.Decision = ClaudeRuleActionAllowAuto
	res.MatchedSource = "builtin_allow"
	res.MatchedRule = firstBuiltinBin
	res.Reason = fmt.Sprintf("命中内置只读命令白名单（%s），可自动执行。", firstBuiltinBin)
	return res
}

func (s *Server) buildClaudePermissionsOverview(ctx context.Context) (protocol.ClaudePermissionsOverviewDTO, error) {
	toolPolicies, err := s.store.ListClaudeToolPolicies(ctx)
	if err != nil {
		return protocol.ClaudePermissionsOverviewDTO{}, err
	}
	rules, err := s.store.ListClaudeCommandRules(ctx)
	if err != nil {
		return protocol.ClaudePermissionsOverviewDTO{}, err
	}

	allTools := claudeToolCatalog(true)
	toolsByDomain := make(map[string][]protocol.ClaudeToolPermissionItem, len(claudeDomainOrder))
	var summary protocol.ClaudePermissionsSummaryDTO
	summary.TotalTools = len(allTools)

	for _, spec := range allTools {
		eff := spec.DefaultMode
		overridden := false
		if rec, ok := toolPolicies[spec.Name]; ok && isValidToolMode(rec.Mode) {
			eff = rec.Mode
			overridden = true
		}
		switch eff {
		case ClaudeToolModeAuto:
			summary.AutoTools++
		case ClaudeToolModeConfirm:
			summary.ConfirmTools++
		case ClaudeToolModeDeny:
			summary.DeniedTools++
		}
		item := protocol.ClaudeToolPermissionItem{
			Name:          spec.Name,
			Label:         spec.Label,
			Description:   spec.Description,
			Category:      spec.Category,
			ExecutionMode: spec.ExecutionMode,
			DefaultMode:   spec.DefaultMode,
			EffectiveMode: eff,
			Overridden:    overridden,
			AllowedModes:  allowedModesForTool(spec),
		}
		toolsByDomain[spec.Domain] = append(toolsByDomain[spec.Domain], item)
	}

	domains := make([]protocol.ClaudeToolDomainGroup, 0, len(claudeDomainOrder))
	for _, dm := range claudeDomainOrder {
		items := toolsByDomain[dm.ID]
		if items == nil {
			items = []protocol.ClaudeToolPermissionItem{}
		}
		domains = append(domains, protocol.ClaudeToolDomainGroup{
			ID:          dm.ID,
			Label:       dm.Label,
			Description: dm.Description,
			Tools:       items,
		})
	}

	// Organize DB command rules by type.
	builtinOverrides := make(map[string]ClaudeCommandRuleRecord)
	builtinRootOverrides := make(map[string]ClaudeCommandRuleRecord)
	customAllowDTOs := make([]protocol.ClaudeCommandRuleDTO, 0)
	customDenyDTOs := make([]protocol.ClaudeCommandRuleDTO, 0)
	customRoots := make([]protocol.ClaudeReadonlyRootItem, 0)

	for _, r := range rules {
		dto := protocol.ClaudeCommandRuleDTO{
			ID:        r.ID,
			RuleType:  r.RuleType,
			Pattern:   r.Pattern,
			Action:    r.Action,
			Enabled:   r.Enabled,
			Note:      r.Note,
			CreatedAt: r.CreatedAt.UTC().Format(time.RFC3339),
			UpdatedAt: r.UpdatedAt.UTC().Format(time.RFC3339),
		}
		switch r.RuleType {
		case ClaudeRuleTypeBuiltinCmdOverride:
			builtinOverrides[strings.ToLower(r.Pattern)] = r
		case ClaudeRuleTypeCustomAllowCmd:
			customAllowDTOs = append(customAllowDTOs, dto)
			if r.Enabled {
				summary.CustomAllowCount++
			}
		case ClaudeRuleTypeReadonlyRoot:
			p := path.Clean(r.Pattern)
			if claudeBuiltinRootSet[p] {
				builtinRootOverrides[p] = r
			} else {
				customRoots = append(customRoots, protocol.ClaudeReadonlyRootItem{
					Path:    p,
					Builtin: false,
					Enabled: r.Enabled,
					ID:      r.ID,
				})
				if r.Enabled {
					summary.CustomRootCount++
				}
			}
		case ClaudeRuleTypeCustomDeny:
			customDenyDTOs = append(customDenyDTOs, dto)
			if r.Enabled {
				summary.CustomDenyCount++
			}
		}
	}

	builtinCmds := make([]protocol.ClaudeBuiltinCommandItem, 0, len(claudeBuiltinCommandsCatalog))
	for _, meta := range claudeBuiltinCommandsCatalog {
		enabled := true
		overridden := false
		if ov, ok := builtinOverrides[meta.Name]; ok {
			enabled = ov.Enabled && ov.Action != ClaudeRuleActionDeny
			overridden = !enabled
		}
		builtinCmds = append(builtinCmds, protocol.ClaudeBuiltinCommandItem{
			Name:        meta.Name,
			Group:       meta.Group,
			Description: meta.Description,
			Enabled:     enabled,
			Overridden:  overridden,
		})
	}

	readonlyRoots := make([]protocol.ClaudeReadonlyRootItem, 0, len(claudeReadOnlyAllowedRoots)+len(customRoots))
	for _, root := range claudeReadOnlyAllowedRoots {
		item := protocol.ClaudeReadonlyRootItem{
			Path:    root,
			Builtin: true,
			Enabled: true,
		}
		if ov, ok := builtinRootOverrides[root]; ok {
			item.Enabled = ov.Enabled && ov.Action != ClaudeRuleActionDeny
			item.ID = ov.ID
		}
		readonlyRoots = append(readonlyRoots, item)
	}
	readonlyRoots = append(readonlyRoots, customRoots...)

	secretPaths := make([]string, len(claudeProtectedSecretFragments))
	copy(secretPaths, claudeProtectedSecretFragments)
	dangerousCmds := make([]string, len(claudeRedlineDangerousDescriptions))
	copy(dangerousCmds, claudeRedlineDangerousDescriptions)

	return protocol.ClaudePermissionsOverviewDTO{
		Domains:            domains,
		BuiltinCommands:    builtinCmds,
		CustomCommandRules: customAllowDTOs,
		ReadonlyRoots:      readonlyRoots,
		CustomDenyRules:    customDenyDTOs,
		Redlines: protocol.ClaudeRedlinesDTO{
			SecretPaths:       secretPaths,
			DangerousCommands: dangerousCmds,
		},
		Summary: summary,
	}, nil
}

// ============================================================================
// REST API Handlers: /api/v1/claude/permissions/*
// ============================================================================

func (s *Server) handleGetClaudePermissions(w http.ResponseWriter, r *http.Request) {
	overview, err := s.buildClaudePermissionsOverview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude permissions failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handlePutClaudeToolPolicies(w http.ResponseWriter, r *http.Request) {
	var req protocol.UpdateClaudeToolPoliciesRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Updates) == 0 {
		writeError(w, http.StatusBadRequest, "updates 不能为空")
		return
	}

	now := s.now().UTC()
	records := make([]ClaudeToolPolicyRecord, 0, len(req.Updates))
	summaryParts := make([]string, 0, len(req.Updates))
	for _, u := range req.Updates {
		name := strings.TrimSpace(u.ToolName)
		mode := strings.ToLower(strings.TrimSpace(u.Mode))
		if _, ok := findClaudeToolSpec(name); !ok {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("未知工具名称：%q", u.ToolName))
			return
		}
		if !isValidToolMode(mode) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("工具 %s 的策略模式无效：%q（仅允许 auto / confirm / deny）", name, u.Mode))
			return
		}
		records = append(records, ClaudeToolPolicyRecord{
			ToolName: name,
			Mode:     mode,
		})
		summaryParts = append(summaryParts, fmt.Sprintf("%s=%s", name, mode))
	}

	if err := s.store.UpsertClaudeToolPolicies(r.Context(), records, now); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save tool policies failed: %v", err))
		return
	}

	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           "admin",
		HostID:          "global",
		TargetType:      "kernel",
		TargetLabel:     "claude-permissions",
		Action:          "claude_tool_policy_update",
		Result:          protocol.AuditResultSuccess,
		Detail:          truncateString("已更新 AI 能力权限矩阵："+strings.Join(summaryParts, ", "), 480),
		ViaConfirmation: false,
	})

	overview, err := s.buildClaudePermissionsOverview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude permissions failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleResetClaudeToolPolicies(w http.ResponseWriter, r *http.Request) {
	now := s.now().UTC()
	if err := s.store.ResetClaudeToolPolicies(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("reset tool policies failed: %v", err))
		return
	}
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           "admin",
		HostID:          "global",
		TargetType:      "kernel",
		TargetLabel:     "claude-permissions",
		Action:          "claude_tool_policy_reset",
		Result:          protocol.AuditResultSuccess,
		Detail:          "已将全部 AI 能力权限矩阵恢复为系统默认策略。",
		ViaConfirmation: false,
	})
	overview, err := s.buildClaudePermissionsOverview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude permissions failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handlePostClaudeCommandRule(w http.ResponseWriter, r *http.Request) {
	var req protocol.UpsertClaudeCommandRuleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	rec, err := validateAndNormalizeCommandRule(req.RuleType, req.Pattern, req.Action, req.Enabled, req.Note)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	now := s.now().UTC()
	saved, err := s.store.UpsertClaudeCommandRule(r.Context(), rec, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save command rule failed: %v", err))
		return
	}

	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           "admin",
		HostID:          "global",
		TargetType:      "kernel",
		TargetLabel:     "claude-permissions",
		Action:          "claude_command_rule_save",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已保存 AI 规则（type=%s, pattern=%s, action=%s, enabled=%t）。", saved.RuleType, saved.Pattern, saved.Action, saved.Enabled),
		ViaConfirmation: false,
	})

	overview, err := s.buildClaudePermissionsOverview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude permissions failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handlePatchClaudeCommandRule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "rule id is required")
		return
	}
	var req protocol.PatchClaudeCommandRuleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	cur, err := s.store.GetClaudeCommandRule(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "command rule not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load command rule failed: %v", err))
		return
	}

	nextEnabled := cur.Enabled
	if req.Enabled != nil {
		nextEnabled = *req.Enabled
	}
	nextAction := cur.Action
	if req.Action != nil {
		nextAction = strings.TrimSpace(*req.Action)
	} else if req.Enabled != nil && (cur.RuleType == ClaudeRuleTypeBuiltinCmdOverride || cur.RuleType == ClaudeRuleTypeReadonlyRoot) {
		if *req.Enabled {
			nextAction = ClaudeRuleActionAllowAuto
		} else {
			nextAction = ClaudeRuleActionDeny
		}
	}
	nextNote := cur.Note
	if req.Note != nil {
		nextNote = *req.Note
	}

	validated, valErr := validateAndNormalizeCommandRule(cur.RuleType, cur.Pattern, nextAction, &nextEnabled, nextNote)
	if valErr != nil {
		writeError(w, http.StatusBadRequest, valErr.Error())
		return
	}

	now := s.now().UTC()
	saved, err := s.store.UpdateClaudeCommandRule(r.Context(), id, &validated.Enabled, &validated.Action, &validated.Note, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "command rule not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("update command rule failed: %v", err))
		return
	}

	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           "admin",
		HostID:          "global",
		TargetType:      "kernel",
		TargetLabel:     "claude-permissions",
		Action:          "claude_command_rule_save",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已更新 AI 规则 %s（type=%s, pattern=%s, action=%s, enabled=%t）。", saved.ID, saved.RuleType, saved.Pattern, saved.Action, saved.Enabled),
		ViaConfirmation: false,
	})

	overview, err := s.buildClaudePermissionsOverview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude permissions failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleDeleteClaudeCommandRule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "rule id is required")
		return
	}
	cur, err := s.store.GetClaudeCommandRule(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "command rule not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load command rule failed: %v", err))
		return
	}
	if err := s.store.DeleteClaudeCommandRule(r.Context(), id); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "command rule not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("delete command rule failed: %v", err))
		return
	}

	now := s.now().UTC()
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           "admin",
		HostID:          "global",
		TargetType:      "kernel",
		TargetLabel:     "claude-permissions",
		Action:          "claude_command_rule_delete",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已删除 AI 规则（type=%s, pattern=%s）。", cur.RuleType, cur.Pattern),
		ViaConfirmation: false,
	})

	overview, err := s.buildClaudePermissionsOverview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude permissions failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleResetClaudeCommandRules(w http.ResponseWriter, r *http.Request) {
	now := s.now().UTC()
	if err := s.store.ResetClaudeCommandRules(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("reset command rules failed: %v", err))
		return
	}
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           "admin",
		HostID:          "global",
		TargetType:      "kernel",
		TargetLabel:     "claude-permissions",
		Action:          "claude_command_rule_reset",
		Result:          protocol.AuditResultSuccess,
		Detail:          "已清空全部自定义命令与目录规则，恢复默认内置只读策略。",
		ViaConfirmation: false,
	})
	overview, err := s.buildClaudePermissionsOverview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude permissions failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleTestClaudeCommandRule(w http.ResponseWriter, r *http.Request) {
	var req protocol.TestClaudeCommandRuleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rules, err := s.store.ListClaudeCommandRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load command rules failed: %v", err))
		return
	}
	res := evaluateSSHCommandRule(req.Command, rules)
	writeJSON(w, http.StatusOK, res)
}
