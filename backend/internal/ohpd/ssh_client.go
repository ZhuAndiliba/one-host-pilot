package ohpd

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// TerminalSSHDialer dials an SSH client connection for Web SSH terminals and Claude SSH tools.
// Injectable on Server for deterministic unit tests.
type TerminalSSHDialer func(ctx context.Context, addr string, config *ssh.ClientConfig) (*ssh.Client, error)

// SetTerminalSSHDialer overrides the SSH dialer used by Web SSH terminals and Claude streaming tools.
func (s *Server) SetTerminalSSHDialer(fn TerminalSSHDialer) {
	s.terminalSSHDialer = fn
}

var defaultSSHHostKeyAlgorithms = []string{
	ssh.KeyAlgoED25519,
	ssh.KeyAlgoECDSA256,
	ssh.KeyAlgoECDSA384,
	ssh.KeyAlgoECDSA521,
	ssh.KeyAlgoRSASHA512,
	ssh.KeyAlgoRSASHA256,
	ssh.KeyAlgoRSA,
}

func defaultTerminalSSHDialer(ctx context.Context, addr string, config *ssh.ClientConfig) (*ssh.Client, error) {
	dialTimeout := terminalSSHDialTimeout
	if config != nil && config.Timeout > 0 {
		dialTimeout = config.Timeout
	}
	dialer := &net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}

	// Bound the SSH handshake to the dial timeout so stalled TCP endpoints never hang.
	_ = conn.SetDeadline(time.Now().Add(dialTimeout))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

func (s *Server) loadMasterSSHSigner() (ssh.Signer, error) {
	keyPath := strings.TrimSpace(s.cfg.MasterSSHKeyPath)
	if keyPath == "" {
		keyPath = DefaultMasterSSHKeyPath
	}
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read master SSH private key: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("parse master SSH private key: %w", err)
	}
	return signer, nil
}

func (s *Server) resolveHostTerminalTarget(ctx context.Context, hostID string) (sshHost string, sshPort int, sshUser string, configured bool, err error) {
	rec, err := s.store.GetHostSSHConfig(ctx, hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", 22, "root", false, nil
		}
		return "", 0, "", false, err
	}
	sshHost = strings.TrimSpace(rec.SSHHost)
	sshPort = rec.SSHPort
	if sshPort <= 0 {
		sshPort = 22
	}
	sshUser = strings.TrimSpace(rec.SSHUser)
	if sshUser == "" {
		sshUser = "root"
	}
	if sshHost == "" {
		return "", sshPort, sshUser, false, nil
	}
	if ValidateSSHTarget(sshHost, sshPort, sshUser) != nil {
		return sshHost, sshPort, sshUser, false, nil
	}
	return sshHost, sshPort, sshUser, true, nil
}

// matchOpenSSHHashedHost matches an OpenSSH HMAC-SHA1 hashed known_hosts entry
// formatted as "|1|<base64(salt)>|<base64(hmac_sha1(salt, hostname))>".
func matchOpenSSHHashedHost(pattern, normTarget string) bool {
	parts := strings.Split(pattern, "|")
	if len(parts) != 4 || parts[0] != "" || parts[1] != "1" {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) == 0 {
		return false
	}
	expected, err := base64.StdEncoding.DecodeString(parts[3])
	if err != nil || len(expected) == 0 {
		return false
	}
	mac := hmac.New(sha1.New, salt)
	_, _ = mac.Write([]byte(normTarget))
	return hmac.Equal(mac.Sum(nil), expected)
}

func matchKnownHostPatterns(patterns []string, normTarget string) bool {
	matched := false
	for _, raw := range patterns {
		pat := strings.TrimSpace(raw)
		if pat == "" {
			continue
		}
		negated := false
		if strings.HasPrefix(pat, "!") {
			negated = true
			pat = pat[1:]
		}
		hit := false
		if strings.HasPrefix(pat, "|1|") {
			hit = matchOpenSSHHashedHost(pat, normTarget)
		} else if strings.ContainsAny(pat, "*?") {
			if ok, err := filepath.Match(strings.ToLower(pat), strings.ToLower(normTarget)); err == nil && ok {
				hit = true
			}
		} else {
			hit = strings.EqualFold(pat, normTarget)
		}
		if hit {
			if negated {
				return false
			}
			matched = true
		}
	}
	return matched
}

// preferredHostKeyAlgorithms reads known_hosts in a single pass and places any
// recorded host key algorithms for targetAddr (supporting both plain entries and
// OpenSSH "|1|..." HMAC-SHA1 hashed entries) ahead of standard defaults.
func (s *Server) preferredHostKeyAlgorithms(targetAddr string) []string {
	knownHostsPath := strings.TrimSpace(s.cfg.MasterSSHKnownHosts)
	if knownHostsPath == "" {
		knownHostsPath = DefaultMasterSSHKnownHosts
	}

	seen := make(map[string]struct{}, len(defaultSSHHostKeyAlgorithms)+4)
	algos := make([]string, 0, len(defaultSSHHostKeyAlgorithms)+4)
	addAlgo := func(a string) {
		if a == "" {
			return
		}
		if _, exists := seen[a]; exists {
			return
		}
		seen[a] = struct{}{}
		algos = append(algos, a)
	}

	normTarget := knownhosts.Normalize(targetAddr)

	s.knownHostsMu.Lock()
	raw, readErr := os.ReadFile(knownHostsPath)
	s.knownHostsMu.Unlock()

	if readErr == nil && len(raw) > 0 {
		rem := raw
		for len(rem) > 0 {
			marker, hosts, pubKey, _, rest, err := ssh.ParseKnownHosts(rem)
			if err != nil {
				// Skip any single malformed line without aborting the rest of known_hosts.
				nl := bytes.IndexByte(rem, '\n')
				if nl < 0 {
					break
				}
				rem = rem[nl+1:]
				continue
			}
			rem = rest
			if marker == "revoked" || marker == "cert-authority" || pubKey == nil {
				continue
			}
			if matchKnownHostPatterns(hosts, normTarget) {
				kt := pubKey.Type()
				if kt == ssh.KeyAlgoRSA {
					addAlgo(ssh.KeyAlgoRSASHA512)
					addAlgo(ssh.KeyAlgoRSASHA256)
					addAlgo(ssh.KeyAlgoRSA)
				} else {
					addAlgo(kt)
				}
			}
		}
	}

	for _, fallback := range defaultSSHHostKeyAlgorithms {
		addAlgo(fallback)
	}
	return algos
}

