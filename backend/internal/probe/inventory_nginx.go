package probe

import (
	"bufio"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

// DefaultNginxDirs lists standard Ubuntu/Debian and Baota panel Nginx site directories.
var DefaultNginxDirs = []string{
	"/etc/nginx/sites-enabled",
	"/etc/nginx/conf.d",
	"/www/server/panel/vhost/nginx",
}

// CollectNginxSites scans enabled Nginx site configurations in read-only mode
// and returns an accurate CollectorState so restricted dirs report 缺测 instead of 0.
func CollectNginxSites(dirs []string) ([]protocol.ProbeNginxSite, protocol.CollectorState) {
	if len(dirs) == 0 {
		dirs = DefaultNginxDirs
	}
	var sites []protocol.ProbeNginxSite
	seenPaths := make(map[string]struct{})

	existingDirs := 0
	readableDirs := 0
	deniedDirs := 0
	readFiles := 0
	deniedFiles := 0

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if isPermissionErr(err) {
				existingDirs++
				deniedDirs++
			} else if !errors.Is(err, os.ErrNotExist) {
				existingDirs++
			}
			continue
		}
		existingDirs++
		readableDirs++

		for _, entry := range entries {
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			fullPath := filepath.Join(dir, entry.Name())
			info, err := os.Stat(fullPath) // follows symlinks in sites-enabled
			if err != nil {
				if isPermissionErr(err) {
					deniedFiles++
				}
				continue
			}
			if info.IsDir() {
				continue
			}
			if _, ok := seenPaths[fullPath]; ok {
				continue
			}
			seenPaths[fullPath] = struct{}{}

			data, err := os.ReadFile(fullPath)
			if err != nil {
				if isPermissionErr(err) {
					deniedFiles++
				}
				continue
			}
			readFiles++
			site, ok := ParseNginxConfig(entry.Name(), string(data), readCertExpiry)
			if !ok {
				continue
			}
			site.ConfigPath = fullPath
			sites = append(sites, site)
		}
	}

	sort.Slice(sites, func(i, j int) bool {
		return sites[i].Name < sites[j].Name
	})

	if existingDirs == 0 {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusUnavailable,
			Reason: "no Nginx site configuration directories found",
		}
	}
	if readableDirs == 0 && deniedDirs > 0 {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusRestricted,
			Reason: "permission denied reading Nginx site directory",
		}
	}
	if readFiles == 0 && deniedFiles > 0 {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusRestricted,
			Reason: "permission denied reading Nginx site configuration files",
		}
	}
	return sites, protocol.CollectorState{Status: protocol.CollectorStatusOK}
}

type certInspector func(certPath string) (domain string, daysLeft *int)

