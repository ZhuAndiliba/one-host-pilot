package ohpd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

type recordedCmd struct {
	dir  string
	name string
	args []string
}

func TestValidateDockerContainerName_InjectionRejected(t *testing.T) {
	valid := []string{"nginx", "api_worker-1.prod", "a", "0123456789abcdef"}
	for _, name := range valid {
		if err := ValidateDockerContainerName(name); err != nil {
			t.Errorf("expected %q to be valid, got %v", name, err)
		}
	}

	invalid := []string{
		"",
		"-leading-dash",
		"foo;rm -rf /",
		"foo && id",
		"$(whoami)",
		"`id`",
		"foo|bar",
		"foo bar",
		"../etc/passwd",
		"a/b",
		strings.Repeat("a", 129),
	}
	for _, name := range invalid {
		err := ValidateDockerContainerName(name)
		if !errors.Is(err, ErrInvalidTarget) {
			t.Errorf("expected ErrInvalidTarget for %q, got %v", name, err)
		}
	}
}

func TestValidateSystemdUnitName_InjectionAndTraversalRejected(t *testing.T) {
	valid := []string{
		"ohp-probe.service",
		"nginx.service",
		"getty@tty1.service",
		"apt-daily.timer",
		"docker.socket",
		"my_app:v1.service",
	}
	for _, unit := range valid {
		if err := ValidateSystemdUnitName(unit); err != nil {
			t.Errorf("expected %q to be valid, got %v", unit, err)
		}
	}

	invalid := []string{
		"",
		"../../etc/passwd",
		"../ohp-probe.service",
		"foo/bar.service",
		`foo\bar.service`,
		"foo..bar.service",
		"-ohp-probe.service",
		"ohp-probe.service;id",
		"ohp-probe.service && ls",
		"ohp-probe.conf",
		"passwd",
		"$(id).service",
	}
	for _, unit := range invalid {
		err := ValidateSystemdUnitName(unit)
		if !errors.Is(err, ErrInvalidTarget) {
			t.Errorf("expected ErrInvalidTarget for %q, got %v", unit, err)
		}
	}
}

func TestValidateSystemdUnitPath_StrictPrefixCheck(t *testing.T) {
	prefixes := []string{"/etc/systemd/system", "/lib/systemd/system", "/usr/lib/systemd/system"}

	for _, p := range []string{
		"/etc/systemd/system/ohp-probe.service",
		"/lib/systemd/system/nginx.service",
		"/usr/lib/systemd/system/docker.socket",
	} {
		if got, err := ValidateSystemdUnitPath(p, prefixes); err != nil || got != p {
			t.Errorf("expected valid path %q, got (%q, %v)", p, got, err)
		}
	}

	for _, p := range []string{
		"/etc/passwd",
		"/etc/systemd/system/../../etc/passwd",
		"/etc/systemd/system/../../etc/evil.service",
		"/tmp/fake.service",
		"/etc/systemd/system/override.conf",
		"etc/systemd/system/relative.service",
	} {
		if _, err := ValidateSystemdUnitPath(p, prefixes); !errors.Is(err, ErrInvalidTarget) {
			t.Errorf("expected ErrInvalidTarget for %q, got %v", p, err)
		}
	}
}

