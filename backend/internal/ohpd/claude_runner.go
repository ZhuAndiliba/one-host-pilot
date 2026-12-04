package ohpd

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	HeaderClaudeRunToken     = "X-OHP-Run-Token"
	HeaderClaudeRunnerSecret = "X-OHP-Runner-Secret"

	claudeRunnerHealthTimeout = 2 * time.Second
	claudeRunnerHealthCache   = 3 * time.Second
	claudeRunnerCtrlTimeout   = 3 * time.Second
	claudeRunnerMaxLineBytes  = 8 << 20 // 8 MiB per NDJSON line
)

// claudeRunBinding connects a live ohp-claude subprocess run (authenticating to
// POST /api/v1/mcp via ephemeral X-OHP-Run-Token) back to the active SSE chat
// stream so tool cards, PiP terminal streaming, and Diff approvals work 1:1.
type claudeRunBinding struct {
	runID            string
	sessionID        string
	assistantMsgID   string
	interactive      bool
	emitSSE          func(event string, payload any)
	textOffsetFn     func() int
	thinkingOffsetFn func() int

	mu        sync.Mutex
	toolCalls []protocol.ClaudeToolCallRecord
}

func (b *claudeRunBinding) currentTextOffset() int {
	if b == nil || b.textOffsetFn == nil {
		return 0
	}
	return b.textOffsetFn()
}

func (b *claudeRunBinding) currentThinkingOffset() int {
	if b == nil || b.thinkingOffsetFn == nil {
		return 0
	}
	return b.thinkingOffsetFn()
}

func (b *claudeRunBinding) emit(event string, payload any) {
	if b == nil || b.emitSSE == nil {
		return
	}
	b.emitSSE(event, payload)
}

func (b *claudeRunBinding) appendToolCall(tc protocol.ClaudeToolCallRecord) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.toolCalls = append(b.toolCalls, tc)
	b.mu.Unlock()
}

func (b *claudeRunBinding) snapshotToolCalls() []protocol.ClaudeToolCallRecord {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.toolCalls) == 0 {
		return []protocol.ClaudeToolCallRecord{}
	}
	out := make([]protocol.ClaudeToolCallRecord, len(b.toolCalls))
	copy(out, b.toolCalls)
	return out
}

func generateClaudeRunToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate claude run token: %w", err)
	}
	return "ohprun_" + hex.EncodeToString(raw[:]), nil
}

func (s *Server) registerClaudeRunBinding(token string, binding *claudeRunBinding) {
	if token == "" || binding == nil {
		return
	}
	s.claudeRunMu.Lock()
	if s.claudeRunBindings == nil {
		s.claudeRunBindings = make(map[string]*claudeRunBinding)
	}
	s.claudeRunBindings[token] = binding
	s.claudeRunMu.Unlock()
}

func (s *Server) lookupClaudeRunBinding(token string) *claudeRunBinding {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	s.claudeRunMu.Lock()
	b := s.claudeRunBindings[token]
	s.claudeRunMu.Unlock()
	return b
}

func (s *Server) unregisterClaudeRunBinding(token string) {
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	s.claudeRunMu.Lock()
	delete(s.claudeRunBindings, token)
	s.claudeRunMu.Unlock()
}

type claudeRunnerRunRequest struct {
	RunID              string `json:"runId"`
	Prompt             string `json:"prompt"`
	CLISessionID       string `json:"cliSessionId,omitempty"`
	Model              string `json:"model"`
	ThinkingEffort     string `json:"thinkingEffort"`
	APIFormat          string `json:"apiFormat,omitempty"`
	BaseURL            string `json:"baseUrl"`
	APIKey             string `json:"apiKey"`
	AuthHeaderMode     string `json:"authHeaderMode"`
	AppendSystemPrompt string `json:"appendSystemPrompt,omitempty"`
	MaxTurns           int    `json:"maxTurns,omitempty"`
	MCPURL             string `json:"mcpUrl"`
	MCPRunToken        string `json:"mcpRunToken"`
}

