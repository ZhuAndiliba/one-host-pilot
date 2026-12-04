package claudeapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const defaultOpenAITestModel = "gpt-4o-mini"

// NormalizeOpenAIChatURL validates and normalizes a base URL into the full
// OpenAI-compatible Chat Completions endpoint ending in "/chat/completions".
//
// Rules:
//   - Empty input -> "https://api.openai.com/v1/chat/completions".
//   - Must use http:// or https:// with a non-empty host.
//   - Trims trailing '/' and strips trailing "/v1/messages" if switched from Anthropic.
//   - already ends with "/chat/completions" -> kept as-is
//   - ends with "/v1" -> appends "/chat/completions" (never duplicates "/v1/v1")
//   - otherwise -> appends "/v1/chat/completions"
func NormalizeOpenAIChatURL(baseURL string) (string, error) {
	raw := strings.TrimSpace(baseURL)
	if raw == "" {
		return DefaultOpenAIBaseURL + "/chat/completions", nil
	}

	u, err := parseValidatedBaseURL(raw)
	if err != nil {
		return "", err
	}

	p := strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(p, "/v1/messages") {
		p = strings.TrimSuffix(p, "/messages")
	}
	switch {
	case strings.HasSuffix(p, "/chat/completions"):
		u.Path = p
	case strings.HasSuffix(p, "/v1"):
		u.Path = p + "/chat/completions"
	default:
		u.Path = p + "/v1/chat/completions"
	}

	return u.String(), nil
}

// --- OpenAI Wire Request Types ---

type openAIStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIFunctionCall `json:"function"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    *string          `json:"content"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openAIToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

type openAITool struct {
	Type     string             `json:"type"`
	Function openAIToolFunction `json:"function"`
}

type openAIChatRequest struct {
	Model           string               `json:"model"`
	Messages        []openAIMessage      `json:"messages"`
	Tools           []openAITool         `json:"tools,omitempty"`
	MaxTokens       int                  `json:"max_tokens,omitempty"`
	ReasoningEffort string               `json:"reasoning_effort,omitempty"`
	Stream          bool                 `json:"stream"`
	StreamOptions   *openAIStreamOptions `json:"stream_options,omitempty"`
}

func mapOpenAIReasoningEffort(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case ThinkingLow:
		return "low"
	case ThinkingMedium:
		return "medium"
	case ThinkingHigh, ThinkingMax, "xhigh":
		return "high"
	default:
		return ""
	}
}

type openAIReasoningDetail struct {
	Text    string `json:"text"`
	Summary string `json:"summary"`
	Content string `json:"content"`
}

func extractOpenAIReasoning(reasoningContent, reasoning, thinking string, details []openAIReasoningDetail) string {
	if reasoningContent != "" {
		return reasoningContent
	}
	if reasoning != "" {
		return reasoning
	}
	if thinking != "" {
		return thinking
	}
	if len(details) > 0 {
		var sb strings.Builder
		for _, d := range details {
			switch {
			case d.Text != "":
				sb.WriteString(d.Text)
			case d.Summary != "":
				sb.WriteString(d.Summary)
			case d.Content != "":
				sb.WriteString(d.Content)
			}
		}
		return sb.String()
	}
	return ""
}

type thinkTagSplitter struct {
	inThink    bool
	pending    string
	onThinking func(string)
	onText     func(string)
}

func (s *thinkTagSplitter) trailingPrefixLen(str, tag string) int {
	maxLen := len(tag) - 1
	if len(str) < maxLen {
		maxLen = len(str)
	}
	for l := maxLen; l > 0; l-- {
		if strings.EqualFold(str[len(str)-l:], tag[:l]) {
			return l
		}
	}
	return 0
}