func TestLocalExecutor_DockerActionsAndComposeVsStandaloneUpdate(t *testing.T) {
	composeDir := t.TempDir()
	var cmds []recordedCmd

	exec := &LocalExecutor{
		Runner: func(_ context.Context, dir, name string, args ...string) ([]byte, error) {
			cmds = append(cmds, recordedCmd{dir: dir, name: name, args: append([]string{}, args...)})
			if name == "docker" && len(args) >= 1 && args[0] == "inspect" {
				target := args[len(args)-1]
				if target == "compose-api" {
					return []byte(composeDir + "\tapi\tghcr.io/org/api:latest\n"), nil
				}
				return []byte("\t\tnginx:1.27\n"), nil
			}
			return []byte("ok\n"), nil
		},
	}

	// 1. docker_restart uses direct argv, zero shell.
	if _, err := exec.RunHostAction(context.Background(), "h1", protocol.HostActionRequest{
		ActionCode:     "docker_restart",
		TargetObjectID: "web-app",
	}); err != nil {
		t.Fatalf("docker_restart failed: %v", err)
	}
	if len(cmds) != 1 || cmds[0].name != "docker" || !reflect.DeepEqual(cmds[0].args, []string{"restart", "web-app"}) {
		t.Fatalf("unexpected docker_restart cmd: %+v", cmds)
	}

	// 2. Injection in container name is rejected BEFORE running any command.
	cmds = nil
	_, err := exec.RunHostAction(context.Background(), "h1", protocol.HostActionRequest{
		ActionCode:     "docker_restart",
		TargetObjectID: "web;rm -rf /",
	})
	if !errors.Is(err, ErrInvalidTarget) || len(cmds) != 0 {
		t.Fatalf("expected ErrInvalidTarget with 0 cmds, got err=%v cmds=%+v", err, cmds)
	}

	// 3. docker_update on Compose-managed container runs pull + up -d in composeDir.
	cmds = nil
	res, err := exec.RunHostAction(context.Background(), "h1", protocol.HostActionRequest{
		ActionCode:     "docker_update",
		TargetObjectID: "compose-api",
	})
	if err != nil {
		t.Fatalf("compose docker_update failed: %v", err)
	}
	if len(cmds) != 3 {
		t.Fatalf("expected 3 cmds (inspect, compose pull, compose up), got %+v", cmds)
	}
	if cmds[1].dir != composeDir || !reflect.DeepEqual(cmds[1].args, []string{"compose", "pull", "api"}) {
		t.Fatalf("unexpected compose pull cmd: %+v", cmds[1])
	}
	if cmds[2].dir != composeDir || !reflect.DeepEqual(cmds[2].args, []string{"compose", "up", "-d", "api"}) {
		t.Fatalf("unexpected compose up cmd: %+v", cmds[2])
	}
	if !strings.Contains(res.Output, "docker compose up -d api") {
		t.Fatalf("expected compose output snippet, got %q", res.Output)
	}

	// 4. docker_update on standalone container runs docker pull ONLY and warns about manual recreate.
	cmds = nil
	res, err = exec.RunHostAction(context.Background(), "h1", protocol.HostActionRequest{
		ActionCode:     "docker_update",
		TargetObjectID: "standalone-nginx",
	})
	if err != nil {
		t.Fatalf("standalone docker_update failed: %v", err)
	}
	if len(cmds) != 2 || !reflect.DeepEqual(cmds[1].args, []string{"pull", "nginx:1.27"}) {
		t.Fatalf("unexpected standalone pull cmds: %+v", cmds)
	}
	if !strings.Contains(res.Output, "未检测到 Docker Compose 标签") {
		t.Fatalf("expected standalone manual-recreate notice, got %q", res.Output)
	}
}

func TestLocalExecutor_SystemdSelfStopGuardAndNginxTestFirst(t *testing.T) {
	var cmds []recordedCmd
	nginxTestFails := true

	exec := &LocalExecutor{
		NginxBinary: "/usr/sbin/nginx",
		Runner: func(_ context.Context, dir, name string, args ...string) ([]byte, error) {
			cmds = append(cmds, recordedCmd{dir: dir, name: name, args: append([]string{}, args...)})
			if name == "/usr/sbin/nginx" && len(args) == 1 && args[0] == "-t" && nginxTestFails {
				return []byte("nginx: [emerg] syntax error"), errors.New("exit status 1")
			}
			return []byte("syntax is ok"), nil
		},
	}

	// Stopping ohpd.service must be refused with ErrActionRefused and 0 commands run.
	_, err := exec.RunHostAction(context.Background(), "h1", protocol.HostActionRequest{
		ActionCode:     "systemd_stop",
		TargetObjectID: "ohpd.service",
	})
	if !errors.Is(err, ErrActionRefused) || len(cmds) != 0 {
		t.Fatalf("expected ErrActionRefused with 0 cmds for stopping ohpd.service, got err=%v cmds=%+v", err, cmds)
	}

	// Nginx reload MUST abort if nginx -t fails.
	cmds = nil
	res, err := exec.RunHostAction(context.Background(), "h1", protocol.HostActionRequest{
		ActionCode: "nginx_reload",
	})
	if !errors.Is(err, ErrCommandFailed) {
		t.Fatalf("expected ErrCommandFailed when nginx -t fails, got %v", err)
	}
	if len(cmds) != 1 || !reflect.DeepEqual(cmds[0].args, []string{"-t"}) {
		t.Fatalf("expected only nginx -t to run when test fails, got %+v", cmds)
	}
	if !strings.Contains(res.Output, "syntax error") {
		t.Fatalf("expected nginx -t stderr in output, got %q", res.Output)
	}

	// Nginx reload succeeds when nginx -t passes.
	nginxTestFails = false
	cmds = nil
	if _, err := exec.RunHostAction(context.Background(), "h1", protocol.HostActionRequest{
		ActionCode: "nginx_reload",
	}); err != nil {
		t.Fatalf("expected nginx_reload to succeed, got %v", err)
	}
	if len(cmds) != 2 || !reflect.DeepEqual(cmds[1].args, []string{"-s", "reload"}) {
		t.Fatalf("expected nginx -t then nginx -s reload, got %+v", cmds)
	}
}

