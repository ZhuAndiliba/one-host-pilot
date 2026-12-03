package claudeapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizeMessagesURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{
			name:  "empty defaults to official anthropic",
			input: "",
			want:  "https://api.anthropic.com/v1/messages",
		},
		{
			name:  "whitespace defaults to official anthropic",
			input: "   \t  ",
			want:  "https://api.anthropic.com/v1/messages",
		},
		{
			name:  "bare host",
			input: "https://api.anthropic.com",
			want:  "https://api.anthropic.com/v1/messages",
		},
		{
			name:  "bare host with trailing slashes",
			input: "https://api.anthropic.com///",
			want:  "https://api.anthropic.com/v1/messages",
		},
		{
			name:  "host with /v1",
			input: "https://api.anthropic.com/v1",
			want:  "https://api.anthropic.com/v1/messages",
		},
		{
			name:  "host with /v1/",
			input: "https://api.anthropic.com/v1/",
			want:  "https://api.anthropic.com/v1/messages",
		},
		{
			name:  "host already ending with /v1/messages",
			input: "https://api.anthropic.com/v1/messages",
			want:  "https://api.anthropic.com/v1/messages",
		},
		{
			name:  "host ending with /v1/messages/",
			input: "https://api.anthropic.com/v1/messages/",
			want:  "https://api.anthropic.com/v1/messages",
		},
		{
			name:  "relay with subpath",
			input: "https://relay.example.com/anthropic/",
			want:  "https://relay.example.com/anthropic/v1/messages",
		},
		{
			name:  "relay with subpath and /v1",
			input: "https://relay.example.com/anthropic/v1",
			want:  "https://relay.example.com/anthropic/v1/messages",
		},
		{
			name:  "relay with subpath and /v1/messages",
			input: "https://relay.example.com/anthropic/v1/messages",
			want:  "https://relay.example.com/anthropic/v1/messages",
		},
		{
			name:  "local http proxy with port",
			input: "http://127.0.0.1:3000",
			want:  "http://127.0.0.1:3000/v1/messages",
		},
		{
			name:  "path ending in /v10 does not match /v1",
			input: "https://relay.example.com/v10",
			want:  "https://relay.example.com/v10/v1/messages",
		},
		{
			name:    "invalid scheme ftp",
			input:   "ftp://api.anthropic.com",
			wantErr: true,
		},
		{
			name:    "missing scheme",
			input:   "api.anthropic.com/v1",
			wantErr: true,
		},
		{
			name:    "empty host",
			input:   "https:///v1/messages",
			wantErr: true,
		},
		{
			name:    "only scheme",
			input:   "https://",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeMessagesURL(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeMessagesURL(%q) = %q, want error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeMessagesURL(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeMessagesURL(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestThinkingBudget(t *testing.T) {
	t.Parallel()

	cases := map[string]int{
		ThinkingOff:    0,
		"":             0,
		"unknown":      0,
		ThinkingLow:    2048,
		ThinkingMedium: 6144,
		ThinkingHigh:   16384,
		"  HIGH ":      16384,
		ThinkingMax:    32768,
		"  MAX ":       32768,
	}
	for effort, want := range cases {
		if got := ThinkingBudget(effort); got != want {
			t.Errorf("ThinkingBudget(%q) = %d, want %d", effort, got, want)
		}
	}
}

func TestNewClientValidation(t *testing.T) {
	t.Parallel()

	if _, err := NewClient(ClientConfig{BaseURL: "https://api.anthropic.com"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for missing API key, got %v", err)
	}
	if _, err := NewClient(ClientConfig{APIKey: "sk-test", BaseURL: "ftp://bad"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for bad URL, got %v", err)
	}
	if _, err := NewClient(ClientConfig{APIKey: "sk-test", AuthHeaderMode: "basic"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for bad auth mode, got %v", err)
	}
}

func TestAuthHeaderModesAndRequestHeaders(t *testing.T) {
	t.Parallel()

	modes := []struct {
		name           string
		mode           string
		wantXAPIKey    string
		wantAuthHeader string
	}{
		{
			name:           "default x-api-key",
			mode:           "",
			wantXAPIKey:    "sk-secret-key-1",
			wantAuthHeader: "",
		},
		{
			name:           "explicit x-api-key",
			mode:           AuthHeaderXAPIKey,
			wantXAPIKey:    "sk-secret-key-2",
			wantAuthHeader: "",
		},
		{
			name:           "bearer token for relays",
			mode:           AuthHeaderBearer,
			wantXAPIKey:    "",
			wantAuthHeader: "Bearer sk-secret-key-3",
		},
	}

	for _, tc := range modes {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			apiKey := tc.wantXAPIKey
			if apiKey == "" {
				apiKey = strings.TrimPrefix(tc.wantAuthHeader, "Bearer ")
			}

			var capturedHeaders http.Header
			var capturedPath string

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				capturedHeaders = r.Header.Clone()
				capturedPath = r.URL.Path
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w,
					"event: message_start\n"+
						"data: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-sonnet-4-6\",\"usage\":{\"input_tokens\":10}}}\n\n"+
						"event: message_stop\n"+
						"data: {\"type\":\"message_stop\"}\n\n",
				)
			}))
			defer srv.Close()

			client, err := NewClient(ClientConfig{
				BaseURL:        srv.URL,
				APIKey:         apiKey,
				AuthHeaderMode: tc.mode,
				HTTPClient:     srv.Client(),
			})
			if err != nil {
				t.Fatalf("NewClient failed: %v", err)
			}

			_, err = client.StreamMessage(context.Background(), StreamRequest{
				Model: "claude-sonnet-4-6",
				Messages: []Message{
					{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hi"}}},
				},
			}, StreamCallbacks{})
			if err != nil {
				t.Fatalf("StreamMessage failed: %v", err)
			}

			if capturedPath != "/v1/messages" {
				t.Errorf("request path = %q, want /v1/messages", capturedPath)
			}
			if got := capturedHeaders.Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			if got := capturedHeaders.Get("Accept"); got != "text/event-stream" {
				t.Errorf("Accept = %q, want text/event-stream", got)
			}
			if got := capturedHeaders.Get("anthropic-version"); got != AnthropicVersion {
				t.Errorf("anthropic-version = %q, want %q", got, AnthropicVersion)
			}
			if got := capturedHeaders.Get("x-api-key"); got != tc.wantXAPIKey {
				t.Errorf("x-api-key = %q, want %q", got, tc.wantXAPIKey)
			}
			if got := capturedHeaders.Get("Authorization"); got != tc.wantAuthHeader {
				t.Errorf("Authorization = %q, want %q", got, tc.wantAuthHeader)
			}
		})
	}
}

func TestThinkingEffortSerializationAndMaxTokensBumping(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name             string
		effort           string
		reqMaxTokens     int
		wantHasThinking  bool
		wantBudgetTokens int
		wantMaxTokens    int
	}{
		{
			name:            "off omits thinking completely and defaults max_tokens",
			effort:          ThinkingOff,
			reqMaxTokens:    0,
			wantHasThinking: false,
			wantMaxTokens:   DefaultMaxTokens,
		},
		{
			name:            "empty effort omits thinking completely",
			effort:          "",
			reqMaxTokens:    4096,
			wantHasThinking: false,
			wantMaxTokens:   4096,
		},
		{
			name:             "low bumps small max_tokens to budget+2048",
			effort:           ThinkingLow,
			reqMaxTokens:     2048,
			wantHasThinking:  true,
			wantBudgetTokens: 2048,
			wantMaxTokens:    4096,
		},
		{
			name:             "medium preserves default 8192 since 8192 == 6144+2048",
			effort:           ThinkingMedium,
			reqMaxTokens:     0,
			wantHasThinking:  true,
			wantBudgetTokens: 6144,
			wantMaxTokens:    8192,
		},
		{
			name:             "high bumps default 8192 to 20480 (budget+4096)",
			effort:           ThinkingHigh,
			reqMaxTokens:     8192,
			wantHasThinking:  true,
			wantBudgetTokens: 16384,
			wantMaxTokens:    20480,
		},
		{
			name:             "high keeps larger max_tokens untouched",
			effort:           ThinkingHigh,
			reqMaxTokens:     32000,
			wantHasThinking:  true,
			wantBudgetTokens: 16384,
			wantMaxTokens:    32000,
		},
		{
			name:             "max bumps default 8192 to 36864 (32768+4096)",
			effort:           ThinkingMax,
			reqMaxTokens:     8192,
			wantHasThinking:  true,
			wantBudgetTokens: 32768,
			wantMaxTokens:    36864,
		},
		{
			name:             "max keeps larger max_tokens untouched",
			effort:           ThinkingMax,
			reqMaxTokens:     40960,
			wantHasThinking:  true,
			wantBudgetTokens: 32768,
			wantMaxTokens:    40960,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var rawBody map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read body: %v", err)
				}
				if err := json.Unmarshal(b, &rawBody); err != nil {
					t.Errorf("unmarshal body: %v", err)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w,
					"event: message_start\n"+
						"data: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-sonnet-4-6\",\"usage\":{\"input_tokens\":5}}}\n\n"+
						"event: message_stop\n"+
						"data: {\"type\":\"message_stop\"}\n\n",
				)
			}))
			defer srv.Close()

			client, err := NewClient(ClientConfig{
				BaseURL:    srv.URL,
				APIKey:     "sk-test-thinking",
				HTTPClient: srv.Client(),
			})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}

			_, err = client.StreamMessage(context.Background(), StreamRequest{
				Model:          "claude-sonnet-4-6",
				MaxTokens:      tc.reqMaxTokens,
				ThinkingEffort: tc.effort,
				Messages: []Message{
					{Role: "user", Content: []ContentBlock{{Type: "text", Text: "check disk"}}},
				},
			}, StreamCallbacks{})
			if err != nil {
				t.Fatalf("StreamMessage: %v", err)
			}

			if streamFlag, ok := rawBody["stream"].(bool); !ok || !streamFlag {
				t.Errorf("stream field = %#v, want true", rawBody["stream"])
			}
			if gotMax, ok := rawBody["max_tokens"].(float64); !ok || int(gotMax) != tc.wantMaxTokens {
				t.Errorf("max_tokens = %#v, want %d", rawBody["max_tokens"], tc.wantMaxTokens)
			}

			thinkingVal, exists := rawBody["thinking"]
			if exists != tc.wantHasThinking {
				t.Fatalf("thinking field exists=%v (val=%#v), want exists=%v", exists, thinkingVal, tc.wantHasThinking)
			}
			if tc.wantHasThinking {
				tm, ok := thinkingVal.(map[string]any)
				if !ok {
					t.Fatalf("thinking field is %T, want object", thinkingVal)
				}
				if tm["type"] != "enabled" {
					t.Errorf("thinking.type = %#v, want \"enabled\"", tm["type"])
				}
				if gotBudget, ok := tm["budget_tokens"].(float64); !ok || int(gotBudget) != tc.wantBudgetTokens {
					t.Errorf("thinking.budget_tokens = %#v, want %d", tm["budget_tokens"], tc.wantBudgetTokens)
				}
			}
		})
	}
}

