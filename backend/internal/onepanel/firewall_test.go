package onepanel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type firewallMockStep struct {
	method string
	path   string
	body   string
	data   any
}

func mockFirewall(t *testing.T, version string, steps ...firewallMockStep) *Client {
	t.Helper()
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index := int(requests.Add(1)) - 1
		if index >= len(steps) {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", http.StatusNotFound)
			return
		}
		step := steps[index]
		if r.Method != step.method || r.URL.RequestURI() != "/api/"+version+step.path {
			t.Errorf("got %s %s, want %s /api/%s%s", r.Method, r.URL.RequestURI(), step.method, version, step.path)
			http.Error(w, "unexpected", http.StatusNotFound)
			return
		}
		if step.body != "" {
			var got, want any
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("decode request: %v", err)
			}
			if err := json.Unmarshal([]byte(step.body), &want); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("body = %v, want %s", got, step.body)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": step.data})
	}))
	t.Cleanup(func() {
		server.Close()
		// 冷却记录按面板地址绑定；测试端口可能被复用，不能跨用例保留。
		recentFirewallDeletes.Clear()
		if got := int(requests.Load()); got != len(steps) {
			t.Errorf("made %d requests, want %d", got, len(steps))
		}
	})
	c, err := NewClient(server.URL, version, "test-key", "", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestFirewallV1ListOnly(t *testing.T) {
	c := mockFirewall(t, APIV1, firewallMockStep{"POST", "/hosts/firewall/search", `{"page":2,"pageSize":50,"type":"port"}`,
		json.RawMessage(`{"total":52,"items":[
			{"port":"8080","protocol":"tcp","address":"192.0.2.0/24","strategy":"accept","description":"service"},
			{"port":"9000","protocol":"udp","address":"Anywhere","strategy":"drop","usedStatus":"(1panel)"}
		]}`)})
	page, err := c.ListFirewallRules(context.Background(), 2)
	if err != nil || page.Total != 52 || len(page.Items) != 2 {
		t.Fatalf("list = %+v, %v", page, err)
	}
	if got := page.Items[0]; got != (FirewallRule{
		ID: "v1-view-50", Port: "8080", Protocol: "tcp", Address: "192.0.2.0/24", Action: "accept", Comment: "service",
	}) {
		t.Fatalf("rule = %+v", got)
	}
	for _, rule := range page.Items {
		if rule.CanDelete {
			t.Fatalf("v1 must not advertise lossy deletes: %+v", rule)
		}
		if err := c.DeleteFirewallRule(context.Background(), rule.ID); !errors.Is(err, ErrTarget) {
			t.Fatalf("delete = %v, want ErrTarget", err)
		}
	}
}

func TestFirewallV1AllowUsesUFWOnly(t *testing.T) {
	t.Run("ufw", func(t *testing.T) {
		c := mockFirewall(t, APIV1,
			firewallMockStep{"GET", "/hosts/firewall/base", "", json.RawMessage(`{"name":"ufw"}`)},
			firewallMockStep{"POST", "/hosts/firewall/port", `{"operation":"add","address":"192.0.2.0/24","port":"5353","protocol":"udp","strategy":"accept"}`, nil},
		)
		if err := c.AllowFirewallPort(context.Background(), 5353, "UDP", "192.0.2.0/24"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("firewalld would reload other runtime rules", func(t *testing.T) {
		c := mockFirewall(t, APIV1, firewallMockStep{"GET", "/hosts/firewall/base", "", json.RawMessage(`{"name":"firewalld"}`)})
		if err := c.AllowFirewallPort(context.Background(), 5353, "udp", "192.0.2.1"); !errors.Is(err, ErrTarget) {
			t.Fatalf("allow = %v, want ErrTarget", err)
		}
	})
}

func TestFirewallAllowRejectsNonAtomicInput(t *testing.T) {
	for _, version := range []string{APIV1, APIV2} {
		c := mockFirewall(t, version)
		for _, tc := range []struct {
			port     int
			protocol string
			source   string
		}{
			{0, "tcp", "192.0.2.1"}, {65536, "tcp", "192.0.2.1"},
			{443, "tcp/udp", "192.0.2.1"}, {443, "all", "192.0.2.1"},
			{443, "tcp", ""}, {443, "tcp", "Anywhere"}, {443, "tcp", "0.0.0.0/0"}, {443, "tcp", "::/0"},
			{443, "tcp", "192.0.2.1,192.0.2.2"}, {443, "tcp", "192.0.2.1/24"},
			{443, "tcp", "fe80::1%eth0"}, {443, "tcp", "::ffff:192.0.2.1"}, {443, "tcp", "[2001:db8::1]:80"},
		} {
			if err := c.AllowFirewallPort(context.Background(), tc.port, tc.protocol, tc.source); !errors.Is(err, ErrQuery) {
				t.Errorf("%s allow %v: %v, want ErrQuery", version, tc, err)
			}
		}
		if _, err := c.ListFirewallRules(context.Background(), 0); !errors.Is(err, ErrQuery) {
			t.Errorf("%s list invalid page: %v, want ErrQuery", version, err)
		}
	}
}

func firewallMockV2Settings(provider, panelPort string, ipv6 bool) firewallMockStep {
	return firewallMockStep{"GET", "/hosts/firewall/settings", "", map[string]any{
		"system": map[string]any{"selected": provider}, "panelPort": panelPort, "sshPort": "2222", "ipv6Enabled": ipv6,
	}}
}

func TestFirewallV2AllowQueuesOneRuleWithoutInitializing(t *testing.T) {
	for _, tc := range []struct{ provider, scope string }{
		{"ufw", `"chain":"incoming"`},
		{"firewalld", `"zone":"public"`},
		{"iptables", `"table":"filter","chain":"1PANEL_BASIC"`},
		{"nftables", `"table":"filter","chain":"1PANEL_BASIC"`},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			c := mockFirewall(t, APIV2, firewallMockV2Settings(tc.provider, "12345", true), firewallMockStep{
				"POST", "/hosts/firewall/rules",
				fmt.Sprintf(`{"items":[{"rule":{"scope":{"provider":%q,"family":"ipv6","direction":"input",%s},"protocol":"tcp","sourceAddress":"2001:db8::/64","destinationPort":"8443","action":"accept"}}]}`, tc.provider, tc.scope),
				json.RawMessage(`{"queued":true,"taskID":"create-task","succeeded":0}`),
			})
			if err := c.AllowFirewallPort(context.Background(), 8443, "tcp", "2001:db8::/64"); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Run("IPv6 disabled", func(t *testing.T) {
		c := mockFirewall(t, APIV2, firewallMockV2Settings("ufw", "12345", false))
		if err := c.AllowFirewallPort(context.Background(), 8443, "tcp", "2001:db8::1"); !errors.Is(err, ErrTarget) {
			t.Fatalf("allow = %v, want ErrTarget", err)
		}
	})
}

type firewallV2Fixture struct {
	Rule        map[string]any `json:"rule"`
	Observed    map[string]any `json:"observed"`
	IsWhitelist bool           `json:"isWhitelist"`
}

func firewallMockV2Rule(provider, port string, position int) firewallV2Fixture {
	scope, _, locatorKey := firewallMockV2Scope(provider)
	native, persistence := "rule", ""
	raw := "-A 1PANEL_BASIC -s 192.0.2.0/24 -p tcp -m tcp --dport " + port + " -j ACCEPT"
	canonical, nativeID := raw, ""
	switch provider {
	case "ufw":
		native, persistence = "ufw_rule", "converged"
		raw = fmt.Sprintf("[%2d] %s/tcp ALLOW IN 192.0.2.0/24", position, port)
		canonical, nativeID = "accept|tcp|192.0.2.0/24||"+port+"|", fmt.Sprint(position)
	case "firewalld":
		native, persistence = "rich_rule", "converged"
		raw = `rule family="ipv4" source address="192.0.2.0/24" port port="` + port + `" protocol="tcp" accept`
		canonical, nativeID = "rich:"+raw, "rich:"+raw
	case "nftables":
		raw = "ip saddr 192.0.2.0/24 tcp dport " + port + " accept"
		canonical, nativeID = raw, fmt.Sprint(position)
	}
	rule := map[string]any{
		"scope": scope, "destinationPort": port, "protocol": "tcp", "sourceAddress": "192.0.2.0/24",
		"action": "accept", "nativeKind": native,
	}
	display := make(map[string]any, len(rule)+1)
	for k, v := range rule {
		display[k] = v
	}
	display["description"] = "operator note"
	return firewallV2Fixture{
		Rule: display, Observed: map[string]any{
			"rule": rule, "instanceKey": fmt.Sprintf("sha256:%064x", position), "parseStatus": "supported",
			"protected": false, "persistence": persistence, "raw": raw,
			"locator": map[string]any{"provider": provider, "scopeKey": locatorKey, "canonical": canonical, "nativeId": nativeID, "position": position},
		},
	}
}

func firewallMockV2Scope(provider string) (map[string]any, string, string) {
	scope := map[string]any{"provider": provider, "family": "ipv4", "direction": "input"}
	var locatorKey string
	switch provider {
	case "ufw":
		scope["chain"], locatorKey = "incoming", "ufw:incoming:ipv4"
	case "firewalld":
		scope["zone"], locatorKey = "public", "firewalld:public:input"
	default:
		scope["table"], scope["chain"], locatorKey = "filter", "1PANEL_BASIC", provider+":ipv4:filter:1PANEL_BASIC:input"
	}
	searchScope := make(map[string]any, len(scope))
	for k, v := range scope {
		searchScope[k] = v
	}
	if provider == "firewalld" {
		searchScope["family"] = "inet"
	}
	data, _ := json.Marshal(searchScope)
	return scope, string(data), locatorKey
}

func firewallMockV2Inventory(provider string, items ...firewallV2Fixture) firewallMockStep {
	_, scope, _ := firewallMockV2Scope(provider)
	return firewallMockStep{"POST", "/hosts/firewall/rules/search", `{"all":true,"page":1,"pageSize":50,"scopes":[` + scope + `]}`, map[string]any{
		"total": len(items), "items": items,
	}}
}

func TestFirewallV2DeletesFreshSingleObservedRule(t *testing.T) {
	for _, provider := range []string{"ufw", "iptables", "firewalld"} {
		t.Run(provider, func(t *testing.T) {
			item := firewallMockV2Rule(provider, "8443", 5)
			observed, _ := json.Marshal(item.Observed)
			scope, _ := json.Marshal(item.Rule["scope"])
			deleteBody := fmt.Sprintf(`{"targets":[{"scope":%s,"instanceKey":%q,"observed":%s}]}`, scope, item.Observed["instanceKey"], observed)
			settings := firewallMockV2Settings(provider, "12345", false)
			inventory := firewallMockV2Inventory(provider, item)
			c := mockFirewall(t, APIV2, settings, inventory, settings, inventory,
				firewallMockStep{"POST", "/hosts/firewall/rules/delete", deleteBody, json.RawMessage(`{"queued":true,"taskID":"delete-task"}`)},
			)
			page, err := c.ListFirewallRules(context.Background(), 1)
			if err != nil || page.Total != 1 || len(page.Items) != 1 {
				t.Fatalf("list = %+v, %v", page, err)
			}
			rule := page.Items[0]
			if !rule.CanDelete || rule.Comment != "operator note" || rule.Port != "8443" || rule.Address != "192.0.2.0/24" || rule.Protocol != "tcp" || rule.Action != "accept" {
				t.Fatalf("rule = %+v", rule)
			}
			if err := c.DeleteFirewallRule(context.Background(), rule.ID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFirewallV2DeleteFailsClosedOnFreshInventory(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*firewallV2Fixture)
	}{
		{"protected", func(item *firewallV2Fixture) { item.Observed["protected"] = true }},
		{"whitelisted", func(item *firewallV2Fixture) { item.IsWhitelist = true }},
		{"missing protection flag", func(item *firewallV2Fixture) { delete(item.Observed, "protected") }},
		{"partially parsed", func(item *firewallV2Fixture) { item.Observed["parseStatus"] = "partial" }},
		{"stale instance", func(item *firewallV2Fixture) { item.Observed["instanceKey"] = fmt.Sprintf("sha256:%064x", 99) }},
		{"mismatched row", func(item *firewallV2Fixture) { item.Rule["destinationPort"] = "8444" }},
		{"different locator scope", func(item *firewallV2Fixture) {
			item.Observed["locator"].(map[string]any)["scopeKey"] = "ufw:incoming:ipv6"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := firewallMockV2Rule("ufw", "8443", 1)
			tc.mutate(&current)
			settings := firewallMockV2Settings("ufw", "12345", false)
			c := mockFirewall(t, APIV2, settings, firewallMockV2Inventory("ufw", firewallMockV2Rule("ufw", "8443", 1)),
				settings, firewallMockV2Inventory("ufw", current))
			page, err := c.ListFirewallRules(context.Background(), 1)
			if err != nil || len(page.Items) != 1 || !page.Items[0].CanDelete {
				t.Fatalf("initial list = %+v, %v", page, err)
			}
			if err := c.DeleteFirewallRule(context.Background(), page.Items[0].ID); !errors.Is(err, ErrTarget) {
				t.Fatalf("delete = %v, want ErrTarget without issuing a write", err)
			}
		})
	}
}

func TestFirewallV2AmbiguityAcrossPagesPreventsDelete(t *testing.T) {
	settings := firewallMockV2Settings("ufw", "12345", false)
	first := firewallMockV2Rule("ufw", "8443", 1)
	rules := []firewallV2Fixture{first}
	for i := 1; i < PageSize; i++ {
		rules = append(rules, firewallMockV2Rule("ufw", fmt.Sprint(9000+i), i+1))
	}
	// Its position/instanceKey differ, but UFW's actual deletion specification is the same.
	rules = append(rules, firewallMockV2Rule("ufw", "8443", PageSize+1))
	c := mockFirewall(t, APIV2, settings, firewallMockV2Inventory("ufw", first),
		settings, firewallMockV2Inventory("ufw", rules...), settings, firewallMockV2Inventory("ufw", rules...))
	page, err := c.ListFirewallRules(context.Background(), 1)
	if err != nil || len(page.Items) != 1 || !page.Items[0].CanDelete {
		t.Fatalf("initial list = %+v, %v", page, err)
	}
	if err := c.DeleteFirewallRule(context.Background(), page.Items[0].ID); !errors.Is(err, ErrTarget) {
		t.Fatalf("delete with duplicate spec = %v, want ErrTarget", err)
	}
	page, err = c.ListFirewallRules(context.Background(), 2)
	if err != nil || page.Total != PageSize+1 || len(page.Items) != 1 || page.Items[0].CanDelete {
		t.Fatalf("ambiguous page = %+v, %v", page, err)
	}
}

func TestFirewallV2ListsButDoesNotDeleteUnsafeRules(t *testing.T) {
	for _, tc := range []struct{ name, provider, port, panelPort string }{
		{"reusable nft handle", "nftables", "8443", "12345"},
		{"panel port behind reverse proxy", "ufw", "12345", "12345"},
		{"unknown real panel port", "ufw", "8443", ""},
		{"SSH port", "ufw", "2222", "12345"},
		{"range", "ufw", "8443-8445", "12345"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := mockFirewall(t, APIV2, firewallMockV2Settings(tc.provider, tc.panelPort, false),
				firewallMockV2Inventory(tc.provider, firewallMockV2Rule(tc.provider, tc.port, 1)))
			page, err := c.ListFirewallRules(context.Background(), 1)
			if err != nil || len(page.Items) != 1 || page.Items[0].CanDelete {
				t.Fatalf("list = %+v, %v", page, err)
			}
			if err := c.DeleteFirewallRule(context.Background(), page.Items[0].ID); !errors.Is(err, ErrTarget) {
				t.Fatalf("delete = %v, want ErrTarget", err)
			}
		})
	}
}

func TestFirewallV2DeleteRequiresKnownSSHPort(t *testing.T) {
	for _, tc := range []struct {
		name string
		port any
	}{
		{"missing", nil}, {"null", nil}, {"empty", ""}, {"non-numeric", "unknown"}, {"zero", "0"}, {"out-of-range", "65536"}, {"wrong type", 2222},
	} {
		t.Run(tc.name, func(t *testing.T) {
			known := firewallMockV2Settings("ufw", "12345", false)
			unknown := firewallMockV2Settings("ufw", "12345", false)
			fields := unknown.data.(map[string]any)
			if tc.name == "missing" {
				delete(fields, "sshPort")
			} else {
				fields["sshPort"] = tc.port
			}
			inventory := firewallMockV2Inventory("ufw", firewallMockV2Rule("ufw", "8443", 1))
			c := mockFirewall(t, APIV2, known, inventory, unknown, inventory, unknown, inventory)
			initial, err := c.ListFirewallRules(t.Context(), 1)
			if err != nil || len(initial.Items) != 1 || !initial.Items[0].CanDelete {
				t.Fatalf("initial list = %+v, %v", initial, err)
			}
			// A previously deletable ID still has to pass the SSH protection check against fresh settings.
			if err := c.DeleteFirewallRule(t.Context(), initial.Items[0].ID); !errors.Is(err, ErrTarget) {
				t.Fatalf("delete with unknown SSH port = %v, want ErrTarget without issuing a write", err)
			}
			current, err := c.ListFirewallRules(t.Context(), 1)
			if err != nil || len(current.Items) != 1 || current.Items[0].CanDelete {
				t.Fatalf("list with unknown SSH port = %+v, %v", current, err)
			}
		})
	}
}

func TestFirewallV2RequiresCompleteInventory(t *testing.T) {
	settings := firewallMockV2Settings("firewalld", "12345", false)
	item := firewallMockV2Rule("firewalld", "8443", 1)
	inventory := firewallMockV2Inventory("firewalld", item)
	inventory.data.(map[string]any)["total"] = 2
	c := mockFirewall(t, APIV2, settings, inventory)
	if _, err := c.ListFirewallRules(context.Background(), 1); !errors.Is(err, ErrResponse) {
		t.Fatalf("truncated list = %v, want ErrResponse", err)
	}
}

func TestFirewallV2InventoryWithRuntimeMismatchIsReadOnly(t *testing.T) {
	item := firewallMockV2Rule("firewalld", "8443", 1)
	ipOnly := firewallMockV2Rule("firewalld", "", 2)
	inventory := firewallMockV2Inventory("firewalld", item, ipOnly)
	inventory.data.(map[string]any)["notices"] = json.RawMessage(`[{"code":"runtime_permanent_mismatch","values":["rich_rules"]}]`)
	c := mockFirewall(t, APIV2, firewallMockV2Settings("firewalld", "12345", false), inventory)
	page, err := c.ListFirewallRules(context.Background(), 1)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].CanDelete {
		t.Fatalf("list = %+v, %v", page, err)
	}
}

func TestFirewallV2RuleIDIsBoundToPanel(t *testing.T) {
	settings := firewallMockV2Settings("ufw", "12345", false)
	inventory := firewallMockV2Inventory("ufw", firewallMockV2Rule("ufw", "8443", 1))
	from := mockFirewall(t, APIV2, settings, inventory)
	to := mockFirewall(t, APIV2, settings, inventory)
	page, err := from.ListFirewallRules(context.Background(), 1)
	if err != nil || len(page.Items) != 1 || !strings.HasPrefix(page.Items[0].ID, "v2-") {
		t.Fatalf("list = %+v, %v", page, err)
	}
	if err := to.DeleteFirewallRule(context.Background(), page.Items[0].ID); !errors.Is(err, ErrTarget) {
		t.Fatalf("different panel delete = %v, want ErrTarget", err)
	}
}

func TestFirewallV2DeleteIsNotResubmittedWhileSettling(t *testing.T) {
	item := firewallMockV2Rule("ufw", "8443", 5)
	settings := firewallMockV2Settings("ufw", "12345", false)
	inventory := firewallMockV2Inventory("ufw", item)
	deleted := firewallMockStep{"POST", "/hosts/firewall/rules/delete", "", json.RawMessage(`{"queued":true,"taskID":"delete-task"}`)}
	// 第一次删除被写前守卫拒绝，未发送；之后提交一次。规则仍在清单中，
	// 经另一个地址绑定的同一面板也不得再次提交。
	c := mockFirewall(t, APIV2, settings, inventory, settings, inventory, settings, inventory,
		settings, inventory, deleted, settings, inventory, settings, inventory)
	other, err := NewClient(strings.Replace(c.origin, "127.0.0.1", "localhost", 1), APIV2, "test-key", "", time.Now)
	if err != nil {
		t.Fatal(err)
	}
	page, err := c.ListFirewallRules(t.Context(), 1)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("list = %+v, %v", page, err)
	}
	otherPage, err := other.ListFirewallRules(t.Context(), 1)
	if err != nil || len(otherPage.Items) != 1 || otherPage.Items[0].ID == page.Items[0].ID {
		t.Fatalf("other address list = %+v, %v", otherPage, err)
	}
	id := page.Items[0].ID
	refused := errors.New("refused before dispatch")
	guarded := c.WithWriteGuard(func(context.Context) (func(), error) { return nil, refused })
	if err := guarded.DeleteFirewallRule(t.Context(), id); !errors.Is(err, refused) {
		t.Fatalf("guarded delete = %v, want the guard error", err)
	}
	if err := c.DeleteFirewallRule(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteFirewallRule(t.Context(), id); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("repeat delete = %v, want ErrOperationInProgress", err)
	}
	if err := other.DeleteFirewallRule(t.Context(), otherPage.Items[0].ID); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("delete through another address = %v, want ErrOperationInProgress", err)
	}
	var keys []string
	recentFirewallDeletes.Range(func(key, _ any) bool { keys = append(keys, key.(string)); return true })
	if len(keys) != 1 || firewallDeleteSettling(keys[0], time.Now().Add(firewallDeleteSettleTime)) {
		t.Fatalf("settling records = %v; a settled delete must stop blocking the rule", keys)
	}
}

func TestFirewallChangesDoNotOverlap(t *testing.T) {
	c := mockFirewall(t, APIV2)
	firewallChanges.Lock()
	t.Cleanup(firewallChanges.Unlock)
	if err := c.DeleteFirewallRule(t.Context(), "v2-"+strings.Repeat("a", 64)); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("delete during another change = %v", err)
	}
	if err := c.AllowFirewallPort(t.Context(), 8443, "tcp", "192.0.2.10"); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("allow during another change = %v", err)
	}
}

func TestFirewallV2EmptyNullItemsAccepted(t *testing.T) {
	settings := firewallMockV2Settings("ufw", "12345", false)
	nullEmpty := firewallMockStep{"POST", "/hosts/firewall/rules/search", "", json.RawMessage(`{"total":0,"items":null}`)}
	sliceEmpty := firewallMockStep{"POST", "/hosts/firewall/rules/search", "", json.RawMessage(`{"total":0,"items":[]}`)}
	badTotal := firewallMockStep{"POST", "/hosts/firewall/rules/search", "", json.RawMessage(`{"total":1,"items":null}`)}

	c := mockFirewall(t, APIV2, settings, nullEmpty, settings, sliceEmpty, settings, badTotal)
	for _, label := range []string{"null items", "empty slice"} {
		page, err := c.ListFirewallRules(t.Context(), 1)
		if err != nil || page.Total != 0 || len(page.Items) != 0 {
			t.Fatalf("%s: page = %+v, err = %v", label, page, err)
		}
	}
	if _, err := c.ListFirewallRules(t.Context(), 1); !errors.Is(err, ErrResponse) {
		t.Fatalf("total=1 with null items = %v, want ErrResponse", err)
	}
}

func TestFirewallWriteDoesNotInheritReadTimeout(t *testing.T) {
	item := firewallMockV2Rule("ufw", "8444", 6)
	settings := firewallMockV2Settings("ufw", "12345", false)
	inventory := firewallMockV2Inventory("ufw", item)
	allowOK := firewallMockStep{"POST", "/hosts/firewall/rules", "", json.RawMessage(`{"queued":true}`)}
	deleteOK := firewallMockStep{"POST", "/hosts/firewall/rules/delete", "", json.RawMessage(`{"queued":true}`)}

	c := mockFirewall(t, APIV2, settings, inventory, settings, allowOK, settings, inventory, deleteOK)
	page, err := c.ListFirewallRules(t.Context(), 1)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("list = %+v, %v", page, err)
	}
	// Caller context carries a 30s deadline; writeGuard must NOT see it clipped to panelHTTP.Timeout (8s).
	checkWriteDeadline := func(label string, run func(context.Context, *Client) error) {
		t.Helper()
		callerCtx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		var guardRemaining time.Duration
		guarded := c.WithWriteGuard(func(gctx context.Context) (func(), error) {
			if dl, ok := gctx.Deadline(); ok {
				guardRemaining = time.Until(dl)
			}
			return func() {}, nil
		})
		if err := run(callerCtx, guarded); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if guardRemaining <= panelHTTP.Timeout+5*time.Second {
			t.Fatalf("%s: writeGuard deadline was clipped to %v (panelHTTP.Timeout=%v)", label, guardRemaining, panelHTTP.Timeout)
		}
	}
	checkWriteDeadline("allow", func(ctx context.Context, client *Client) error {
		return client.AllowFirewallPort(ctx, 8445, "tcp", "192.0.2.10")
	})
	checkWriteDeadline("delete", func(ctx context.Context, client *Client) error {
		return client.DeleteFirewallRule(ctx, page.Items[0].ID)
	})
}
