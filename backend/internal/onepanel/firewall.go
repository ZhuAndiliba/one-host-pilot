package onepanel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	firewallPath   = "/hosts/firewall"
	firewallV2Path = firewallPath + "/rules"
	firewallChain  = "1PANEL_BASIC"
)

type FirewallRule struct {
	ID        string `json:"id"`
	Port      string `json:"port"`
	Protocol  string `json:"protocol"`
	Address   string `json:"address"`
	Action    string `json:"action"`
	Comment   string `json:"comment"`
	CanDelete bool   `json:"canDelete"`
}

func (c *Client) ListFirewallRules(ctx context.Context, page int) (Page[FirewallRule], error) {
	if page < 1 || page > 10000 {
		return Page[FirewallRule]{}, ErrQuery
	}
	ctx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
	defer cancel()
	if c.prefix == "/api/v1" {
		return c.listFirewallV1(ctx, page)
	}
	entries, err := c.listFirewallV2(ctx)
	if err != nil {
		return Page[FirewallRule]{}, err
	}
	start := min((page-1)*PageSize, len(entries))
	end := min(start+PageSize, len(entries))
	result := Page[FirewallRule]{Total: int64(len(entries)), Items: make([]FirewallRule, 0, end-start)}
	for _, entry := range entries[start:end] {
		result.Items = append(result.Items, entry.rule)
	}
	return result, nil
}

func (c *Client) listFirewallV1(ctx context.Context, page int) (Page[FirewallRule], error) {
	type upstreamRule struct {
		Port        string `json:"port"`
		Protocol    string `json:"protocol"`
		Address     string `json:"address"`
		Strategy    string `json:"strategy"`
		Description string `json:"description"`
	}
	// v1 搜索会探查端口占用、异步清理已失效的面板备注记录，但不修改防火墙规则。
	rules, err := readHistoryPage[upstreamRule](ctx, c, firewallPath+"/search", page, struct {
		historyPageRequest
		Type string `json:"type"`
	}{historyPageRequest{page, PageSize}, "port"})
	if err != nil {
		return Page[FirewallRule]{}, err
	}
	items := make([]FirewallRule, 0, len(rules.Items))
	for i, rule := range rules.Items {
		items = append(items, FirewallRule{
			ID: "v1-view-" + strconv.Itoa((page-1)*PageSize+i), Port: rule.Port, Protocol: rule.Protocol,
			Address: rule.Address, Action: rule.Strategy, Comment: rule.Description,
		})
	}
	return Page[FirewallRule]{Total: rules.Total, Items: items}, nil
}

// AllowFirewallPort 只提交一条指定来源的入站规则。v2 的成功回执表示任务已入队。
func (c *Client) AllowFirewallPort(ctx context.Context, port int, protocol, source string) error {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	source = strings.TrimSpace(source)
	address, valid := firewallSource(source)
	if port < 1 || port > 65535 || !firewallProtocol(protocol) || !valid {
		return ErrQuery
	}
	sourceIP := address.Addr()
	if strings.Contains(source, "/") {
		source = address.String()
	} else {
		source = sourceIP.String()
	}
	if !firewallChanges.TryLock() {
		return ErrOperationInProgress
	}
	defer firewallChanges.Unlock()
	if c.prefix == "/api/v1" {
		var base struct {
			Name string `json:"name"`
		}
		readCtx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
		err := c.read(readCtx, http.MethodGet, firewallPath+"/base", nil, &base)
		cancel()
		if err != nil {
			return err
		}
		// v1 firewalld 每次写入都会全局 reload，可能覆盖无关的 runtime-only 规则。
		if base.Name != "ufw" {
			return fmt.Errorf("%w: only UFW can add rules without a firewall reload on 1Panel v1", ErrTarget)
		}
		return c.writeJSON(ctx, firewallPath+"/port", struct {
			Operation string `json:"operation"`
			Address   string `json:"address"`
			Port      string `json:"port"`
			Protocol  string `json:"protocol"`
			Strategy  string `json:"strategy"`
		}{"add", source, strconv.Itoa(port), protocol, "accept"})
	}
	readCtx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
	settings, err := c.firewallSettingsV2(readCtx)
	cancel()
	if err != nil {
		return err
	}
	family := "ipv4"
	if sourceIP.Is6() {
		if !*settings.IPv6Enabled {
			return fmt.Errorf("%w: IPv6 firewall support is disabled", ErrTarget)
		}
		family = "ipv6"
	}
	type item struct {
		Rule firewallV2Rule `json:"rule"`
	}
	// 不发送 initialize、备份、raw 或描述，也不使用 v2 的 /port（面板自身端口迁移）。
	return c.writeJSON(ctx, firewallV2Path, struct {
		Items []item `json:"items"`
	}{[]item{{Rule: firewallV2Rule{
		Scope: firewallScope(settings.System.Selected, family), DestinationPort: strconv.Itoa(port),
		Protocol: protocol, SourceAddress: source, Action: "accept",
	}}}})
}

