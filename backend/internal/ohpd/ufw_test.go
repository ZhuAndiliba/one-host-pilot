package ohpd

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func setupUFWTestServer(t *testing.T, sshPort int, connected bool) (*Server, *MemStore, *[][]string) {
	t.Helper()
	store := NewMemStore()
	cfg := DefaultConfig()
	srv := NewServer(cfg, store)

	t0 := time.Date(2026, 12, 1, 21, 30, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return t0 })

	var captured [][]string
	exec := NewLocalExecutor()
	exec.Runner = func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		call := append([]string{name}, args...)
		captured = append(captured, call)
		return []byte("Rule updated\n"), nil
	}
	srv.SetExecutor(exec)

	cred, err := GenerateCredential("host-ufw-1")
	if err != nil {
		t.Fatalf("gen cred: %v", err)
	}
	reg, err := store.RegisterHost(context.Background(), protocol.RegisterHostRequest{
		ID:   "host-ufw-1",
		Name: "UFW Test Host",
		IP:   "10.0.0.10",
	}, cred, t0)
	if err != nil {
		t.Fatalf("register host: %v", err)
	}

	if connected {
		rep := protocol.ProbeReport{
			HostID:        "host-ufw-1",
			CredentialID:  reg.CredentialID,
			Seq:           1,
			CollectedAt:   t0,
			PayloadDigest: "sha256:ufw-1",
			Inventory: &protocol.ProbeInventory{
				SSHPolicy: &protocol.ProbeSSHPolicy{
					Port:            sshPort,
					PasswordAuth:    false,
					PermitRootLogin: "prohibit-password",
				},
			},
		}
		rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))
		if rec.Code != http.StatusOK {
			t.Fatalf("probe report failed: %d %s", rec.Code, rec.Body.String())
		}
	}

	return srv, store, &captured
}

func TestUFW_ValidAllowDenyDeleteCommandArgs(t *testing.T) {
	srv, _, captured := setupUFWTestServer(t, 22, true)

	// 1. ufw_allow single port tcp with comment
	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_allow",
		TargetType:      "firewall",
		TargetLabel:     "18091/tcp",
		ViaConfirmation: true,
		Params: map[string]string{
			"port":    "18091",
			"proto":   "tcp",
			"comment": "OH Pilot 探针上报",
		},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on ufw_allow, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. ufw_allow single port with proto=any (no /proto suffix)
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_allow",
		TargetType:      "firewall",
		TargetLabel:     "8888",
		ViaConfirmation: true,
		Params: map[string]string{
			"port":  "8888",
			"proto": "any",
		},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on ufw_allow any, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. ufw_deny port range udp
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_deny",
		TargetType:      "firewall",
		TargetLabel:     "8000:8010/udp",
		ViaConfirmation: true,
		Params: map[string]string{
			"port":    "8000:8010",
			"proto":   "udp",
			"comment": "block range",
		},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on ufw_deny range, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. ufw_delete with trailing (v6) stripped cleanly
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_delete",
		TargetType:      "firewall",
		TargetLabel:     "18091/tcp (v6)",
		ViaConfirmation: true,
		Params: map[string]string{
			"portProto":  "18091/tcp (v6)",
			"ruleAction": "allow",
		},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on ufw_delete, got %d: %s", rec.Code, rec.Body.String())
	}

	expectedCalls := [][]string{
		{"ufw", "allow", "18091/tcp", "comment", "OH Pilot 探针上报"},
		{"ufw", "allow", "8888"},
		{"ufw", "deny", "8000:8010/udp", "comment", "block range"},
		{"ufw", "--force", "delete", "allow", "18091/tcp"},
	}
	if !reflect.DeepEqual(*captured, expectedCalls) {
		t.Fatalf("captured ufw argv mismatch:\ngot:  %#v\nwant: %#v", *captured, expectedCalls)
	}
}

