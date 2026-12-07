package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"one-host-pilot/backend/internal/claudeapi"
	"one-host-pilot/backend/internal/protocol"
)

// handleSendClaudeMessage runs the real-time SSE streaming Agent loop on
// POST /api/v1/claude/sessions/{id}/messages.
func (s *Server) handleSendClaudeMessage(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.PathValue("id"))
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	detail, err := s.store.GetClaudeSessionDetail(r.Context(), sessionID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "claude session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude session failed: %v", err))
		return
	}

	var req protocol.SendClaudeMessageRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	userContent := strings.TrimSpace(req.Content)
	if userContent == "" {
		writeError(w, http.StatusBadRequest, "消息内容不能为空")
		return
	}

	cfg, err := s.ensureLegacyClaudeConfigMigrated(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude config failed: %v", err))
		return
	}
	apiKey, err := s.decryptClaudeAPIKey(cfg)
	if err != nil || apiKey == "" {
		writeError(w, http.StatusBadRequest, "Claude AI 尚未配置 API Key，请先前往「插件与设置 → 系统设置」完成配置")
		return
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = strings.TrimSpace(detail.Model)
	}
	if model == "" {
		model = resolveClaudeModel("", cfg)
	}
	if model == "" {
		writeError(w, http.StatusBadRequest, "尚未获取或选择模型，请先在 Claude 设置中在线获取模型或添加自定义模型")
		return
	}

	effort := strings.TrimSpace(req.ThinkingEffort)
	if effort == "" {
		effort = strings.TrimSpace(detail.ThinkingEffort)
	}
	if effort == "" {
		effort = cfg.ThinkingEffort
	}
	effort = normalizeThinkingEffort(effort)

	timeoutSec := cfg.TimeoutSec
	if timeoutSec < 15 {
		timeoutSec = 120
	}
	useRunner := normalizeRuntimeModeDefault(cfg.RuntimeMode) == "claude-code" && s.claudeRunnerBaseURL() != ""

	var client *claudeapi.Client
	if !useRunner {
		client, err = s.newClaudeAPIClient(claudeapi.ClientConfig{
			APIFormat:      normalizeAPIFormatDefault(cfg.APIFormat),
			BaseURL:        cfg.BaseURL,
			APIKey:         apiKey,
			AuthHeaderMode: cfg.AuthHeaderMode,
			Timeout:        time.Duration(timeoutSec) * time.Second,
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	// CRITICAL: Disable http.Server.WriteTimeout (30s) for this long-lived SSE stream!
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = rc.Flush()

	var sseMu sync.Mutex
	emitSSE := func(event string, payload any) {
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		sseMu.Lock()
		defer sseMu.Unlock()
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(b))
		_ = rc.Flush()
	}

	runID := NewID("crun")
	agentCtx, cancelAgent := context.WithCancel(r.Context())
	s.registerClaudeSessionCancel(sessionID, runID, cancelAgent)
	defer func() {
		cancelAgent()
		s.unregisterClaudeSessionCancel(sessionID, runID)
	}()

	now := s.now().UTC()

	// Auto-title brand-new sessions from the first user prompt.
	if len(detail.Messages) == 0 && (detail.Title == "" || detail.Title == "新对话" || detail.Title == "新建会话") {
		autoTitle := strings.ReplaceAll(userContent, "\n", " ")
		runes := []rune(autoTitle)
		if len(runes) > 36 {
			autoTitle = string(runes[:36]) + "…"
		}
		_, _ = s.store.UpdateClaudeSession(r.Context(), sessionID, &autoTitle, &model, &effort, now)
	} else if detail.Model != model || detail.ThinkingEffort != effort {
		_, _ = s.store.UpdateClaudeSession(r.Context(), sessionID, nil, &model, &effort, now)
	}

	userMsgID := NewID("cmsg")
	if _, err := s.store.CreateClaudeMessage(r.Context(), protocol.ClaudeMessageDTO{
		ID:        userMsgID,
		SessionID: sessionID,
		Role:      "user",
		Content:   userContent,
		ToolCalls: []protocol.ClaudeToolCallRecord{},
		Status:    "done",
	}, now); err != nil {
		emitSSE("error", map[string]any{"message": "保存用户消息失败: " + err.Error()})
		return
	}

	assistantMsgID := NewID("cmsg")
	assistantMsg := protocol.ClaudeMessageDTO{
		ID:             assistantMsgID,
		SessionID:      sessionID,
		Role:           "assistant",
		Content:        "",
		ThinkingText:   "",
		ToolCalls:      []protocol.ClaudeToolCallRecord{},
		Status:         "streaming",
		Model:          model,
		ThinkingEffort: effort,
	}
	savedAssistant, err := s.store.CreateClaudeMessage(r.Context(), assistantMsg, now.Add(time.Millisecond))
	if err != nil {
		emitSSE("error", map[string]any{"message": "创建助手消息失败: " + err.Error()})
		return
	}
	assistantMsg = *savedAssistant

	emitSSE("session_meta", map[string]any{
		"sessionId":          sessionID,
		"userMessageId":      userMsgID,
		"assistantMessageId": assistantMsgID,
		"model":              model,
		"thinkingEffort":     effort,
	})

	systemPrompt := s.buildClaudeSystemPrompt(r.Context(), cfg, detail.ClaudeSessionSummaryDTO, now)

	maxToolSteps := cfg.MaxToolSteps
	if maxToolSteps < 1 {
		maxToolSteps = 15
	}
	if maxToolSteps > 30 {
		maxToolSteps = 30
	}
	maxTokens := cfg.MaxTokens
	if maxTokens < 256 {
		maxTokens = claudeapi.DefaultMaxTokens
	}

	var (
		textBufMu         sync.Mutex
		thinkingBufMu     sync.Mutex
		thinkingBuf       strings.Builder
		textBuf           strings.Builder
		totalInTok        int64
		totalOutTok       int64
		stepToolCount     int
		newCLISessionID   string
		lastContextTokens int64
	)

	finalStatus := "done"
	finalErrMsg := ""

	if useRunner {
		// =====================================================================
		// ENGINE A: Isolated Official Claude Code Container (ohp-claude + MCP)
		// =====================================================================
		runToken, tokErr := generateClaudeRunToken()
		if tokErr != nil {
			finalStatus = "error"
			finalErrMsg = "生成运行令牌失败: " + tokErr.Error()
		} else {
			lastToolCount := 0
			lastThinkingToolCount := 0
			binding := &claudeRunBinding{
				runID:          runID,
				sessionID:      sessionID,
				assistantMsgID: assistantMsgID,
				interactive:    true,
				emitSSE:        emitSSE,
				textOffsetFn: func() int {
					textBufMu.Lock()
					defer textBufMu.Unlock()
					return utf16CodeUnitLen(textBuf.String())
				},
				thinkingOffsetFn: func() int {
					thinkingBufMu.Lock()
					defer thinkingBufMu.Unlock()
					return utf16CodeUnitLen(thinkingBuf.String())
				},
			}
			s.registerClaudeRunBinding(runToken, binding)
			defer s.unregisterClaudeRunBinding(runToken)

			promptText := userContent
			if hint := strings.TrimSpace(req.ContextHint); hint != "" {
				promptText = fmt.Sprintf("[上下文提示: %s]\n\n%s", hint, userContent)
			}

			runRes, runErr := s.streamClaudeRunnerRun(agentCtx, claudeRunnerRunRequest{
				RunID:              runID,
				Prompt:             promptText,
				CLISessionID:       strings.TrimSpace(detail.CLISessionID),
				Model:              model,
				ThinkingEffort:     effort,
				APIFormat:          normalizeAPIFormatDefault(cfg.APIFormat),
				BaseURL:            cfg.BaseURL,
				APIKey:             apiKey,
				AuthHeaderMode:     cfg.AuthHeaderMode,
				AppendSystemPrompt: systemPrompt,
				MaxTurns:           maxToolSteps,
				MCPURL:             s.internalMCPURL(),
				MCPRunToken:        runToken,
			}, claudeRunnerStreamCallbacks{
				OnInit: func(cliSessID string) {
					if cliSessID != "" {
						newCLISessionID = cliSessID
					}
				},
				OnThinkingDelta: func(delta string) {
					if delta == "" {
						return
					}
					curToolCount := len(binding.snapshotToolCalls())
					thinkingBufMu.Lock()
					needSep := curToolCount > lastThinkingToolCount && thinkingBuf.Len() > 0 && !strings.HasSuffix(thinkingBuf.String(), "\n")
					if needSep {
						thinkingBuf.WriteString("\n\n")
					}
					lastThinkingToolCount = curToolCount
					thinkingBuf.WriteString(delta)
					thinkingBufMu.Unlock()
					if needSep {
						emitSSE("thinking_delta", map[string]any{"delta": "\n\n"})
					}
					emitSSE("thinking_delta", map[string]any{"delta": delta})
				},
				OnTextDelta: func(delta string) {
					if delta == "" {
						return
					}
					curToolCount := len(binding.snapshotToolCalls())
					textBufMu.Lock()
					if curToolCount > lastToolCount && textBuf.Len() > 0 && !strings.HasSuffix(textBuf.String(), "\n") {
						textBuf.WriteString("\n\n")
						textBufMu.Unlock()
						emitSSE("text_delta", map[string]any{"delta": "\n\n"})
						textBufMu.Lock()
					}
					lastToolCount = curToolCount
					textBuf.WriteString(delta)
					textBufMu.Unlock()
					emitSSE("text_delta", map[string]any{"delta": delta})
				},
				OnCompact: func(meta claudeCompactMetadata) {
					if meta.PostTokens > 0 {
						lastContextTokens = meta.PostTokens
					}
					emitSSE("context_compacted", meta)
				},
			})

			if runRes.CLISessionID != "" {
				newCLISessionID = runRes.CLISessionID
			}
			if runRes.LastContextTokens > 0 {
				lastContextTokens = runRes.LastContextTokens
			}
			totalInTok = runRes.InputTokens
			totalOutTok = runRes.OutputTokens
			assistantMsg.ToolCalls = binding.snapshotToolCalls()
			stepToolCount = len(assistantMsg.ToolCalls)

			if runErr != nil {
				if errors.Is(runErr, context.Canceled) || agentCtx.Err() != nil {
					finalStatus = "cancelled"
				} else {
					finalStatus = "error"
					finalErrMsg = runErr.Error()
				}
			} else if runRes.IsError {
				finalStatus = "error"
				finalErrMsg = runRes.ErrorMessage
			} else {
				textBufMu.Lock()
				emptyText := textBuf.Len() == 0
				if emptyText && strings.TrimSpace(runRes.ResultText) != "" {
					textBuf.WriteString(runRes.ResultText)
				}
				textBufMu.Unlock()
				if emptyText && strings.TrimSpace(runRes.ResultText) != "" {
					emitSSE("text_delta", map[string]any{"delta": runRes.ResultText})
				}
			}
		}
	} else {
		// =====================================================================
		// ENGINE B: Lightweight Direct Anthropic Messages API (direct-api)
		// =====================================================================
		llmMessages := buildAnthropicHistory(detail.Messages, userContent, req.ContextHint)
		lastThinkingStep := -1
		for step := 0; step < maxToolSteps; step++ {
			if agentCtx.Err() != nil {
				finalStatus = "cancelled"
				break
			}

			// Re-evaluate Plan 2 debug shell exposure each step so TTL expiry takes effect immediately!
			includeDebug := s.anyHostDebugShellActive(agentCtx, s.now().UTC())
			catalog := s.visibleClaudeToolCatalog(agentCtx, includeDebug)
			apiTools := make([]claudeapi.ToolDef, 0, len(catalog))
			for _, spec := range catalog {
				apiTools = append(apiTools, claudeapi.ToolDef{
					Name:        spec.Name,
					Description: spec.Description,
					InputSchema: spec.InputSchema,
				})
			}

			if step > 0 && textBuf.Len() > 0 && !strings.HasSuffix(textBuf.String(), "\n") {
				textBuf.WriteString("\n\n")
				emitSSE("text_delta", map[string]any{"delta": "\n\n"})
			}

			res, streamErr := client.StreamMessage(agentCtx, claudeapi.StreamRequest{
				Model:          model,
				System:         systemPrompt,
				Messages:       llmMessages,
				Tools:          apiTools,
				MaxTokens:      maxTokens,
				ThinkingEffort: effort,
			}, claudeapi.StreamCallbacks{
				OnThinkingDelta: func(delta string) {
					if delta == "" {
						return
					}
					if step > lastThinkingStep && thinkingBuf.Len() > 0 && !strings.HasSuffix(thinkingBuf.String(), "\n") {
						thinkingBuf.WriteString("\n\n")
						emitSSE("thinking_delta", map[string]any{"delta": "\n\n"})
					}
					lastThinkingStep = step
					thinkingBuf.WriteString(delta)
					emitSSE("thinking_delta", map[string]any{"delta": delta})
				},
				OnTextDelta: func(delta string) {
					if delta == "" {
						return
					}
					textBuf.WriteString(delta)
					emitSSE("text_delta", map[string]any{"delta": delta})
				},
			})

			totalInTok += int64(res.InputTokens)
			totalOutTok += int64(res.OutputTokens)
			if res.InputTokens > 0 {
				lastContextTokens = int64(res.InputTokens)
			}

			if streamErr != nil {
				if errors.Is(streamErr, context.Canceled) || agentCtx.Err() != nil {
					finalStatus = "cancelled"
				} else {
					finalStatus = "error"
					finalErrMsg = streamErr.Error()
				}
				break
			}

			// Collect any tool_use blocks returned in this turn.
			var toolUses []claudeapi.ContentBlock
			for _, blk := range res.Content {
				if blk.Type == "tool_use" {
					toolUses = append(toolUses, blk)
				}
			}

			if len(toolUses) == 0 || res.StopReason != "tool_use" {
				break
			}

			// Append assistant turn (preserving thinking+signature, text, and tool_use blocks).
			llmMessages = append(llmMessages, claudeapi.Message{
				Role:    "assistant",
				Content: res.Content,
			})

			toolResults := make([]claudeapi.ContentBlock, 0, len(toolUses))
			for _, tu := range toolUses {
				if agentCtx.Err() != nil {
					finalStatus = "cancelled"
					break
				}
				stepToolCount++
				startedAt := s.now().UTC()
				spec, _ := findClaudeToolSpec(tu.Name)
				cat := spec.Category
				if cat == "" {
					cat = "read"
				}

				var argPreview map[string]any
				_ = json.Unmarshal(tu.Input, &argPreview)
				hostID, _ := argPreview["hostId"].(string)
				hostID = strings.TrimSpace(hostID)
				hostName := hostID
				if hostID != "" {
					if h, herr := s.store.GetHost(agentCtx, hostID, startedAt); herr == nil && h != nil {
						hostName = h.Name
					}
				}
				execMode := claudeToolExecutionMode(tu.Name)
				cmdPreview := ""
				if execMode == "ssh" {
					cmdPreview = resolveToolCommandHeader(tu.Name, tu.Input)
				} else if rawCmd, ok := argPreview["command"].(string); ok {
					cmdPreview = strings.TrimSpace(rawCmd)
				}

				textOffset := utf16CodeUnitLen(textBuf.String())
				thinkingOffset := utf16CodeUnitLen(thinkingBuf.String())

				emitSSE("tool_start", map[string]any{
					"toolCallId":     tu.ID,
					"toolName":       tu.Name,
					"category":       cat,
					"executionMode":  execMode,
					"hostId":         hostID,
					"hostName":       hostName,
					"summary":        fmt.Sprintf("正在执行 %s", tu.Name),
					"command":        cmdPreview,
					"textOffset":     textOffset,
					"thinkingOffset": thinkingOffset,
				})

				execRes := s.executeClaudeTool(agentCtx, tu.Name, tu.Input, ClaudeToolExecContext{
					SessionID:   sessionID,
					MessageID:   assistantMsgID,
					ToolCallID:  tu.ID,
					Interactive: true,
					Actor:       claudeActorName,
					Callbacks: ClaudeToolCallbacks{
						OnChunk: func(stream, chunk string) {
							emitSSE("tool_chunk", map[string]any{
								"toolCallId": tu.ID,
								"hostId":     hostID,
								"hostName":   hostName,
								"stream":     stream,
								"chunk":      chunk,
							})
						},
						OnApprovalRequired: func(appr protocol.ClaudeApprovalDTO) {
							emitSSE("approval_required", map[string]any{
								"approval": appr,
							})
						},
						OnApprovalResolved: func(approvalID, status string) {
							emitSSE("approval_resolved", map[string]any{
								"approvalId": approvalID,
								"toolCallId": tu.ID,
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

				tcRecord := protocol.ClaudeToolCallRecord{
					ID:            tu.ID,
					ToolName:      tu.Name,
					Category:      execRes.Category,
					ExecutionMode: execRes.ExecutionMode,
					HostID:        execRes.HostID,
					HostName:      execRes.HostName,
					Summary:       execRes.Summary,
					Command:       execRes.Command,
					ArgsJSON:      string(tu.Input),
					Status:        execRes.Status,
					Output:        execRes.Output,
					Truncated:     execRes.Truncated,
					DurationMs:    durMs,
					ApprovalID:    execRes.ApprovalID,
					DiffBefore:    execRes.DiffBefore,
					DiffAfter:     execRes.DiffAfter,
					BackupPath:    execRes.BackupPath,
					AuditID:        execRes.AuditID,
					TextOffset:     textOffset,
					ThinkingOffset: &thinkingOffset,
					UIAction:       execRes.UIAction,
					StartedAt:     startedAt.Format(time.RFC3339),
					FinishedAt:    finishedAt.Format(time.RFC3339),
				}
				assistantMsg.ToolCalls = append(assistantMsg.ToolCalls, tcRecord)
				emitSSE("tool_done", map[string]any{"toolCall": tcRecord})

				toolOutputForLLM := execRes.Output
				if strings.TrimSpace(toolOutputForLLM) == "" {
					toolOutputForLLM = execRes.Summary
				}
				toolResults = append(toolResults, claudeapi.ContentBlock{
					Type:      "tool_result",
					ToolUseID: tu.ID,
					Content:   toolOutputForLLM,
					IsError:   execRes.IsError,
				})
			}

			if finalStatus == "cancelled" {
				break
			}
			llmMessages = append(llmMessages, claudeapi.Message{
				Role:    "user",
				Content: toolResults,
			})
		}
	}

	// Persist final assistant message & session token/tool/CLI totals using a fresh background context
	// so even client disconnects / cancellations cleanly commit partial progress.
	saveCtx, cancelSave := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelSave()

	textBufMu.Lock()
	assistantMsg.Content = textBuf.String()
	textBufMu.Unlock()
	assistantMsg.ThinkingText = thinkingBuf.String()
	assistantMsg.Status = finalStatus
	assistantMsg.ErrorMessage = finalErrMsg
	assistantMsg.InputTokens = totalInTok
	assistantMsg.OutputTokens = totalOutTok
	_ = s.store.UpdateClaudeMessage(saveCtx, assistantMsg)
	_ = s.store.AddClaudeSessionUsage(saveCtx, sessionID, totalInTok, totalOutTok, stepToolCount, s.now().UTC())
	if newCLISessionID != "" || lastContextTokens > 0 {
		_ = s.store.UpdateClaudeSessionCLIState(saveCtx, sessionID, newCLISessionID, lastContextTokens, s.now().UTC())
	}

	updatedDetail, _ := s.store.GetClaudeSessionDetail(saveCtx, sessionID)
	var updatedSummary protocol.ClaudeSessionSummaryDTO
	if updatedDetail != nil {
		updatedSummary = updatedDetail.ClaudeSessionSummaryDTO
	} else {
		updatedSummary = detail.ClaudeSessionSummaryDTO
	}

	if finalStatus == "error" {
		emitSSE("error", map[string]any{"message": finalErrMsg})
	}
	emitSSE("done", map[string]any{
		"message": assistantMsg,
		"session": updatedSummary,
	})
}

// utf16CodeUnitLen returns the UTF-16 code unit count of s, matching
// JavaScript's String.prototype.length 1:1 (including BMP Chinese & surrogate-pair emoji).
func utf16CodeUnitLen(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func sanitizeAnthropicToolUseID(raw string, msgIdx, tcIdx int, used map[string]struct{}) string {
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	id := b.String()
	if id == "" {
		id = fmt.Sprintf("hist_tc_%d_%d", msgIdx, tcIdx)
	}
	if _, dup := used[id]; dup {
		id = fmt.Sprintf("hist_tc_%d_%d", msgIdx, tcIdx)
	}
	used[id] = struct{}{}
	return id
}

func normalizeToolInputObject(raw string) json.RawMessage {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return json.RawMessage("{}")
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
		return json.RawMessage("{}")
	}
	return json.RawMessage(trimmed)
}

func truncateHistoryToolOutput(text string, maxRunes int, isOlderTurn bool) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	if isOlderTurn {
		return fmt.Sprintf("%s\n... [更早轮次输出已压缩以节省上下文，原长 %d 字符；该轮助手回复已基于完整输出生成，请勿仅因压缩而否定该轮结论]", string(runes[:maxRunes]), len(runes))
	}
	return fmt.Sprintf("%s\n... [历史输出已截断，原长 %d 字符]", string(runes[:maxRunes]), len(runes))
}

func buildAnthropicHistory(past []protocol.ClaudeMessageDTO, currentPrompt, contextHint string) []claudeapi.Message {
	const (
		maxPastMessages             = 24
		recentLosslessMessageWindow = 8
		maxRecentHistoryOutputRunes = 24000
		maxOlderHistoryOutputRunes  = 4000
	)
	start := 0
	if len(past) > maxPastMessages {
		start = len(past) - maxPastMessages
	}
	window := past[start:]
	recentCutoff := len(window) - recentLosslessMessageWindow
	if recentCutoff < 0 {
		recentCutoff = 0
	}

	msgs := make([]claudeapi.Message, 0, len(window)+1)
	appendBlocks := func(role string, blocks ...claudeapi.ContentBlock) {
		if len(blocks) == 0 {
			return
		}
		// Anthropic Messages API requires conversations to begin with a "user" turn.
		if len(msgs) == 0 && role != "user" {
			return
		}
		if len(msgs) > 0 && msgs[len(msgs)-1].Role == role {
			msgs[len(msgs)-1].Content = append(msgs[len(msgs)-1].Content, blocks...)
			return
		}
		msgs = append(msgs, claudeapi.Message{
			Role:    role,
			Content: blocks,
		})
	}

	usedToolIDs := make(map[string]struct{})
	for msgIdx, m := range window {
		role := m.Role
		if role != "user" && role != "assistant" {
			continue
		}
		text := strings.TrimSpace(m.Content)

		if role == "user" {
			if text != "" {
				appendBlocks("user", claudeapi.ContentBlock{Type: "text", Text: text})
			}
			continue
		}

		// Assistant turn: reconstruct tool_use + matching user tool_result turns BEFORE
		// the final assistant text so multi-turn follow-ups retain full tool evidence!
		if len(m.ToolCalls) > 0 && len(msgs) > 0 {
			isOlderTurn := msgIdx < recentCutoff
			runeLimit := maxRecentHistoryOutputRunes
			if isOlderTurn {
				runeLimit = maxOlderHistoryOutputRunes
			}
			toolUseBlocks := make([]claudeapi.ContentBlock, 0, len(m.ToolCalls))
			toolResultBlocks := make([]claudeapi.ContentBlock, 0, len(m.ToolCalls))
			for tcIdx, tc := range m.ToolCalls {
				toolName := strings.TrimSpace(tc.ToolName)
				if toolName == "" {
					continue
				}
				tid := sanitizeAnthropicToolUseID(tc.ID, msgIdx, tcIdx, usedToolIDs)
				toolUseBlocks = append(toolUseBlocks, claudeapi.ContentBlock{
					Type:  "tool_use",
					ID:    tid,
					Name:  toolName,
					Input: normalizeToolInputObject(tc.ArgsJSON),
				})

				hostTag := tc.HostID
				if hostTag == "" {
					hostTag = "global"
				}
				header := fmt.Sprintf("[host=%s status=%s duration=%dms]", hostTag, tc.Status, tc.DurationMs)
				body := truncateHistoryToolOutput(tc.Output, runeLimit, isOlderTurn)
				if body == "" {
					body = tc.Summary
				}
				content := header
				if body != "" {
					content = header + "\n" + body
				}
				isErr := tc.Status == "error" || tc.Status == "blocked" || tc.Status == "rejected"
				toolResultBlocks = append(toolResultBlocks, claudeapi.ContentBlock{
					Type:      "tool_result",
					ToolUseID: tid,
					Content:   content,
					IsError:   isErr,
				})
			}
			if len(toolUseBlocks) > 0 {
				appendBlocks("assistant", toolUseBlocks...)
				appendBlocks("user", toolResultBlocks...)
			}
		}

		if text != "" {
			appendBlocks("assistant", claudeapi.ContentBlock{Type: "text", Text: text})
		}
	}

	promptText := currentPrompt
	if hint := strings.TrimSpace(contextHint); hint != "" {
		promptText = fmt.Sprintf("[上下文提示: %s]\n\n%s", hint, currentPrompt)
	}
	appendBlocks("user", claudeapi.ContentBlock{Type: "text", Text: promptText})
	return msgs
}

func (s *Server) buildClaudeSystemPrompt(ctx context.Context, cfg *ClaudeConfigRecord, sess protocol.ClaudeSessionSummaryDTO, now time.Time) string {
	var b strings.Builder
	b.WriteString(claudeKernelSystemPrompt)

	if cfg != nil && strings.TrimSpace(cfg.CustomSystemPrompt) != "" {
		b.WriteString("\n\n【用户全局自定义运维提示词】\n")
		b.WriteString(strings.TrimSpace(cfg.CustomSystemPrompt))
	}

	b.WriteString("\n\n【当前会话上下文】\n")
	b.WriteString(fmt.Sprintf("- 作用域类型: %s\n", sess.ScopeType))
	if sess.ScopeTargetID != "" {
		b.WriteString(fmt.Sprintf("- 目标对象 ID: %s\n", sess.ScopeTargetID))
	}
	if sess.ScopeLabel != "" {
		b.WriteString(fmt.Sprintf("- 目标名称: %s\n", sess.ScopeLabel))
	}
	if sess.ScopeSublabel != "" {
		b.WriteString(fmt.Sprintf("- 附加说明: %s\n", sess.ScopeSublabel))
	}
	if cfg != nil && cfg.GlobalWriteKillSwitch {
		b.WriteString("- 警告: 全局 AI 写权限急停开关当前处于开启状态，所有写操作与调试命令均会被拦截。\n")
	}

	if sess.ScopeType == "host" && sess.ScopeTargetID != "" {
		policy := s.effectiveHostPolicy(ctx, sess.ScopeTargetID)
		active, rem := s.isHostDebugShellActive(&policy, now)
		b.WriteString(fmt.Sprintf("- 当前主机 AI 授权等级: %s\n", policy.PermissionTier))
		if policy.PermissionTier == "full_access" {
			b.WriteString("- 权限说明: 该主机为全授权模式（full_access），可自动执行白名单修复且 SSH 调试通道（ssh_debug_exec）常开，但仍无条件受全局急停开关、主机断联拦截与系统安全限制约束。\n")
		} else if active {
			b.WriteString(fmt.Sprintf("- 临时 SSH 调试通道: 已开启（剩余约 %d 秒）\n", rem))
		}
		if strings.TrimSpace(policy.HostNote) != "" {
			b.WriteString(fmt.Sprintf("- 主机运维备注: %s\n", strings.TrimSpace(policy.HostNote)))
		}
	}
	return b.String()
}