type claudeCompactMetadata struct {
	Trigger       string `json:"trigger"`
	PreTokens     int64  `json:"preTokens"`
	PostTokens    int64  `json:"postTokens"`
	DroppedTokens int64  `json:"droppedTokens"`
	DurationMs    int64  `json:"durationMs"`
}

type claudeRunnerStreamCallbacks struct {
	OnInit          func(cliSessionID string)
	OnThinkingDelta func(delta string)
	OnTextDelta     func(delta string)
	OnCompact       func(meta claudeCompactMetadata)
}

type claudeRunnerStreamResult struct {
	CLISessionID      string
	ResultText        string
	InputTokens       int64
	OutputTokens      int64
	LastContextTokens int64
	IsError           bool
	ErrorMessage      string
	LastCompact       *claudeCompactMetadata
}

func (s *Server) claudeRunnerBaseURL() string {
	return strings.TrimRight(strings.TrimSpace(s.cfg.ClaudeRunnerURL), "/")
}

func (s *Server) internalMCPURL() string {
	if u := strings.TrimSpace(s.cfg.InternalMCPURL); u != "" {
		return u
	}
	return DefaultInternalMCPURL
}

func (s *Server) checkClaudeRunnerHealth(ctx context.Context) (online bool, cliVersion string) {
	baseURL := s.claudeRunnerBaseURL()
	if baseURL == "" {
		return false, ""
	}

	now := time.Now()
	s.claudeRunnerHealthMu.Lock()
	if s.claudeRunnerHealthURL == baseURL && !s.claudeRunnerHealthAt.IsZero() && now.Sub(s.claudeRunnerHealthAt) < claudeRunnerHealthCache {
		o, v := s.claudeRunnerOnline, s.claudeRunnerVersion
		s.claudeRunnerHealthMu.Unlock()
		return o, v
	}
	s.claudeRunnerHealthMu.Unlock()

	hctx, cancel := context.WithTimeout(ctx, claudeRunnerHealthTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(hctx, http.MethodGet, baseURL+"/health", nil)
	if err != nil {
		return false, ""
	}
	client := &http.Client{Timeout: claudeRunnerHealthTimeout}
	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var parsed struct {
				OK         bool   `json:"ok"`
				CLIVersion string `json:"cliVersion"`
			}
			if decErr := json.NewDecoder(io.LimitReader(resp.Body, 16*1024)).Decode(&parsed); decErr == nil && parsed.OK {
				online = true
				cliVersion = strings.TrimSpace(parsed.CLIVersion)
			}
		}
	}

	s.claudeRunnerHealthMu.Lock()
	s.claudeRunnerHealthURL = baseURL
	s.claudeRunnerHealthAt = time.Now()
	s.claudeRunnerOnline = online
	s.claudeRunnerVersion = cliVersion
	s.claudeRunnerHealthMu.Unlock()
	return online, cliVersion
}

func (s *Server) cancelClaudeRunnerRun(runID string) {
	baseURL := s.claudeRunnerBaseURL()
	runID = strings.TrimSpace(runID)
	if baseURL == "" || runID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), claudeRunnerCtrlTimeout)
	defer cancel()
	endpoint := fmt.Sprintf("%s/v1/runs/%s/cancel", baseURL, url.PathEscape(runID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return
	}
	if sec := strings.TrimSpace(s.cfg.ClaudeRunnerSecret); sec != "" {
		req.Header.Set(HeaderClaudeRunnerSecret, sec)
	}
	client := &http.Client{Timeout: claudeRunnerCtrlTimeout}
	resp, err := client.Do(req)
	if err == nil && resp != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}
}

func (s *Server) deleteClaudeRunnerSession(cliSessionID string) {
	baseURL := s.claudeRunnerBaseURL()
	cliSessionID = strings.TrimSpace(cliSessionID)
	if baseURL == "" || cliSessionID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), claudeRunnerCtrlTimeout)
	defer cancel()
	endpoint := fmt.Sprintf("%s/v1/sessions/%s", baseURL, url.PathEscape(cliSessionID))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return
	}
	if sec := strings.TrimSpace(s.cfg.ClaudeRunnerSecret); sec != "" {
		req.Header.Set(HeaderClaudeRunnerSecret, sec)
	}
	client := &http.Client{Timeout: claudeRunnerCtrlTimeout}
	resp, err := client.Do(req)
	if err == nil && resp != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}
}