func TestStreamMessageFullSSEFlow(t *testing.T) {
	t.Parallel()

	ssePayload := strings.Join([]string{
		": keep-alive comment from relay",
		"",
		"event: ping",
		`data: {"type":"ping"}`,
		"",
		"event: message_start",
		`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","usage":{"input_tokens":412,"output_tokens":1}}}`,
		"",
		"event: content_block_start",
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Inspecting host "}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"status first."}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_part_1_"}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_part_2"}}`,
		"",
		"event: content_block_stop",
		`data: {"type":"content_block_stop","index":0}`,
		"",
		"event: content_block_start",
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Let me check "}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"your hosts."}}`,
		"",
		"event: content_block_stop",
		`data: {"type":"content_block_stop","index":1}`,
		"",
		"event: content_block_start",
		`data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_01","name":"read_docker_logs","input":{}}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"host_id\":\"h-1\","}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"tail\":50}"}}`,
		"",
		"event: content_block_stop",
		`data: {"type":"content_block_stop","index":2}`,
		"",
		"event: content_block_start",
		`data: {"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_02","name":"list_hosts","input":{}}}`,
		"",
		"event: content_block_stop",
		`data: {"type":"content_block_stop","index":3}`,
		"",
		"event: message_delta",
		`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":185}}`,
		"",
		"event: message_stop",
		`data: {"type":"message_stop"}`,
		"",
	}, "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		flusher, _ := w.(http.Flusher)
		for _, line := range strings.SplitAfter(ssePayload, "\n") {
			_, _ = io.WriteString(w, line)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:    srv.URL + "/v1",
		APIKey:     "sk-ant-test-stream",
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	var (
		thinkingChunks []string
		textChunks     []string
		toolStarts     []string
	)

	res, err := client.StreamMessage(context.Background(), StreamRequest{
		Model:          "claude-sonnet-4-6",
		System:         "You are an ops assistant.",
		ThinkingEffort: ThinkingMedium,
		Tools: []ToolDef{
			{
				Name:        "read_docker_logs",
				Description: "Read logs",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"host_id":{"type":"string"}}}`),
			},
			{
				Name:        "list_hosts",
				Description: "List hosts",
			},
		},
		Messages: []Message{
			{Role: "user", Content: []ContentBlock{{Type: "text", Text: "Why is nginx down?"}}},
		},
	}, StreamCallbacks{
		OnThinkingDelta: func(delta string) { thinkingChunks = append(thinkingChunks, delta) },
		OnTextDelta:     func(delta string) { textChunks = append(textChunks, delta) },
		OnToolUseStart:  func(id, name string) { toolStarts = append(toolStarts, id+":"+name) },
	})
	if err != nil {
		t.Fatalf("StreamMessage failed: %v", err)
	}

	if res.Model != "claude-sonnet-4-6" {
		t.Errorf("Model = %q, want claude-sonnet-4-6", res.Model)
	}
	if res.StopReason != "tool_use" {
		t.Errorf("StopReason = %q, want tool_use", res.StopReason)
	}
	if res.InputTokens != 412 || res.OutputTokens != 185 {
		t.Errorf("Usage = (%d, %d), want (412, 185)", res.InputTokens, res.OutputTokens)
	}

	if strings.Join(thinkingChunks, "") != "Inspecting host status first." {
		t.Errorf("thinking callbacks = %q", strings.Join(thinkingChunks, ""))
	}
	if strings.Join(textChunks, "") != "Let me check your hosts." {
		t.Errorf("text callbacks = %q", strings.Join(textChunks, ""))
	}
	if len(toolStarts) != 2 || toolStarts[0] != "toolu_01:read_docker_logs" || toolStarts[1] != "toolu_02:list_hosts" {
		t.Errorf("toolStarts = %#v", toolStarts)
	}

	if len(res.Content) != 4 {
		t.Fatalf("len(Content) = %d, want 4", len(res.Content))
	}

	// Block 0: thinking + signature
	if res.Content[0].Type != "thinking" || res.Content[0].Thinking != "Inspecting host status first." || res.Content[0].Signature != "sig_part_1_sig_part_2" {
		t.Errorf("block[0] = %+v", res.Content[0])
	}
	// Block 1: text
	if res.Content[1].Type != "text" || res.Content[1].Text != "Let me check your hosts." {
		t.Errorf("block[1] = %+v", res.Content[1])
	}
	// Block 2: tool_use with streamed JSON
	if res.Content[2].Type != "tool_use" || res.Content[2].ID != "toolu_01" || res.Content[2].Name != "read_docker_logs" {
		t.Errorf("block[2] = %+v", res.Content[2])
	}
	if string(res.Content[2].Input) != `{"host_id":"h-1","tail":50}` {
		t.Errorf("block[2].Input = %s", string(res.Content[2].Input))
	}
	// Block 3: tool_use with empty input -> defaults to "{}"
	if res.Content[3].Type != "tool_use" || res.Content[3].ID != "toolu_02" || res.Content[3].Name != "list_hosts" || string(res.Content[3].Input) != "{}" {
		t.Errorf("block[3] = %+v (input=%s)", res.Content[3], string(res.Content[3].Input))
	}
}

func TestStreamMessageLargePayloadOver100KB(t *testing.T) {
	t.Parallel()

	// Build a >200KB single-line JSON payload to verify no 64KB bufio.Scanner failure.
	largeBody := strings.Repeat("nginx-server-config-line-0123456789\n", 6000) // ~216KB
	inputObj, err := json.Marshal(map[string]string{"content": largeBody})
	if err != nil {
		t.Fatalf("marshal large input: %v", err)
	}
	deltaEvent, err := json.Marshal(map[string]any{
		"type":  "content_block_delta",
		"index": 0,
		"delta": map[string]string{
			"type":         "input_json_delta",
			"partial_json": string(inputObj),
		},
	})
	if err != nil {
		t.Fatalf("marshal delta event: %v", err)
	}
	if len(deltaEvent) <= 100*1024 {
		t.Fatalf("expected >100KB SSE payload, got %d bytes", len(deltaEvent))
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: message_start\r\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-opus-4-6\",\"usage\":{\"input_tokens\":50}}}\r\n\r\n")
		fmt.Fprintf(w, "event: content_block_start\r\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_big\",\"name\":\"write_compose_file\",\"input\":{}}}\r\n\r\n")
		fmt.Fprintf(w, "event: content_block_delta\r\ndata: %s\r\n\r\n", deltaEvent)
		fmt.Fprintf(w, "event: content_block_stop\r\ndata: {\"type\":\"content_block_stop\",\"index\":0}\r\n\r\n")
		fmt.Fprintf(w, "event: message_delta\r\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":9000}}\r\n\r\n")
		fmt.Fprintf(w, "event: message_stop\r\ndata: {\"type\":\"message_stop\"}\r\n\r\n")
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:    srv.URL,
		APIKey:     "sk-large-test",
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	res, err := client.StreamMessage(context.Background(), StreamRequest{
		Model: "claude-opus-4-6",
		Messages: []Message{
			{Role: "user", Content: []ContentBlock{{Type: "text", Text: "write big file"}}},
		},
	}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("StreamMessage failed on >100KB payload: %v", err)
	}
	if len(res.Content) != 1 || res.Content[0].Type != "tool_use" {
		t.Fatalf("unexpected content: %+v", res.Content)
	}
	var decoded struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(res.Content[0].Input, &decoded); err != nil {
		t.Fatalf("unmarshal returned tool_use input: %v", err)
	}
	if decoded.Content != largeBody {
		t.Fatalf("large tool input mismatch: got len %d, want len %d", len(decoded.Content), len(largeBody))
	}
}

func TestStreamMessageErrorsAndSecretRedaction(t *testing.T) {
	t.Parallel()

	secretKey := "sk-ant-super-secret-value-99999"

	cases := []struct {
		name        string
		statusCode  int
		contentType string
		body        string
		wantSubstr  string
		wantType    string
	}{
		{
			name:        "anthropic 401 JSON error redacts echoed key",
			statusCode:  http.StatusUnauthorized,
			contentType: "application/json",
			body:        fmt.Sprintf(`{"type":"error","error":{"type":"authentication_error","message":"invalid key %s provided"}}`, secretKey),
			wantSubstr:  "invalid key [REDACTED] provided",
			wantType:    "authentication_error",
		},
		{
			name:        "openai/new-api 429 JSON error",
			statusCode:  http.StatusTooManyRequests,
			contentType: "application/json",
			body:        `{"error":{"message":"Quota exceeded for token","type":"new_api_error","code":"insufficient_quota"}}`,
			wantSubstr:  "Quota exceeded for token",
			wantType:    "new_api_error",
		},
		{
			name:        "plain text 502 gateway error",
			statusCode:  http.StatusBadGateway,
			contentType: "text/plain",
			body:        "<html><body>502 Bad Gateway " + secretKey + "</body></html>",
			wantSubstr:  "502 Bad Gateway [REDACTED]",
		},
		{
			name:        "SSE mid-stream error event",
			statusCode:  http.StatusOK,
			contentType: "text/event-stream",
			body: "event: message_start\n" +
				`data: {"type":"message_start","message":{"model":"claude-sonnet-4-6","usage":{"input_tokens":10}}}` + "\n\n" +
				"event: error\n" +
				fmt.Sprintf(`data: {"type":"error","error":{"type":"overloaded_error","message":"upstream overloaded (%s)"}}`, secretKey) + "\n\n",
			wantSubstr: "upstream overloaded ([REDACTED])",
			wantType:   "overloaded_error",
		},
		{
			name:        "HTTP 200 JSON error envelope from relay",
			statusCode:  http.StatusOK,
			contentType: "application/json",
			body:        `{"error":{"type":"relay_error","message":"channel unavailable"}}`,
			wantSubstr:  "channel unavailable",
			wantType:    "relay_error",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.statusCode)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()

			client, err := NewClient(ClientConfig{
				BaseURL:    srv.URL,
				APIKey:     secretKey,
				HTTPClient: srv.Client(),
			})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}

			_, err = client.StreamMessage(context.Background(), StreamRequest{
				Model: "claude-sonnet-4-6",
				Messages: []Message{
					{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hello"}}},
				},
			}, StreamCallbacks{})
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !errors.Is(err, ErrAPI) {
				t.Errorf("expected errors.Is(err, ErrAPI), got %T: %v", err, err)
			}
			if strings.Contains(err.Error(), secretKey) {
				t.Fatalf("error leaked raw API key: %s", err.Error())
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Errorf("err.Error() = %q, want substring %q", err.Error(), tc.wantSubstr)
			}
			if tc.wantType != "" {
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.Type != tc.wantType {
					t.Errorf("APIError.Type = %v, want %q", apiErr, tc.wantType)
				}
			}
		})
	}
}

func TestStreamMessageContextCancellation(t *testing.T) {
	t.Parallel()

	firstChunkReceived := make(chan struct{})
	serverReleased := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(serverReleased)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		fmt.Fprint(w,
			"event: message_start\n"+
				`data: {"type":"message_start","message":{"model":"claude-sonnet-4-6","usage":{"input_tokens":12}}}`+"\n\n"+
				"event: content_block_start\n"+
				`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`+"\n\n"+
				"event: content_block_delta\n"+
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}`+"\n\n",
		)
		if flusher != nil {
			flusher.Flush()
		}

		// Hang until client cancels the in-flight HTTP request.
		<-r.Context().Done()
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:    srv.URL,
		APIKey:     "sk-cancel-test",
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var once sync.Once
	go func() {
		<-firstChunkReceived
		cancel()
	}()

	start := time.Now()
	_, err = client.StreamMessage(ctx, StreamRequest{
		Model: "claude-sonnet-4-6",
		Messages: []Message{
			{Role: "user", Content: []ContentBlock{{Type: "text", Text: "stream forever"}}},
		},
	}, StreamCallbacks{
		OnTextDelta: func(delta string) {
			if delta == "partial" {
				once.Do(func() { close(firstChunkReceived) })
			}
		},
	})
	elapsed := time.Since(start)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("cancellation took too long: %v", elapsed)
	}

	select {
	case <-serverReleased:
	case <-time.After(3 * time.Second):
		t.Fatalf("server handler did not observe request cancellation in time")
	}
}

func TestTestConnection(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		var gotBody map[string]any
		var gotAuth string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &gotBody)

			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"msg_ok","type":"message","role":"assistant","model":"claude-sonnet-4-6-20260101","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn"}`)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:        srv.URL + "/relay",
			APIKey:         "sk-relay-bearer",
			AuthHeaderMode: AuthHeaderBearer,
			HTTPClient:     srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res := client.TestConnection(context.Background(), "claude-sonnet-4-6")
		if !res.OK {
			t.Fatalf("TestConnection failed: %+v", res)
		}
		if res.Model != "claude-sonnet-4-6-20260101" {
			t.Errorf("Model = %q, want claude-sonnet-4-6-20260101", res.Model)
		}
		if res.LatencyMs < 0 {
			t.Errorf("LatencyMs = %d, want >= 0", res.LatencyMs)
		}
		if !strings.Contains(res.Message, "OK") {
			t.Errorf("Message = %q, expected reply snippet", res.Message)
		}
		if gotAuth != "Bearer sk-relay-bearer" {
			t.Errorf("Authorization = %q, want Bearer header", gotAuth)
		}
		if _, hasThinking := gotBody["thinking"]; hasThinking {
			t.Errorf("TestConnection must omit thinking field, got %#v", gotBody["thinking"])
		}
		if gotMax, ok := gotBody["max_tokens"].(float64); !ok || int(gotMax) != 16 {
			t.Errorf("max_tokens = %#v, want 16", gotBody["max_tokens"])
		}
		if gotStream, ok := gotBody["stream"].(bool); !ok || gotStream {
			t.Errorf("stream = %#v, want false", gotBody["stream"])
		}
		msgs, ok := gotBody["messages"].([]any)
		if !ok || len(msgs) != 1 {
			t.Fatalf("messages = %#v, want single user message", gotBody["messages"])
		}
		m0 := msgs[0].(map[string]any)
		if m0["role"] != "user" || m0["content"] != "Reply with OK" {
			t.Errorf("message[0] = %#v, want user 'Reply with OK'", m0)
		}
	})

	t.Run("auth failure redacts key", func(t *testing.T) {
		t.Parallel()
		secret := "sk-fail-secret-42"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"error":{"type":"authentication_error","message":"bad key %s"}}`, secret)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     secret,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res := client.TestConnection(context.Background(), "claude-sonnet-4-6")
		if res.OK {
			t.Fatalf("expected OK=false, got %+v", res)
		}
		if strings.Contains(res.Message, secret) {
			t.Fatalf("TestConnection leaked secret: %s", res.Message)
		}
		if !strings.Contains(res.Message, "HTTP 401") || !strings.Contains(res.Message, "[REDACTED]") {
			t.Errorf("unexpected Message: %q", res.Message)
		}
	})
}

