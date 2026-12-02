package btpanel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

type btProjectModSpec struct {
	mod   string
	label string
}

var btProjectModules = []btProjectModSpec{
	{mod: "nodejs", label: "Node"},
	{mod: "go", label: "Go"},
	{mod: "python", label: "Python"},
	{mod: "other", label: "Other"},
}

func resolveProjectModule(projectType string) (mod string, label string) {
	switch strings.ToLower(strings.TrimSpace(projectType)) {
	case "", "node", "nodejs":
		return "nodejs", "Node"
	case "go", "golang":
		return "go", "Go"
	case "python", "py":
		return "python", "Python"
	case "other":
		return "other", "Other"
	default:
		return "nodejs", strings.TrimSpace(projectType)
	}
}

// ListProjects queries Baota 13's Node/Go/Python/Other project managers and
// merges them into a single slice, gracefully ignoring any uninstalled module.
func (c *Client) ListProjects(ctx context.Context) ([]protocol.BtProject, error) {
	out := make([]protocol.BtProject, 0)
	seen := make(map[string]struct{})
	dataJSON, _ := json.Marshal(map[string]any{"p": 1, "limit": 100})

	var (
		anyOK        bool
		anyNotFound  bool
		firstRealErr error
	)

	for _, spec := range btProjectModules {
		form := url.Values{}
		form.Set("data", string(dataJSON))
		raw, err := c.postForm(ctx, "/project/"+spec.mod+"/get_project_list", form)
		if err != nil {
			if isFatalBaotaError(err) {
				return nil, err
			}
			if errors.Is(err, errHTTPNotFound) {
				anyNotFound = true
			} else if firstRealErr == nil {
				firstRealErr = err
			}
			continue
		}
		if err := checkBaotaError(raw); err != nil {
			if isFatalBaotaError(err) {
				return nil, err
			}
			// Some Baota builds do not implement get_project_list on pythonModel.
			anyNotFound = true
			continue
		}
		rows, err := extractRowList(raw)
		if err != nil {
			if firstRealErr == nil {
				firstRealErr = err
			}
			continue
		}
		anyOK = true
		for _, r := range rows {
			p := parseBtProjectRow(r, spec.label)
			if p.Name == "" {
				continue
			}
			key := strings.ToLower(p.ProjectType + ":" + p.Name)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, p)
		}
	}

	if !anyOK && !anyNotFound && firstRealErr != nil {
		return nil, firstRealErr
	}
	return out, nil
}

func parseBtProjectRow(r map[string]any, defaultType string) protocol.BtProject {
	name := asString(r["name"])
	projType := asString(r["project_type"])
	if projType == "" {
		projType = defaultType
	}

	// Parse optional nested project_config (may be map or JSON string).
	var cfg map[string]any
	switch v := r["project_config"].(type) {
	case map[string]any:
		cfg = v
	case string:
		_ = json.Unmarshal([]byte(v), &cfg)
	}

	// Determine runtime status from run / listen_ok / load_info / status.
	running := false
	if b, ok := r["run"].(bool); ok {
		running = b
	} else if b, ok := r["listen_ok"].(bool); ok && b {
		running = true
	} else if loadMap, ok := r["load_info"].(map[string]any); ok && len(loadMap) > 0 {
		running = true
	} else if normalizeStatus(r["status"]) == "1" {
		running = true
	}
	runStatus := "stopped"
	if running {
		runStatus = "running"
	}

	// Extract listening port from `listen` array, `port`, or `project_config.port`.
	var port string
	if listenArr, ok := r["listen"].([]any); ok && len(listenArr) > 0 {
		port = asString(listenArr[0])
	}
	if port == "" {
		port = asString(r["port"])
	}
	if port == "" && cfg != nil {
		port = asString(cfg["port"])
	}

	// Extract a clean single-line startup command (prefer live exe / run_opt over multi-line wrapper script).
	var runCmd string
	if loadMap, ok := r["load_info"].(map[string]any); ok {
		for _, proc := range loadMap {
			if pm, ok := proc.(map[string]any); ok {
				if exe := asString(pm["exe"]); exe != "" {
					runCmd = exe
					break
				}
			}
		}
	}
	if runCmd == "" && cfg != nil {
		for _, k := range []string{"run_opt", "run_cmd", "script", "project_script"} {
			if s := asString(cfg[k]); s != "" {
				runCmd = summarizeRunScript(s)
				break
			}
		}
	}

	// Extract bound domains if present.
	domains := make([]string, 0)
	appendDomains := func(raw any) {
		switch dv := raw.(type) {
		case []any:
			for _, item := range dv {
				switch iv := item.(type) {
				case string:
					if d := strings.TrimSpace(iv); d != "" {
						domains = append(domains, d)
					}
				case map[string]any:
					if d := asString(iv["name"]); d != "" {
						domains = append(domains, d)
					}
				}
			}
		case string:
			for _, part := range strings.Split(dv, ",") {
				if d := strings.TrimSpace(part); d != "" {
					domains = append(domains, d)
				}
			}
		}
	}
	appendDomains(r["domains"])
	if len(domains) == 0 && cfg != nil {
		appendDomains(cfg["domains"])
	}

	path := asString(r["path"])
	if path == "" && cfg != nil {
		path = asString(cfg["path"])
	}

	return protocol.BtProject{
		ID:          asInt(r["id"]),
		Name:        name,
		ProjectType: projType,
		Path:        path,
		RunStatus:   runStatus,
		Port:        port,
		RunCmd:      runCmd,
		Domains:     domains,
		PS:          asString(r["ps"]),
		Addtime:     formatBaotaTime(r["addtime"]),
	}
}

