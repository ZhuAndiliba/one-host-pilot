package ohpd

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func strPtr(s string) *string { return &s }
func intPtr(n int) *int       { return &n }

func TestEvaluateAndReconcileEndpointDNS(t *testing.T) {
	t.Run("cloudflare proxied edge IPs are healthy proxied and recover legacy degraded", func(t *testing.T) {
		ep := protocol.HostnameEndpoint{
			ID:             "ep-media",
			FQDN:           "media.example.org",
			RecordType:     "A",
			ExpectedValue:  "203.0.113.10",
			ObservedValue:  strPtr("104.21.1.121, 172.67.129.53, 2606:4700:3034::6815:179"),
			ObservedAt:     "2026-12-02T15:54:33Z",
			Proxied:        true,
			TLSStatus:      "valid",
			HTTPStatus:     intPtr(200),
			EndpointHealth: "degraded",
			DNSMatch:       false,
		}
		reconcileEndpointDNS(&ep, "")
		if ep.DNSStatus != DNSStatusProxied || !ep.DNSMatch {
			t.Fatalf("expected proxied + dnsMatch=true, got status=%q match=%v", ep.DNSStatus, ep.DNSMatch)
		}
		if ep.EndpointHealth != "ok" {
			t.Fatalf("expected legacy false-degraded proxy endpoint recovered to ok, got %q", ep.EndpointHealth)
		}
	})

	t.Run("proxied endpoint with non-DNS degradation keeps degraded health", func(t *testing.T) {
		ep := protocol.HostnameEndpoint{
			ID:             "ep-app-org",
			FQDN:           "app.example.org",
			RecordType:     "A",
			ExpectedValue:  "203.0.113.10",
			ObservedValue:  strPtr("104.21.1.121, 172.67.129.53"),
			ObservedAt:     "2026-12-02T05:35:57Z",
			Proxied:        true,
			TLSStatus:      "valid",
			HTTPStatus:     nil, // discovery-only Nginx stopped
			EndpointHealth: "degraded",
		}
		reconcileEndpointDNS(&ep, "")
		if ep.DNSStatus != DNSStatusProxied || !ep.DNSMatch {
			t.Fatalf("expected proxied + dnsMatch=true, got status=%q match=%v", ep.DNSStatus, ep.DNSMatch)
		}
		if ep.EndpointHealth != "degraded" {
			t.Fatalf("expected real degraded health preserved, got %q", ep.EndpointHealth)
		}
	})

	t.Run("proxied endpoint returning origin IP flags origin_exposed", func(t *testing.T) {
		ep := protocol.HostnameEndpoint{
			FQDN:          "media.example.org",
			RecordType:    "A",
			ExpectedValue: "203.0.113.10",
			ObservedValue: strPtr("203.0.113.10"),
			ObservedAt:    "2026-12-02T15:54:33Z",
			Proxied:       true,
		}
		reconcileEndpointDNS(&ep, "")
		if ep.DNSStatus != DNSStatusOriginExposed || ep.DNSMatch {
			t.Fatalf("expected origin_exposed + dnsMatch=false, got status=%q match=%v", ep.DNSStatus, ep.DNSMatch)
		}
	})

	t.Run("missing observation distinguishes unresolved vs unknown", func(t *testing.T) {
		probed := protocol.HostnameEndpoint{
			FQDN:          "app.example.net",
			RecordType:    "A",
			ExpectedValue: "10.0.0.10",
			ObservedValue: nil,
			ObservedAt:    "2026-12-02T15:54:47Z",
		}
		reconcileEndpointDNS(&probed, "")
		if probed.DNSStatus != DNSStatusUnresolved || probed.DNSMatch {
			t.Fatalf("expected unresolved + dnsMatch=false, got status=%q match=%v", probed.DNSStatus, probed.DNSMatch)
		}

		neverProbed := protocol.HostnameEndpoint{
			FQDN:       "pending.example.com",
			RecordType: "A",
		}
		reconcileEndpointDNS(&neverProbed, "")
		if neverProbed.DNSStatus != DNSStatusUnknown || neverProbed.DNSMatch {
			t.Fatalf("expected unknown + dnsMatch=false, got status=%q match=%v", neverProbed.DNSStatus, neverProbed.DNSMatch)
		}
	})

	t.Run("private expected IP or internal hostname does not trigger public mismatch", func(t *testing.T) {
		for _, target := range []string{
			"10.0.0.10", "192.168.1.10", "172.16.0.5", "100.64.1.2", "127.0.0.1",
			"host.docker.internal", "gateway.docker.internal", "localhost", "mybox.local", "ubuntu",
		} {
			if !isPrivateOrNonPublicTarget(target) {
				t.Fatalf("expected %s to be classified as private/non-public", target)
			}
		}
		for _, pub := range []string{"203.0.113.10", "edge.example.net.cdn.example-dns.net"} {
			if isPrivateOrNonPublicTarget(pub) {
				t.Fatalf("expected public target %s NOT to be private", pub)
			}
		}
		for _, badExp := range []string{"10.0.0.10", "host.docker.internal"} {
			ep := protocol.HostnameEndpoint{
				FQDN:          "app.example.com",
				RecordType:    "A",
				ExpectedValue: badExp,
				ObservedValue: strPtr("203.0.113.10"),
				ObservedAt:    "2026-12-02T15:54:47Z",
			}
			reconcileEndpointDNS(&ep, "")
			if ep.DNSStatus != DNSStatusUnverified || !ep.DNSMatch {
				t.Fatalf("expected unverified + dnsMatch=true for non-public expected %q, got status=%q match=%v", badExp, ep.DNSStatus, ep.DNSMatch)
			}
		}
	})

	t.Run("direct public A record matches or flags true mismatch", func(t *testing.T) {
		okEp := protocol.HostnameEndpoint{
			FQDN:          "api.example.net",
			RecordType:    "A",
			ExpectedValue: "203.0.113.10",
			ObservedValue: strPtr("203.0.113.10"),
			ObservedAt:    "2026-12-02T15:54:47Z",
		}
		reconcileEndpointDNS(&okEp, "")
		if okEp.DNSStatus != DNSStatusMatched || !okEp.DNSMatch {
			t.Fatalf("expected matched + dnsMatch=true, got status=%q match=%v", okEp.DNSStatus, okEp.DNSMatch)
		}

		badEp := okEp
		badEp.ObservedValue = strPtr("203.0.113.99")
		reconcileEndpointDNS(&badEp, "")
		if badEp.DNSStatus != DNSStatusMismatch || badEp.DNSMatch {
			t.Fatalf("expected mismatch + dnsMatch=false, got status=%q match=%v", badEp.DNSStatus, badEp.DNSMatch)
		}
	})

	t.Run("CNAME with discovery IP observation stays unverified before CNAME probe", func(t *testing.T) {
		for _, stored := range []string{"", DNSStatusUnverified} {
			ep := protocol.HostnameEndpoint{
				FQDN:          "edge.example.net",
				RecordType:    "CNAME",
				ExpectedValue: "edge.example.net.cdn.example-dns.net",
				ObservedValue: strPtr("124.232.159.166"),
				ObservedAt:    "2026-12-02T05:35:57Z",
			}
			reconcileEndpointDNS(&ep, stored)
			if ep.DNSStatus != DNSStatusUnverified || !ep.DNSMatch {
				t.Fatalf("expected unverified + dnsMatch=true for pre-probe CNAME IP obs (stored=%q), got status=%q match=%v", stored, ep.DNSStatus, ep.DNSMatch)
			}
		}
	})
}

