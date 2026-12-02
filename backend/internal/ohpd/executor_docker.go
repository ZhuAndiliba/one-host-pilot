package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func (e *LocalExecutor) composeBackupDir() string {
	if strings.TrimSpace(e.ComposeBackupDir) != "" {
		return filepath.Clean(e.ComposeBackupDir)
	}
	return DefaultComposeBackupDir
}

// ValidateComposeFilePath ensures a resolved Docker Compose file path is
// canonical, absolute, free of traversal, and ends with .yml or .yaml.
func ValidateComposeFilePath(rawPath string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", fmt.Errorf("%w: empty compose file path", ErrComposeFileNotFound)
	}
	if strings.Contains(trimmed, "..") || strings.ContainsRune(trimmed, '\x00') {
		return "", fmt.Errorf("%w: path traversal rejected: %q", ErrInvalidTarget, rawPath)
	}
	cleaned := filepath.Clean(trimmed)
	if !filepath.IsAbs(cleaned) || cleaned != trimmed {
		return "", fmt.Errorf("%w: non-canonical compose path rejected: %q", ErrInvalidTarget, rawPath)
	}
	lower := strings.ToLower(cleaned)
	if !strings.HasSuffix(lower, ".yml") && !strings.HasSuffix(lower, ".yaml") {
		return "", fmt.Errorf("%w: compose file must end with .yml or .yaml: %q", ErrInvalidTarget, cleaned)
	}
	return cleaned, nil
}

// ReadDockerLogs runs `docker logs --tail <N> --timestamps <container>` directly
// (zero shell interpolation) and returns lines capped to 256KB.
func (e *LocalExecutor) ReadDockerLogs(ctx context.Context, hostID, container string, tail int) (protocol.DockerLogsResponse, error) {
	if err := ValidateDockerContainerName(container); err != nil {
		return protocol.DockerLogsResponse{}, err
	}
	if tail <= 0 {
		tail = 100
	}
	if tail > 500 {
		tail = 500
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	raw, err := e.runner()(cmdCtx, "", "docker", "logs", "--tail", strconv.Itoa(tail), "--timestamps", container)
	if err != nil {
		msg := strings.TrimSpace(string(raw))
		if strings.Contains(strings.ToLower(msg), "no such container") {
			return protocol.DockerLogsResponse{}, fmt.Errorf("%w: %s", ErrContainerNotFound, container)
		}
		return protocol.DockerLogsResponse{}, fmt.Errorf("%w: docker logs %s: %s (%v)", ErrCommandFailed, container, truncateString(msg, 240), err)
	}

	// Cap total bytes to 256KB, keeping the newest trailing lines if truncated.
	if len(raw) > MaxDockerLogsBytes {
		raw = raw[len(raw)-MaxDockerLogsBytes:]
		if idx := strings.IndexByte(string(raw), '\n'); idx >= 0 && idx+1 < len(raw) {
			raw = raw[idx+1:]
		}
	}

	lines := make([]string, 0)
	text := strings.TrimRight(string(raw), "\r\n")
	if text != "" {
		for _, line := range strings.Split(text, "\n") {
			lines = append(lines, strings.TrimRight(line, "\r"))
		}
	}

	return protocol.DockerLogsResponse{
		HostID:    hostID,
		Container: container,
		Tail:      tail,
		Lines:     lines,
		FetchedAt: e.now().UTC().Format(time.RFC3339),
	}, nil
}

type dockerInspectJSON struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	Image        string `json:"Image"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Status    string `json:"Status"`
		StartedAt string `json:"StartedAt"`
		Health    *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	HostConfig struct {
		RestartPolicy struct {
			Name              string `json:"Name"`
			MaximumRetryCount int    `json:"MaximumRetryCount"`
		} `json:"RestartPolicy"`
	} `json:"HostConfig"`
	Config struct {
		Image  string            `json:"Image"`
		Env    []string          `json:"Env"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	Mounts []struct {
		Type        string `json:"Type"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		RW          bool   `json:"RW"`
	} `json:"Mounts"`
	NetworkSettings struct {
		Ports    map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"Ports"`
		Networks map[string]any `json:"Networks"`
	} `json:"NetworkSettings"`
}

