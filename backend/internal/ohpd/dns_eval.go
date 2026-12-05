package ohpd

import (
	"net/netip"
	"strings"

	"one-host-pilot/backend/internal/protocol"
)

const (
	DNSStatusMatched       = "matched"
	DNSStatusProxied       = "proxied"
	DNSStatusOriginExposed = "origin_exposed"
	DNSStatusUnverified    = "unverified"
	DNSStatusMismatch      = "mismatch"
	DNSStatusUnresolved    = "unresolved"
	DNSStatusUnknown       = "unknown"
)

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func normalizeDNSStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case DNSStatusMatched:
		return DNSStatusMatched
	case DNSStatusProxied:
		return DNSStatusProxied
	case DNSStatusOriginExposed:
		return DNSStatusOriginExposed
	case DNSStatusUnverified:
		return DNSStatusUnverified
	case DNSStatusMismatch:
		return DNSStatusMismatch
	case DNSStatusUnresolved:
		return DNSStatusUnresolved
	case DNSStatusUnknown:
		return DNSStatusUnknown
	default:
		return ""
	}
}

func isPrivateOrNonPublicIP(raw string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsPrivate() ||
		addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsUnspecified() ||
		addr.IsMulticast() ||
		cgnatPrefix.Contains(addr)
}

// isNonPublicHostname reports whether raw is a non-public/container/local hostname
// alias (such as host.docker.internal, localhost, *.local, or a bare single-label
// hostname) that must never be used as a public DNS expected value or host IP.
func isNonPublicHostname(raw string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if h == "" {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return false
	}
	if h == "localhost" || !strings.Contains(h, ".") {
		return true
	}
	for _, suffix := range []string{".localhost", ".internal", ".local", ".lan", ".home.arpa", ".localdomain"} {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	return false
}

// isPrivateOrNonPublicTarget reports whether a comma-separated expected DNS target
// consists solely of private/non-routable IP addresses or internal hostname aliases
// (e.g. a host's LAN IP like 10.0.0.10 or Docker's host.docker.internal).
func isPrivateOrNonPublicTarget(expected string) bool {
	parts := splitObservedValues(expected)
	if len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		if !isPrivateOrNonPublicIP(p) && !isNonPublicHostname(p) {
			return false
		}
	}
	return true
}

func splitObservedValues(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func allValuesAreIPs(vals []string) bool {
	if len(vals) == 0 {
		return false
	}
	for _, v := range vals {
		if _, err := netip.ParseAddr(strings.TrimSpace(v)); err != nil {
			return false
		}
	}
	return true
}

func slicesIntersectFold(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(a))
	for _, item := range a {
		if norm := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(item)), "."); norm != "" {
			set[norm] = struct{}{}
		}
	}
	for _, item := range b {
		if norm := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(item)), "."); norm != "" {
			if _, ok := set[norm]; ok {
				return true
			}
		}
	}
	return false
}

func cleanSingleExpectedTarget(expected string) string {
	parts := splitObservedValues(expected)
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSpace(parts[0]), ".")
}

// evaluateProbedDNS computes semantic (dnsStatus, dnsMatch) from live single-point DNS
// observations while honoring provider proxy mode (e.g. Cloudflare Orange Cloud) and
// non-public expected values.
func evaluateProbedDNS(ep protocol.HostnameEndpoint, observedVals []string, cnameMatched bool) (string, bool) {
	if len(observedVals) == 0 {
		return DNSStatusUnresolved, false
	}
	exp := strings.TrimSpace(ep.ExpectedValue)
	if ep.Proxied {
		if exp != "" && !isPrivateOrNonPublicTarget(exp) && matchExpectedDNS(exp, observedVals) {
			return DNSStatusOriginExposed, false
		}
		return DNSStatusProxied, true
	}
	if exp == "" || isPrivateOrNonPublicTarget(exp) {
		return DNSStatusUnverified, true
	}
	if cnameMatched || matchExpectedDNS(exp, observedVals) {
		return DNSStatusMatched, true
	}
	return DNSStatusMismatch, false
}

// reconcileEndpointDNS derives consistent DNSStatus / DNSMatch (and clears legacy
// false-positive proxy degradation on pre-upgrade observations) whenever an endpoint
// is read from storage with its current authoritative Proxied state.
func reconcileEndpointDNS(ep *protocol.HostnameEndpoint, storedStatus string) {
	if ep == nil {
		return
	}
	if ep.ObservedValue == nil || strings.TrimSpace(*ep.ObservedValue) == "" {
		if strings.TrimSpace(ep.ObservedAt) == "" {
			ep.DNSStatus = DNSStatusUnknown
		} else {
			ep.DNSStatus = DNSStatusUnresolved
		}
		ep.DNSMatch = false
		return
	}

	obsVals := splitObservedValues(*ep.ObservedValue)
	if len(obsVals) == 0 {
		if strings.TrimSpace(ep.ObservedAt) == "" {
			ep.DNSStatus = DNSStatusUnknown
		} else {
			ep.DNSStatus = DNSStatusUnresolved
		}
		ep.DNSMatch = false
		return
	}

	stored := normalizeDNSStatus(storedStatus)
	if ep.Proxied {
		status, match := evaluateProbedDNS(*ep, obsVals, false)
		ep.DNSStatus = status
		ep.DNSMatch = match
		// Recover pre-upgrade observations that were marked degraded solely due to
		// comparing a Cloudflare-proxied origin IP against Cloudflare edge IPs.
		if stored == "" && status == DNSStatusProxied && ep.EndpointHealth == "degraded" &&
			ep.TLSStatus != "error" && ep.TLSStatus != "expiring" &&
			ep.HTTPStatus != nil && *ep.HTTPStatus < 400 {
			ep.EndpointHealth = "ok"
		}
		return
	}

	exp := strings.TrimSpace(ep.ExpectedValue)
	isCNAME := strings.EqualFold(strings.TrimSpace(ep.RecordType), "CNAME")
	if exp == "" || isPrivateOrNonPublicTarget(exp) {
		ep.DNSStatus = DNSStatusUnverified
		ep.DNSMatch = true
		if stored == "" && ep.EndpointHealth == "degraded" &&
			ep.TLSStatus != "error" && ep.TLSStatus != "expiring" &&
			ep.HTTPStatus != nil && *ep.HTTPStatus < 400 {
			ep.EndpointHealth = "ok"
		}
		return
	}

	if isCNAME {
		if stored == DNSStatusMatched {
			ep.DNSStatus = DNSStatusMatched
			ep.DNSMatch = true
			return
		}
		if matchExpectedDNS(exp, obsVals) {
			ep.DNSStatus = DNSStatusMatched
			ep.DNSMatch = true
			return
		}
		// Discovery observations store resolved A/AAAA IPs (with empty or "unverified"
		// status) while provider sync aligns record_type to CNAME; treat as unverified
		// until an explicit CNAME probe runs (never flag a resolved IP as a CNAME mismatch).
		if (stored == "" || stored == DNSStatusUnverified) && allValuesAreIPs(obsVals) {
			ep.DNSStatus = DNSStatusUnverified
			ep.DNSMatch = true
			return
		}
		ep.DNSStatus = DNSStatusMismatch
		ep.DNSMatch = false
		return
	}

	status, match := evaluateProbedDNS(*ep, obsVals, false)
	ep.DNSStatus = status
	ep.DNSMatch = match
}
