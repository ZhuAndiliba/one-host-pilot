package claudeapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	testConnTimeout      = 20 * time.Second
	listModelsTimeout    = 15 * time.Second
	maxErrorBodyBytes    = 64 << 10 // 64 KiB
	maxJSONRespBytes     = 4 << 20  // 4 MiB
	maxSSELineBytes      = 8 << 20  // 8 MiB per SSE line (well above 64 KiB default scanner limit)
	maxErrorMessageRunes = 400
)

// sharedTransport bounds outbound connection pools across Anthropic/relay calls
// without setting ResponseHeaderTimeout so slow extended-thinking or proxy
// responses are governed strictly by the caller's context/timeout.
var sharedTransport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	ForceAttemptHTTP2:   true,
	MaxIdleConns:        32,
	MaxIdleConnsPerHost: 8,
	IdleConnTimeout:     60 * time.Second,
	TLSHandshakeTimeout: 15 * time.Second,
}

// Client communicates with the Anthropic Messages API or OpenAI-compatible
// Chat Completions API endpoints and relays.
type Client struct {
	baseURL        string
	apiFormat      string
	messagesURL    string
	chatURL        string
	modelsURL      string
	apiKey         string
	authHeaderMode string
	timeout        time.Duration
	httpClient     *http.Client
}

func parseValidatedBaseURL(baseURL string) (*url.URL, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid base URL: %v", ErrInvalidConfig, err)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: base URL scheme must be http or https", ErrInvalidConfig)
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: base URL must include a non-empty host", ErrInvalidConfig)
	}

	u.Scheme = scheme
	u.RawPath = ""
	u.Fragment = ""
	return u, nil
}

// NormalizeMessagesURL validates and normalizes a base URL into the full
// Anthropic Messages API endpoint URL ending in "/v1/messages".
//
// Rules:
//   - Empty input -> "https://api.anthropic.com/v1/messages".
//   - Must use http:// or https:// with a non-empty host.
//   - Trims trailing '/':
//   - already ends with "/v1/messages" -> kept as-is
//   - ends with "/v1" -> appends "/messages"
//   - otherwise -> appends "/v1/messages"
func NormalizeMessagesURL(baseURL string) (string, error) {
	raw := strings.TrimSpace(baseURL)
	if raw == "" {
		return DefaultBaseURL + "/v1/messages", nil
	}

	u, err := parseValidatedBaseURL(raw)
	if err != nil {
		return "", err
	}

	p := strings.TrimRight(u.Path, "/")
	switch {
	case strings.HasSuffix(p, "/v1/messages"):
		u.Path = p
	case strings.HasSuffix(p, "/v1"):
		u.Path = p + "/messages"
	default:
		u.Path = p + "/v1/messages"
	}

	return u.String(), nil
}

// NormalizeModelsURL validates and normalizes a base URL into the full
// Anthropic/OpenAI-compatible models listing endpoint ending in "/v1/models".
//
// Rules:
//   - Empty input -> "https://api.anthropic.com/v1/models".
//   - Must use http:// or https:// with a non-empty host.
//   - Trims trailing '/' and strips trailing "/messages" if present.
//   - already ends with "/v1/models" -> kept as-is
//   - ends with "/v1" -> appends "/models"
//   - otherwise -> appends "/v1/models"
func NormalizeModelsURL(baseURL string) (string, error) {
	raw := strings.TrimSpace(baseURL)
	if raw == "" {
		return DefaultBaseURL + "/v1/models", nil
	}

	u, err := parseValidatedBaseURL(raw)
	if err != nil {
		return "", err
	}

	p := strings.TrimRight(u.Path, "/")
	switch {
	case strings.HasSuffix(p, "/chat/completions"):
		p = strings.TrimRight(strings.TrimSuffix(p, "/chat/completions"), "/")
	case strings.HasSuffix(p, "/messages"):
		p = strings.TrimRight(strings.TrimSuffix(p, "/messages"), "/")
	}
	switch {
	case strings.HasSuffix(p, "/v1/models"):
		u.Path = p
	case strings.HasSuffix(p, "/v1"):
		u.Path = p + "/models"
	default:
		u.Path = p + "/v1/models"
	}

	return u.String(), nil
}