// InspectDockerContainer runs `docker inspect <container>` directly and builds
// a sanitized DockerInspectSummary with ONLY env key names (NEVER env values).
func (e *LocalExecutor) InspectDockerContainer(ctx context.Context, hostID, container string) (protocol.DockerInspectSummary, error) {
	if err := ValidateDockerContainerName(container); err != nil {
		return protocol.DockerInspectSummary{}, err
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	raw, err := e.runner()(cmdCtx, "", "docker", "inspect", container)
	if err != nil {
		msg := strings.TrimSpace(string(raw))
		if strings.Contains(strings.ToLower(msg), "no such object") || strings.Contains(strings.ToLower(msg), "no such container") {
			return protocol.DockerInspectSummary{}, fmt.Errorf("%w: %s", ErrContainerNotFound, container)
		}
		return protocol.DockerInspectSummary{}, fmt.Errorf("%w: docker inspect %s: %s (%v)", ErrCommandFailed, container, truncateString(msg, 240), err)
	}

	return parseDockerInspectSummary(hostID, container, raw)
}

func parseDockerInspectSummary(hostID, container string, raw []byte) (protocol.DockerInspectSummary, error) {
	var items []dockerInspectJSON
	if err := json.Unmarshal(raw, &items); err != nil {
		return protocol.DockerInspectSummary{}, fmt.Errorf("parse docker inspect %s: %w", container, err)
	}
	if len(items) == 0 {
		return protocol.DockerInspectSummary{}, fmt.Errorf("%w: %s", ErrContainerNotFound, container)
	}

	item := items[0]
	image := strings.TrimSpace(item.Config.Image)
	if image == "" {
		image = strings.TrimSpace(item.Image)
	}

	state := strings.TrimSpace(item.State.Status)
	statusText := state
	if item.State.Health != nil && strings.TrimSpace(item.State.Health.Status) != "" {
		statusText = fmt.Sprintf("%s (%s)", state, strings.TrimSpace(item.State.Health.Status))
	}

	restartPolicy := strings.TrimSpace(item.HostConfig.RestartPolicy.Name)
	if restartPolicy == "" {
		restartPolicy = "no"
	} else if restartPolicy == "on-failure" && item.HostConfig.RestartPolicy.MaximumRetryCount > 0 {
		restartPolicy = fmt.Sprintf("on-failure:%d", item.HostConfig.RestartPolicy.MaximumRetryCount)
	}

	networks := make([]string, 0, len(item.NetworkSettings.Networks))
	for netName := range item.NetworkSettings.Networks {
		if n := strings.TrimSpace(netName); n != "" {
			networks = append(networks, n)
		}
	}
	sort.Strings(networks)

	portSet := make(map[string]struct{})
	ports := make([]string, 0)
	for containerPort, bindings := range item.NetworkSettings.Ports {
		if len(bindings) == 0 {
			if _, dup := portSet[containerPort]; !dup {
				portSet[containerPort] = struct{}{}
				ports = append(ports, containerPort)
			}
			continue
		}
		for _, b := range bindings {
			var entry string
			if b.HostIP != "" && b.HostIP != "0.0.0.0" && b.HostIP != "::" {
				entry = fmt.Sprintf("%s:%s->%s", b.HostIP, b.HostPort, containerPort)
			} else if b.HostPort != "" {
				entry = fmt.Sprintf("%s->%s", b.HostPort, containerPort)
			} else {
				entry = containerPort
			}
			if _, dup := portSet[entry]; !dup {
				portSet[entry] = struct{}{}
				ports = append(ports, entry)
			}
		}
	}
	sort.Strings(ports)

	mounts := make([]protocol.DockerMount, 0, len(item.Mounts))
	for _, m := range item.Mounts {
		mounts = append(mounts, protocol.DockerMount{
			Type:        m.Type,
			Source:      m.Source,
			Destination: m.Destination,
			RW:          m.RW,
		})
	}

	// SECURITY CRITICAL: extract ONLY environment variable KEY names.
	// Split on first '=' and discard everything after it so secret values NEVER leak.
	envKeySet := make(map[string]struct{}, len(item.Config.Env))
	envKeys := make([]string, 0, len(item.Config.Env))
	for _, entry := range item.Config.Env {
		var keyName string
		if idx := strings.IndexByte(entry, '='); idx >= 0 {
			keyName = strings.TrimSpace(entry[:idx])
		} else {
			keyName = strings.TrimSpace(entry)
		}
		if keyName == "" {
			continue
		}
		if _, dup := envKeySet[keyName]; !dup {
			envKeySet[keyName] = struct{}{}
			envKeys = append(envKeys, keyName)
		}
	}
	sort.Strings(envKeys)

	composeConfigFiles := make([]string, 0)
	if rawFiles := strings.TrimSpace(item.Config.Labels["com.docker.compose.project.config_files"]); rawFiles != "" {
		for _, f := range strings.Split(rawFiles, ",") {
			if trimmed := strings.TrimSpace(f); trimmed != "" {
				composeConfigFiles = append(composeConfigFiles, trimmed)
			}
		}
	}

	return protocol.DockerInspectSummary{
		HostID:             hostID,
		Container:          container,
		ID:                 item.ID,
		Image:              image,
		State:              state,
		Status:             statusText,
		StartedAt:          strings.TrimSpace(item.State.StartedAt),
		RestartCount:       item.RestartCount,
		RestartPolicy:      restartPolicy,
		Networks:           networks,
		Ports:              ports,
		Mounts:             mounts,
		EnvKeys:            envKeys,
		ComposeProject:     strings.TrimSpace(item.Config.Labels["com.docker.compose.project"]),
		ComposeService:     strings.TrimSpace(item.Config.Labels["com.docker.compose.service"]),
		ComposeWorkdir:     strings.TrimSpace(item.Config.Labels["com.docker.compose.project.working_dir"]),
		ComposeConfigFiles: composeConfigFiles,
	}, nil
}

// resolveComposeFilePath discovers a project's Compose file STRICTLY from live
// Docker container labels (never from any client-supplied file path).
func (e *LocalExecutor) resolveComposeFilePath(ctx context.Context, project string) (string, string, error) {
	if err := ValidateDockerContainerName(project); err != nil {
		return "", "", fmt.Errorf("%w: invalid compose project name %q", ErrInvalidTarget, project)
	}

	psCtx, cancelPS := context.WithTimeout(ctx, 5*time.Second)
	defer cancelPS()
	rawIDs, err := e.runner()(psCtx, "", "docker", "ps", "-a", "--filter", "label=com.docker.compose.project="+project, "--format", "{{.ID}}")
	if err != nil {
		return "", "", fmt.Errorf("%w: docker ps for compose project %s: %v", ErrCommandFailed, project, err)
	}

	var firstCID string
	for _, line := range strings.Split(string(rawIDs), "\n") {
		if id := strings.TrimSpace(line); id != "" {
			firstCID = id
			break
		}
	}
	if firstCID == "" {
		return "", "", fmt.Errorf("%w: no containers found for compose project %q", ErrComposeFileNotFound, project)
	}

	inspCtx, cancelInsp := context.WithTimeout(ctx, 5*time.Second)
	defer cancelInsp()
	format := `{{index .Config.Labels "com.docker.compose.project.config_files"}}` + "\t" +
		`{{index .Config.Labels "com.docker.compose.project.working_dir"}}`
	rawLabels, err := e.runner()(inspCtx, "", "docker", "inspect", "--format", format, firstCID)
	if err != nil {
		return "", "", fmt.Errorf("%w: docker inspect compose labels for %s: %v", ErrCommandFailed, project, err)
	}

	parts := strings.Split(strings.TrimRight(string(rawLabels), "\r\n"), "\t")
	var rawConfigFiles, rawWorkdir string
	if len(parts) > 0 {
		rawConfigFiles = strings.TrimSpace(parts[0])
	}
	if len(parts) > 1 {
		rawWorkdir = strings.TrimSpace(parts[1])
	}
	if rawConfigFiles == "<no value>" {
		rawConfigFiles = ""
	}
	if rawWorkdir == "<no value>" {
		rawWorkdir = ""
	}

	var cleanWorkdir string
	if rawWorkdir != "" {
		if strings.Contains(rawWorkdir, "..") || !filepath.IsAbs(filepath.Clean(rawWorkdir)) {
			return "", "", fmt.Errorf("%w: unsafe compose working_dir %q", ErrInvalidTarget, rawWorkdir)
		}
		cleanWorkdir = filepath.Clean(rawWorkdir)
	}

	var candidates []string
	if rawConfigFiles != "" {
		for _, part := range strings.Split(rawConfigFiles, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			if !filepath.IsAbs(p) && cleanWorkdir != "" {
				p = filepath.Join(cleanWorkdir, p)
			}
			candidates = append(candidates, p)
		}
	}
	if cleanWorkdir != "" {
		for _, fallbackName := range []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"} {
			candidates = append(candidates, filepath.Join(cleanWorkdir, fallbackName))
		}
	}

	for _, cand := range candidates {
		validPath, valErr := ValidateComposeFilePath(cand)
		if valErr != nil {
			continue
		}
		info, statErr := os.Stat(validPath)
		if statErr == nil && !info.IsDir() {
			wd := cleanWorkdir
			if wd == "" {
				wd = filepath.Dir(validPath)
			}
			return validPath, wd, nil
		}
	}

	return "", "", fmt.Errorf("%w: compose file for project %q not found on disk", ErrComposeFileNotFound, project)
}