// streamClaudeRunnerRun invokes POST /v1/runs on the isolated ohp-claude container
// and consumes its application/x-ndjson Claude Code stream-json event stream.
func (s *Server) streamClaudeRunnerRun(
	ctx context.Context,
	runReq claudeRunnerRunRequest,
	cb claudeRunnerStreamCallbacks,
) (claudeRunnerStreamResult, error) {
	baseURL := s.claudeRunnerBaseURL()
	if baseURL == "" {
		return claudeRunnerStreamResult{}, errors.New("未配置 OHP_CLAUDE_RUNNER_URL，无法连接 Claude Code 容器")
	}

	bodyBytes, err := json.Marshal(runReq)
	if err != nil {
		return claudeRunnerStreamResult{}, fmt.Errorf("marshal runner request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/runs", bytes.NewReader(bodyBytes))
	if err != nil {
		return claudeRunnerStreamResult{}, fmt.Errorf("create runner request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/x-ndjson")
	if sec := strings.TrimSpace(s.cfg.ClaudeRunnerSecret); sec != "" {
		httpReq.Header.Set(HeaderClaudeRunnerSecret, sec)
	}

	// No client-level timeout: long thinking turns & human Diff approvals are governed by ctx.
	client := &http.Client{}
	resp, err := client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return claudeRunnerStreamResult{}, ctx.Err()
		}
		return claudeRunnerStreamResult{}, fmt.Errorf("连接 Claude Code 容器失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		msg := strings.TrimSpace(string(rawErr))
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return claudeRunnerStreamResult{}, fmt.Errorf("Claude Code 容器返回 HTTP %d: %s", resp.StatusCode, truncateString(msg, 300))
	}

	type runnerUsage struct {
		InputTokens              int64 `json:"input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
	}
	totalInput := func(u runnerUsage) int64 {
		return u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
	}

	var result claudeRunnerStreamResult
	reader := bufio.NewReaderSize(resp.Body, 64*1024)

	for {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		line, eof, readErr := readNDJSONLine(reader, claudeRunnerMaxLineBytes)
		if readErr != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			return result, fmt.Errorf("读取 Claude Code 输出流失败: %w", readErr)
		}
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			var env struct {
				Type            string          `json:"type"`
				Subtype         string          `json:"subtype"`
				SessionID       string          `json:"session_id"`
				Message         json.RawMessage `json:"message"`
				Event           json.RawMessage `json:"event"`
				CompactMetadata *struct {
					Trigger                 string `json:"trigger"`
					PreTokens               int64  `json:"pre_tokens"`
					PostTokens              int64  `json:"post_tokens"`
					CumulativeDroppedTokens int64  `json:"cumulative_dropped_tokens"`
					DurationMs              int64  `json:"duration_ms"`
				} `json:"compact_metadata"`
				Result  string      `json:"result"`
				IsError bool        `json:"is_error"`
				Usage   runnerUsage `json:"usage"`
			}
			if json.Unmarshal([]byte(trimmed), &env) == nil {
				if sid := strings.TrimSpace(env.SessionID); sid != "" {
					if result.CLISessionID == "" {
						result.CLISessionID = sid
						if cb.OnInit != nil {
							cb.OnInit(sid)
						}
					} else {
						result.CLISessionID = sid
					}
				}

				switch env.Type {
				case "system":
					if env.Subtype == "compact_boundary" && env.CompactMetadata != nil {
						cm := env.CompactMetadata
						dropped := cm.CumulativeDroppedTokens
						if dropped == 0 && cm.PreTokens > cm.PostTokens {
							dropped = cm.PreTokens - cm.PostTokens
						}
						trigger := strings.TrimSpace(cm.Trigger)
						if trigger == "" {
							trigger = "auto"
						}
						meta := claudeCompactMetadata{
							Trigger:       trigger,
							PreTokens:     cm.PreTokens,
							PostTokens:    cm.PostTokens,
							DroppedTokens: dropped,
							DurationMs:    cm.DurationMs,
						}
						result.LastCompact = &meta
						if meta.PostTokens > 0 {
							result.LastContextTokens = meta.PostTokens
						}
						if cb.OnCompact != nil {
							cb.OnCompact(meta)
						}
					}

				case "stream_event":
					var se struct {
						Type    string `json:"type"`
						Message struct {
							Usage runnerUsage `json:"usage"`
						} `json:"message"`
						ContentBlock struct {
							Type     string `json:"type"`
							Thinking string `json:"thinking"`
							Text     string `json:"text"`
						} `json:"content_block"`
						Delta struct {
							Type     string `json:"type"`
							Thinking string `json:"thinking"`
							Text     string `json:"text"`
						} `json:"delta"`
					}
					if len(env.Event) > 0 && json.Unmarshal(env.Event, &se) == nil {
						switch se.Type {
						case "message_start":
							if turnCtx := totalInput(se.Message.Usage); turnCtx > 0 {
								result.LastContextTokens = turnCtx
							}
						case "content_block_start":
							if se.ContentBlock.Type == "thinking" && se.ContentBlock.Thinking != "" && cb.OnThinkingDelta != nil {
								cb.OnThinkingDelta(se.ContentBlock.Thinking)
							} else if se.ContentBlock.Type == "text" && se.ContentBlock.Text != "" && cb.OnTextDelta != nil {
								cb.OnTextDelta(se.ContentBlock.Text)
							}
						case "content_block_delta":
							switch se.Delta.Type {
							case "thinking_delta":
								if se.Delta.Thinking != "" && cb.OnThinkingDelta != nil {
									cb.OnThinkingDelta(se.Delta.Thinking)
								}
							case "text_delta":
								if se.Delta.Text != "" && cb.OnTextDelta != nil {
									cb.OnTextDelta(se.Delta.Text)
								}
							}
						}
					}

				case "assistant":
					var am struct {
						Usage runnerUsage `json:"usage"`
					}
					if len(env.Message) > 0 && json.Unmarshal(env.Message, &am) == nil {
						if turnCtx := totalInput(am.Usage); turnCtx > 0 {
							result.LastContextTokens = turnCtx
						}
					}

				case "result":
					result.ResultText = env.Result
					inTok := totalInput(env.Usage)
					if inTok > 0 {
						result.InputTokens = inTok
						if result.LastContextTokens == 0 {
							result.LastContextTokens = inTok
						}
					}
					if env.Usage.OutputTokens > 0 {
						result.OutputTokens = env.Usage.OutputTokens
					}
					if env.IsError {
						result.IsError = true
						result.ErrorMessage = strings.TrimSpace(env.Result)
						if result.ErrorMessage == "" {
							result.ErrorMessage = "Claude Code 执行失败"
						}
					}

				case "runner_error":
					var re struct {
						Message string `json:"message"`
					}
					_ = json.Unmarshal([]byte(trimmed), &re)
					result.IsError = true
					result.ErrorMessage = strings.TrimSpace(re.Message)
					if result.ErrorMessage == "" {
						result.ErrorMessage = "Claude Code 进程异常退出"
					}
				}
			}
		}

		if eof {
			break
		}
	}

	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	return result, nil
}

func readNDJSONLine(r *bufio.Reader, maxBytes int) (string, bool, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(frag) > 0 {
			if len(buf)+len(frag) > maxBytes {
				return "", false, fmt.Errorf("NDJSON line exceeded %d bytes", maxBytes)
			}
			if buf == nil && err == nil {
				return strings.TrimRight(string(frag), "\r\n"), false, nil
			}
			buf = append(buf, frag...)
		}
		if err == nil {
			return strings.TrimRight(string(buf), "\r\n"), false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(buf) > 0 {
				return strings.TrimRight(string(buf), "\r\n"), true, nil
			}
			return "", true, nil
		}
		return "", false, err
	}
}
