package ohpd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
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
	Proto     string // "tcp", "udp", or "any"
	PortSpec  string // e.g. "18091/tcp", "8000:8010/tcp", "8888"
	Comment   string
	Args      []string // direct argv passed to exec.CommandContext(ctx, "ufw", args...)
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

// BuildUFWCommand validates parameters for ufw_allow, ufw_deny, or ufw_delete,
// enforces SSH lockout protection on deny/delete, and constructs direct exec argv.
func BuildUFWCommand(action string, params map[string]string, fallbackTarget string, protectedPorts []int) (UFWCommandSpec, error) {
	norm := normalizeActionCode(action)
	if params == nil {
		params = map[string]string{}
	}

	switch norm {
	case "ufw_allow", "ufw_deny":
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
		comment, err := ValidateUFWComment(params["comment"])
		if err != nil {
			return UFWCommandSpec{}, err
		}

		if norm == "ufw_deny" {
			if err := CheckUFWSSHLockout(start, end, protectedPorts); err != nil {
				return UFWCommandSpec{}, err
			}
		}

		portSpec := rawPort
		if proto == "tcp" || proto == "udp" {
			portSpec = fmt.Sprintf("%s/%s", rawPort, proto)
		}

		sub := "allow"
		if norm == "ufw_deny" {
			sub = "deny"
		}
		args := []string{sub, portSpec}
		if comment != "" {
			args = append(args, "comment", comment)
		}
		return UFWCommandSpec{
			Action:    norm,
			PortStart: start,
			PortEnd:   end,
			IsRange:   isRange,
			Proto:     proto,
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
		if ruleAction != "allow" && ruleAction != "deny" {
			return UFWCommandSpec{}, fmt.Errorf("%w: invalid UFW ruleAction %q (expected allow or deny)", ErrInvalidTarget, params["ruleAction"])
		}

		if err := CheckUFWSSHLockout(start, end, protectedPorts); err != nil {
			return UFWCommandSpec{}, err
		}

		portSpec := portPart
		if proto == "tcp" || proto == "udp" {
			portSpec = fmt.Sprintf("%s/%s", portPart, proto)
		}

		return UFWCommandSpec{
			Action:    norm,
			PortStart: start,
			PortEnd:   end,
			IsRange:   isRange,
			Proto:     proto,
			PortSpec:  portSpec,
			Args:      []string{"--force", "delete", ruleAction, portSpec},
		}, nil

	default:
		return UFWCommandSpec{}, fmt.Errorf("%w: %q", ErrUnsupportedAction, action)
	}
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