func TestContentBlockMarshalJSON(t *testing.T) {
	t.Parallel()

	blocks := []ContentBlock{
		{Type: "thinking", Thinking: "step 1", Signature: "sig_abc"},
		{Type: "text", Text: ""},
		{Type: "tool_use", ID: "toolu_1", Name: "list_hosts"},
		{Type: "tool_result", ToolUseID: "toolu_1", Content: "", IsError: true},
	}

	raw, err := json.Marshal(blocks)
	if err != nil {
		t.Fatalf("Marshal ContentBlocks: %v", err)
	}

	var decoded []map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal back: %v", err)
	}
	if len(decoded) != 4 {
		t.Fatalf("len = %d, want 4", len(decoded))
	}

	if decoded[0]["thinking"] != "step 1" || decoded[0]["signature"] != "sig_abc" {
		t.Errorf("thinking block = %#v", decoded[0])
	}
	if v, ok := decoded[1]["text"]; !ok || v != "" {
		t.Errorf("empty text block must keep text field: %#v", decoded[1])
	}
	inMap, ok := decoded[2]["input"].(map[string]any)
	if !ok || len(inMap) != 0 {
		t.Errorf("empty tool_use input must serialize as {}: %#v", decoded[2])
	}
	if v, ok := decoded[3]["content"]; !ok || v != "" || decoded[3]["is_error"] != true || decoded[3]["tool_use_id"] != "toolu_1" {
		t.Errorf("tool_result block = %#v", decoded[3])
	}
}