// buildTOFUHostKeyCallback validates remote SSH host keys against
// s.cfg.MasterSSHKnownHosts with OpenSSH StrictHostKeyChecking=accept-new semantics:
//   - known & matching host key -> accept
//   - known & mismatched host key -> REJECT with explicit error
//   - unknown new host key -> atomically persist to known_hosts (0600) under mutex & accept
func (s *Server) buildTOFUHostKeyCallback() ssh.HostKeyCallback {
	knownHostsPath := strings.TrimSpace(s.cfg.MasterSSHKnownHosts)
	if knownHostsPath == "" {
		knownHostsPath = DefaultMasterSSHKnownHosts
	}

	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		s.knownHostsMu.Lock()
		defer s.knownHostsMu.Unlock()

		var checkErr error
		if _, statErr := os.Stat(knownHostsPath); statErr == nil {
			cb, err := knownhosts.New(knownHostsPath)
			if err != nil {
				return fmt.Errorf("解析 known_hosts 失败: %w", err)
			}
			checkErr = cb(hostname, remote, key)
			if checkErr == nil {
				return nil
			}
			var keyErr *knownhosts.KeyError
			if !errors.As(checkErr, &keyErr) {
				return fmt.Errorf("校验 SSH 主机指纹失败: %w", checkErr)
			}
			if len(keyErr.Want) > 0 {
				return fmt.Errorf("SSH 主机指纹与 known_hosts 不匹配（%s），可能存在中间人攻击或主机已重装，已拒绝连接", knownhosts.Normalize(hostname))
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("读取 known_hosts 失败: %w", statErr)
		}

		// Unknown host key -> TOFU accept-new: persist atomically with 0600 permissions.
		line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
		if err := appendKnownHostsAtomic(knownHostsPath, line); err != nil {
			return fmt.Errorf("写入 known_hosts 失败: %w", err)
		}
		return nil
	}
}

func appendKnownHostsAtomic(path, line string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	var buf strings.Builder
	buf.Write(existing)
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		buf.WriteByte('\n')
	}
	buf.WriteString(strings.TrimSpace(line))
	buf.WriteByte('\n')

	tmp, err := os.CreateTemp(dir, ".known_hosts.tmp.*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(buf.String()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

// dialSSHAddress dials an already-resolved SSH target using the master Ed25519 key,
// single-pass known_hosts algorithm preference, and strict TOFU verification.
func (s *Server) dialSSHAddress(
	ctx context.Context,
	sshHost string,
	sshPort int,
	sshUser string,
	signer ssh.Signer,
	timeout time.Duration,
) (*ssh.Client, error) {
	if timeout <= 0 {
		timeout = terminalSSHDialTimeout
	}
	targetAddr := net.JoinHostPort(sshHost, strconv.Itoa(sshPort))
	sshCfg := &ssh.ClientConfig{
		User:              sshUser,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   s.buildTOFUHostKeyCallback(),
		HostKeyAlgorithms: s.preferredHostKeyAlgorithms(targetAddr),
		Timeout:           timeout,
	}

	dialFn := s.terminalSSHDialer
	if dialFn == nil {
		dialFn = defaultTerminalSSHDialer
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return dialFn(dialCtx, targetAddr, sshCfg)
}

// dialHostSSH resolves host SSH settings, loads the master SSH signer, and dials
// the target host through the unified SSH transport layer.
func (s *Server) dialHostSSH(ctx context.Context, hostID string, timeout time.Duration) (*ssh.Client, string, error) {
	sshHost, sshPort, sshUser, configured, err := s.resolveHostTerminalTarget(ctx, hostID)
	if err != nil {
		return nil, "", err
	}
	if !configured {
		return nil, "", fmt.Errorf("%w: %s", ErrInvalidTarget, sshMissingConfigMessage)
	}
	signer, err := s.loadMasterSSHSigner()
	if err != nil {
		return nil, "", fmt.Errorf("主控端 SSH 私钥不可用: %w", err)
	}
	targetStr := fmt.Sprintf("%s@%s:%d", sshUser, sshHost, sshPort)
	client, err := s.dialSSHAddress(ctx, sshHost, sshPort, sshUser, signer, timeout)
	if err != nil {
		return nil, targetStr, fmt.Errorf("SSH 连接失败（%s）: %w", targetStr, err)
	}
	return client, targetStr, nil
}