func TestLocalExecutor_SystemdUnitFile_BackupOverrideAndAutoRollback(t *testing.T) {
	root := t.TempDir()
	etcDir := filepath.Join(root, "etc", "systemd", "system")
	libDir := filepath.Join(root, "lib", "systemd", "system")
	backupDir := filepath.Join(root, "var", "lib", "ohp", "backups", "systemd")
	if err := os.MkdirAll(etcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}

	etcUnitPath := filepath.Join(etcDir, "app.service")
	origEtcContent := "[Unit]\nDescription=Original App\n"
	if err := os.WriteFile(etcUnitPath, []byte(origEtcContent), 0o644); err != nil {
		t.Fatal(err)
	}

	vendorUnitPath := filepath.Join(libDir, "vendor.service")
	origVendorContent := "[Unit]\nDescription=Vendor Unit\n"
	if err := os.WriteFile(vendorUnitPath, []byte(origVendorContent), 0o644); err != nil {
		t.Fatal(err)
	}

	failDaemonReload := false
	var cmds []recordedCmd
	fixedNow := time.Date(2026, 12, 1, 9, 10, 11, 0, time.UTC)

	exec := &LocalExecutor{
		EtcSystemdDir:   etcDir,
		AllowedPrefixes: []string{etcDir, libDir},
		BackupDir:       backupDir,
		Now:             func() time.Time { return fixedNow },
		Runner: func(_ context.Context, dir, name string, args ...string) ([]byte, error) {
			cmds = append(cmds, recordedCmd{dir: dir, name: name, args: append([]string{}, args...)})
			if name == "systemctl" && len(args) >= 4 && args[0] == "show" {
				switch args[len(args)-1] {
				case "app.service":
					return []byte(etcUnitPath + "\n"), nil
				case "vendor.service":
					return []byte(vendorUnitPath + "\n"), nil
				}
			}
			if name == "systemctl" && len(args) == 1 && args[0] == "daemon-reload" && failDaemonReload {
				return []byte("Failed to reload daemon: syntax error"), errors.New("exit status 1")
			}
			return []byte("ok"), nil
		},
	}

	// 1. Read unit file.
	readResp, err := exec.ReadSystemdUnitFile(context.Background(), "host-1", "app.service")
	if err != nil {
		t.Fatalf("read unit file failed: %v", err)
	}
	if readResp.Path != etcUnitPath || readResp.Content != origEtcContent || !readResp.Editable {
		t.Fatalf("unexpected readResp: %+v", readResp)
	}

	// 2. Write unit file in /etc/systemd/system with backup + reload + restart.
	updatedContent := "[Unit]\nDescription=Updated App\n"
	writeRes, err := exec.WriteSystemdUnitFile(context.Background(), "host-1", "app.service", protocol.UpdateSystemdUnitFileRequest{
		Content:         updatedContent,
		DaemonReload:    true,
		RestartUnit:     true,
		ViaConfirmation: true,
	})
	if err != nil {
		t.Fatalf("write unit file failed: %v", err)
	}
	if !writeRes.Reloaded || !writeRes.Restarted || writeRes.Path != etcUnitPath {
		t.Fatalf("unexpected writeRes: %+v", writeRes)
	}
	if got, _ := os.ReadFile(etcUnitPath); string(got) != updatedContent {
		t.Fatalf("target file not updated: %q", string(got))
	}
	if gotBak, _ := os.ReadFile(writeRes.BackupPath); string(gotBak) != origEtcContent {
		t.Fatalf("backup file mismatch: %q", string(gotBak))
	}

	// 3. Simulate daemon-reload failure -> MUST automatically restore previous content!
	failDaemonReload = true
	fixedNow = fixedNow.Add(5 * time.Second)
	badContent := "[Unit]\nBroken=Yes\n"
	rbRes, err := exec.WriteSystemdUnitFile(context.Background(), "host-1", "app.service", protocol.UpdateSystemdUnitFileRequest{
		Content:         badContent,
		DaemonReload:    true,
		RestartUnit:     false,
		ViaConfirmation: true,
	})
	if !errors.Is(err, ErrCommandFailed) {
		t.Fatalf("expected ErrCommandFailed on failed daemon-reload, got %v", err)
	}
	if !strings.Contains(rbRes.Output, "已自动回滚") {
		t.Fatalf("expected rollback message in output, got %q", rbRes.Output)
	}
	if got, _ := os.ReadFile(etcUnitPath); string(got) != updatedContent {
		t.Fatalf("auto-rollback failed to restore previous unit content; got %q", string(got))
	}

	// 4. Writing a vendor unit (/lib/systemd/system/vendor.service) MUST write override in /etc/systemd/system/vendor.service
	// and NEVER overwrite the vendor file!
	failDaemonReload = false
	fixedNow = fixedNow.Add(5 * time.Second)
	overrideContent := "[Unit]\nDescription=Custom Override\n"
	overrideRes, err := exec.WriteSystemdUnitFile(context.Background(), "host-1", "vendor.service", protocol.UpdateSystemdUnitFileRequest{
		Content:         overrideContent,
		DaemonReload:    true,
		RestartUnit:     false,
		ViaConfirmation: true,
	})
	if err != nil {
		t.Fatalf("vendor override write failed: %v", err)
	}
	expectedOverridePath := filepath.Join(etcDir, "vendor.service")
	if overrideRes.Path != expectedOverridePath {
		t.Fatalf("expected override path %q, got %q", expectedOverridePath, overrideRes.Path)
	}
	if gotVendor, _ := os.ReadFile(vendorUnitPath); string(gotVendor) != origVendorContent {
		t.Fatalf("vendor unit file MUST NOT be modified; got %q", string(gotVendor))
	}
	if gotOverride, _ := os.ReadFile(expectedOverridePath); string(gotOverride) != overrideContent {
		t.Fatalf("override file content mismatch: %q", string(gotOverride))
	}

	// 5. Failed daemon-reload when creating a brand-new vendor override MUST delete the new override file.
	_ = os.Remove(expectedOverridePath)
	failDaemonReload = true
	fixedNow = fixedNow.Add(5 * time.Second)
	_, err = exec.WriteSystemdUnitFile(context.Background(), "host-1", "vendor.service", protocol.UpdateSystemdUnitFileRequest{
		Content:         "[Unit]\nBrokenOverride\n",
		DaemonReload:    true,
		ViaConfirmation: true,
	})
	if !errors.Is(err, ErrCommandFailed) {
		t.Fatalf("expected ErrCommandFailed on broken vendor override, got %v", err)
	}
	if _, statErr := os.Stat(expectedOverridePath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected failed new vendor override to be removed on rollback, statErr=%v", statErr)
	}
}