func TestDefaultEndpointProber_ProxiedAndMultiHopCNAME(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv := NewServer(cfg, store)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	// Configure deterministic mock DNS/CNAME resolvers (no external DNS calls).
	srv.SetDNSLookup(func(_ context.Context, host string) ([]string, error) {
		switch host {
		case "media.example.org":
			return []string{"104.21.1.121", "172.67.129.53"}, nil
		case "flattened.example.com", "target.cdn.example.net":
			return []string{"124.232.159.166"}, nil
		default:
			return nil, nil
		}
	})
	srv.SetCNAMELookup(func(_ context.Context, host string) (string, error) {
		switch host {
		case "edge.example.net":
			return "edge-pool.gslb.example.net.", nil
		case "edge.example.net.cdn.example-dns.net":
			return "edge-pool.gslb.example.net.", nil
		case "flattened.example.com":
			return "flattened.example.com.", nil
		default:
			return "", nil
		}
	})

	// 1. Proxied endpoint returns edge IPs -> DNSStatusProxied & DNSMatch=true (not degraded by DNS).
	proxied := true
	store.mu.Lock()
	store.domains["dom-cc"] = protocol.RegisteredDomain{ID: "dom-cc", Domain: "example.org", Provider: "cloudflare"}
	store.dnsRecords["dom-cc"] = []protocol.DNSRecord{{
		ID:                 "rec-1",
		RegisteredDomainID: "dom-cc",
		Provider:           "cloudflare",
		FQDN:               "media.example.org",
		Type:               "A",
		Content:            "203.0.113.10",
		Proxied:            &proxied,
		Status:             "active",
	}}
	store.endpoints["ep-media"] = protocol.HostnameEndpoint{
		ID:                 "ep-media",
		FQDN:               "media.example.org",
		RegisteredDomainID: "dom-cc",
		RecordType:         "A",
		ExpectedValue:      "203.0.113.10",
		ObservedValue:      strPtr("104.21.1.121, 172.67.129.53"),
		ObservedAt:         now.Format(time.RFC3339),
		TLSStatus:          "valid",
		HTTPStatus:         intPtr(200),
		EndpointHealth:     "degraded",
	}
	store.mu.Unlock()

	// GET /api/v1/domains immediately exposes proxied=true, dnsStatus=proxied, endpointHealth=ok.
	listRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/domains", nil, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/domains failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var payload protocol.DomainsPayload
	_ = json.Unmarshal(listRec.Body.Bytes(), &payload)
	if len(payload.Endpoints) != 1 {
		t.Fatalf("expected 1 endpoint, got %d", len(payload.Endpoints))
	}
	got := payload.Endpoints[0]
	if !got.Proxied || got.DNSStatus != DNSStatusProxied || !got.DNSMatch || got.EndpointHealth != "ok" {
		t.Fatalf("unexpected reconciled proxied endpoint: %+v", got)
	}

	// 2. Proxied endpoint DNS probe + health rollup stays ok (zero false degradation).
	obsProxyVal, obsProxyStatus, obsProxyMatch := srv.probeEndpointDNS(context.Background(), got)
	if obsProxyVal == nil || obsProxyStatus != DNSStatusProxied || !obsProxyMatch {
		t.Fatalf("expected proxied probe match, got val=%v status=%q match=%v", obsProxyVal, obsProxyStatus, obsProxyMatch)
	}
	if health := rollupEndpointHealth(EndpointProbeObservation{
		ObservedValue: obsProxyVal,
		DNSStatus:     obsProxyStatus,
		DNSMatch:      obsProxyMatch,
		TLSStatus:     "valid",
		HTTPStatus:    intPtr(200),
	}); health != "ok" {
		t.Fatalf("expected proxied + TLS valid + HTTP 200 rollup to be ok, got %q", health)
	}
	if health := rollupEndpointHealth(EndpointProbeObservation{
		ObservedValue: strPtr("203.0.113.10"),
		DNSStatus:     DNSStatusOriginExposed,
		DNSMatch:      false,
		TLSStatus:     "valid",
		HTTPStatus:    intPtr(200),
	}); health != "degraded" {
		t.Fatalf("expected origin_exposed rollup to be degraded, got %q", health)
	}

	// 3. Multi-hop CNAME evaluation via probeEndpointDNS.
	obsMultiVal, obsMultiStatus, obsMultiMatch := srv.probeEndpointDNS(context.Background(), protocol.HostnameEndpoint{
		ID:            "ep-esa",
		FQDN:          "edge.example.net",
		RecordType:    "CNAME",
		ExpectedValue: "edge.example.net.cdn.example-dns.net",
	})
	if obsMultiStatus != DNSStatusMatched || !obsMultiMatch {
		t.Fatalf("expected multi-hop CNAME matched, got status=%q match=%v obs=%v", obsMultiStatus, obsMultiMatch, obsMultiVal)
	}

	// 4. Flattened CNAME fallback via IP intersection.
	obsFlatVal, obsFlatStatus, obsFlatMatch := srv.probeEndpointDNS(context.Background(), protocol.HostnameEndpoint{
		ID:            "ep-flat",
		FQDN:          "flattened.example.com",
		RecordType:    "CNAME",
		ExpectedValue: "target.cdn.example.net",
	})
	if obsFlatStatus != DNSStatusMatched || !obsFlatMatch {
		t.Fatalf("expected flattened CNAME matched via IP intersection, got status=%q match=%v obs=%v", obsFlatStatus, obsFlatMatch, obsFlatVal)
	}
}

