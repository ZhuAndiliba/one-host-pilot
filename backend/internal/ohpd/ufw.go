package ohpd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	networkPluginID    = "network"
	maxUFWCommentRunes = 64
	sshLockoutMessage  = "禁止封禁或删除 SSH 管理端口，防止服务器失联"
)

var (
	// ErrUFWSSHLockout indicates an attempted ufw_deny or ufw_delete covering port 22 or the host's SSH port.
	ErrUFWSSHLockout = errors.New(sshLockoutMessage)

	ufwPortRangeRe = regexp.MustCompile(`^\d{1,5}(:\d{1,5})?$`)
)

// UFWCommandSpec is a strictly validated, shell-free argv specification for /usr/sbin/ufw.
type UFWCommandSpec struct {
	Action    string
	PortStart int
	PortEnd   int
	IsRange   bool
	Proto     string     // "tcp", "udp", or "any"
	Direction string     // "in" or "out"
	Source    string     // "" (Anywhere) or validated IP/CIDR
	PortSpec  string     // e.g. "18091/tcp", "8000:8010/tcp", "8888"
	Comment   string
	PreSteps  [][]string // optional prerequisite ufw argv invocations (e.g. pre-allowing SSH before enable)
	Args      []string   // direct argv passed to exec.CommandContext(ctx, "ufw", args...)
}

// ParseUFWPortRange validates a single port ("18091") or range ("8000:8010") strictly within 1..65535.
func ParseUFWPortRange(raw string) (start, end int, isRange bool, err error) {
	s := strings.TrimSpace(raw)
	if !ufwPortRangeRe.MatchString(s) {
		return 0, 0, false, fmt.Errorf("%w: invalid UFW port or range %q (expected 1-65535 or start:end)", ErrInvalidTarget, raw)
	}
	if idx := strings.IndexByte(s, ':'); idx >= 0 {
		p1, err1 := strconv.Atoi(s[:idx])
		p2, err2 := strconv.Atoi(s[idx+1:])
		if err1 != nil || err2 != nil || p1 < 1 || p1 > 65535 || p2 < 1 || p2 > 65535 || p1 > p2 {
			return 0, 0, false, fmt.Errorf("%w: invalid UFW port range %q (must be 1..65535 with start <= end)", ErrInvalidTarget, raw)
		}
		return p1, p2, true, nil
	}
	p, err := strconv.Atoi(s)
	if err != nil || p < 1 || p > 65535 {
		return 0, 0, false, fmt.Errorf("%w: invalid UFW port %q (must be 1..65535)", ErrInvalidTarget, raw)
	}
	return p, p, false, nil
}

// NormalizeUFWProto validates and normalizes protocol to "tcp", "udp", or "any".
func NormalizeUFWProto(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	switch p {
	case "", "any":
		return "any", nil
	case "tcp", "udp":
		return p, nil
	default:
		return "", fmt.Errorf("%w: invalid UFW protocol %q (allowed: tcp, udp, any)", ErrInvalidTarget, raw)
	}
}

// NormalizeUFWDirection validates and normalizes direction to "in" or "out".
func NormalizeUFWDirection(raw string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(raw))
	switch d {
	case "", "in":
		return "in", nil
	case "out":
		return "out", nil
	default:
		return "", fmt.Errorf("%w: invalid UFW direction %q (allowed: in, out)", ErrInvalidTarget, raw)
	}
}