func TestLocalExecutor_DockerLogsAndInspectStripsEnvValues(t *testing.T) {
	var cmds []recordedCmd
	fixedNow := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	inspectPayload := `[{
		"Id": "abcdef1234567890",
		"Name": "/new-api",
		"Image": "sha256:deadbeef",
		"RestartCount": 2,
		"State": {
			"Status": "running",
			"StartedAt": "2026-11-20T01:02:03Z",
			"Health": {"Status": "healthy"}
		},
		"HostConfig": {
			"RestartPolicy": {"Name": "unless-stopped", "MaximumRetryCount": 0}
		},
		"Config": {
			"Image": "calciumion/new-api:latest",
			"Env": [
				"DB_PASSWORD=SUPER_SECRET_DB_PASS_123",
				"API_TOKEN=sk-secret-token-xyz",
				"TZ=Asia/Shanghai",
				"EMPTY_FLAG="
			],
			"Labels": {
				"com.docker.compose.project": "new-api",
				"com.docker.compose.service": "new-api",
				"com.docker.compose.project.working_dir": "/opt/new-api",
				"com.docker.compose.project.config_files": "/opt/new-api/docker-compose.yml"
			}
		},
		"Mounts": [
			{"Type": "bind", "Source": "/opt/new-api/data", "Destination": "/data", "RW": true}
		],
		"NetworkSettings": {
			"Ports": {
				"3000/tcp": [{"HostIp": "127.0.0.1", "HostPort": "65530"}],
				"9090/tcp": null
			},
			"Networks": {"new-api_default": {}}
		}
	}]`

	exec := &LocalExecutor{
		Now: func() time.Time { return fixedNow },
		Runner: func(_ context.Context, dir, name string, args ...string) ([]byte, error) {
			cmds = append(cmds, recordedCmd{dir: dir, name: name, args: append([]string{}, args...)})
			if name == "docker" && len(args) > 0 && args[0] == "logs" {
				return []byte("2026-12-01T10:00:00Z line1\n2026-12-01T10:00:01Z line2\n"), nil
			}
			if name == "docker" && len(args) > 0 && args[0] == "inspect" {
				return []byte(inspectPayload), nil
			}
			return nil, errors.New("unexpected command")
		},
	}

	// 1. ReadDockerLogs clamps tail > 500 to 500 and runs exact argv.
	logsResp, err := exec.ReadDockerLogs(context.Background(), "h1", "new-api", 999)
	if err != nil {
		t.Fatalf("ReadDockerLogs failed: %v", err)
	}
	if logsResp.Tail != 500 || len(logsResp.Lines) != 2 {
		t.Fatalf("unexpected logsResp: %+v", logsResp)
	}
	if len(cmds) != 1 || !reflect.DeepEqual(cmds[0].args, []string{"logs", "--tail", "500", "--timestamps", "new-api"}) {
		t.Fatalf("unexpected docker logs cmd: %+v", cmds)
	}

	// 2. InspectDockerContainer strips ALL env values so ZERO secrets ever leak!
	summary, err := exec.InspectDockerContainer(context.Background(), "h1", "new-api")
	if err != nil {
		t.Fatalf("InspectDockerContainer failed: %v", err)
	}
	wantKeys := []string{"API_TOKEN", "DB_PASSWORD", "EMPTY_FLAG", "TZ"}
	if !reflect.DeepEqual(summary.EnvKeys, wantKeys) {
		t.Fatalf("expected envKeys %v, got %v", wantKeys, summary.EnvKeys)
	}
	for _, k := range summary.EnvKeys {
		if strings.Contains(k, "=") || strings.Contains(k, "SECRET") || strings.Contains(k, "sk-secret") {
			t.Fatalf("secret leaked in envKeys: %q", k)
		}
	}
	if summary.Status != "running (healthy)" || summary.ComposeProject != "new-api" || len(summary.Mounts) != 1 || len(summary.Ports) != 2 {
		t.Fatalf("unexpected inspect summary: %+v", summary)
	}

	// 3. Invalid container name is rejected BEFORE running any command.
	cmds = nil
	if _, err := exec.ReadDockerLogs(context.Background(), "h1", "bad;id", 50); !errors.Is(err, ErrInvalidTarget) || len(cmds) != 0 {
		t.Fatalf("expected ErrInvalidTarget with 0 cmds, got err=%v cmds=%+v", err, cmds)
	}
}