func (s *thinkTagSplitter) Push(chunk string) {
	if chunk == "" {
		return
	}
	const openTag = "<think>"
	const closeTag = "</think>"
	s.pending += chunk
	for len(s.pending) > 0 {
		lower := strings.ToLower(s.pending)
		if !s.inThink {
			if idx := strings.Index(lower, openTag); idx >= 0 {
				if idx > 0 && s.onText != nil {
					s.onText(s.pending[:idx])
				}
				s.pending = s.pending[idx+len(openTag):]
				s.inThink = true
				continue
			}
			keep := s.trailingPrefixLen(s.pending, openTag)
			emitLen := len(s.pending) - keep
			if emitLen > 0 {
				if s.onText != nil {
					s.onText(s.pending[:emitLen])
				}
				s.pending = s.pending[emitLen:]
			}
			return
		}
		if idx := strings.Index(lower, closeTag); idx >= 0 {
			if idx > 0 && s.onThinking != nil {
				s.onThinking(s.pending[:idx])
			}
			s.pending = s.pending[idx+len(closeTag):]
			s.inThink = false
			continue
		}
		keep := s.trailingPrefixLen(s.pending, closeTag)
		emitLen := len(s.pending) - keep
		if emitLen > 0 {
			if s.onThinking != nil {
				s.onThinking(s.pending[:emitLen])
			}
			s.pending = s.pending[emitLen:]
		}
		return
	}
}

func (s *thinkTagSplitter) Flush() {
	if s.pending == "" {
		return
	}
	if s.inThink {
		if s.onThinking != nil {
			s.onThinking(s.pending)
		}
	} else if s.onText != nil {
		s.onText(s.pending)
	}
	s.pending = ""
}

func strPtr(s string) *string {
	return &s
}

func buildOpenAIMessages(system string, messages []Message) []openAIMessage {
	out := make([]openAIMessage, 0, len(messages)+2)

	if strings.TrimSpace(system) != "" {
		out = append(out, openAIMessage{
			Role:    "system",
			Content: strPtr(system),
		})
	}

	for _, m := range messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		switch role {
		case "user":
			var toolMsgs []openAIMessage
			var textParts []string
			for _, blk := range m.Content {
				switch blk.Type {
				case "tool_result":
					content := blk.Content
					if content == "" && blk.IsError {
						content = "Tool execution error"
					}
					toolMsgs = append(toolMsgs, openAIMessage{
						Role:       "tool",
						ToolCallID: blk.ToolUseID,
						Content:    strPtr(content),
					})
				case "text":
					if blk.Text != "" {
						textParts = append(textParts, blk.Text)
					}
				}
			}
			// OpenAI requires role:"tool" messages immediately after assistant tool_calls.
			out = append(out, toolMsgs...)
			if len(textParts) > 0 {
				out = append(out, openAIMessage{
					Role:    "user",
					Content: strPtr(strings.Join(textParts, "\n")),
				})
			} else if len(toolMsgs) == 0 {
				out = append(out, openAIMessage{
					Role:    "user",
					Content: strPtr(""),
				})
			}

		case "assistant":
			var textParts []string
			var toolCalls []openAIToolCall
			for _, blk := range m.Content {
				switch blk.Type {
				case "text":
					if blk.Text != "" {
						textParts = append(textParts, blk.Text)
					}
				case "tool_use":
					rawIn := bytes.TrimSpace(blk.Input)
					if len(rawIn) == 0 || bytes.Equal(rawIn, []byte("null")) {
						rawIn = []byte("{}")
					}
					toolCalls = append(toolCalls, openAIToolCall{
						ID:   blk.ID,
						Type: "function",
						Function: openAIFunctionCall{
							Name:      blk.Name,
							Arguments: string(rawIn),
						},
					})
					// "thinking" / signature blocks are intentionally dropped for OpenAI compatibility.
				}
			}
			joined := strings.Join(textParts, "")
			if len(toolCalls) > 0 {
				var contentPtr *string
				if joined != "" {
					contentPtr = strPtr(joined)
				}
				out = append(out, openAIMessage{
					Role:      "assistant",
					Content:   contentPtr,
					ToolCalls: toolCalls,
				})
			} else if joined != "" {
				out = append(out, openAIMessage{
					Role:    "assistant",
					Content: strPtr(joined),
				})
			}

		default:
			var textParts []string
			for _, blk := range m.Content {
				if blk.Type == "text" && blk.Text != "" {
					textParts = append(textParts, blk.Text)
				}
			}
			out = append(out, openAIMessage{
				Role:    m.Role,
				Content: strPtr(strings.Join(textParts, "\n")),
			})
		}
	}

	return out
}