// ParseNginxConfig extracts server_name, listen ports, root/proxy_pass,
// ssl_certificate / ssl_certificate_key paths, certificate expiry metadata,
// and a concise config excerpt from an Nginx config. It never opens or reads
// the file referenced by ssl_certificate_key.
// Returns (site, false) if the file does not define a `server` block.
func ParseNginxConfig(fileName string, content string, inspectCert certInspector) (protocol.ProbeNginxSite, bool) {
	hasServerBlock := false
	serverNameSet := make(map[string]struct{})
	portSet := make(map[int]struct{})
	var serverNames []string
	var listenPorts []int
	var proxyPass string
	var rootDir string
	var certPath string
	var certKeyPath string
	var excerptLines []string

	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		rawLine := scanner.Text()
		line := stripNginxComment(rawLine)
		if line == "" {
			continue
		}

		if len(excerptLines) < 12 {
			excerptLines = append(excerptLines, line)
		}

		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "server ") || lower == "server{" || strings.HasPrefix(lower, "server{") || lower == "server" {
			hasServerBlock = true
		}

		for _, stmt := range splitNginxStatements(line) {
			fields := strings.Fields(stmt)
			if len(fields) < 2 {
				continue
			}

			directive := strings.ToLower(fields[0])
			switch directive {
			case "server_name":
				for _, name := range fields[1:] {
					n := strings.Trim(name, `"'`)
					if n == "" {
						continue
					}
					if _, ok := serverNameSet[n]; !ok {
						serverNameSet[n] = struct{}{}
						serverNames = append(serverNames, n)
					}
				}
			case "listen":
				if p, ok := parseNginxListenPort(fields[1]); ok {
					if _, exists := portSet[p]; !exists {
						portSet[p] = struct{}{}
						listenPorts = append(listenPorts, p)
					}
				}
			case "proxy_pass":
				if proxyPass == "" {
					proxyPass = fields[1]
				}
			case "root":
				if rootDir == "" {
					rootDir = fields[1]
				}
			case "ssl_certificate":
				if certPath == "" {
					certPath = parseNginxDirectivePath(stmt)
				}
			case "ssl_certificate_key":
				if certKeyPath == "" {
					certKeyPath = parseNginxDirectivePath(stmt)
				}
			}
		}
	}

	if !hasServerBlock || (len(serverNames) == 0 && len(listenPorts) == 0) {
		return protocol.ProbeNginxSite{}, false
	}

	sort.Ints(listenPorts)
	if serverNames == nil {
		serverNames = []string{}
	}

	rootOrUpstream := proxyPass
	if rootOrUpstream == "" {
		rootOrUpstream = rootDir
	}
	if rootOrUpstream == "" {
		rootOrUpstream = "-"
	}

	siteName := strings.TrimSuffix(fileName, ".conf")
	if len(serverNames) > 0 && serverNames[0] != "_" && serverNames[0] != "127.0.0.1" {
		siteName = serverNames[0]
	}

	var tlsDomain string
	var tlsDaysLeft *int
	status := "ok"

	if certPath != "" && inspectCert != nil {
		tlsDomain, tlsDaysLeft = inspectCert(certPath)
		if tlsDaysLeft != nil {
			if *tlsDaysLeft <= 0 {
				status = "error"
			} else if *tlsDaysLeft <= 14 {
				status = "warn"
			}
		}
	}

	if isStoppedNginxSite(rootDir, content) {
		status = "stopped"
	}

	excerpt := strings.Join(excerptLines, "\n")
	if len(excerpt) > 500 {
		excerpt = excerpt[:500]
	}

	return protocol.ProbeNginxSite{
		Name:                  siteName,
		ServerNames:           serverNames,
		ListenPorts:           listenPorts,
		RootOrUpstream:        rootOrUpstream,
		Status:                status,
		TLSCertDomain:         tlsDomain,
		TLSDaysLeft:           tlsDaysLeft,
		SSLCertificatePath:    certPath,
		SSLCertificateKeyPath: certKeyPath,
		HTTPCheckCode:         nil,
		ConfigExcerpt:         excerpt,
	}, true
}

func isStoppedNginxSite(rootDir, content string) bool {
	lowerRoot := strings.ToLower(strings.TrimSpace(rootDir))
	if strings.Contains(lowerRoot, "/sites/stop") || strings.Contains(lowerRoot, "/www/server/stop") {
		return true
	}
	return strings.Contains(strings.ToLower(content), "bt-stop.html")
}

func stripNginxComment(line string) string {
	var inQuote byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inQuote != 0 {
			if ch == '\\' && i+1 < len(line) {
				i++
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == '#' {
			line = line[:i]
			break
		}
	}
	return strings.TrimSpace(line)
}

func splitNginxStatements(line string) []string {
	var stmts []string
	var inQuote byte
	start := 0
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inQuote != 0 {
			if ch == '\\' && i+1 < len(line) {
				i++
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == ';' {
			if stmt := strings.TrimSpace(line[start:i]); stmt != "" {
				stmts = append(stmts, stmt)
			}
			start = i + 1
		}
	}
	if rest := strings.TrimSpace(line[start:]); rest != "" {
		stmts = append(stmts, rest)
	}
	return stmts
}

func parseNginxDirectivePath(stmt string) string {
	idx := strings.IndexAny(stmt, " \t")
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(stmt[idx:])
	if rest == "" {
		return ""
	}
	if rest[0] == '"' || rest[0] == '\'' {
		quote := rest[0]
		if end := strings.IndexByte(rest[1:], quote); end >= 0 {
			return strings.TrimSpace(rest[1 : 1+end])
		}
		return strings.TrimSpace(strings.Trim(rest, `"'`))
	}
	if end := strings.IndexAny(rest, " \t;"); end >= 0 {
		return rest[:end]
	}
	return rest
}

func parseNginxListenPort(token string) (int, bool) {
	t := strings.TrimSpace(token)
	if strings.HasPrefix(t, "unix:") {
		return 0, false
	}
	if idx := strings.LastIndexByte(t, ':'); idx >= 0 {
		t = t[idx+1:]
	}
	p, err := strconv.Atoi(t)
	if err != nil || p <= 0 || p > 65535 {
		return 0, false
	}
	return p, true
}

func readCertExpiry(certPath string) (string, *int) {
	data, err := os.ReadFile(certPath)
	if err != nil {
		return "", nil
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return "", nil
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", nil
	}
	domain := cert.Subject.CommonName
	if domain == "" && len(cert.DNSNames) > 0 {
		domain = cert.DNSNames[0]
	}
	days := int(math.Floor(time.Until(cert.NotAfter).Hours() / 24.0))
	return domain, protocol.IntPtr(days)
}