// DeleteFirewallRule 只使用本次清单中重新核对的目标。v2 成功仅表示面板受理任务。
func (c *Client) DeleteFirewallRule(ctx context.Context, id string) error {
	if c.prefix == "/api/v1" {
		// UFW 清单丢失方向、IPv6、DENY/REJECT 区别；firewalld rich 清单丢失选择条件，
		// 且读取 runtime、删除 permanent。两者都没有可核对的单条实例身份。
		return fmt.Errorf("%w: 1Panel v1 cannot identify a single rule for deletion", ErrTarget)
	}
	if !firewallDigest(id, "v2-") {
		return ErrTarget
	}
	// 规则核对与提交在本控制面内不交错。v2 删除异步执行，刚提交的规则在清单中
	// 可能仍然存在，冷却期内不得据旧清单再次提交。
	if !firewallChanges.TryLock() {
		return ErrOperationInProgress
	}
	defer firewallChanges.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, panelHTTP.Timeout)
	entries, err := c.listFirewallV2(readCtx)
	cancel()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.rule.ID == id && entry.rule.CanDelete {
			settleKey := entry.target.settleKey()
			if firewallDeleteSettling(settleKey, c.now()) {
				return ErrOperationInProgress
			}
			err := c.writeJSON(ctx, firewallV2Path+"/delete", struct {
				Targets []firewallV2Target `json:"targets"`
			}{[]firewallV2Target{entry.target}})
			// 受理或结果不明时都可能已入队；写前守卫拒绝等未发送的错误不计入。
			if err == nil || errors.Is(err, ErrTimeout) || errors.Is(err, ErrNetwork) || errors.Is(err, ErrResponse) {
				recentFirewallDeletes.Store(settleKey, c.now())
			}
			return err
		}
	}
	return ErrTarget
}

// firewallDeleteSettleTime 覆盖 v2 删除任务通常的排队与执行时间。
const firewallDeleteSettleTime = 2 * time.Minute

// 同一面板可经 IP、域名等不同地址绑定，地址无法证明是否同一面板：
// 防火墙变更在整个控制面串行，冷却按面板返回的规则实例标识记录，宁可误报繁忙。
var (
	firewallChanges       sync.Mutex
	recentFirewallDeletes sync.Map // 规则作用域与实例标识 -> 提交时间。
)

// settleKey 只用面板返回的规则身份，不含访问地址。
func (t firewallV2Target) settleKey() string {
	return t.Scope.locatorKey() + "|" + t.InstanceKey
}

func firewallDeleteSettling(key string, now time.Time) bool {
	settling := false
	recentFirewallDeletes.Range(func(stored, value any) bool {
		if now.Sub(value.(time.Time)) >= firewallDeleteSettleTime {
			recentFirewallDeletes.Delete(stored)
		} else if stored == key {
			settling = true
		}
		return true
	})
	return settling
}

func firewallProtocol(protocol string) bool { return protocol == "tcp" || protocol == "udp" }

// 不能把 /0 限制交给 v2：上游会将它规范化为无限制来源。
func firewallSource(source string) (netip.Prefix, bool) {
	if ip, err := netip.ParseAddr(source); err == nil && ip.Zone() == "" && !ip.Is4In6() && !ip.IsUnspecified() {
		return netip.PrefixFrom(ip, ip.BitLen()), true
	}
	p, err := netip.ParsePrefix(source)
	return p, err == nil && p.Bits() > 0 && p == p.Masked() && !p.Addr().Is4In6() &&
		(p.Bits() < p.Addr().BitLen() || !p.Addr().IsUnspecified())
}

func firewallPort(port string) int {
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return 0
	}
	return int(n)
}