func TestUFW_ValidationAndInjectionRejected(t *testing.T) {
	srv, _, captured := setupUFWTestServer(t, 22, true)

	cases := []struct {
		name   string
		action string
		params map[string]string
	}{
		{"shell injection semicolon", "ufw_allow", map[string]string{"port": "18091;id", "proto": "tcp"}},
		{"port zero", "ufw_allow", map[string]string{"port": "0", "proto": "tcp"}},
		{"port over 65535", "ufw_allow", map[string]string{"port": "70000", "proto": "tcp"}},
		{"inverted range", "ufw_allow", map[string]string{"port": "9000:8000", "proto": "tcp"}},
		{"range without proto", "ufw_allow", map[string]string{"port": "8000:8010", "proto": "any"}},
		{"invalid proto", "ufw_allow", map[string]string{"port": "8080", "proto": "icmp"}},
		{"comment with newline", "ufw_allow", map[string]string{"port": "8080", "proto": "tcp", "comment": "ok\nrm -rf /"}},
		{"comment with quote", "ufw_allow", map[string]string{"port": "8080", "proto": "tcp", "comment": "bad'quote"}},
		{"comment over 64 chars", "ufw_allow", map[string]string{"port": "8080", "proto": "tcp", "comment": strings.Repeat("a", 65)}},
		{"delete bad ruleAction", "ufw_delete", map[string]string{"portProto": "8080/tcp", "ruleAction": "reset"}},
		{"delete injection portProto", "ufw_delete", map[string]string{"portProto": "8080/tcp;id", "ruleAction": "allow"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
				ActionCode:      tc.action,
				TargetType:      "firewall",
				ViaConfirmation: true,
				Params:          tc.params,
			}, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s: expected 400, got %d (%s)", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	if len(*captured) != 0 {
		t.Fatalf("expected ZERO ufw invocations on invalid inputs, got %#v", *captured)
	}
}

func TestUFW_SSHLockoutProtectionDefault22AndCustomSSHPort(t *testing.T) {
	// Host runs SSH on custom port 2222; BOTH 22 and 2222 must be protected!
	srv, store, captured := setupUFWTestServer(t, 2222, true)

	lockoutCases := []struct {
		name   string
		action string
		params map[string]string
	}{
		{"deny port 22", "ufw_deny", map[string]string{"port": "22", "proto": "tcp"}},
		{"deny range covering 22", "ufw_deny", map[string]string{"port": "20:25", "proto": "tcp"}},
		{"delete 22/tcp", "ufw_delete", map[string]string{"portProto": "22/tcp", "ruleAction": "allow"}},
		{"delete 22/tcp (v6)", "ufw_delete", map[string]string{"portProto": "22/tcp (v6)", "ruleAction": "allow"}},
		{"deny custom ssh port 2222", "ufw_deny", map[string]string{"port": "2222", "proto": "any"}},
		{"deny range covering 2222", "ufw_deny", map[string]string{"port": "2200:2250", "proto": "tcp"}},
		{"delete custom ssh port 2222/tcp", "ufw_delete", map[string]string{"portProto": "2222/tcp", "ruleAction": "allow"}},
	}

	for _, tc := range lockoutCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
				ActionCode:      tc.action,
				TargetType:      "firewall",
				TargetLabel:     tc.name,
				ViaConfirmation: true,
				Params:          tc.params,
			}, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s: expected 400 SSH lockout rejection, got %d (%s)", tc.name, rec.Code, rec.Body.String())
			}
			var resp protocol.HostActionResponse
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			if resp.Result != protocol.AuditResultBlocked || !strings.Contains(resp.Message, sshLockoutMessage) {
				t.Fatalf("%s: expected blocked SSH lockout message, got %+v", tc.name, resp)
			}
		})
	}

	if len(*captured) != 0 {
		t.Fatalf("expected ZERO ufw invocations on SSH lockout attempts, got %#v", *captured)
	}

	// Verify blocked audit entries were persisted.
	audits, _ := store.ListAuditLogs(context.Background(), "host-ufw-1", 20)
	blockedCount := 0
	for _, a := range audits {
		if a.Result == protocol.AuditResultBlocked && strings.Contains(a.Detail, sshLockoutMessage) {
			blockedCount++
		}
	}
	if blockedCount != len(lockoutCases) {
		t.Fatalf("expected %d blocked SSH lockout audit logs, got %d", len(lockoutCases), blockedCount)
	}
}

func TestUFW_PluginDisabledDisconnectedAndUnconfirmedGuards(t *testing.T) {
	// 1. Unconfirmed -> 400 + blocked audit
	srv, _, captured := setupUFWTestServer(t, 22, true)
	unconf := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_allow",
		TargetType:      "firewall",
		ViaConfirmation: false,
		Params:          map[string]string{"port": "18091", "proto": "tcp"},
	}, nil)
	if unconf.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when viaConfirmation=false, got %d", unconf.Code)
	}

	// 2. Network plugin disabled -> 403 plugin_disabled
	disRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/network", map[string]any{"enabled": false}, nil)
	if disRec.Code != http.StatusOK {
		t.Fatalf("disable network plugin failed: %d", disRec.Code)
	}
	forbid := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_allow",
		TargetType:      "firewall",
		ViaConfirmation: true,
		Params:          map[string]string{"port": "18091", "proto": "tcp"},
	}, nil)
	if forbid.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when network plugin disabled, got %d (%s)", forbid.Code, forbid.Body.String())
	}
	if !strings.Contains(forbid.Body.String(), `"plugin_disabled"`) || !strings.Contains(forbid.Body.String(), `"network"`) {
		t.Fatalf("expected plugin_disabled error for network, got %s", forbid.Body.String())
	}

	// 3. Disconnected host -> 409 + blocked audit
	srvDisc, _, capturedDisc := setupUFWTestServer(t, 22, false)
	disc := doJSONReq(t, srvDisc, http.MethodPost, "/api/v1/hosts/host-ufw-1/actions", protocol.HostActionRequest{
		ActionCode:      "ufw_allow",
		TargetType:      "firewall",
		ViaConfirmation: true,
		Params:          map[string]string{"port": "18091", "proto": "tcp"},
	}, nil)
	if disc.Code != http.StatusConflict {
		t.Fatalf("expected 409 on disconnected host, got %d (%s)", disc.Code, disc.Body.String())
	}

	if len(*captured) != 0 || len(*capturedDisc) != 0 {
		t.Fatalf("expected ZERO ufw invocations when blocked by guards")
	}
}
