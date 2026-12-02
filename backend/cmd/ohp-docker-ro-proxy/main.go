// Command ohp-docker-ro-proxy is a minimal, stdlib-only read-only Unix socket
// proxy in front of /var/run/docker.sock for ohp-probe.
//
// Security invariant:
//   - STRICT ALLOWLIST: only HTTP GET on /_ping, /version, /info,
//     (/vX.Y)?/containers/json, and (/vX.Y)?/containers/<id>/json.
//   - EVERY non-GET method and EVERY other path (exec, start, stop, kill,
//     attach, logs, images, volumes, create, delete, etc.) returns 403 Forbidden.
//   - Listens ONLY on a local Unix socket (/run/ohp/docker-ro.sock, 0660 root:ohp-probe),
//     NEVER on any TCP/UDP port.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const proxyVersion = "0.1.0"

var (
	allowedContainersListRe   = regexp.MustCompile(`^(/v[0-9]+(\.[0-9]+)?)?/containers/json$`)
	allowedContainerInspectRe = regexp.MustCompile(`^(/v[0-9]+(\.[0-9]+)?)?/containers/[a-zA-Z0-9_.-]+/json$`)
	allowedContainerStatsRe   = regexp.MustCompile(`^(/v[0-9]+(\.[0-9]+)?)?/containers/[a-zA-Z0-9_.-]+/stats$`)
)

// isAllowedRequest strictly enforces the read-only Docker Engine API allowlist.
func isAllowedRequest(r *http.Request) bool {
	if r == nil || r.Method != http.MethodGet {
		return false
	}

	rawPath := r.URL.EscapedPath()
	path := r.URL.Path

	// Reject any traversal or encoded slash/dot tricks.
	lowerRaw := strings.ToLower(rawPath)
	if strings.Contains(path, "..") ||
		strings.Contains(lowerRaw, "..") ||
		strings.Contains(lowerRaw, "%2f") ||
		strings.Contains(lowerRaw, "%5c") ||
		strings.Contains(lowerRaw, "%2e") {
		return false
	}

	switch path {
	case "/_ping", "/version", "/info":
		return true
	}
	if allowedContainersListRe.MatchString(path) {
		return true
	}
	if allowedContainerInspectRe.MatchString(path) {
		return true
	}
	if allowedContainerStatsRe.MatchString(path) {
		return isAllowedStatsQuery(r.URL.Query())
	}
	return false
}

// isAllowedStatsQuery permits /containers/<id>/stats ONLY when stream=false
// (with optional one-shot=true|false) so callers can never hold streaming connections open.
func isAllowedStatsQuery(q url.Values) bool {
	streamVals, ok := q["stream"]
	if !ok || len(streamVals) != 1 || streamVals[0] != "false" {
		return false
	}
	for key, vals := range q {
		switch key {
		case "stream":
			continue
		case "one-shot":
			if len(vals) != 1 || (vals[0] != "true" && vals[0] != "false") {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// newReadOnlyProxyHandler builds an HTTP handler that enforces the strict
// read-only allowlist and forwards allowed GET requests to the upstream proxy.
func newReadOnlyProxyHandler(upstream http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowedRequest(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"forbidden: ohp-docker-ro-proxy allows read-only container metadata GET requests only"}` + "\n"))
			return
		}
		// Never permit HTTP connection upgrades (e.g. attach/exec hijacking).
		r.Header.Del("Upgrade")
		r.Header.Del("Connection")
		upstream.ServeHTTP(w, r)
	})
}

func newUnixReverseProxy(upstreamSocket string) *httputil.ReverseProxy {
	target := &url.URL{
		Scheme: "http",
		Host:   "docker",
	}
	rp := httputil.NewSingleHostReverseProxy(target)
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	rp.Transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", upstreamSocket)
		},
		MaxIdleConns:          48,
		MaxIdleConnsPerHost:   24,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	rp.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, err error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = fmt.Fprintf(w, `{"message":"upstream docker socket unavailable: %s"}`+"\n", strings.ReplaceAll(err.Error(), `"`, `'`))
	}
	return rp
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	log.SetPrefix("ohp-docker-ro-proxy: ")

	listenPath := envOrDefault("OHP_DOCKER_PROXY_LISTEN", "/run/ohp/docker-ro.sock")
	upstreamPath := envOrDefault("OHP_DOCKER_PROXY_UPSTREAM", "/var/run/docker.sock")
	groupName := envOrDefault("OHP_DOCKER_PROXY_GROUP", "ohp-probe")
	modeOctal := envOrDefault("OHP_DOCKER_PROXY_MODE", "0660")
	showVersion := false

	flag.StringVar(&listenPath, "listen", listenPath, "Unix socket path to listen on")
	flag.StringVar(&upstreamPath, "upstream", upstreamPath, "Upstream Docker Unix socket path")
	flag.StringVar(&groupName, "group", groupName, "Group owner for listening Unix socket")
	flag.StringVar(&modeOctal, "mode", modeOctal, "Octal permission mode for listening Unix socket")
	flag.BoolVar(&showVersion, "version", false, "Print version and exit")
	flag.Parse()

	if showVersion {
		fmt.Printf("ohp-docker-ro-proxy %s\n", proxyVersion)
		return
	}

	modeVal, err := strconv.ParseUint(modeOctal, 8, 32)
	if err != nil {
		log.Fatalf("invalid --mode %q: %v", modeOctal, err)
	}

	if err := os.MkdirAll(filepath.Dir(listenPath), 0o750); err != nil {
		log.Fatalf("create socket parent dir: %v", err)
	}
	// Remove stale socket if it exists.
	if st, err := os.Lstat(listenPath); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			log.Fatalf("refusing to overwrite non-socket file at %s", listenPath)
		}
		if err := os.Remove(listenPath); err != nil {
			log.Fatalf("remove stale socket %s: %v", listenPath, err)
		}
	}

	ln, err := net.Listen("unix", listenPath)
	if err != nil {
		log.Fatalf("listen unix %s: %v", listenPath, err)
	}
	defer func() {
		_ = ln.Close()
		_ = os.Remove(listenPath)
	}()

	if groupName != "" {
		grp, err := user.LookupGroup(groupName)
		if err != nil {
			log.Fatalf("lookup group %q: %v", groupName, err)
		}
		gid, err := strconv.Atoi(grp.Gid)
		if err != nil {
			log.Fatalf("parse gid %q: %v", grp.Gid, err)
		}
		if err := os.Chown(listenPath, -1, gid); err != nil {
			log.Fatalf("chown socket %s to group %s: %v", listenPath, groupName, err)
		}
	}
	if err := os.Chmod(listenPath, os.FileMode(modeVal)); err != nil {
		log.Fatalf("chmod socket %s: %v", listenPath, err)
	}

	srv := &http.Server{
		Handler:           newReadOnlyProxyHandler(newUnixReverseProxy(upstreamPath)),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		log.Printf("shutting down cleanly")
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	log.Printf("listening on unix:%s (group=%s mode=%s) -> upstream unix:%s",
		listenPath, groupName, modeOctal, upstreamPath)
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatalf("serve error: %v", err)
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