// NormalizeBaseURL validates and normalizes a base URL for the specified API
// format ("anthropic" or "openai", defaulting to "anthropic").
func NormalizeBaseURL(baseURL, apiFormat string) (string, error) {
	format, err := normalizeAPIFormat(apiFormat)
	if err != nil {
		return "", err
	}
	if format == APIFormatOpenAI {
		return NormalizeOpenAIChatURL(baseURL)
	}
	return NormalizeMessagesURL(baseURL)
}

func normalizeAPIFormat(raw string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(raw))
	if f == "" || f == APIFormatAnthropic {
		return APIFormatAnthropic, nil
	}
	if f == APIFormatOpenAI {
		return APIFormatOpenAI, nil
	}
	return "", fmt.Errorf("%w: unsupported api format %q", ErrInvalidConfig, raw)
}

func normalizeModelsURLForFormat(baseURL, apiFormat string) (string, error) {
	if strings.TrimSpace(baseURL) == "" && apiFormat == APIFormatOpenAI {
		return DefaultOpenAIBaseURL + "/models", nil
	}
	return NormalizeModelsURL(baseURL)
}

// ThinkingBudget maps a thinking effort tier to Anthropic extended thinking
// budget_tokens. Returns 0 when thinking is disabled.
func ThinkingBudget(effort string) int {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case ThinkingLow:
		return 2048
	case ThinkingMedium:
		return 6144
	case ThinkingHigh:
		return 16384
	case ThinkingMax:
		return 32768
	case ThinkingOff, "":
		return 0
	default:
		return 0
	}
}

// NewClient constructs a validated Client ready for streaming and connectivity checks.
func NewClient(cfg ClientConfig) (*Client, error) {
	apiFormat, err := normalizeAPIFormat(cfg.APIFormat)
	if err != nil {
		return nil, err
	}

	var messagesURL, chatURL string
	if apiFormat == APIFormatOpenAI {
		chatURL, err = NormalizeOpenAIChatURL(cfg.BaseURL)
		if err != nil {
			return nil, err
		}
	} else {
		messagesURL, err = NormalizeMessagesURL(cfg.BaseURL)
		if err != nil {
			return nil, err
		}
	}

	modelsURL, err := normalizeModelsURLForFormat(cfg.BaseURL, apiFormat)
	if err != nil {
		return nil, err
	}

	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return nil, fmt.Errorf("%w: api key is required", ErrInvalidConfig)
	}

	authMode := strings.ToLower(strings.TrimSpace(cfg.AuthHeaderMode))
	if authMode == "" {
		if apiFormat == APIFormatOpenAI {
			authMode = AuthHeaderBearer
		} else {
			authMode = AuthHeaderXAPIKey
		}
	}
	if authMode != AuthHeaderXAPIKey && authMode != AuthHeaderBearer {
		return nil, fmt.Errorf("%w: unsupported auth header mode %q", ErrInvalidConfig, cfg.AuthHeaderMode)
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Transport: sharedTransport,
		}
	}

	return &Client{
		baseURL:        strings.TrimSpace(cfg.BaseURL),
		apiFormat:      apiFormat,
		messagesURL:    messagesURL,
		chatURL:        chatURL,
		modelsURL:      modelsURL,
		apiKey:         apiKey,
		authHeaderMode: authMode,
		timeout:        timeout,
		httpClient:     httpClient,
	}, nil
}

type thinkingWireConfig struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type streamWireRequest struct {
	Model     string              `json:"model"`
	MaxTokens int                 `json:"max_tokens"`
	Stream    bool                `json:"stream"`
	System    string              `json:"system,omitempty"`
	Messages  []Message           `json:"messages"`
	Tools     []ToolDef           `json:"tools,omitempty"`
	Thinking  *thinkingWireConfig `json:"thinking,omitempty"`
}

