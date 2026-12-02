package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestReadOnlyProxyAllowlist(t *testing.T) {
	upstreamCalled := 0
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalled++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	handler := newReadOnlyProxyHandler(upstream)

	allowed := []struct {
		method string
		target string
	}{
		{http.MethodGet, "/_ping"},
		{http.MethodGet, "/version"},
		{http.MethodGet, "/info"},
		{http.MethodGet, "/containers/json?all=1"},
		{http.MethodGet, "/v1.45/containers/json?all=1"},
		{http.MethodGet, "/containers/ca1be3a85856/json"},
		{http.MethodGet, "/v1.45/containers/libretv-direct-app-1/json"},
		{http.MethodGet, "/containers/my_container.01/json"},
		{http.MethodGet, "/containers/ca1be3a85856/stats?stream=false"},
		{http.MethodGet, "/v1.45/containers/ca1be3a85856/stats?stream=false"},
		{http.MethodGet, "/containers/ca1be3a85856/stats?stream=false&one-shot=true"},
	}

	for _, tc := range allowed {
		req := httptest.NewRequest(tc.method, tc.target, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("expected 200 for %s %s, got %d (%s)", tc.method, tc.target, rec.Code, rec.Body.String())
		}
	}
	if upstreamCalled != len(allowed) {
		t.Fatalf("expected %d upstream calls, got %d", len(allowed), upstreamCalled)
	}

	upstreamBeforeForbidden := upstreamCalled
	forbidden := []struct {
		method string
		target string
	}{
		// Non-GET methods on otherwise-allowed paths
		{http.MethodPost, "/containers/json"},
		{http.MethodDelete, "/containers/abc123/json"},
		{http.MethodPut, "/_ping"},
		{http.MethodPatch, "/version"},
		{http.MethodHead, "/info"},
		// Stats endpoint without stream=false or non-GET methods
		{http.MethodGet, "/containers/abc123/stats"},
		{http.MethodGet, "/containers/abc123/stats?stream=true"},
		{http.MethodGet, "/containers/abc123/stats?stream=1"},
		{http.MethodGet, "/containers/abc123/stats?stream=false&stream=true"},
		{http.MethodGet, "/containers/abc123/stats?stream=false&extra=1"},
		{http.MethodPost, "/containers/abc123/stats?stream=false"},
		{http.MethodDelete, "/containers/abc123/stats?stream=false"},
		{http.MethodPut, "/v1.45/containers/abc123/stats?stream=false"},
		// Mutating / dangerous container & daemon paths
		{http.MethodPost, "/containers/create"},
		{http.MethodPost, "/v1.45/containers/create"},
		{http.MethodPost, "/containers/abc123/start"},
		{http.MethodPost, "/containers/abc123/stop"},
		{http.MethodPost, "/containers/abc123/restart"},
		{http.MethodPost, "/containers/abc123/kill"},
		{http.MethodPost, "/containers/abc123/exec"},
		{http.MethodGet, "/containers/abc123/exec"},
		{http.MethodPost, "/containers/abc123/attach"},
		{http.MethodGet, "/containers/abc123/logs"},
		{http.MethodDelete, "/containers/abc123"},
		{http.MethodGet, "/images/json"},
		{http.MethodPost, "/images/create"},
		{http.MethodGet, "/volumes"},
		{http.MethodGet, "/secrets"},
		{http.MethodGet, "/exec/deadbeef/json"},
		// Traversal attempts
		{http.MethodGet, "/containers/../images/json"},
		{http.MethodGet, "/containers/abc%2fexec/json"},
		{http.MethodGet, "/containers/abc%2e%2e/json"},
	}

	for _, tc := range forbidden {
		req := httptest.NewRequest(tc.method, tc.target, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("expected 403 for %s %s, got %d (%s)", tc.method, tc.target, rec.Code, rec.Body.String())
		}
	}
	if upstreamCalled != upstreamBeforeForbidden {
		t.Fatalf("forbidden requests must NEVER reach upstream; upstream calls increased from %d to %d",
			upstreamBeforeForbidden, upstreamCalled)
	}
}

func TestUnixSocketRoundTrip(t *testing.T) {
	dir := t.TempDir()
	upstreamSock := filepath.Join(dir, "upstream.sock")
	proxySock := filepath.Join(dir, "proxy.sock")

	// Start fake upstream Docker Unix socket
	upLn, err := net.Listen("unix", upstreamSock)
	if err != nil {
		t.Fatalf("listen upstream: %v", err)
	}
	defer upLn.Close()

	upSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"Id":"abc123","Names":["/demo"]}]`))
		}),
	}
	go func() { _ = upSrv.Serve(upLn) }()
	defer upSrv.Close()

	// Start read-only proxy on Unix socket
	pxLn, err := net.Listen("unix", proxySock)
	if err != nil {
		t.Fatalf("listen proxy: %v", err)
	}
	defer pxLn.Close()

	pxSrv := &http.Server{
		Handler: newReadOnlyProxyHandler(newUnixReverseProxy(upstreamSock)),
	}
	go func() { _ = pxSrv.Serve(pxLn) }()
	defer pxSrv.Close()

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", proxySock)
			},
		},
	}

	// Allowed GET
	resp, err := client.Get("http://docker/containers/json?all=1")
	if err != nil {
		t.Fatalf("GET /containers/json failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != `[{"Id":"abc123","Names":["/demo"]}]` {
		t.Fatalf("unexpected GET response: status=%d body=%s", resp.StatusCode, string(body))
	}

	// Forbidden POST
	resp2, err := client.Post("http://docker/containers/create", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /containers/create transport error: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for POST /containers/create, got %d", resp2.StatusCode)
	}
}