// ValidateUFWSource validates an optional source IP or CIDR block.
// Empty / "any" / "Anywhere" / "0.0.0.0/0" / "::/0" normalize to "" (meaning Anywhere).
func ValidateUFWSource(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	lower := strings.ToLower(s)
	switch lower {
	case "any", "anywhere", "anywhere (v6)", "0.0.0.0/0", "::/0":
		return "", nil
	}
	if strings.ContainsAny(s, " \t\r\n;'\"\\") {
		return "", fmt.Errorf("%w: invalid UFW source %q", ErrInvalidTarget, raw)
	}
	if strings.Contains(s, "/") {
		if _, _, err := net.ParseCIDR(s); err != nil {
			return "", fmt.Errorf("%w: invalid UFW source CIDR %q", ErrInvalidTarget, raw)
		}
		return s, nil
	}
	if ip := net.ParseIP(s); ip == nil {
		return "", fmt.Errorf("%w: invalid UFW source IP %q", ErrInvalidTarget, raw)
	}
	return s, nil
}

// ValidateUFWComment trims and validates an optional UFW rule comment (<=64 runes, no control chars or quotes).
func ValidateUFWComment(raw string) (string, error) {
	c := strings.TrimSpace(raw)
	if c == "" {
		return "", nil
	}
	if len([]rune(c)) > maxUFWCommentRunes {
		return "", fmt.Errorf("%w: UFW comment exceeds %d characters", ErrInvalidTarget, maxUFWCommentRunes)
	}
	for _, r := range c {
		if r == '\r' || r == '\n' || r == '\x00' || r == '\'' || r == '"' || unicode.IsControl(r) {
			return "", fmt.Errorf("%w: UFW comment contains forbidden control or quote characters", ErrInvalidTarget)
		}
	}
	return c, nil
}

// CheckUFWSSHLockout returns ErrUFWSSHLockout if [start, end] overlaps port 22 or any protected SSH port.
func CheckUFWSSHLockout(start, end int, protectedPorts []int) error {
	if start <= 22 && 22 <= end {
		return fmt.Errorf("%w (22)", ErrUFWSSHLockout)
	}
	for _, p := range protectedPorts {
		if p >= 1 && p <= 65535 && start <= p && p <= end {
			return fmt.Errorf("%w (%d)", ErrUFWSSHLockout, p)
		}
	}
	return nil
}

func mergeProtectedSSHPorts(protectedPorts []int, params map[string]string) []int {
	seen := map[int]struct{}{22: {}}
	out := []int{22}
	addPort := func(p int) {
		if p >= 1 && p <= 65535 {
			if _, ok := seen[p]; !ok {
				seen[p] = struct{}{}
				out = append(out, p)
			}
		}
	}
	for _, p := range protectedPorts {
		addPort(p)
	}
	if raw := strings.TrimSpace(params["_protectedSshPorts"]); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if p, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
				addPort(p)
			}
		}
	}
	sort.Ints(out)
	return out
}