// StreamMessage sends a streaming request using the configured API format
// (Anthropic Messages or OpenAI Chat Completions), dispatches incremental
// deltas to cb in real time, and returns the assembled turn result.
func (c *Client) StreamMessage(ctx context.Context, req StreamRequest, cb StreamCallbacks) (StreamResult, error) {
	if c.apiFormat == APIFormatOpenAI {
		return c.streamOpenAIMessage(ctx, req, cb)
	}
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

	budget := ThinkingBudget(req.ThinkingEffort)
	var thinking *thinkingWireConfig
	if budget > 0 {
		thinking = &thinkingWireConfig{
			Type:         "enabled",
			BudgetTokens: budget,
		}
		headroom := 2048
		if budget >= 16384 {
			headroom = 4096
		}
		if maxTokens < budget+headroom {
			maxTokens = budget + headroom
		}
	}

	wireTools := normalizeTools(req.Tools)

	wireBody := streamWireRequest{
		Model:     model,
		MaxTokens: maxTokens,
		Stream:    true,
		System:    req.System,
		Messages:  req.Messages,
		Tools:     wireTools,
		Thinking:  thinking,
	}

	payload, err := json.Marshal(wireBody)
	if err != nil {
		return StreamResult{}, fmt.Errorf("claudeapi: marshal request: %w", err)
	}

	reqCtx := ctx
	var cancel context.CancelFunc
	if c.timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.messagesURL, bytes.NewReader(payload))
	if err != nil {
		return StreamResult{}, fmt.Errorf("claudeapi: create request: %s", redactSecret(err.Error(), c.apiKey))
	}
	c.applyHeaders(httpReq, "text/event-stream")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if reqCtx.Err() != nil {
			return StreamResult{}, reqCtx.Err()
		}
		return StreamResult{}, fmt.Errorf("claudeapi: request failed: %s", redactSecret(err.Error(), c.apiKey))
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return StreamResult{}, parseAPIError(resp.StatusCode, body, c.apiKey)
	}

	// Some custom relays return HTTP 200 with a JSON error envelope or a
	// non-streaming JSON message even when stream=true was requested.
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") && !strings.Contains(ct, "text/event-stream") {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxJSONRespBytes))
		if readErr != nil {
			if reqCtx.Err() != nil {
				return StreamResult{}, reqCtx.Err()
			}
			return StreamResult{}, fmt.Errorf("claudeapi: read response: %s", redactSecret(readErr.Error(), c.apiKey))
		}
		return c.parseNonStreamingFallback(resp.StatusCode, body, cb)
	}

	return c.consumeSSEStream(reqCtx, resp.StatusCode, resp.Body, cb)
}

type testWireMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type testWireRequest struct {
	Model     string            `json:"model"`
	MaxTokens int               `json:"max_tokens"`
	Stream    bool              `json:"stream"`
	Messages  []testWireMessage `json:"messages"`
}

