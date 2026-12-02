package probe

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"one-host-pilot/backend/internal/protocol"
)

var fail2banBannedRe = regexp.MustCompile(`Currently banned:\s+(\d+)`)

// CollectSSHInventory collects read-only SSH daemon policy from /etc/ssh/sshd_config
// (+ sshd_config.d) and public key fingerprints/comments from readable authorized_keys.
// NEVER reads private keys or secret material.
func CollectSSHInventory(ctx context.Context) (*protocol.ProbeSSHPolicy, []protocol.ProbeSSHKey, protocol.CollectorState) {
	policy, policyErr := collectSSHPolicy(ctx, "/etc/ssh/sshd_config")
	keys, rootKeysDenied := collectAuthorizedPublicKeys()

	if policyErr != nil {
		if isPermissionErr(policyErr) {
			return nil, keys, protocol.CollectorState{
				Status: protocol.CollectorStatusRestricted,
				Reason: "permission denied reading /etc/ssh/sshd_config",
			}
		}
		if errors.Is(policyErr, os.ErrNotExist) {
			return nil, keys, protocol.CollectorState{
				Status: protocol.CollectorStatusUnavailable,
				Reason: "/etc/ssh/sshd_config not found",
			}
		}
		return nil, keys, protocol.CollectorState{
			Status: protocol.CollectorStatusError,
			Reason: fmt.Sprintf("read sshd_config: %v", policyErr),
		}
	}

	if rootKeysDenied && len(keys) == 0 {
		return policy, nil, protocol.CollectorState{
			Status: protocol.CollectorStatusRestricted,
			Reason: "SSH policy readable; permission denied reading /root/.ssh/authorized_keys",
		}
	}
	return policy, keys, protocol.CollectorState{Status: protocol.CollectorStatusOK}
}

func collectSSHPolicy(ctx context.Context, configPath string) (*protocol.ProbeSSHPolicy, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}

	var combined strings.Builder
	// Expand Include directives (e.g. /etc/ssh/sshd_config.d/*.conf) inline so
	// OpenSSH's "first match wins" semantics are preserved.
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], "Include") {
			for _, pattern := range fields[1:] {
				if !filepath.IsAbs(pattern) {
					pattern = filepath.Join(filepath.Dir(configPath), pattern)
				}
				matches, err := filepath.Glob(pattern)
				if err != nil {
					continue
				}
				sort.Strings(matches)
				for _, m := range matches {
					if incData, err := os.ReadFile(m); err == nil {
						combined.Write(incData)
						combined.WriteByte('\n')
					}
				}
			}
			continue
		}
		combined.WriteString(line)
		combined.WriteByte('\n')
	}

	policy := ParseSSHDConfig(combined.String())
	if enabled, banned := checkFail2banSSHD(ctx); enabled {
		policy.Fail2banEnabled = true
		policy.BannedCount = banned
	}
	return policy, nil
}

// ParseSSHDConfig parses sshd_config text following OpenSSH first-match-wins rules.
func ParseSSHDConfig(content string) *protocol.ProbeSSHPolicy {
	policy := &protocol.ProbeSSHPolicy{
		Port:            22,
		PermitRootLogin: "prohibit-password",
		PasswordAuth:    true,
		PubkeyAuth:      true,
		MaxAuthTries:    6,
	}

	seen := make(map[string]bool)
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Stop parsing global options once a Match block starts.
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.ToLower(fields[0])
		if key == "match" {
			break
		}
		if seen[key] {
			continue
		}
		val := strings.Trim(fields[1], `"'`)

		switch key {
		case "port":
			if p, err := strconv.Atoi(val); err == nil && p > 0 && p <= 65535 {
				policy.Port = p
				seen[key] = true
			}
		case "permitrootlogin":
			switch strings.ToLower(val) {
			case "yes":
				policy.PermitRootLogin = "yes"
			case "no":
				policy.PermitRootLogin = "no"
			case "prohibit-password", "without-password", "forced-commands-only":
				policy.PermitRootLogin = "prohibit-password"
			}
			seen[key] = true
		case "passwordauthentication":
			policy.PasswordAuth = strings.EqualFold(val, "yes")
			seen[key] = true
		case "pubkeyauthentication":
			policy.PubkeyAuth = strings.EqualFold(val, "yes")
			seen[key] = true
		case "maxauthtries":
			if n, err := strconv.Atoi(val); err == nil && n > 0 {
				policy.MaxAuthTries = n
				seen[key] = true
			}
		}
	}
	return policy
}