func buildOpenAITools(tools []ToolDef) []openAITool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]openAITool, 0, len(tools))
	for _, t := range tools {
		out = append(out, openAITool{
			Type: "function",
			Function: openAIToolFunction{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  sanitizeOpenAISchema(t.InputSchema),
			},
		})
	}
	return out
}

func sanitizeOpenAISchema(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	delete(obj, "$schema")
	if _, ok := obj["type"]; !ok {
		obj["type"] = "object"
	}
	if obj["type"] == "object" {
		if _, ok := obj["properties"]; !ok || obj["properties"] == nil {
			obj["properties"] = map[string]any{}
		}
	}
	cleaned, err := json.Marshal(obj)
	if err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return json.RawMessage(cleaned)
}

// --- OpenAI Streaming & Connection Testing ---

func (c *Client) streamOpenAIMessage(ctx context.Context, req StreamRequest, cb StreamCallbacks) (StreamResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		return StreamResult{}, fmt.Errorf("%w: model is required", ErrInvalidConfig)
	}
	if len(req.Messages) == 0 {
		return StreamResult{}, fmt.Errorf("%w: messages must not be empty", ErrInvalidConfig)
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
	}

	chatURL := c.chatURL
	if chatURL == "" {
		var err error
		chatURL, err = NormalizeOpenAIChatURL(c.baseURL)
		if err != nil {
			return StreamResult{}, err
		}
	}

	wireReq := openAIChatRequest{
		Model:           model,
		Messages:        buildOpenAIMessages(req.System, req.Messages),
		Tools:           buildOpenAITools(req.Tools),
		MaxTokens:       maxTokens,
		ReasoningEffort: mapOpenAIReasoningEffort(req.ThinkingEffort),
		Stream:          true,
		StreamOptions:   &openAIStreamOptions{IncludeUsage: true},
	}

	reqCtx := ctx
	var cancel context.CancelFunc
	if c.timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	doRequest := func(body openAIChatRequest) (*http.Response, error) {
		payload, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("claudeapi: marshal openai request: %w", err)
		}
		httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, chatURL, bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("claudeapi: create request: %s", redactSecret(err.Error(), c.apiKey))
		}
		c.applyAuthHeaders(httpReq, "text/event-stream", true)
		resp, err := c.httpClient.Do(httpReq)
		if err != nil {
			if reqCtx.Err() != nil {
				return nil, reqCtx.Err()
			}
			return nil, fmt.Errorf("claudeapi: request failed: %s", redactSecret(err.Error(), c.apiKey))
		}
		return resp, nil
	}

	resp, err := doRequest(wireReq)
	if err != nil {
		return StreamResult{}, err
	}

	// Automatically retry without optional stream_options / reasoning_effort if upstream rejects them with HTTP 400.
	for retry := 0; retry < 2 && resp.StatusCode == http.StatusBadRequest; retry++ {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		resp.Body.Close()

		lowerErr := strings.ToLower(string(errBody))
		changed := false
		if wireReq.StreamOptions != nil && strings.Contains(lowerErr, "stream_options") {
			wireReq.StreamOptions = nil
			changed = true
		}
		if wireReq.ReasoningEffort != "" && (strings.Contains(lowerErr, "reasoning_effort") ||
			strings.Contains(lowerErr, "unknown") ||
			strings.Contains(lowerErr, "unsupported") ||
			strings.Contains(lowerErr, "unrecognized") ||
			strings.Contains(lowerErr, "extra_forbidden")) {
			wireReq.ReasoningEffort = ""
			changed = true
		}
		if !changed || reqCtx.Err() != nil {
			return StreamResult{}, parseAPIError(http.StatusBadRequest, errBody, c.apiKey)
		}
		resp, err = doRequest(wireReq)
		if err != nil {
			return StreamResult{}, err
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return StreamResult{}, parseAPIError(resp.StatusCode, body, c.apiKey)
	}

	// Support relays that ignore stream=true or wrap errors in HTTP 200 JSON.
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") && !strings.Contains(ct, "text/event-stream") {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxJSONRespBytes))
		if readErr != nil {
			if reqCtx.Err() != nil {
				return StreamResult{}, reqCtx.Err()
			}
			return StreamResult{}, fmt.Errorf("claudeapi: read response: %s", redactSecret(readErr.Error(), c.apiKey))
		}
		return c.parseOpenAINonStreamingFallback(resp.StatusCode, body, cb)
	}

	return c.consumeOpenAISSEStream(reqCtx, resp.StatusCode, resp.Body, cb)
}

type openAIUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
}

type openAIDeltaToolCall struct {
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAIStreamChunk struct {
	Model   string `json:"model"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role             string                  `json:"role"`
			Content          string                  `json:"content"`
			ReasoningContent string                  `json:"reasoning_content"`
			Reasoning        string                  `json:"reasoning"`
			Thinking         string                  `json:"thinking"`
			ReasoningDetails []openAIReasoningDetail `json:"reasoning_details"`
			ToolCalls        []openAIDeltaToolCall   `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsage `json:"usage"`
}

type openAIToolBuilder struct {
	index   int
	id      string
	name    string
	argsBuf strings.Builder
	started bool
}

func mapOpenAIFinishReason(finishReason string, hasToolCalls bool) string {
	if hasToolCalls {
		return "tool_use"
	}
	switch strings.ToLower(strings.TrimSpace(finishReason)) {
	case "tool_calls", "function_call":
		return "tool_use"
	case "length":
		return "max_tokens"
	default:
		return "end_turn"
	}
}

func (c *Client) consumeOpenAISSEStream(ctx context.Context, statusCode int, r io.Reader, cb StreamCallbacks) (StreamResult, error) {
	reader := bufio.NewReaderSize(r, 64*1024)

	var (
		result       StreamResult
		thinkingBuf  strings.Builder
		textBuf      strings.Builder
		toolBuilders = make(map[int]*openAIToolBuilder)
		nextToolIdx  int
		lastToolIdx  = -1
		finishReason string
		sawAnyChunk  bool
		sawDone      bool
		dataLines    []string
	)

	emitThinking := func(chunk string) {
		if chunk == "" {
			return
		}
		thinkingBuf.WriteString(chunk)
		if cb.OnThinkingDelta != nil {
			cb.OnThinkingDelta(chunk)
		}
	}
	emitText := func(chunk string) {
		if chunk == "" {
			return
		}
		textBuf.WriteString(chunk)
		if cb.OnTextDelta != nil {
			cb.OnTextDelta(chunk)
		}
	}
	splitter := &thinkTagSplitter{onThinking: emitThinking, onText: emitText}

	dispatchFrame := func() (bool, error) {
		if len(dataLines) == 0 {
			return false, nil
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = dataLines[:0]

		if payload == "" {
			return false, nil
		}
		if payload == "[DONE]" {
			sawDone = true
			return true, nil
		}

		if apiErr := detectEmbeddedError(statusCode, []byte(payload), c.apiKey); apiErr != nil {
			return false, apiErr
		}

		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return false, fmt.Errorf("claudeapi: invalid OpenAI SSE JSON payload: %s", truncateText(redactSecret(err.Error(), c.apiKey), maxErrorMessageRunes))
		}
		sawAnyChunk = true

		if chunk.Model != "" {
			result.Model = chunk.Model
		}
		if chunk.Usage != nil {
			inTok := chunk.Usage.PromptTokens
			if inTok == 0 {
				inTok = chunk.Usage.InputTokens
			}
			outTok := chunk.Usage.CompletionTokens
			if outTok == 0 {
				outTok = chunk.Usage.OutputTokens
			}
			if inTok > 0 {
				result.InputTokens = inTok
			}
			if outTok > 0 {
				result.OutputTokens = outTok
			}
		}

		if len(chunk.Choices) > 0 {
			ch := chunk.Choices[0]

			reasoning := extractOpenAIReasoning(
				ch.Delta.ReasoningContent,
				ch.Delta.Reasoning,
				ch.Delta.Thinking,
				ch.Delta.ReasoningDetails,
			)
			if reasoning != "" {
				emitThinking(reasoning)
			}

			if ch.Delta.Content != "" {
				splitter.Push(ch.Delta.Content)
			}

			for _, tc := range ch.Delta.ToolCalls {
				var idx int
				if tc.Index != nil {
					idx = *tc.Index
					if idx >= nextToolIdx {
						nextToolIdx = idx + 1
					}
				} else if tc.ID != "" || lastToolIdx < 0 {
					idx = nextToolIdx
					nextToolIdx++
				} else {
					idx = lastToolIdx
				}
				lastToolIdx = idx

				tb := toolBuilders[idx]
				if tb == nil {
					tb = &openAIToolBuilder{index: idx}
					toolBuilders[idx] = tb
				}
				if tc.ID != "" {
					tb.id = tc.ID
				}
				if tc.Function.Name != "" {
					if tb.name == "" {
						tb.name = tc.Function.Name
					} else if !tb.started {
						tb.name += tc.Function.Name
					}
				}
				if tc.Function.Arguments != "" {
					tb.argsBuf.WriteString(tc.Function.Arguments)
				}
				if !tb.started && tb.name != "" {
					if tb.id == "" {
						tb.id = fmt.Sprintf("call_%d", idx)
					}
					tb.started = true
					if cb.OnToolUseStart != nil {
						cb.OnToolUseStart(tb.id, tb.name)
					}
				}
			}

			if ch.FinishReason != "" {
				finishReason = ch.FinishReason
			}
		}

		return false, nil
	}

	for {
		if ctx.Err() != nil {
			return StreamResult{}, ctx.Err()
		}

		line, eof, err := readSSELine(reader, maxSSELineBytes)
		if err != nil {
			if ctx.Err() != nil {
				return StreamResult{}, ctx.Err()
			}
			return StreamResult{}, fmt.Errorf("claudeapi: read openai stream: %s", redactSecret(err.Error(), c.apiKey))
		}

		if eof {
			if _, derr := dispatchFrame(); derr != nil {
				return StreamResult{}, derr
			}
			break
		}

		if line == "" {
			stop, derr := dispatchFrame()
			if derr != nil {
				return StreamResult{}, derr
			}
			if stop {
				break
			}
			continue
		}

		if strings.HasPrefix(line, ":") {
			continue
		}

		field, value, hasColon := strings.Cut(line, ":")
		if !hasColon {
			continue
		}
		if strings.HasPrefix(value, " ") {
			value = value[1:]
		}
		if field == "data" {
			dataLines = append(dataLines, value)
		}
	}

	if ctx.Err() != nil {
		return StreamResult{}, ctx.Err()
	}
	splitter.Flush()
	if !sawAnyChunk && !sawDone {
		return StreamResult{}, fmt.Errorf("%w: empty SSE stream from upstream", ErrAPI)
	}

	result.Content = make([]ContentBlock, 0, 2+len(toolBuilders))
	if thinkingBuf.Len() > 0 {
		result.Content = append(result.Content, ContentBlock{
			Type:     "thinking",
			Thinking: thinkingBuf.String(),
		})
	}
	if textBuf.Len() > 0 {
		result.Content = append(result.Content, ContentBlock{
			Type: "text",
			Text: textBuf.String(),
		})
	}

	if len(toolBuilders) > 0 {
		indices := make([]int, 0, len(toolBuilders))
		for idx := range toolBuilders {
			indices = append(indices, idx)
		}
		sort.Ints(indices)

		for _, idx := range indices {
			tb := toolBuilders[idx]
			if tb.id == "" {
				tb.id = fmt.Sprintf("call_%d", idx)
			}
			if !tb.started && tb.name != "" && cb.OnToolUseStart != nil {
				tb.started = true
				cb.OnToolUseStart(tb.id, tb.name)
			}
			rawArgs := strings.TrimSpace(tb.argsBuf.String())
			var input json.RawMessage
			if rawArgs == "" {
				input = json.RawMessage("{}")
			} else {
				if !json.Valid([]byte(rawArgs)) {
					return StreamResult{}, fmt.Errorf("claudeapi: invalid tool_use JSON arguments for %q", tb.name)
				}
				input = json.RawMessage(rawArgs)
			}
			result.Content = append(result.Content, ContentBlock{
				Type:  "tool_use",
				ID:    tb.id,
				Name:  tb.name,
				Input: input,
			})
		}
	}

	result.StopReason = mapOpenAIFinishReason(finishReason, len(toolBuilders) > 0)
	return result, nil
}

func (c *Client) parseOpenAINonStreamingFallback(statusCode int, body []byte, cb StreamCallbacks) (StreamResult, error) {
	if apiErr := detectEmbeddedError(statusCode, body, c.apiKey); apiErr != nil {
		return StreamResult{}, apiErr
	}

	var parsed struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content          string                  `json:"content"`
				ReasoningContent string                  `json:"reasoning_content"`
				Reasoning        string                  `json:"reasoning"`
				Thinking         string                  `json:"thinking"`
				ReasoningDetails []openAIReasoningDetail `json:"reasoning_details"`
				ToolCalls        []openAIToolCall        `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *openAIUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return StreamResult{}, fmt.Errorf("claudeapi: invalid OpenAI JSON response: %s", truncateText(redactSecret(err.Error(), c.apiKey), maxErrorMessageRunes))
	}

	res := StreamResult{
		Model:   parsed.Model,
		Content: make([]ContentBlock, 0, 2),
	}
	if parsed.Usage != nil {
		res.InputTokens = parsed.Usage.PromptTokens
		if res.InputTokens == 0 {
			res.InputTokens = parsed.Usage.InputTokens
		}
		res.OutputTokens = parsed.Usage.CompletionTokens
		if res.OutputTokens == 0 {
			res.OutputTokens = parsed.Usage.OutputTokens
		}
	}

	var finishReason string
	hasTools := false
	if len(parsed.Choices) > 0 {
		ch := parsed.Choices[0]
		finishReason = ch.FinishReason

		var thinkOut, textOut strings.Builder
		if r := extractOpenAIReasoning(
			ch.Message.ReasoningContent,
			ch.Message.Reasoning,
			ch.Message.Thinking,
			ch.Message.ReasoningDetails,
		); r != "" {
			thinkOut.WriteString(r)
		}
		if ch.Message.Content != "" {
			sp := &thinkTagSplitter{
				onThinking: func(s string) { thinkOut.WriteString(s) },
				onText:     func(s string) { textOut.WriteString(s) },
			}
			sp.Push(ch.Message.Content)
			sp.Flush()
		}
		if thinkStr := thinkOut.String(); thinkStr != "" {
			if cb.OnThinkingDelta != nil {
				cb.OnThinkingDelta(thinkStr)
			}
			res.Content = append(res.Content, ContentBlock{
				Type:     "thinking",
				Thinking: thinkStr,
			})
		}
		if textStr := textOut.String(); textStr != "" {
			if cb.OnTextDelta != nil {
				cb.OnTextDelta(textStr)
			}
			res.Content = append(res.Content, ContentBlock{
				Type: "text",
				Text: textStr,
			})
		}
		for i, tc := range ch.Message.ToolCalls {
			hasTools = true
			id := tc.ID
			if id == "" {
				id = fmt.Sprintf("call_%d", i)
			}
			rawArgs := strings.TrimSpace(tc.Function.Arguments)
			var input json.RawMessage
			if rawArgs == "" {
				input = json.RawMessage("{}")
			} else {
				if !json.Valid([]byte(rawArgs)) {
					return StreamResult{}, fmt.Errorf("claudeapi: invalid tool_use JSON arguments for %q", tc.Function.Name)
				}
				input = json.RawMessage(rawArgs)
			}
			if cb.OnToolUseStart != nil {
				cb.OnToolUseStart(id, tc.Function.Name)
			}
			res.Content = append(res.Content, ContentBlock{
				Type:  "tool_use",
				ID:    id,
				Name:  tc.Function.Name,
				Input: input,
			})
		}
	}

	res.StopReason = mapOpenAIFinishReason(finishReason, hasTools)
	return res, nil
}

func (c *Client) testOpenAIConnection(ctx context.Context, model string) TestResult {
	if ctx == nil {
		ctx = context.Background()
	}

	start := time.Now()
	targetModel := strings.TrimSpace(model)
	if targetModel == "" {
		targetModel = defaultOpenAITestModel
	}

	chatURL := c.chatURL
	if chatURL == "" {
		var err error
		chatURL, err = NormalizeOpenAIChatURL(c.baseURL)
		if err != nil {
			return TestResult{
				OK:        false,
				LatencyMs: time.Since(start).Milliseconds(),
				Model:     targetModel,
				Message:   redactSecret(err.Error(), c.apiKey),
			}
		}
	}

	payload, err := json.Marshal(openAIChatRequest{
		Model:     targetModel,
		MaxTokens: 16,
		Stream:    false,
		Messages: []openAIMessage{
			{Role: "user", Content: strPtr("Reply OK.")},
		},
	})
	if err != nil {
		return TestResult{
			OK:        false,
			LatencyMs: time.Since(start).Milliseconds(),
			Model:     targetModel,
			Message:   redactSecret(err.Error(), c.apiKey),
		}
	}

	tctx, cancel := context.WithTimeout(ctx, testConnTimeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(tctx, http.MethodPost, chatURL, bytes.NewReader(payload))
	if err != nil {
		return TestResult{
			OK:        false,
			LatencyMs: time.Since(start).Milliseconds(),
			Model:     targetModel,
			Message:   redactSecret(err.Error(), c.apiKey),
		}
	}
	c.applyAuthHeaders(httpReq, "application/json", true)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		msg := err.Error()
		if tctx.Err() != nil {
			msg = tctx.Err().Error()
		}
		return TestResult{
			OK:        false,
			LatencyMs: time.Since(start).Milliseconds(),
			Model:     targetModel,
			Message:   truncateText(redactSecret(msg, c.apiKey), maxErrorMessageRunes),
		}
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	latencyMs := time.Since(start).Milliseconds()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := parseAPIError(resp.StatusCode, body, c.apiKey)
		return TestResult{
			OK:        false,
			LatencyMs: latencyMs,
			Model:     targetModel,
			Message:   apiErr.Error(),
		}
	}

	if readErr != nil {
		return TestResult{
			OK:        false,
			LatencyMs: latencyMs,
			Model:     targetModel,
			Message:   truncateText(redactSecret(readErr.Error(), c.apiKey), maxErrorMessageRunes),
		}
	}

	if apiErr := detectEmbeddedError(resp.StatusCode, body, c.apiKey); apiErr != nil {
		return TestResult{
			OK:        false,
			LatencyMs: latencyMs,
			Model:     targetModel,
			Message:   apiErr.Error(),
		}
	}

	var parsed struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				Reasoning        string `json:"reasoning"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return TestResult{
			OK:        false,
			LatencyMs: latencyMs,
			Model:     targetModel,
			Message:   fmt.Sprintf("invalid JSON response: %s", truncateText(redactSecret(err.Error(), c.apiKey), maxErrorMessageRunes)),
		}
	}

	resolvedModel := strings.TrimSpace(parsed.Model)
	if resolvedModel == "" {
		resolvedModel = targetModel
	}

	var replySnippet string
	if len(parsed.Choices) > 0 {
		rawReply := strings.TrimSpace(parsed.Choices[0].Message.Content)
		if rawReply == "" {
			rawReply = strings.TrimSpace(parsed.Choices[0].Message.ReasoningContent)
		}
		if rawReply == "" {
			rawReply = strings.TrimSpace(parsed.Choices[0].Message.Reasoning)
		}
		if rawReply != "" {
			replySnippet = truncateText(rawReply, 80)
		}
	}

	msg := fmt.Sprintf("Connected (HTTP %d)", resp.StatusCode)
	if replySnippet != "" {
		msg = fmt.Sprintf("Connected (HTTP %d): %s", resp.StatusCode, redactSecret(replySnippet, c.apiKey))
	}

	return TestResult{
		OK:        true,
		LatencyMs: latencyMs,
		Model:     resolvedModel,
		Message:   msg,
	}
}