// TestConnection performs a minimal non-streaming API call with a 20s timeout
// to verify endpoint reachability, credentials, and model availability.
func (c *Client) TestConnection(ctx context.Context, model string) TestResult {
	if c.apiFormat == APIFormatOpenAI {
		return c.testOpenAIConnection(ctx, model)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	start := time.Now()
	targetModel := strings.TrimSpace(model)
	if targetModel == "" {
		targetModel = DefaultModel
	}

	payload, err := json.Marshal(testWireRequest{
		Model:     targetModel,
		MaxTokens: 16,
		Stream:    false,
		Messages: []testWireMessage{
			{Role: "user", Content: "Reply with OK"},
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

	httpReq, err := http.NewRequestWithContext(tctx, http.MethodPost, c.messagesURL, bytes.NewReader(payload))
	if err != nil {
		return TestResult{
			OK:        false,
			LatencyMs: time.Since(start).Milliseconds(),
			Model:     targetModel,
			Message:   redactSecret(err.Error(), c.apiKey),
		}
	}
	c.applyHeaders(httpReq, "application/json")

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

	// Detect relays that wrap errors in HTTP 200 JSON responses.
	if apiErr := detectEmbeddedError(resp.StatusCode, body, c.apiKey); apiErr != nil {
		return TestResult{
			OK:        false,
			LatencyMs: latencyMs,
			Model:     targetModel,
			Message:   apiErr.Error(),
		}
	}

	var parsed struct {
		Type    string         `json:"type"`
		Model   string         `json:"model"`
		Content []ContentBlock `json:"content"`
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
	for _, blk := range parsed.Content {
		if blk.Type == "text" && strings.TrimSpace(blk.Text) != "" {
			replySnippet = truncateText(strings.TrimSpace(blk.Text), 80)
			break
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

// ListModels fetches available models via GET /v1/models with a 15s timeout,
// supporting both official Anthropic and OpenAI/new-api compatible payloads.
func (c *Client) ListModels(ctx context.Context) ListModelsResult {
	if ctx == nil {
		ctx = context.Background()
	}

	modelsURL := c.modelsURL
	if modelsURL == "" {
		var err error
		modelsURL, err = normalizeModelsURLForFormat(c.baseURL, c.apiFormat)
		if err != nil {
			return ListModelsResult{
				OK:      false,
				Models:  []ModelInfo{},
				Message: truncateText(redactSecret(err.Error(), c.apiKey), maxErrorMessageRunes),
			}
		}
	}

	lctx, cancel := context.WithTimeout(ctx, listModelsTimeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(lctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return ListModelsResult{
			OK:      false,
			Models:  []ModelInfo{},
			Message: truncateText(redactSecret(err.Error(), c.apiKey), maxErrorMessageRunes),
		}
	}
	c.applyAuthHeaders(httpReq, "application/json", false)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		msg := err.Error()
		if lctx.Err() != nil {
			msg = lctx.Err().Error()
		}
		return ListModelsResult{
			OK:      false,
			Models:  []ModelInfo{},
			Message: truncateText(redactSecret(msg, c.apiKey), maxErrorMessageRunes),
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		apiErr := parseAPIError(resp.StatusCode, body, c.apiKey)
		return ListModelsResult{
			OK:      false,
			Models:  []ModelInfo{},
			Message: apiErr.Error(),
		}
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxJSONRespBytes))
	if readErr != nil {
		msg := readErr.Error()
		if lctx.Err() != nil {
			msg = lctx.Err().Error()
		}
		return ListModelsResult{
			OK:      false,
			Models:  []ModelInfo{},
			Message: truncateText(redactSecret(msg, c.apiKey), maxErrorMessageRunes),
		}
	}

	if apiErr := detectEmbeddedError(resp.StatusCode, body, c.apiKey); apiErr != nil {
		return ListModelsResult{
			OK:      false,
			Models:  []ModelInfo{},
			Message: apiErr.Error(),
		}
	}

	type rawModelItem struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
		DisplayAlt  string `json:"displayName"`
		OwnedBy     string `json:"owned_by"`
		OwnedAlt    string `json:"ownedBy"`
	}
	var parsed struct {
		Data   []rawModelItem `json:"data"`
		Models []rawModelItem `json:"models"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ListModelsResult{
			OK:      false,
			Models:  []ModelInfo{},
			Message: fmt.Sprintf("invalid JSON response: %s", truncateText(redactSecret(err.Error(), c.apiKey), maxErrorMessageRunes)),
		}
	}

	rawItems := parsed.Data
	if len(rawItems) == 0 && len(parsed.Models) > 0 {
		rawItems = parsed.Models
	}

	seen := make(map[string]int, len(rawItems))
	models := make([]ModelInfo, 0, len(rawItems))
	for _, item := range rawItems {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		displayName := strings.TrimSpace(item.DisplayName)
		if displayName == "" {
			displayName = strings.TrimSpace(item.DisplayAlt)
		}
		ownedBy := strings.TrimSpace(item.OwnedBy)
		if ownedBy == "" {
			ownedBy = strings.TrimSpace(item.OwnedAlt)
		}

		if idx, exists := seen[id]; exists {
			if models[idx].DisplayName == "" && displayName != "" {
				models[idx].DisplayName = displayName
			}
			if models[idx].OwnedBy == "" && ownedBy != "" {
				models[idx].OwnedBy = ownedBy
			}
			continue
		}

		seen[id] = len(models)
		models = append(models, ModelInfo{
			ID:          id,
			DisplayName: displayName,
			OwnedBy:     ownedBy,
		})
	}

	sortModels(models)

	msg := fmt.Sprintf("Loaded %d models", len(models))
	if len(models) == 0 {
		msg = "Connected, but endpoint returned 0 models"
	}

	return ListModelsResult{
		OK:      true,
		Models:  models,
		Message: msg,
	}
}

func sortModels(models []ModelInfo) {
	sort.Slice(models, func(i, j int) bool {
		a, b := models[i].ID, models[j].ID
		aClaude := isClaudeModel(a)
		bClaude := isClaudeModel(b)
		if aClaude != bClaude {
			return aClaude
		}
		if aClaude {
			// Descending natural sort so newer Claude releases appear first.
			return compareNatural(a, b) > 0
		}
		la, lb := strings.ToLower(a), strings.ToLower(b)
		if la != lb {
			return la < lb
		}
		return a < b
	})
}

func isClaudeModel(id string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(id)), "claude")
}

func compareNatural(a, b string) int {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		da := a[ia] >= '0' && a[ia] <= '9'
		db := b[ib] >= '0' && b[ib] <= '9'
		if da && db {
			sa := ia
			for ia < len(a) && a[ia] >= '0' && a[ia] <= '9' {
				ia++
			}
			sb := ib
			for ib < len(b) && b[ib] >= '0' && b[ib] <= '9' {
				ib++
			}
			na := strings.TrimLeft(a[sa:ia], "0")
			nb := strings.TrimLeft(b[sb:ib], "0")
			if len(na) != len(nb) {
				if len(na) < len(nb) {
					return -1
				}
				return 1
			}
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
			if (ia - sa) != (ib - sb) {
				if (ia - sa) < (ib - sb) {
					return -1
				}
				return 1
			}
			continue
		}
		ca := toLowerASCII(a[ia])
		cb := toLowerASCII(b[ib])
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
		ia++
		ib++
	}
	if ia < len(a) {
		return 1
	}
	if ib < len(b) {
		return -1
	}
	return strings.Compare(a, b)
}

func toLowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func (c *Client) applyHeaders(req *http.Request, accept string) {
	c.applyAuthHeaders(req, accept, true)
}

func (c *Client) applyAuthHeaders(req *http.Request, accept string, withJSONContentType bool) {
	if withJSONContentType {
		req.Header.Set("Content-Type", "application/json")
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if c.apiFormat != APIFormatOpenAI {
		req.Header.Set("anthropic-version", AnthropicVersion)
	}
	if c.authHeaderMode == AuthHeaderBearer {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	} else {
		req.Header.Set("x-api-key", c.apiKey)
	}
}

func normalizeTools(tools []ToolDef) []ToolDef {
	if len(tools) == 0 {
		return nil
	}
	out := make([]ToolDef, len(tools))
	for i, t := range tools {
		schema := bytes.TrimSpace(t.InputSchema)
		if len(schema) == 0 || bytes.Equal(schema, []byte("null")) {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		out[i] = ToolDef{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: schema,
		}
	}
	return out
}

// --- SSE Streaming State Machine ---

type blockBuilder struct {
	index        int
	blockType    string
	id           string
	name         string
	thinkingBuf  strings.Builder
	signatureBuf strings.Builder
	textBuf      strings.Builder
	inputJSONBuf strings.Builder
	initialInput json.RawMessage
	finalized    bool
	finalBlock   ContentBlock
}

func (b *blockBuilder) finalize() (ContentBlock, error) {
	if b.finalized {
		return b.finalBlock, nil
	}
	var blk ContentBlock
	blk.Type = b.blockType
	switch b.blockType {
	case "thinking":
		blk.Thinking = b.thinkingBuf.String()
		blk.Signature = b.signatureBuf.String()
	case "text":
		blk.Text = b.textBuf.String()
	case "tool_use":
		blk.ID = b.id
		blk.Name = b.name
		raw := strings.TrimSpace(b.inputJSONBuf.String())
		switch {
		case raw != "":
			if !json.Valid([]byte(raw)) {
				return ContentBlock{}, fmt.Errorf("claudeapi: invalid tool_use JSON input for %q", b.name)
			}
			blk.Input = json.RawMessage(raw)
		case len(b.initialInput) > 0:
			blk.Input = b.initialInput
		default:
			blk.Input = json.RawMessage("{}")
		}
	}
	b.finalBlock = blk
	b.finalized = true
	return blk, nil
}

type sseEnvelope struct {
	Type string `json:"type"`
}

type sseUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type sseMessageStart struct {
	Message struct {
		Model string   `json:"model"`
		Usage sseUsage `json:"usage"`
	} `json:"message"`
}

type sseContentBlockStart struct {
	Index        int `json:"index"`
	ContentBlock struct {
		Type      string          `json:"type"`
		Thinking  string          `json:"thinking"`
		Signature string          `json:"signature"`
		Text      string          `json:"text"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
	} `json:"content_block"`
}

type sseContentBlockDelta struct {
	Index int `json:"index"`
	Delta struct {
		Type        string `json:"type"`
		Thinking    string `json:"thinking"`
		Signature   string `json:"signature"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
	} `json:"delta"`
}

type sseContentBlockStop struct {
	Index int `json:"index"`
}

type sseMessageDelta struct {
	Delta struct {
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	Usage *sseUsage `json:"usage"`
}

func (c *Client) consumeSSEStream(ctx context.Context, statusCode int, r io.Reader, cb StreamCallbacks) (StreamResult, error) {
	reader := bufio.NewReaderSize(r, 64*1024)

	var (
		result         StreamResult
		blocks         = make(map[int]*blockBuilder)
		sawAnyEvent    bool
		sawMessageStop bool
		eventName      string
		dataLines      []string
	)

	dispatchEvent := func() (bool, error) {
		if len(dataLines) == 0 {
			eventName = ""
			return false, nil
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		evName := strings.TrimSpace(eventName)
		eventName = ""
		dataLines = dataLines[:0]

		if payload == "" || payload == "[DONE]" {
			return false, nil
		}

		var env sseEnvelope
		if err := json.Unmarshal([]byte(payload), &env); err != nil {
			// If the server explicitly signaled an SSE error event with non-JSON data, surface it.
			if evName == "error" {
				return false, parseAPIError(statusCode, []byte(payload), c.apiKey)
			}
			return false, fmt.Errorf("claudeapi: invalid SSE JSON payload: %s", truncateText(redactSecret(err.Error(), c.apiKey), maxErrorMessageRunes))
		}

		evType := strings.TrimSpace(env.Type)
		if evType == "" {
			evType = evName
		}

		switch evType {
		case "ping":
			return false, nil

		case "message_start":
			sawAnyEvent = true
			var ev sseMessageStart
			if err := json.Unmarshal([]byte(payload), &ev); err != nil {
				return false, fmt.Errorf("claudeapi: parse message_start: %w", err)
			}
			if ev.Message.Model != "" {
				result.Model = ev.Message.Model
			}
			if ev.Message.Usage.InputTokens > 0 {
				result.InputTokens = ev.Message.Usage.InputTokens
			}
			if ev.Message.Usage.OutputTokens > result.OutputTokens {
				result.OutputTokens = ev.Message.Usage.OutputTokens
			}

		case "content_block_start":
			sawAnyEvent = true
			var ev sseContentBlockStart
			if err := json.Unmarshal([]byte(payload), &ev); err != nil {
				return false, fmt.Errorf("claudeapi: parse content_block_start: %w", err)
			}
			blk := &blockBuilder{
				index:     ev.Index,
				blockType: ev.ContentBlock.Type,
				id:        ev.ContentBlock.ID,
				name:      ev.ContentBlock.Name,
			}
			switch ev.ContentBlock.Type {
			case "thinking":
				if ev.ContentBlock.Thinking != "" {
					blk.thinkingBuf.WriteString(ev.ContentBlock.Thinking)
					if cb.OnThinkingDelta != nil {
						cb.OnThinkingDelta(ev.ContentBlock.Thinking)
					}
				}
				if ev.ContentBlock.Signature != "" {
					blk.signatureBuf.WriteString(ev.ContentBlock.Signature)
				}
			case "text":
				if ev.ContentBlock.Text != "" {
					blk.textBuf.WriteString(ev.ContentBlock.Text)
					if cb.OnTextDelta != nil {
						cb.OnTextDelta(ev.ContentBlock.Text)
					}
				}
			case "tool_use":
				// Official Anthropic sends `"input": {}` in content_block_start and
				// streams real arguments via input_json_delta; only retain a non-empty
				// initial object in case a relay skips input_json_delta.
				trimmedIn := bytes.TrimSpace(ev.ContentBlock.Input)
				if len(trimmedIn) > 0 && !bytes.Equal(trimmedIn, []byte("{}")) && !bytes.Equal(trimmedIn, []byte("null")) && json.Valid(trimmedIn) {
					blk.initialInput = append(json.RawMessage(nil), trimmedIn...)
				}
				if cb.OnToolUseStart != nil {
					cb.OnToolUseStart(blk.id, blk.name)
				}
			}
			blocks[ev.Index] = blk

		case "content_block_delta":
			sawAnyEvent = true
			var ev sseContentBlockDelta
			if err := json.Unmarshal([]byte(payload), &ev); err != nil {
				return false, fmt.Errorf("claudeapi: parse content_block_delta: %w", err)
			}
			blk := blocks[ev.Index]
			if blk == nil {
				blk = &blockBuilder{index: ev.Index}
				switch ev.Delta.Type {
				case "thinking_delta", "signature_delta":
					blk.blockType = "thinking"
				case "text_delta":
					blk.blockType = "text"
				case "input_json_delta":
					blk.blockType = "tool_use"
				}
				blocks[ev.Index] = blk
			}

			switch ev.Delta.Type {
			case "thinking_delta":
				if ev.Delta.Thinking != "" {
					blk.thinkingBuf.WriteString(ev.Delta.Thinking)
					if cb.OnThinkingDelta != nil {
						cb.OnThinkingDelta(ev.Delta.Thinking)
					}
				}
			case "signature_delta":
				if ev.Delta.Signature != "" {
					blk.signatureBuf.WriteString(ev.Delta.Signature)
				}
			case "text_delta":
				if ev.Delta.Text != "" {
					blk.textBuf.WriteString(ev.Delta.Text)
					if cb.OnTextDelta != nil {
						cb.OnTextDelta(ev.Delta.Text)
					}
				}
			case "input_json_delta":
				if ev.Delta.PartialJSON != "" {
					blk.inputJSONBuf.WriteString(ev.Delta.PartialJSON)
				}
			}

		case "content_block_stop":
			sawAnyEvent = true
			var ev sseContentBlockStop
			if err := json.Unmarshal([]byte(payload), &ev); err != nil {
				return false, fmt.Errorf("claudeapi: parse content_block_stop: %w", err)
			}
			if blk := blocks[ev.Index]; blk != nil {
				if _, err := blk.finalize(); err != nil {
					return false, err
				}
			}

		case "message_delta":
			sawAnyEvent = true
			var ev sseMessageDelta
			if err := json.Unmarshal([]byte(payload), &ev); err != nil {
				return false, fmt.Errorf("claudeapi: parse message_delta: %w", err)
			}
			if ev.Delta.StopReason != "" {
				result.StopReason = ev.Delta.StopReason
			}
			if ev.Usage != nil {
				if ev.Usage.OutputTokens > 0 {
					result.OutputTokens = ev.Usage.OutputTokens
				}
				if ev.Usage.InputTokens > 0 {
					result.InputTokens = ev.Usage.InputTokens
				}
			}

		case "message_stop":
			sawAnyEvent = true
			sawMessageStop = true
			return true, nil

		case "error":
			return false, parseAPIError(statusCode, []byte(payload), c.apiKey)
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
			return StreamResult{}, fmt.Errorf("claudeapi: read stream: %s", redactSecret(err.Error(), c.apiKey))
		}

		if eof {
			// Flush any trailing buffered event when the server closes without a final blank line.
			if _, derr := dispatchEvent(); derr != nil {
				return StreamResult{}, derr
			}
			break
		}

		if line == "" {
			stop, derr := dispatchEvent()
			if derr != nil {
				return StreamResult{}, derr
			}
			if stop {
				break
			}
			continue
		}

		// Ignore SSE comment lines (e.g. ": keep-alive").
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

		switch field {
		case "event":
			eventName = value
		case "data":
			dataLines = append(dataLines, value)
		}
	}

	if ctx.Err() != nil {
		return StreamResult{}, ctx.Err()
	}
	if !sawAnyEvent && !sawMessageStop {
		return StreamResult{}, fmt.Errorf("%w: empty SSE stream from upstream", ErrAPI)
	}

	indices := make([]int, 0, len(blocks))
	for idx := range blocks {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	result.Content = make([]ContentBlock, 0, len(indices))
	for _, idx := range indices {
		blk := blocks[idx]
		switch blk.blockType {
		case "thinking", "text", "tool_use":
			finalized, err := blk.finalize()
			if err != nil {
				return StreamResult{}, err
			}
			result.Content = append(result.Content, finalized)
		}
	}

	return result, nil
}

// readSSELine reads a single line terminated by '\n' or '\r\n' without a 64 KiB
// token cap, enforcing maxBytes to prevent unbounded memory growth.
func readSSELine(r *bufio.Reader, maxBytes int) (string, bool, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(frag) > 0 {
			if len(buf)+len(frag) > maxBytes {
				return "", false, fmt.Errorf("SSE line exceeded %d bytes", maxBytes)
			}
			if buf == nil && err == nil {
				// Fast path: full line fit in bufio's buffer without copying into buf.
				return trimLineEnding(frag), false, nil
			}
			buf = append(buf, frag...)
		}

		if err == nil {
			return trimLineEnding(buf), false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(buf) > 0 {
				return trimLineEnding(buf), false, nil
			}
			return "", true, nil
		}
		return "", false, err
	}
}

func trimLineEnding(b []byte) string {
	n := len(b)
	if n > 0 && b[n-1] == '\n' {
		n--
	}
	if n > 0 && b[n-1] == '\r' {
		n--
	}
	return string(b[:n])
}

func (c *Client) parseNonStreamingFallback(statusCode int, body []byte, cb StreamCallbacks) (StreamResult, error) {
	if apiErr := detectEmbeddedError(statusCode, body, c.apiKey); apiErr != nil {
		return StreamResult{}, apiErr
	}

	var parsed struct {
		Model      string         `json:"model"`
		Content    []ContentBlock `json:"content"`
		StopReason string         `json:"stop_reason"`
		Usage      sseUsage       `json:"usage"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return StreamResult{}, fmt.Errorf("claudeapi: invalid JSON response: %s", truncateText(redactSecret(err.Error(), c.apiKey), maxErrorMessageRunes))
	}

	content := make([]ContentBlock, 0, len(parsed.Content))
	for _, blk := range parsed.Content {
		switch blk.Type {
		case "thinking":
			if blk.Thinking != "" && cb.OnThinkingDelta != nil {
				cb.OnThinkingDelta(blk.Thinking)
			}
			content = append(content, blk)
		case "text":
			if blk.Text != "" && cb.OnTextDelta != nil {
				cb.OnTextDelta(blk.Text)
			}
			content = append(content, blk)
		case "tool_use":
			rawIn := bytes.TrimSpace(blk.Input)
			if len(rawIn) == 0 || bytes.Equal(rawIn, []byte("null")) {
				blk.Input = json.RawMessage("{}")
			}
			if cb.OnToolUseStart != nil {
				cb.OnToolUseStart(blk.ID, blk.Name)
			}
			content = append(content, blk)
		}
	}

	return StreamResult{
		Content:      content,
		StopReason:   parsed.StopReason,
		InputTokens:  parsed.Usage.InputTokens,
		OutputTokens: parsed.Usage.OutputTokens,
		Model:        parsed.Model,
	}, nil
}

// --- Error Parsing & Secret Redaction ---

func detectEmbeddedError(statusCode int, body []byte, apiKey string) *APIError {
	var env struct {
		Type  string          `json:"type"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil
	}
	trimmedErr := bytes.TrimSpace(env.Error)
	if env.Type == "error" || (len(trimmedErr) > 0 && !bytes.Equal(trimmedErr, []byte("null"))) {
		return parseAPIError(statusCode, body, apiKey)
	}
	return nil
}

func parseAPIError(statusCode int, body []byte, apiKey string) *APIError {
	apiErr := &APIError{StatusCode: statusCode}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 {
		// Try standard Anthropic & OpenAI/new-api/OneAPI JSON error shapes.
		var nested struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Error   struct {
				Type    string `json:"type"`
				Code    any    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(trimmed, &nested); err == nil {
			if nested.Error.Type != "" {
				apiErr.Type = nested.Error.Type
			} else if nested.Error.Code != nil {
				apiErr.Type = fmt.Sprintf("%v", nested.Error.Code)
			}
			if nested.Error.Message != "" {
				apiErr.Message = nested.Error.Message
			} else if nested.Message != "" {
				apiErr.Message = nested.Message
			}
		}

		// Handle flat {"error": "string message"} relays.
		if apiErr.Message == "" {
			var flat struct {
				Error   string `json:"error"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(trimmed, &flat); err == nil {
				if flat.Error != "" {
					apiErr.Message = flat.Error
				} else if flat.Message != "" {
					apiErr.Message = flat.Message
				}
			}
		}

		// Fall back to sanitized plain-text body snippet.
		if apiErr.Message == "" {
			apiErr.Message = collapseWhitespace(string(trimmed))
		}
	}

	if apiErr.Message == "" {
		apiErr.Message = http.StatusText(statusCode)
	}

	apiErr.Type = truncateText(redactSecret(apiErr.Type, apiKey), 80)
	apiErr.Message = truncateText(redactSecret(apiErr.Message, apiKey), maxErrorMessageRunes)
	return apiErr
}

func redactSecret(text, secret string) string {
	if text == "" || secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
}
