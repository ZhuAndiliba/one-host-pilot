package ohpd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const mcpProtocolVersion = "2025-03-26"

type mcpRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpRPCError    `json:"error,omitempty"`
}

// handleMCP handles standard MCP Streamable HTTP JSON-RPC 2.0 calls on POST /api/v1/mcp.
// Protected by adminAuthMiddleware (or ephemeral per-run X-OHP-Run-Token) and NEVER mounted on :19114 probeMux.
func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	// Disable http.Server.WriteTimeout (30s) so interactive Diff approval waits
	// triggered by ohp-claude tool calls NEVER time out mid-approval.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	// If X-OHP-Run-Token header is present, require an active registered binding
	// (reject revoked/expired tokens with 401 even when OHP_ADMIN_KEY is empty in tests).
	var binding *claudeRunBinding
	if runTok := strings.TrimSpace(r.Header.Get(HeaderClaudeRunToken)); runTok != "" {
		binding = s.lookupClaudeRunBinding(runTok)
		if binding == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"ok":      false,
				"error":   "unauthorized",
				"message": "无效或已失效的 X-OHP-Run-Token",
			})
			return
		}
	}

	var req mcpRPCRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, mcpRPCResponse{
			JSONRPC: "2.0",
			Error:   &mcpRPCError{Code: -32700, Message: "parse error: " + err.Error()},
		})
		return
	}
	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		writeJSON(w, http.StatusBadRequest, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcpRPCError{Code: -32600, Message: "invalid jsonrpc version"},
		})
		return
	}

	switch strings.TrimSpace(req.Method) {
	case "initialize":
		writeJSON(w, http.StatusOK, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": mcpProtocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{
						"listChanged": false,
					},
				},
				"serverInfo": map[string]any{
					"name":    "one-host-pilot",
					"version": Version,
				},
			},
		})
		return

	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		return

	case "ping":
		writeJSON(w, http.StatusOK, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		})
		return

	case "tools/list":
		includeDebug := s.anyHostDebugShellActive(r.Context(), s.now().UTC())
		catalog := s.visibleClaudeToolCatalog(r.Context(), includeDebug)
		mcpTools := make([]map[string]any, 0, len(catalog))
		for _, spec := range catalog {
			mcpTools = append(mcpTools, map[string]any{
				"name":        spec.Name,
				"description": spec.Description,
				"inputSchema": json.RawMessage(spec.InputSchema),
			})
		}
		writeJSON(w, http.StatusOK, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": mcpTools,
			},
		})
		return

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if len(req.Params) > 0 {
			if err := json.Unmarshal(req.Params, &params); err != nil {
				writeJSON(w, http.StatusOK, mcpRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &mcpRPCError{Code: -32602, Message: "invalid tools/call params"},
				})
				return
			}
		}
		toolName := strings.TrimSpace(params.Name)
		if toolName == "" {
			writeJSON(w, http.StatusOK, mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpRPCError{Code: -32602, Message: "tool name is required"},
			})
			return
		}

		var res ClaudeToolExecResult
		if binding != nil && binding.interactive {
			startedAt := s.now().UTC()
			tcID := NewID("mcptc")
			spec, _ := findClaudeToolSpec(toolName)
			cat := spec.Category
			if cat == "" {
				cat = "read"
			}
			execMode := claudeToolExecutionMode(toolName)

			var argPreview map[string]any
			_ = json.Unmarshal(params.Arguments, &argPreview)
			hostID, _ := argPreview["hostId"].(string)
			hostID = strings.TrimSpace(hostID)
			hostName := hostID
			if hostID != "" {
				if h, herr := s.store.GetHost(r.Context(), hostID, startedAt); herr == nil && h != nil {
					hostName = h.Name
				}
			}
			cmdPreview := ""
			if execMode == "ssh" {
				cmdPreview = resolveToolCommandHeader(toolName, params.Arguments)
			} else if rawCmd, ok := argPreview["command"].(string); ok {
				cmdPreview = strings.TrimSpace(rawCmd)
			}
			textOffset := binding.currentTextOffset()
			thinkingOffset := binding.currentThinkingOffset()

			binding.emit("tool_start", map[string]any{
				"toolCallId":     tcID,
				"toolName":       toolName,
				"category":       cat,
				"executionMode":  execMode,
				"hostId":         hostID,
				"hostName":       hostName,
				"summary":        fmt.Sprintf("正在执行 %s", toolName),
				"command":        cmdPreview,
				"textOffset":     textOffset,
				"thinkingOffset": thinkingOffset,
			})

			res = s.executeClaudeTool(r.Context(), toolName, params.Arguments, ClaudeToolExecContext{
				SessionID:   binding.sessionID,
				MessageID:   binding.assistantMsgID,
				ToolCallID:  tcID,
				Interactive: true,
				Actor:       claudeActorName,
				Callbacks: ClaudeToolCallbacks{
					OnChunk: func(stream, chunk string) {
						binding.emit("tool_chunk", map[string]any{
							"toolCallId": tcID,
							"hostId":     hostID,
							"hostName":   hostName,
							"stream":     stream,
							"chunk":      chunk,
						})
					},
					OnApprovalRequired: func(appr protocol.ClaudeApprovalDTO) {
						binding.emit("approval_required", map[string]any{
							"approval": appr,
						})
					},
					OnApprovalResolved: func(approvalID, status string) {
						binding.emit("approval_resolved", map[string]any{
							"approvalId": approvalID,
							"toolCallId": tcID,
							"status":     status,
						})
					},
				},
			})

			finishedAt := s.now().UTC()
			durMs := finishedAt.Sub(startedAt).Milliseconds()
			if durMs < 0 {
				durMs = 0
			}
			argsStr := string(params.Arguments)
			if strings.TrimSpace(argsStr) == "" {
				argsStr = "{}"
			}
			tcRecord := protocol.ClaudeToolCallRecord{
				ID:            tcID,
				ToolName:      toolName,
				Category:      res.Category,
				ExecutionMode: res.ExecutionMode,
				HostID:        res.HostID,
				HostName:      res.HostName,
				Summary:       res.Summary,
				Command:       res.Command,
				ArgsJSON:      argsStr,
				Status:        res.Status,
				Output:        res.Output,
				Truncated:     res.Truncated,
				DurationMs:    durMs,
				ApprovalID:    res.ApprovalID,
				DiffBefore:    res.DiffBefore,
				DiffAfter:     res.DiffAfter,
				BackupPath:    res.BackupPath,
				AuditID:        res.AuditID,
				TextOffset:     textOffset,
				ThinkingOffset: &thinkingOffset,
				UIAction:       res.UIAction,
				StartedAt:     startedAt.Format(time.RFC3339),
				FinishedAt:    finishedAt.Format(time.RFC3339),
			}
			binding.appendToolCall(tcRecord)
			binding.emit("tool_done", map[string]any{"toolCall": tcRecord})
		} else {
			res = s.executeClaudeTool(r.Context(), toolName, params.Arguments, ClaudeToolExecContext{
				Interactive: false, // Stateless MCP cannot hold open a panel Diff approval card.
				Actor:       claudeActorName,
			})
		}

		textOut := res.Output
		if strings.TrimSpace(textOut) == "" {
			textOut = res.Summary
		}
		writeJSON(w, http.StatusOK, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{
						"type": "text",
						"text": textOut,
					},
				},
				"isError": res.IsError,
				"meta": map[string]any{
					"status":        res.Status,
					"category":      res.Category,
					"executionMode": res.ExecutionMode,
					"hostId":        res.HostID,
					"auditId":       res.AuditID,
				},
			},
		})
		return

	default:
		writeJSON(w, http.StatusOK, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcpRPCError{Code: -32601, Message: "method not found: " + req.Method},
		})
	}
}