func checkFail2banSSHD(ctx context.Context) (bool, int) {
	bin, err := exec.LookPath("fail2ban-client")
	if err != nil {
		return false, 0
	}
	cctx, cancel := context.WithTimeout(ctx, inventoryCmdTimeout)
	defer cancel()

	out, err := exec.CommandContext(cctx, bin, "status", "sshd").Output()
	if err != nil {
		return false, 0
	}
	banned := 0
	if m := fail2banBannedRe.FindStringSubmatch(string(out)); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			banned = n
		}
	}
	return true, banned
}

func collectAuthorizedPublicKeys() (keys []protocol.ProbeSSHKey, rootKeysDenied bool) {
	type candidate struct {
		owner string
		path  string
	}
	candidates := []candidate{
		{owner: "root", path: "/root/.ssh/authorized_keys"},
	}

	if homeEntries, err := os.ReadDir("/home"); err == nil {
		for _, e := range homeEntries {
			if e.IsDir() {
				candidates = append(candidates, candidate{
					owner: e.Name(),
					path:  filepath.Join("/home", e.Name(), ".ssh", "authorized_keys"),
				})
			}
		}
	}

	seenFP := make(map[string]struct{})
	for _, c := range candidates {
		info, err := os.Stat(c.path)
		if err != nil {
			if c.owner == "root" && isPermissionErr(err) {
				rootKeysDenied = true
			}
			continue
		}
		if info.IsDir() {
			continue
		}
		data, err := os.ReadFile(c.path)
		if err != nil {
			if c.owner == "root" && isPermissionErr(err) {
				rootKeysDenied = true
			}
			continue
		}
		// Leave AddedAt empty: authorized_keys file mtime does not represent
		// per-key creation time and would falsely stamp every historical key identically.
		parsed := ParseAuthorizedKeys(string(data), c.owner, "")
		for _, k := range parsed {
			dedup := k.Owner + "|" + k.Fingerprint
			if _, exists := seenFP[dedup]; exists {
				continue
			}
			seenFP[dedup] = struct{}{}
			keys = append(keys, k)
		}
	}

	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Owner != keys[j].Owner {
			return keys[i].Owner < keys[j].Owner
		}
		return keys[i].Fingerprint < keys[j].Fingerprint
	})
	return keys, rootKeysDenied
}

// ParseAuthorizedKeys parses OpenSSH public key lines into fingerprints and labels.
// It strictly processes public key blobs and never touches private keys.
func ParseAuthorizedKeys(content string, owner string, addedAt string) []protocol.ProbeSSHKey {
	var keys []protocol.ProbeSSHKey
	idx := 0
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		// Locate the key type token (optional leading authorized_keys options may precede it).
		keyTypeIdx := -1
		for i, f := range fields {
			if isSSHPublicKeyType(f) {
				keyTypeIdx = i
				break
			}
		}
		if keyTypeIdx < 0 || keyTypeIdx+1 >= len(fields) {
			continue
		}
		keyType := fields[keyTypeIdx]
		keyBlobB64 := fields[keyTypeIdx+1]
		blob, err := base64.StdEncoding.DecodeString(keyBlobB64)
		if err != nil || len(blob) == 0 {
			continue
		}
		sum := sha256.Sum256(blob)
		fp := "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])

		idx++
		label := fmt.Sprintf("%s-key-%d", owner, idx)
		if keyTypeIdx+2 < len(fields) {
			comment := strings.TrimSpace(strings.Join(fields[keyTypeIdx+2:], " "))
			if comment != "" {
				label = comment
			}
		}

		keys = append(keys, protocol.ProbeSSHKey{
			Label:       label,
			Fingerprint: fp,
			KeyType:     keyType,
			Owner:       owner,
			AddedAt:     addedAt,
			LastUsedAt:  nil,
			Status:      "active",
		})
	}
	return keys
}

func isSSHPublicKeyType(token string) bool {
	switch token {
	case "ssh-ed25519",
		"ssh-rsa",
		"ecdsa-sha2-nistp256",
		"ecdsa-sha2-nistp384",
		"ecdsa-sha2-nistp521",
		"sk-ssh-ed25519@openssh.com",
		"sk-ecdsa-sha2-nistp256@openssh.com":
		return true
	default:
		return false
	}
}