func TestStreamMessageRelayQuirks(t *testing.T) {
	t.Parallel()

	t.Run("missing event header and trailing DONE", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w,
				`data: {"type":"message_start","message":{"model":"claude-sonnet-4-6","usage":{"input_tokens":7}}}`+"\n\n"+
					`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Hi "}}`+"\n\n"+
					`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"there"}}`+"\n\n"+
					`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`+"\n\n"+
					`data: [DONE]`+"\n\n",
			)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     "sk-relay",
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		var gotText strings.Builder
		res, err := client.StreamMessage(context.Background(), StreamRequest{
			Model: "claude-sonnet-4-6",
			Messages: []Message{
				{Role: "user", Content: []ContentBlock{{Type: "text", Text: "yo"}}},
			},
		}, StreamCallbacks{
			OnTextDelta: func(d string) { gotText.WriteString(d) },
		})
		if err != nil {
			t.Fatalf("StreamMessage: %v", err)
		}
		if gotText.String() != "Hi there" {
			t.Errorf("streamed text = %q, want %q", gotText.String(), "Hi there")
		}
		if len(res.Content) != 1 || res.Content[0].Text != "Hi there" {
			t.Errorf("Content = %+v", res.Content)
		}
		if res.StopReason != "end_turn" || res.InputTokens != 7 || res.OutputTokens != 3 {
			t.Errorf("unexpected result metadata: %+v", res)
		}
	})

	t.Run("non-streaming JSON 200 fallback", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"type":"message","model":"claude-sonnet-4-6","stop_reason":"end_turn","usage":{"input_tokens":11,"output_tokens":4},"content":[{"type":"text","text":"fallback ok"}]}`)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     "sk-relay-json",
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		var gotText string
		res, err := client.StreamMessage(context.Background(), StreamRequest{
			Model: "claude-sonnet-4-6",
			Messages: []Message{
				{Role: "user", Content: []ContentBlock{{Type: "text", Text: "ping"}}},
			},
		}, StreamCallbacks{
			OnTextDelta: func(d string) { gotText += d },
		})
		if err != nil {
			t.Fatalf("StreamMessage: %v", err)
		}
		if gotText != "fallback ok" || len(res.Content) != 1 || res.Content[0].Text != "fallback ok" {
			t.Errorf("unexpected fallback result: text=%q res=%+v", gotText, res)
		}
	})
}

func TestNormalizeModelsURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{
			name:  "empty defaults to official anthropic models",
			input: "",
			want:  "https://api.anthropic.com/v1/models",
		},
		{
			name:  "whitespace defaults to official anthropic models",
			input: "  \n\t ",
			want:  "https://api.anthropic.com/v1/models",
		},
		{
			name:  "bare host",
			input: "https://api.anthropic.com",
			want:  "https://api.anthropic.com/v1/models",
		},
		{
			name:  "bare host with trailing slashes",
			input: "https://api.anthropic.com///",
			want:  "https://api.anthropic.com/v1/models",
		},
		{
			name:  "host with /v1",
			input: "https://api.anthropic.com/v1",
			want:  "https://api.anthropic.com/v1/models",
		},
		{
			name:  "host with /v1/",
			input: "https://api.anthropic.com/v1/",
			want:  "https://api.anthropic.com/v1/models",
		},
		{
			name:  "full messages url stripped to models",
			input: "https://api.anthropic.com/v1/messages",
			want:  "https://api.anthropic.com/v1/models",
		},
		{
			name:  "full messages url with trailing slash",
			input: "https://api.anthropic.com/v1/messages/",
			want:  "https://api.anthropic.com/v1/models",
		},
		{
			name:  "already ends with /v1/models",
			input: "https://api.anthropic.com/v1/models",
			want:  "https://api.anthropic.com/v1/models",
		},
		{
			name:  "already ends with /v1/models/",
			input: "https://api.anthropic.com/v1/models/",
			want:  "https://api.anthropic.com/v1/models",
		},
		{
			name:  "relay subpath",
			input: "https://relay.example.com/anthropic/",
			want:  "https://relay.example.com/anthropic/v1/models",
		},
		{
			name:  "relay subpath with /v1",
			input: "https://relay.example.com/anthropic/v1",
			want:  "https://relay.example.com/anthropic/v1/models",
		},
		{
			name:  "relay subpath with /v1/messages",
			input: "https://relay.example.com/anthropic/v1/messages",
			want:  "https://relay.example.com/anthropic/v1/models",
		},
		{
			name:  "relay subpath with /v1/models",
			input: "https://relay.example.com/anthropic/v1/models",
			want:  "https://relay.example.com/anthropic/v1/models",
		},
		{
			name:  "host with bare /messages",
			input: "https://relay.example.com/messages",
			want:  "https://relay.example.com/v1/models",
		},
		{
			name:  "path ending in /v10 does not match /v1",
			input: "https://relay.example.com/v10",
			want:  "https://relay.example.com/v10/v1/models",
		},
		{
			name:    "invalid scheme",
			input:   "ftp://api.anthropic.com",
			wantErr: true,
		},
		{
			name:    "missing host",
			input:   "https:///v1/models",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeModelsURL(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeModelsURL(%q) = %q, want error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeModelsURL(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeModelsURL(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestListModels(t *testing.T) {
	t.Parallel()

	t.Run("anthropic format with x-api-key and messages URL stripped", func(t *testing.T) {
		t.Parallel()
		var gotMethod, gotPath string
		var gotHeaders http.Header

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotHeaders = r.Header.Clone()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{
				"data": [
					{"type":"model","id":"claude-3-5-sonnet-20241022","display_name":"Claude 3.5 Sonnet"},
					{"type":"model","id":"claude-sonnet-4-6","display_name":"Claude Sonnet 4.6"},
					{"type":"model","id":"claude-opus-4-6","display_name":"Claude Opus 4.6"},
					{"type":"model","id":"claude-sonnet-4-5","display_name":"Claude Sonnet 4.5"}
				],
				"has_more": false
			}`)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:        srv.URL + "/v1/messages",
			APIKey:         "sk-ant-models-test",
			AuthHeaderMode: AuthHeaderXAPIKey,
			HTTPClient:     srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res := client.ListModels(context.Background())
		if !res.OK {
			t.Fatalf("ListModels failed: %+v", res)
		}
		if gotMethod != http.MethodGet {
			t.Errorf("method = %q, want GET", gotMethod)
		}
		if gotPath != "/v1/models" {
			t.Errorf("path = %q, want /v1/models", gotPath)
		}
		if gotHeaders.Get("Accept") != "application/json" {
			t.Errorf("Accept = %q, want application/json", gotHeaders.Get("Accept"))
		}
		if gotHeaders.Get("anthropic-version") != AnthropicVersion {
			t.Errorf("anthropic-version = %q, want %q", gotHeaders.Get("anthropic-version"), AnthropicVersion)
		}
		if gotHeaders.Get("x-api-key") != "sk-ant-models-test" {
			t.Errorf("x-api-key = %q, want key", gotHeaders.Get("x-api-key"))
		}
		if gotHeaders.Get("Authorization") != "" {
			t.Errorf("Authorization should be empty in x-api-key mode, got %q", gotHeaders.Get("Authorization"))
		}

		wantIDs := []string{
			"claude-sonnet-4-6",
			"claude-sonnet-4-5",
			"claude-opus-4-6",
			"claude-3-5-sonnet-20241022",
		}
		if len(res.Models) != len(wantIDs) {
			t.Fatalf("got %d models (%+v), want %d", len(res.Models), res.Models, len(wantIDs))
		}
		for i, id := range wantIDs {
			if res.Models[i].ID != id {
				t.Errorf("models[%d].ID = %q, want %q (all=%+v)", i, res.Models[i].ID, id, res.Models)
			}
		}
		if res.Models[0].DisplayName != "Claude Sonnet 4.6" {
			t.Errorf("models[0].DisplayName = %q, want Claude Sonnet 4.6", res.Models[0].DisplayName)
		}
	})

	t.Run("openai/new-api format with bearer, dedup, and natural+alpha sorting", func(t *testing.T) {
		t.Parallel()
		var gotAuth, gotPath string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{
				"object": "list",
				"data": [
					{"id":"gpt-4o","object":"model","owned_by":"openai"},
					{"id":"deepseek-chat","object":"model","owned_by":"deepseek"},
					{"id":"claude-sonnet-4-6","object":"model","owned_by":"anthropic"},
					{"id":"claude-sonnet-4-10","object":"model","owned_by":"anthropic"},
					{"id":"claude-sonnet-4-6","object":"model","display_name":"Claude Sonnet 4.6"},
					{"id":"gemini-2.5-pro","object":"model","owned_by":"google"},
					{"id":"  ","object":"model","owned_by":"invalid"},
					{"id":"claude-3-7-sonnet-20250219","object":"model","owned_by":"anthropic"}
				]
			}`)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:        srv.URL + "/relay",
			APIKey:         "sk-newapi-bearer",
			AuthHeaderMode: AuthHeaderBearer,
			HTTPClient:     srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res := client.ListModels(context.Background())
		if !res.OK {
			t.Fatalf("ListModels failed: %+v", res)
		}
		if gotPath != "/relay/v1/models" {
			t.Errorf("path = %q, want /relay/v1/models", gotPath)
		}
		if gotAuth != "Bearer sk-newapi-bearer" {
			t.Errorf("Authorization = %q, want Bearer header", gotAuth)
		}

		wantIDs := []string{
			"claude-sonnet-4-10",
			"claude-sonnet-4-6",
			"claude-3-7-sonnet-20250219",
			"deepseek-chat",
			"gemini-2.5-pro",
			"gpt-4o",
		}
		if len(res.Models) != len(wantIDs) {
			t.Fatalf("got %d models (%+v), want %d", len(res.Models), res.Models, len(wantIDs))
		}
		for i, id := range wantIDs {
			if res.Models[i].ID != id {
				t.Errorf("models[%d].ID = %q, want %q", i, res.Models[i].ID, id)
			}
		}
		// Duplicate claude-sonnet-4-6 should preserve owned_by and merge display_name.
		if res.Models[1].OwnedBy != "anthropic" || res.Models[1].DisplayName != "Claude Sonnet 4.6" {
			t.Errorf("merged duplicate metadata = %+v", res.Models[1])
		}
		if res.Models[5].OwnedBy != "openai" {
			t.Errorf("gpt-4o OwnedBy = %q, want openai", res.Models[5].OwnedBy)
		}
	})

	t.Run("non-2xx error redacts API key", func(t *testing.T) {
		t.Parallel()
		secret := "sk-models-secret-98765"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"error":{"type":"authentication_error","message":"invalid token %s"}}`, secret)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     secret,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res := client.ListModels(context.Background())
		if res.OK {
			t.Fatalf("expected OK=false, got %+v", res)
		}
		if res.Models == nil || len(res.Models) != 0 {
			t.Errorf("expected empty non-nil models slice, got %#v", res.Models)
		}
		if strings.Contains(res.Message, secret) {
			t.Fatalf("ListModels leaked secret: %s", res.Message)
		}
		if !strings.Contains(res.Message, "HTTP 401") || !strings.Contains(res.Message, "[REDACTED]") {
			t.Errorf("unexpected error message: %q", res.Message)
		}
	})

	t.Run("HTTP 200 embedded relay error", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"error":{"type":"new_api_error","message":"models endpoint disabled"}}`)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     "sk-relay-err",
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res := client.ListModels(context.Background())
		if res.OK {
			t.Fatalf("expected OK=false, got %+v", res)
		}
		if !strings.Contains(res.Message, "models endpoint disabled") {
			t.Errorf("unexpected error message: %q", res.Message)
		}
	})
}