func TestBuildDiscoveryPlan_SkipsPrivateHostIPAsExpectedValue(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	host := protocol.ServerNode{
		ID:       "host-ubuntu-main",
		Name:     "主宿主机",
		Hostname: "ubuntu",
		IP:       "10.0.0.10",
	}
	detail := protocol.HostDetailBundle{
		NginxSites: []protocol.NginxSite{
			{ID: "nx-1", ServerNames: []string{"app.example.net"}, Status: "running", ListenPorts: []int{443}},
			{ID: "nx-2", ServerNames: []string{"live.example.net"}, Status: "running", ListenPorts: []int{443}},
		},
	}
	plan := BuildDiscoveryPlan(context.Background(), host, detail, nil, nil, func(_ context.Context, fqdn string) ([]string, error) {
		if fqdn == "live.example.net" {
			return []string{"203.0.113.10"}, nil
		}
		return nil, nil
	}, now)

	byFQDN := make(map[string]protocol.HostnameEndpoint)
	for _, ep := range plan.Endpoints {
		byFQDN[ep.FQDN] = ep
	}
	if ep := byFQDN["app.example.net"]; ep.ExpectedValue != "" || ep.DNSStatus != DNSStatusUnresolved || ep.DNSMatch {
		t.Fatalf("expected private host IP cleared and unresolved status on app.example.net, got %+v", ep)
	}
	if ep := byFQDN["live.example.net"]; ep.ExpectedValue != "" || ep.DNSStatus != DNSStatusUnverified || !ep.DNSMatch {
		t.Fatalf("expected private host IP cleared and unverified+match status on live.example.net, got %+v", ep)
	}
}