// ReadComposeFile resolves and reads a Compose project's YAML file.
func (e *LocalExecutor) ReadComposeFile(ctx context.Context, hostID, project string) (protocol.ComposeFileResponse, error) {
	filePath, _, err := e.resolveComposeFilePath(ctx, project)
	if err != nil {
		return protocol.ComposeFileResponse{}, err
	}

	info, err := os.Stat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return protocol.ComposeFileResponse{}, fmt.Errorf("%w: %s", ErrComposeFileNotFound, filePath)
		}
		return protocol.ComposeFileResponse{}, fmt.Errorf("stat compose file: %w", err)
	}
	if info.Size() > MaxComposeFileBytes {
		return protocol.ComposeFileResponse{}, fmt.Errorf("%w: compose file exceeds 256KB limit", ErrInvalidTarget)
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		return protocol.ComposeFileResponse{}, fmt.Errorf("read compose file: %w", err)
	}

	return protocol.ComposeFileResponse{
		HostID:    hostID,
		Project:   project,
		Path:      filePath,
		Content:   string(raw),
		Editable:  true,
		BackupDir: e.composeBackupDir(),
	}, nil
}

// WriteComposeFile backs up the existing Compose YAML, atomically writes the
// updated file, validates syntax via `docker compose -f <path> config -q`,
// automatically rolls back to the backup if validation fails, and optionally
// applies via `docker compose -f <path> up -d`.
func (e *LocalExecutor) WriteComposeFile(
	ctx context.Context,
	_ string,
	project string,
	req protocol.UpdateComposeFileRequest,
) (ComposeFileWriteResult, error) {
	if err := ValidateDockerContainerName(project); err != nil {
		return ComposeFileWriteResult{}, fmt.Errorf("%w: invalid compose project name %q", ErrInvalidTarget, project)
	}
	if strings.TrimSpace(req.Content) == "" {
		return ComposeFileWriteResult{}, fmt.Errorf("%w: compose file content must not be empty", ErrInvalidTarget)
	}
	if len(req.Content) > MaxComposeFileBytes {
		return ComposeFileWriteResult{}, fmt.Errorf("%w: compose file content exceeds 256KB limit", ErrInvalidTarget)
	}

	filePath, workdir, err := e.resolveComposeFilePath(ctx, project)
	if err != nil {
		return ComposeFileWriteResult{}, err
	}

	info, err := os.Stat(filePath)
	if err != nil {
		return ComposeFileWriteResult{}, fmt.Errorf("stat compose file %s: %w", filePath, err)
	}
	origMode := info.Mode().Perm()
	if origMode == 0 {
		origMode = 0o644
	}
	origBytes, err := os.ReadFile(filePath)
	if err != nil {
		return ComposeFileWriteResult{}, fmt.Errorf("read original compose file %s: %w", filePath, err)
	}

	if err := os.MkdirAll(e.composeBackupDir(), 0o750); err != nil {
		return ComposeFileWriteResult{}, fmt.Errorf("ensure compose backup dir: %w", err)
	}
	stamp := e.now().UTC().Format("20060102-150405")
	backupPath := filepath.Join(e.composeBackupDir(), fmt.Sprintf("%s.%s.yml.bak", project, stamp))
	if err := os.WriteFile(backupPath, origBytes, 0o640); err != nil {
		return ComposeFileWriteResult{}, fmt.Errorf("write compose backup %s: %w", backupPath, err)
	}

	rollback := func() string {
		if rbErr := atomicWriteFile(filePath, origBytes, origMode); rbErr != nil {
			return fmt.Sprintf("rollback restore failed: %v", rbErr)
		}
		return "已自动回滚至原 Compose 文件"
	}

	if err := atomicWriteFile(filePath, []byte(req.Content), origMode); err != nil {
		rbNote := rollback()
		return ComposeFileWriteResult{
			Path:       filePath,
			BackupPath: backupPath,
			Output:     rbNote,
		}, fmt.Errorf("%w: write compose file %s failed (%s): %v", ErrCommandFailed, filePath, rbNote, err)
	}

	// Validate Compose YAML syntax before accepting the edit.
	valCtx, cancelVal := context.WithTimeout(ctx, 20*time.Second)
	defer cancelVal()
	valOut, valErr := e.runner()(valCtx, workdir, "docker", "compose", "-f", filePath, "config", "-q")
	if valErr != nil {
		rbNote := rollback()
		msg := truncateOutput(valOut)
		if msg != "" {
			msg += "\n" + rbNote
		} else {
			msg = rbNote
		}
		return ComposeFileWriteResult{
			Path:       filePath,
			BackupPath: backupPath,
			Applied:    false,
			Output:     truncateString(msg, MaxCommandOutputBytes),
		}, fmt.Errorf("%w: docker compose config validation failed (%s): %v", ErrCommandFailed, rbNote, valErr)
	}

	var (
		applied bool
		outputs []string
	)
	if s := truncateOutput(valOut); s != "" {
		outputs = append(outputs, "[docker compose config -q]\n"+s)
	}

	if req.ApplyUp {
		upCtx, cancelUp := context.WithTimeout(ctx, 3*time.Minute)
		defer cancelUp()
		upOut, upErr := e.runner()(upCtx, workdir, "docker", "compose", "-f", filePath, "up", "-d")
		if s := truncateOutput(upOut); s != "" {
			outputs = append(outputs, "[docker compose up -d]\n"+s)
		}
		if upErr != nil {
			return ComposeFileWriteResult{
				Path:       filePath,
				BackupPath: backupPath,
				Applied:    false,
				Output:     truncateString(strings.Join(outputs, "\n\n"), MaxCommandOutputBytes),
			}, fmt.Errorf("%w: docker compose up -d failed: %v", ErrCommandFailed, upErr)
		}
		applied = true
	}

	return ComposeFileWriteResult{
		Path:       filePath,
		BackupPath: backupPath,
		Applied:    applied,
		Output:     truncateString(strings.Join(outputs, "\n\n"), MaxCommandOutputBytes),
	}, nil
}