func summarizeRunScript(raw string) string {
	if !strings.Contains(raw, "\n") {
		return strings.TrimSpace(raw)
	}
	for _, line := range strings.Split(raw, "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "PATH=") || strings.HasPrefix(l, "export ") || strings.HasPrefix(l, "cd ") || strings.HasPrefix(l, "echo ") {
			continue
		}
		l = strings.TrimPrefix(l, "nohup ")
		if idx := strings.Index(l, "&>>"); idx > 0 {
			l = strings.TrimSpace(l[:idx])
		}
		if l != "" {
			return l
		}
	}
	return strings.TrimSpace(strings.Split(raw, "\n")[0])
}

// ProjectAction executes start / stop / restart on a Baota Node/Go/Python/Other project.
func (c *Client) ProjectAction(ctx context.Context, projectType, name, verb string) (string, error) {
	cleanName, err := validateSiteName(name)
	if err != nil {
		return "", fmt.Errorf("%w: invalid project name %q", ErrInvalidInput, name)
	}

	var method string
	switch strings.ToLower(strings.TrimSpace(verb)) {
	case "start":
		method = "start_project"
	case "stop":
		method = "stop_project"
	case "restart":
		method = "restart_project"
	default:
		return "", fmt.Errorf("%w: unsupported project verb %q", ErrInvalidInput, verb)
	}

	mod, _ := resolveProjectModule(projectType)
	dataJSON, _ := json.Marshal(map[string]string{"project_name": cleanName})
	form := url.Values{}
	form.Set("data", string(dataJSON))

	raw, err := c.postForm(ctx, "/project/"+mod+"/"+method, form)
	if err != nil {
		return trimSnippet(string(raw), 512), err
	}
	if err := checkBaotaError(raw); err != nil {
		return trimSnippet(string(raw), 512), err
	}

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err == nil {
		if msg := asString(obj["msg"]); msg != "" {
			return msg, nil
		}
		if d := asString(obj["data"]); d != "" {
			return d, nil
		}
	}
	return trimSnippet(string(raw), 512), nil
}

// GetProjectLogs fetches recent log lines for a Baota Node/Go/Python/Other project.
func (c *Client) GetProjectLogs(ctx context.Context, hostID, projectType, name string, tail int) (protocol.BtProjectLogsResponse, error) {
	cleanName, err := validateSiteName(name)
	if err != nil {
		return protocol.BtProjectLogsResponse{}, fmt.Errorf("%w: invalid project name %q", ErrInvalidInput, name)
	}
	if tail <= 0 {
		tail = 100
	}
	if tail > 500 {
		tail = 500
	}

	mod, label := resolveProjectModule(projectType)
	dataJSON, _ := json.Marshal(map[string]string{"project_name": cleanName})
	form := url.Values{}
	form.Set("data", string(dataJSON))

	raw, err := c.postForm(ctx, "/project/"+mod+"/get_project_log", form)
	if err != nil {
		return protocol.BtProjectLogsResponse{}, err
	}
	if err := checkBaotaError(raw); err != nil {
		return protocol.BtProjectLogsResponse{}, err
	}

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return protocol.BtProjectLogsResponse{}, fmt.Errorf("parse project logs: %w", err)
	}

	logText := html.UnescapeString(asString(obj["data"]))
	lines := make([]string, 0)
	if trimmed := strings.TrimRight(logText, "\r\n"); trimmed != "" {
		all := strings.Split(trimmed, "\n")
		if len(all) > tail {
			all = all[len(all)-tail:]
		}
		for _, line := range all {
			lines = append(lines, strings.TrimRight(line, "\r"))
		}
	}

	return protocol.BtProjectLogsResponse{
		HostID:      hostID,
		Project:     cleanName,
		ProjectType: label,
		Tail:        tail,
		Lines:       lines,
		FetchedAt:   c.now().UTC().Format(time.RFC3339),
	}, nil
}