func firewallDigest(value, prefix string) bool {
	digest, ok := strings.CutPrefix(value, prefix)
	if !ok || len(digest) != 2*sha256.Size {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

type firewallV2Scope struct {
	Provider  string `json:"provider"`
	Family    string `json:"family"`
	Direction string `json:"direction"`
	Table     string `json:"table,omitempty"`
	Zone      string `json:"zone,omitempty"`
	Chain     string `json:"chain,omitempty"`
}

func firewallScope(provider, family string) firewallV2Scope {
	scope := firewallV2Scope{Provider: provider, Family: family, Direction: "input"}
	switch provider {
	case "firewalld":
		scope.Zone = "public"
	case "ufw":
		scope.Chain = "incoming"
	case "iptables", "nftables":
		scope.Table, scope.Chain = "filter", firewallChain
	}
	return scope
}

func (s firewallV2Scope) locatorKey() string {
	switch s.Provider {
	case "firewalld":
		return strings.Join([]string{s.Provider, s.Zone, s.Direction}, ":")
	case "ufw":
		return strings.Join([]string{s.Provider, s.Chain, s.Family}, ":")
	default:
		return strings.Join([]string{s.Provider, s.Family, s.Table, s.Chain, s.Direction}, ":")
	}
}

type firewallV2Rule struct {
	Scope              firewallV2Scope `json:"scope"`
	DestinationPort    string          `json:"destinationPort"`
	SourceAddress      string          `json:"sourceAddress"`
	Protocol           string          `json:"protocol"`
	Action             string          `json:"action"`
	NativeKind         string          `json:"nativeKind,omitempty"`
	SourcePort         string          `json:"sourcePort,omitempty"`
	DestinationAddress string          `json:"destinationAddress,omitempty"`
	Interface          string          `json:"interface,omitempty"`
	ConnectionStates   []string        `json:"connectionStates,omitempty"`
	Priority           *int            `json:"priority,omitempty"`
	Description        string          `json:"description,omitempty"`
}

type firewallV2Observed struct {
	Rule    firewallV2Rule `json:"rule"`
	Locator struct {
		Provider  string `json:"provider"`
		ScopeKey  string `json:"scopeKey"`
		Canonical string `json:"canonical"`
	} `json:"locator"`
	InstanceKey     string   `json:"instanceKey"`
	ParseStatus     string   `json:"parseStatus"`
	Protected       *bool    `json:"protected"`
	Persistence     string   `json:"persistence"`
	UncertainFields []string `json:"uncertainFields"`
	Raw             string   `json:"raw"`
}

type firewallV2Target struct {
	Scope       firewallV2Scope `json:"scope"`
	InstanceKey string          `json:"instanceKey"`
	Observed    json.RawMessage `json:"observed"`
}

type firewallV2Entry struct {
	rule   FirewallRule
	target firewallV2Target
}

type firewallV2Settings struct {
	System struct {
		Selected string `json:"selected"`
	} `json:"system"`
	IPv6Enabled *bool           `json:"ipv6Enabled"`
	PanelPort   string          `json:"panelPort"`
	SSHPort     json.RawMessage `json:"sshPort"`
}

func (c *Client) firewallSettingsV2(ctx context.Context) (firewallV2Settings, error) {
	var settings firewallV2Settings
	if err := c.read(ctx, http.MethodGet, firewallPath+"/settings", nil, &settings); err != nil {
		return settings, err
	}
	switch settings.System.Selected {
	case "ufw", "firewalld", "iptables", "nftables":
	default:
		return settings, fmt.Errorf("%w: no supported system firewall backend selected", ErrRoute)
	}
	if settings.IPv6Enabled == nil {
		return settings, ErrResponse
	}
	return settings, nil
}

func (c *Client) listFirewallV2(ctx context.Context) ([]firewallV2Entry, error) {
	settings, err := c.firewallSettingsV2(ctx)
	if err != nil {
		return nil, err
	}
	provider := settings.System.Selected
	scopes := []firewallV2Scope{firewallScope(provider, "ipv4")}
	if provider == "firewalld" {
		scopes[0].Family = "inet"
	} else if *settings.IPv6Enabled {
		scopes = append(scopes, firewallScope(provider, "ipv6"))
	}
	type firewallV2InventoryItem struct {
		Rule        firewallV2Rule  `json:"rule"`
		Observed    json.RawMessage `json:"observed"`
		IsWhitelist *bool           `json:"isWhitelist"`
	}
	var inventory struct {
		Total   *int64            `json:"total"`
		Items   json.RawMessage   `json:"items"`
		Notices []json.RawMessage `json:"notices"`
	}
	// 原生删除不一定用 instanceKey 选规则。读取整个受控入站范围以排除跨页重复选择条件。
	if err := c.readJSON(ctx, firewallV2Path+"/search", struct {
		historyPageRequest
		Scopes []firewallV2Scope `json:"scopes"`
		All    bool              `json:"all"`
	}{historyPageRequest{1, PageSize}, scopes, true}, &inventory); err != nil {
		return nil, err
	}
	var items []firewallV2InventoryItem
	if inventory.Total == nil || *inventory.Total < 0 || json.Unmarshal(inventory.Items, &items) != nil || *inventory.Total != int64(len(items)) {
		return nil, ErrResponse
	}
	observations := make([]firewallV2Observed, len(items))
	keys, selectors := map[string]int{}, map[string]int{}
	panelPort, originPort := firewallPort(settings.PanelPort), c.firewallOriginPort()
	// 未知 SSH 端口时保留只读清单；不能假定仍使用 22。
	var configuredSSHPort string
	_ = json.Unmarshal(settings.SSHPort, &configuredSSHPort) // 缺失、null 或非字符串保留空值。
	sshPort := firewallPort(configuredSSHPort)
	complete := len(inventory.Notices) == 0 && panelPort != 0 && originPort != 0 && sshPort != 0
	for i, item := range items {
		o := &observations[i]
		if json.Unmarshal(item.Observed, o) != nil || !firewallDigest(o.InstanceKey, "sha256:") ||
			o.Rule.Scope.Provider != provider || o.Locator.Provider != provider ||
			o.Locator.ScopeKey != o.Rule.Scope.locatorKey() || o.Locator.Canonical == "" {
			complete = false
			continue
		}
		keys[o.InstanceKey]++
		selectors[o.selector()]++
	}

	entries := make([]firewallV2Entry, 0, len(items))
	for i, item := range items {
		r, o := item.Rule, observations[i]
		if r.DestinationPort == "" {
			continue // 不投影地址规则或没有目的端口的原生对象。
		}
		port := firewallPort(r.DestinationPort)
		scope := r.Scope
		validFamily := scope.Family == "ipv4" || (scope.Family == "ipv6" && *settings.IPv6Enabled)
		deletable := complete && validFamily && scope == firewallScope(provider, scope.Family) &&
			port != 0 && port != panelPort && port != originPort && port != 22 && port != sshPort &&
			item.IsWhitelist != nil && !*item.IsWhitelist && keys[o.InstanceKey] == 1 && selectors[o.selector()] == 1 && o.exactPort(r)
		entry := firewallV2Entry{rule: FirewallRule{
			ID: "v2-view-" + strconv.Itoa(i), Port: r.DestinationPort, Protocol: r.Protocol,
			Address: r.SourceAddress, Action: r.Action, Comment: r.Description, CanDelete: deletable,
		}}
		if deletable {
			// ID 绑定面板和原生选择条件，而不允许调用方提供 scope、原生规则或删除参数。
			sum := sha256.Sum256([]byte(c.origin + "\x00" + o.InstanceKey + "\x00" + o.selector()))
			entry.rule.ID = "v2-" + hex.EncodeToString(sum[:])
			entry.target = firewallV2Target{scope, o.InstanceKey, item.Observed}
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (c *Client) firewallOriginPort() int {
	u, err := url.Parse(c.origin)
	if err != nil {
		return 0
	}
	if port := u.Port(); port != "" {
		return firewallPort(port)
	}
	if u.Scheme == "https" {
		return 443
	}
	return 80
}

func (o firewallV2Observed) selector() string {
	// iptables 的 command-only 删除使用完整原生规格；UFW 按规则内容而非编号删除。
	value := o.Locator.Canonical
	if o.Rule.Scope.Provider == "iptables" {
		value = o.Raw
	}
	return o.Rule.Scope.locatorKey() + "\x00" + value
}

func (o firewallV2Observed) exactPort(view firewallV2Rule) bool {
	r := o.Rule
	addr, validSource := firewallSource(r.SourceAddress)
	if r.Scope != view.Scope || r.NativeKind != view.NativeKind || r.DestinationPort != view.DestinationPort ||
		r.Action != view.Action || r.SourceAddress != view.SourceAddress || r.Protocol != view.Protocol ||
		!firewallProtocol(r.Protocol) || !validSource || (r.Scope.Family == "ipv6") != addr.Addr().Is6() ||
		r.SourcePort != "" || r.DestinationAddress != "" || r.Interface != "" || len(r.ConnectionStates) != 0 ||
		(r.Action != "accept" && r.Action != "drop" && r.Action != "reject") ||
		o.Protected == nil || *o.Protected || o.ParseStatus != "supported" || len(o.UncertainFields) != 0 ||
		o.Raw == "" || strings.ContainsAny(o.Raw, "\r\n\x00") {
		return false
	}
	switch r.Scope.Provider {
	case "ufw":
		return r.NativeKind == "ufw_rule" && o.Persistence == "converged" &&
			o.Locator.Canonical == strings.Join([]string{r.Action, r.Protocol, r.SourceAddress, "", r.DestinationPort, ""}, "|")
	case "iptables":
		return r.NativeKind == "rule" && o.Locator.Canonical == o.Raw && strings.HasPrefix(o.Raw, "-A "+firewallChain+" ")
	case "firewalld":
		canonical := "rich:rule family=" + strconv.Quote(r.Scope.Family)
		if r.Priority != nil && *r.Priority != 0 {
			canonical += " priority=" + strconv.Quote(strconv.Itoa(*r.Priority))
		}
		canonical += fmt.Sprintf(" source address=%q port port=%q protocol=%q %s", r.SourceAddress, r.DestinationPort, r.Protocol, r.Action)
		return r.NativeKind == "rich_rule" && o.Persistence == "converged" && o.Locator.Canonical == canonical
	default:
		// v2 nftables 在任务中只按 handle 删除，不在执行时复核 instanceKey；handle 可被重用。
		return false
	}
}
