package ohpd

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"one-host-pilot/backend/internal/protocol"
)

const dockerPluginID = "docker"

func (s *Server) requireDockerPluginEnabled(w http.ResponseWriter, r *http.Request) bool {
	enabled, err := s.store.IsPluginEnabled(r.Context(), dockerPluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify docker plugin state")
		return false
	}
	if !enabled {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":       false,
			"error":    "plugin_disabled",
			"pluginId": dockerPluginID,
		})
		return false
	}
	return true
}

func (s *Server) handleGetDockerLogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireDockerPluginEnabled(w, r) {
		return
	}

	hostID := strings.TrimSpace(r.PathValue("id"))
	container := strings.TrimSpace(r.PathValue("name"))

	if err := ValidateDockerContainerName(container); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if _, err := s.store.GetHost(r.Context(), hostID, s.now().UTC()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	tail := 100
	if rawTail := strings.TrimSpace(r.URL.Query().Get("tail")); rawTail != "" {
		n, err := strconv.Atoi(rawTail)
		if err != nil {
			writeError(w, http.StatusBadRequest, "tail must be an integer between 1 and 500")
			return
		}
		if n < 1 {
			n = 1
		}
		if n > 500 {
			n = 500
		}
		tail = n
	}

	resp, err := s.executor.ReadDockerLogs(r.Context(), hostID, container, tail)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidTarget):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, ErrContainerNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("read docker logs failed: %v", err))
		}
		return
	}
	if resp.Lines == nil {
		resp.Lines = []string{}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetDockerInspect(w http.ResponseWriter, r *http.Request) {
	if !s.requireDockerPluginEnabled(w, r) {
		return
	}

	hostID := strings.TrimSpace(r.PathValue("id"))
	container := strings.TrimSpace(r.PathValue("name"))

	if err := ValidateDockerContainerName(container); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if _, err := s.store.GetHost(r.Context(), hostID, s.now().UTC()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	summary, err := s.executor.InspectDockerContainer(r.Context(), hostID, container)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidTarget):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, ErrContainerNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("inspect docker container failed: %v", err))
		}
		return
	}
	if summary.Networks == nil {
		summary.Networks = []string{}
	}
	if summary.Ports == nil {
		summary.Ports = []string{}
	}
	if summary.Mounts == nil {
		summary.Mounts = []protocol.DockerMount{}
	}
	if summary.EnvKeys == nil {
		summary.EnvKeys = []string{}
	}
	if summary.ComposeConfigFiles == nil {
		summary.ComposeConfigFiles = []string{}
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleGetComposeFile(w http.ResponseWriter, r *http.Request) {
	if !s.requireDockerPluginEnabled(w, r) {
		return
	}

	hostID := strings.TrimSpace(r.PathValue("id"))
	project := strings.TrimSpace(r.URL.Query().Get("project"))

	if err := ValidateDockerContainerName(project); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid compose project name: %v", err))
		return
	}

	if _, err := s.store.GetHost(r.Context(), hostID, s.now().UTC()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	resp, err := s.executor.ReadComposeFile(r.Context(), hostID, project)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidTarget):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, ErrComposeFileNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("read compose file failed: %v", err))
		}
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePutComposeFile(w http.ResponseWriter, r *http.Request) {
	if !s.requireDockerPluginEnabled(w, r) {
		return
	}

	_, _ = s.SweepNow(r.Context())

	hostID := strings.TrimSpace(r.PathValue("id"))
	project := strings.TrimSpace(r.URL.Query().Get("project"))
	now := s.now().UTC()

	if err := ValidateDockerContainerName(project); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid compose project name: %v", err))
		return
	}

	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	var req protocol.UpdateComposeFileRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "lin-admin"
	}

	// Disconnect Gate (Semantic Iron Rule #3): block compose edits on disconnected host.
	if host.ProbeStatus == protocol.ProbeStatusDisconnected {
		msg := fmt.Sprintf("目标主机 %s (%s) 当前处于探针断联状态，内核闸门已拦截 Compose 文件编辑「%s」。", host.Name, host.ID, project)
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       now,
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      "docker",
			TargetLabel:     project,
			Action:          "docker_compose_file_update",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: req.ViaConfirmation,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write blocked audit log failed: %v", err))
			return
		}
		writeJSON(w, http.StatusConflict, protocol.UpdateComposeFileResponse{
			OK:       false,
			Project:  project,
			Message:  msg,
			AuditLog: auditEntry,
		})
		return
	}

	// Confirmation Gate: require explicit viaConfirmation == true.
	if !req.ViaConfirmation {
		msg := fmt.Sprintf("编辑 Compose 文件「%s」未携带内核确认标记（viaConfirmation=true），已被确认闸门拦截。", project)
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       now,
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      "docker",
			TargetLabel:     project,
			Action:          "docker_compose_file_update",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: false,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write blocked audit log failed: %v", err))
			return
		}
		writeJSON(w, http.StatusBadRequest, protocol.UpdateComposeFileResponse{
			OK:       false,
			Project:  project,
			Message:  msg,
			AuditLog: auditEntry,
		})
		return
	}

	if strings.TrimSpace(req.Content) == "" || len(req.Content) > MaxComposeFileBytes {
		writeError(w, http.StatusBadRequest, "compose file content must be non-empty and at most 256KB")
		return
	}

	res, execErr := s.executor.WriteComposeFile(r.Context(), host.ID, project, req)
	if execErr != nil {
		statusCode := http.StatusInternalServerError
		auditResult := protocol.AuditResultFailed
		if errors.Is(execErr, ErrInvalidTarget) {
			statusCode = http.StatusBadRequest
			auditResult = protocol.AuditResultBlocked
		} else if errors.Is(execErr, ErrComposeFileNotFound) {
			statusCode = http.StatusNotFound
		}

		msg := fmt.Sprintf("更新 Compose 文件 %s 失败：%v", project, execErr)
		detail := msg
		if res.BackupPath != "" {
			detail += " | 备份：" + res.BackupPath
		}
		if res.Output != "" {
			detail += " | 输出：" + truncateString(res.Output, 512)
		}

		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       s.now().UTC(),
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      "docker",
			TargetLabel:     project,
			Action:          "docker_compose_file_update",
			Result:          auditResult,
			Detail:          detail,
			ViaConfirmation: true,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write failed compose audit log: %v", err))
			return
		}
		writeJSON(w, statusCode, protocol.UpdateComposeFileResponse{
			OK:         false,
			Project:    project,
			Path:       res.Path,
			BackupPath: res.BackupPath,
			Applied:    res.Applied,
			Message:    msg,
			Output:     res.Output,
			AuditLog:   auditEntry,
		})
		return
	}

	msg := fmt.Sprintf("已更新 Compose 项目 %s 配置文件（写入：%s，备份：%s，applyUp=%t）。",
		project, res.Path, res.BackupPath, res.Applied)
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		msg += " 原因：" + reason
	}

	auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		CreatedAt:       s.now().UTC(),
		Actor:           actor,
		HostID:          host.ID,
		TargetType:      "docker",
		TargetLabel:     project,
		Action:          "docker_compose_file_update",
		Result:          protocol.AuditResultSuccess,
		Detail:          msg,
		ViaConfirmation: true,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("write compose audit log failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, protocol.UpdateComposeFileResponse{
		OK:         true,
		Project:    project,
		Path:       res.Path,
		BackupPath: res.BackupPath,
		Applied:    res.Applied,
		Message:    msg,
		Output:     res.Output,
		AuditLog:   auditEntry,
	})
}