// BuildUFWCommand validates parameters for ufw_allow, ufw_deny, ufw_limit, ufw_delete,
// ufw_reload, ufw_enable, or ufw_disable, enforces SSH lockout protection on deny/delete
// and SSH pre-allow on enable, and constructs direct exec argv.
func BuildUFWCommand(action string, params map[string]string, fallbackTarget string, protectedPorts []int) (UFWCommandSpec, error) {
	norm := normalizeActionCode(action)
	if params == nil {
		params = map[string]string{}
	}
	effectiveProtected := mergeProtectedSSHPorts(protectedPorts, params)

	switch norm {
	case "ufw_reload":
		return UFWCommandSpec{
			Action: norm,
			Args:   []string{"reload"},
		}, nil

	case "ufw_disable":
		return UFWCommandSpec{
			Action: norm,
			Args:   []string{"disable"},
		}, nil

	case "ufw_enable":
		// Safety guardrail: always pre-allow SSH ports (22 + custom host SSH port)
		// before enabling UFW so enabling the firewall can NEVER lock out SSH.
		preSteps := make([][]string, 0, len(effectiveProtected))
		for _, p := range effectiveProtected {
			preSteps = append(preSteps, []string{"allow", fmt.Sprintf("%d/tcp", p), "comment", "OH Pilot SSH guard"})
		}
		return UFWCommandSpec{
			Action:   norm,
			PreSteps: preSteps,
			Args:     []string{"--force", "enable"},
		}, nil

	case "ufw_allow", "ufw_deny", "ufw_limit":
		rawPort := strings.TrimSpace(params["port"])
		start, end, isRange, err := ParseUFWPortRange(rawPort)
		if err != nil {
			return UFWCommandSpec{}, err
		}
		proto, err := NormalizeUFWProto(params["proto"])
		if err != nil {
			return UFWCommandSpec{}, err
		}
		if isRange && proto == "any" {
			return UFWCommandSpec{}, fmt.Errorf("%w: UFW port ranges require explicit tcp or udp protocol", ErrInvalidTarget)
		}
		direction, err := NormalizeUFWDirection(params["direction"])
		if err != nil {
			return UFWCommandSpec{}, err
		}
		source, err := ValidateUFWSource(params["source"])
		if err != nil {
			return UFWCommandSpec{}, err
		}
		comment, err := ValidateUFWComment(params["comment"])
		if err != nil {
			return UFWCommandSpec{}, err
		}

		if norm == "ufw_deny" && direction == "in" {
			if err := CheckUFWSSHLockout(start, end, effectiveProtected); err != nil {
				return UFWCommandSpec{}, err
			}
		}

		portSpec := rawPort
		if proto == "tcp" || proto == "udp" {
			portSpec = fmt.Sprintf("%s/%s", rawPort, proto)
		}

		sub := strings.TrimPrefix(norm, "ufw_") // allow | deny | limit
		var args []string
		if source == "" {
			if direction == "out" {
				args = []string{sub, "out", portSpec}
			} else {
				args = []string{sub, portSpec}
			}
		} else {
			if direction == "out" {
				args = []string{sub, "out", "from", source, "to", "any", "port", rawPort}
			} else {
				args = []string{sub, "from", source, "to", "any", "port", rawPort}
			}
			if proto == "tcp" || proto == "udp" {
				args = append(args, "proto", proto)
			}
		}
		if comment != "" {
			args = append(args, "comment", comment)
		}
		return UFWCommandSpec{
			Action:    norm,
			PortStart: start,
			PortEnd:   end,
			IsRange:   isRange,
			Proto:     proto,
			Direction: direction,
			Source:    source,
			PortSpec:  portSpec,
			Comment:   comment,
			Args:      args,
		}, nil

	case "ufw_delete":
		rawPortProto := strings.TrimSpace(params["portProto"])
		if rawPortProto == "" {
			rawPortProto = strings.TrimSpace(fallbackTarget)
		}
		// Strip trailing "(v6)" marker from ufw status output if present.
		cleanPortProto := rawPortProto
		lower := strings.ToLower(cleanPortProto)
		if strings.HasSuffix(lower, "(v6)") {
			cleanPortProto = strings.TrimSpace(cleanPortProto[:len(cleanPortProto)-len("(v6)")])
		}
		if cleanPortProto == "" || strings.ContainsAny(cleanPortProto, " \t\r\n;") {
			return UFWCommandSpec{}, fmt.Errorf("%w: invalid UFW portProto %q", ErrInvalidTarget, rawPortProto)
		}

		portPart := cleanPortProto
		proto := "any"
		if slashIdx := strings.IndexByte(cleanPortProto, '/'); slashIdx >= 0 {
			portPart = cleanPortProto[:slashIdx]
			rawProto := cleanPortProto[slashIdx+1:]
			if rawProto == "" {
				return UFWCommandSpec{}, fmt.Errorf("%w: empty protocol in portProto %q", ErrInvalidTarget, rawPortProto)
			}
			var err error
			proto, err = NormalizeUFWProto(rawProto)
			if err != nil || proto == "any" {
				return UFWCommandSpec{}, fmt.Errorf("%w: invalid protocol in portProto %q (expected tcp or udp)", ErrInvalidTarget, rawPortProto)
			}
		}

		start, end, isRange, err := ParseUFWPortRange(portPart)
		if err != nil {
			return UFWCommandSpec{}, err
		}
		if isRange && proto == "any" {
			return UFWCommandSpec{}, fmt.Errorf("%w: UFW port ranges require explicit tcp or udp protocol", ErrInvalidTarget)
		}

		ruleAction := strings.ToLower(strings.TrimSpace(params["ruleAction"]))
		if ruleAction != "allow" && ruleAction != "deny" && ruleAction != "limit" && ruleAction != "reject" {
			return UFWCommandSpec{}, fmt.Errorf("%w: invalid UFW ruleAction %q (expected allow, deny, limit, or reject)", ErrInvalidTarget, params["ruleAction"])
		}

		direction, err := NormalizeUFWDirection(params["direction"])
		if err != nil {
			return UFWCommandSpec{}, err
		}
		source, err := ValidateUFWSource(params["source"])
		if err != nil {
			return UFWCommandSpec{}, err
		}

		if direction == "in" && ruleAction != "deny" && ruleAction != "reject" {
			if err := CheckUFWSSHLockout(start, end, effectiveProtected); err != nil {
				return UFWCommandSpec{}, err
			}
		}

		portSpec := portPart
		if proto == "tcp" || proto == "udp" {
			portSpec = fmt.Sprintf("%s/%s", portPart, proto)
		}

		var args []string
		if source == "" {
			if direction == "out" {
				args = []string{"--force", "delete", ruleAction, "out", portSpec}
			} else {
				args = []string{"--force", "delete", ruleAction, portSpec}
			}
		} else {
			if direction == "out" {
				args = []string{"--force", "delete", ruleAction, "out", "from", source, "to", "any", "port", portPart}
			} else {
				args = []string{"--force", "delete", ruleAction, "from", source, "to", "any", "port", portPart}
			}
			if proto == "tcp" || proto == "udp" {
				args = append(args, "proto", proto)
			}
		}

		return UFWCommandSpec{
			Action:    norm,
			PortStart: start,
			PortEnd:   end,
			IsRange:   isRange,
			Proto:     proto,
			Direction: direction,
			Source:    source,
			PortSpec:  portSpec,
			Args:      args,
		}, nil

	default:
		return UFWCommandSpec{}, fmt.Errorf("%w: %q", ErrUnsupportedAction, action)
	}
}