func TestLocalExecutor_ComposeFileBackupRollbackAndGroupActions(t *testing.T) {
	root := t.TempDir()
	projDir := filepath.Join(root, "codex2api")
	backupDir := filepath.Join(root, "backups", "compose")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	composePath := filepath.Join(projDir, "docker-compose.yml")
	origYAML := "services:\n  app:\n    image: app:1.0\n"
	if err := os.WriteFile(composePath, []byte(origYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	failConfigCheck := false
	var cmds []recordedCmd
	fixedNow := time.Date(2026, 12, 1, 11, 22, 33, 0, time.UTC)

	exec := &LocalExecutor{
		ComposeBackupDir: backupDir,
		Now:              func() time.Time { return fixedNow },
		Runner: func(_ context.Context, dir, name string, args ...string) ([]byte, error) {
			cmds = append(cmds, recordedCmd{dir: dir, name: name, args: append([]string{}, args...)})
			if name == "docker" && len(args) > 0 {
				switch args[0] {
				case "ps":
					return []byte("cid123456\n"), nil
				case "inspect":
					return []byte(composePath + "\t" + projDir + "\n"), nil
				case "compose":
					if len(args) >= 4 && args[3] == "config" && failConfigCheck {
						return []byte("yaml: line 2: invalid syntax"), errors.New("exit status 1")
					}
					return []byte("compose ok\n"), nil
				}
			}
			return nil, errors.New("unexpected command")
		},
	}

	// 1. ValidateComposeFilePath rejects non-yaml & traversal.
	for _, bad := range []string{"/etc/passwd", "../docker-compose.yml", "/opt/app/../../etc/a.yml", "relative.yml"} {
		if _, err := ValidateComposeFilePath(bad); !errors.Is(err, ErrInvalidTarget) {
			t.Errorf("expected ErrInvalidTarget for compose path %q, got %v", bad, err)
		}
	}

	// 2. ReadComposeFile resolves path strictly from Docker labels.
	readResp, err := exec.ReadComposeFile(context.Background(), "h1", "codex2api")
	if err != nil {
		t.Fatalf("ReadComposeFile failed: %v", err)
	}
	if readResp.Path != composePath || readResp.Content != origYAML || readResp.BackupDir != backupDir {
		t.Fatalf("unexpected ReadComposeFile resp: %+v", readResp)
	}

	// 3. WriteComposeFile backs up, validates config -q, and runs up -d when applyUp=true.
	newYAML := "services:\n  app:\n    image: app:2.0\n"
	writeRes, err := exec.WriteComposeFile(context.Background(), "h1", "codex2api", protocol.UpdateComposeFileRequest{
		Content:         newYAML,
		ApplyUp:         true,
		ViaConfirmation: true,
	})
	if err != nil {
		t.Fatalf("WriteComposeFile failed: %v", err)
	}
	if !writeRes.Applied || writeRes.Path != composePath {
		t.Fatalf("unexpected writeRes: %+v", writeRes)
	}
	if got, _ := os.ReadFile(composePath); string(got) != newYAML {
		t.Fatalf("compose file not updated: %q", string(got))
	}
	if gotBak, _ := os.ReadFile(writeRes.BackupPath); string(gotBak) != origYAML {
		t.Fatalf("compose backup mismatch: %q", string(gotBak))
	}

	// 4. Invalid YAML fails `docker compose -f <path> config -q` -> MUST automatically restore previous file!
	failConfigCheck = true
	fixedNow = fixedNow.Add(5 * time.Second)
	rbRes, err := exec.WriteComposeFile(context.Background(), "h1", "codex2api", protocol.UpdateComposeFileRequest{
		Content:         "services:\n  broken: [unclosed\n",
		ApplyUp:         true,
		ViaConfirmation: true,
	})
	if !errors.Is(err, ErrCommandFailed) {
		t.Fatalf("expected ErrCommandFailed on invalid YAML, got %v", err)
	}
	if !strings.Contains(rbRes.Output, "已自动回滚") {
		t.Fatalf("expected rollback message in output, got %q", rbRes.Output)
	}
	if got, _ := os.ReadFile(composePath); string(got) != newYAML {
		t.Fatalf("compose auto-rollback failed; got %q want %q", string(got), newYAML)
	}

	// 5. Group actions: docker_compose_restart and docker_compose_update.
	failConfigCheck = false
	cmds = nil
	if _, err := exec.RunHostAction(context.Background(), "h1", protocol.HostActionRequest{
		ActionCode:     "docker_compose_restart",
		TargetObjectID: "codex2api",
	}); err != nil {
		t.Fatalf("docker_compose_restart failed: %v", err)
	}
	if last := cmds[len(cmds)-1]; !reflect.DeepEqual(last.args, []string{"compose", "-f", composePath, "restart"}) {
		t.Fatalf("unexpected docker_compose_restart cmd: %+v", last)
	}

	cmds = nil
	if _, err := exec.RunHostAction(context.Background(), "h1", protocol.HostActionRequest{
		ActionCode:     "docker_compose_update",
		TargetObjectID: "codex2api",
	}); err != nil {
		t.Fatalf("docker_compose_update failed: %v", err)
	}
	if len(cmds) < 4 || !reflect.DeepEqual(cmds[len(cmds)-2].args, []string{"compose", "-f", composePath, "pull"}) ||
		!reflect.DeepEqual(cmds[len(cmds)-1].args, []string{"compose", "-f", composePath, "up", "-d"}) {
		t.Fatalf("unexpected docker_compose_update cmds: %+v", cmds)
	}
}