// runDockerComposeAction executes `docker_compose_restart` or `docker_compose_update`
// for a Compose project resolved strictly from live Docker labels.
func (e *LocalExecutor) runDockerComposeAction(ctx context.Context, project string, update bool) (ActionExecResult, error) {
	filePath, workdir, err := e.resolveComposeFilePath(ctx, project)
	if err != nil {
		return ActionExecResult{}, err
	}

	if !update {
		cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		out, err := e.runner()(cmdCtx, workdir, "docker", "compose", "-f", filePath, "restart")
		snippet := truncateOutput(out)
		if err != nil {
			return ActionExecResult{Output: snippet}, fmt.Errorf("%w: docker compose restart %s: %v", ErrCommandFailed, project, err)
		}
		return ActionExecResult{Output: snippet}, nil
	}

	pullCtx, cancelPull := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelPull()
	pullOut, err := e.runner()(pullCtx, workdir, "docker", "compose", "-f", filePath, "pull")
	if err != nil {
		return ActionExecResult{Output: truncateOutput(pullOut)}, fmt.Errorf("%w: docker compose pull %s: %v", ErrCommandFailed, project, err)
	}

	upCtx, cancelUp := context.WithTimeout(ctx, 3*time.Minute)
	defer cancelUp()
	upOut, err := e.runner()(upCtx, workdir, "docker", "compose", "-f", filePath, "up", "-d")
	combined := joinOutputs(
		fmt.Sprintf("docker compose -f %s pull", filePath), pullOut,
		fmt.Sprintf("docker compose -f %s up -d", filePath), upOut,
	)
	if err != nil {
		return ActionExecResult{Output: combined}, fmt.Errorf("%w: docker compose up -d %s: %v", ErrCommandFailed, project, err)
	}
	return ActionExecResult{Output: combined}, nil
}