func formatProtectedSSHPorts(ports []int) string {
	parts := make([]string, 0, len(ports))
	for _, p := range ports {
		if p >= 1 && p <= 65535 {
			parts = append(parts, strconv.Itoa(p))
		}
	}
	return strings.Join(parts, ",")
}

func (s *Server) protectedSSHPortsForHost(ctx context.Context, hostID string, now time.Time) []int {
	seen := map[int]struct{}{22: {}}
	ports := []int{22}

	if detail, err := s.store.GetHostDetail(ctx, hostID, now, 1); err == nil && detail != nil {
		p := detail.SSHPolicy.Port
		if p >= 1 && p <= 65535 {
			if _, ok := seen[p]; !ok {
				seen[p] = struct{}{}
				ports = append(ports, p)
			}
		}
	}
	if sshCfg, err := s.store.GetHostSSHConfig(ctx, hostID); err == nil && sshCfg != nil {
		p := sshCfg.SSHPort
		if p >= 1 && p <= 65535 {
			if _, ok := seen[p]; !ok {
				seen[p] = struct{}{}
				ports = append(ports, p)
			}
		}
	}
	sort.Ints(ports)
	return ports
}

func (s *Server) requireNetworkPluginEnabled(w http.ResponseWriter, r *http.Request) bool {
	enabled, err := s.store.IsPluginEnabled(r.Context(), networkPluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify network plugin state")
		return false
	}
	if !enabled {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":       false,
			"error":    "plugin_disabled",
			"pluginId": networkPluginID,
		})
		return false
	}
	return true
}
