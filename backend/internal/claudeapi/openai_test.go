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
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeOpenAIChatURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{
			name:  "empty defaults to official openai",
			input: "",
			want:  "https://api.openai.com/v1/chat/completions",
		},
		{
			name:  "whitespace defaults to official openai",
			input: "  \t\n ",
			want:  "https://api.openai.com/v1/chat/completions",
		},
		{
			name:  "bare openai host",
			input: "https://api.openai.com",
			want:  "https://api.openai.com/v1/chat/completions",
		},
		{
			name:  "bare host with trailing slashes",
			input: "https://api.openai.com///",
			want:  "https://api.openai.com/v1/chat/completions",
		},
		{
			name:  "host with /v1 does not duplicate /v1",
			input: "https://api.openai.com/v1",
			want:  "https://api.openai.com/v1/chat/completions",
		},
		{
			name:  "host with /v1/",
			input: "https://api.openai.com/v1/",
			want:  "https://api.openai.com/v1/chat/completions",
		},
		{
			name:  "relay already ending with /v1/chat/completions",
			input: "https://relay.example.com/v1/chat/completions",
			want:  "https://relay.example.com/v1/chat/completions",
		},
		{
			name:  "relay ending with /v1/chat/completions/",
			input: "https://relay.example.com/v1/chat/completions/",
			want:  "https://relay.example.com/v1/chat/completions",
		},
		{
			name:  "deepseek direct /chat/completions kept as-is",
			input: "https://api.deepseek.com/chat/completions",
			want:  "https://api.deepseek.com/chat/completions",
		},
		{
			name:  "ollama local http /v1",
			input: "http://host:11434/v1",
			want:  "http://host:11434/v1/chat/completions",
		},
		{
			name:  "relay with subpath without /v1",
			input: "https://relay.example.com/openai",
			want:  "https://relay.example.com/openai/v1/chat/completions",
		},
		{
			name:  "relay with subpath and /v1",
			input: "https://relay.example.com/openai/v1",
			want:  "https://relay.example.com/openai/v1/chat/completions",
		},
		{
			name:  "switched from anthropic /v1/messages",
			input: "https://relay.example.com/v1/messages",
			want:  "https://relay.example.com/v1/chat/completions",
		},
		{
			name:    "invalid scheme",
			input:   "ftp://api.openai.com/v1",
			wantErr: true,
		},
		{
			name:    "missing host",
			input:   "https:///v1/chat/completions",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeOpenAIChatURL(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeOpenAIChatURL(%q) = %q, want error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeOpenAIChatURL(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeOpenAIChatURL(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestNormalizeBaseURLAndModelsChatStrip(t *testing.T) {
	t.Parallel()

	if got, err := NormalizeBaseURL("https://relay.example.com/v1", APIFormatAnthropic); err != nil || got != "https://relay.example.com/v1/messages" {
		t.Fatalf("NormalizeBaseURL anthropic = (%q, %v)", got, err)
	}
	if got, err := NormalizeBaseURL("https://relay.example.com/v1", APIFormatOpenAI); err != nil || got != "https://relay.example.com/v1/chat/completions" {
		t.Fatalf("NormalizeBaseURL openai = (%q, %v)", got, err)
	}
	if got, err := NormalizeBaseURL("", APIFormatOpenAI); err != nil || got != "https://api.openai.com/v1/chat/completions" {
		t.Fatalf("NormalizeBaseURL empty openai = (%q, %v)", got, err)
	}
	if _, err := NormalizeBaseURL("https://relay.example.com", "invalid-proto"); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("NormalizeBaseURL invalid format err = %v, want ErrInvalidConfig", err)
	}
	if got, err := NormalizeModelsURL("https://relay.example.com/v1/chat/completions/"); err != nil || got != "https://relay.example.com/v1/models" {
		t.Fatalf("NormalizeModelsURL from chat/completions = (%q, %v)", got, err)
	}
}

func TestNewClientOpenAIValidationAndAuthDefaults(t *testing.T) {
	t.Parallel()

	if _, err := NewClient(ClientConfig{APIKey: "sk-test", APIFormat: "xml"}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for bad apiFormat, got %v", err)
	}

	cDefault, err := NewClient(ClientConfig{
		APIKey:    "sk-openai-default",
		APIFormat: APIFormatOpenAI,
	})
	if err != nil {
		t.Fatalf("NewClient openai default: %v", err)
	}
	if cDefault.authHeaderMode != AuthHeaderBearer {
		t.Errorf("default openai authHeaderMode = %q, want %q", cDefault.authHeaderMode, AuthHeaderBearer)
	}
	if cDefault.modelsURL != "https://api.openai.com/v1/models" {
		t.Errorf("default openai modelsURL = %q, want https://api.openai.com/v1/models", cDefault.modelsURL)
	}
}

func TestOpenAIStreamSSEThinkingTextToolCallsAndHistoryRoundTrip(t *testing.T) {
	t.Parallel()

	var (
		capturedPath    string
		capturedHeaders http.Header
		capturedReq     map[string]any
	)

	sseStream := strings.Join([]string{
		": keep-alive",
		"",
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"deepseek-reasoner","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"Checking "},"finish_reason":null}]}`,
		"",
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"deepseek-reasoner","choices":[{"index":0,"delta":{"reasoning":"docker logs."},"finish_reason":null}]}`,
		"",
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"deepseek-reasoner","choices":[{"index":0,"delta":{"content":"Inspecting "},"finish_reason":null}]}`,
		"",
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"deepseek-reasoner","choices":[{"index":0,"delta":{"content":"container now."},"finish_reason":null}]}`,
		"",
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"deepseek-reasoner","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_logs_1","type":"function","function":{"name":"read_docker_logs","arguments":"{\"host_id\":"}}]},"finish_reason":null}]}`,
		"",
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"deepseek-reasoner","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"h-1\",\"tail\":100}"}},{"index":1,"id":"call_hosts_2","type":"function","function":{"name":"list_hosts","arguments":""}}]},"finish_reason":null}]}`,
		"",
		// Deliberately send finish_reason:"stop" to verify tool_calls forces StopReason="tool_use".
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"deepseek-reasoner","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		"",
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"deepseek-reasoner","choices":[],"usage":{"prompt_tokens":321,"completion_tokens":89}}`,
		"",
		`data: [DONE]`,
		"",
	}, "\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedHeaders = r.Header.Clone()
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &capturedReq)

		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		flusher, _ := w.(http.Flusher)
		for _, line := range strings.SplitAfter(sseStream, "\n") {
			_, _ = io.WriteString(w, line)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:    srv.URL + "/v1",
		APIKey:     "sk-openai-stream-key",
		APIFormat:  APIFormatOpenAI,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	var (
		thinkingParts []string
		textParts     []string
		toolStarts    []string
	)

	res, err := client.StreamMessage(context.Background(), StreamRequest{
		Model:     "deepseek-reasoner",
		System:    "You are an ops assistant.",
		MaxTokens: 4096,
		Tools: []ToolDef{
			{
				Name:        "read_docker_logs",
				Description: "Read container logs",
				InputSchema: json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"host_id":{"type":"string"}}}`),
			},
			{
				Name:        "list_hosts",
				Description: "List hosts",
				InputSchema: json.RawMessage(`{"type":"object"}`),
			},
		},
		Messages: []Message{
			{
				Role: "user",
				Content: []ContentBlock{
					{Type: "text", Text: "Check host h-1"},
				},
			},
			{
				Role: "assistant",
				Content: []ContentBlock{
					{Type: "thinking", Thinking: "internal thought", Signature: "sig_123"},
					{Type: "text", Text: "Listing hosts first."},
					{Type: "tool_use", ID: "call_prev_1", Name: "list_hosts", Input: json.RawMessage(`{}`)},
				},
			},
			{
				Role: "user",
				Content: []ContentBlock{
					{Type: "tool_result", ToolUseID: "call_prev_1", Content: `{"hosts":["h-1"]}`},
					{Type: "text", Text: "Now inspect docker logs."},
				},
			},
		},
	}, StreamCallbacks{
		OnThinkingDelta: func(d string) { thinkingParts = append(thinkingParts, d) },
		OnTextDelta:     func(d string) { textParts = append(textParts, d) },
		OnToolUseStart:  func(id, name string) { toolStarts = append(toolStarts, id+":"+name) },
	})
	if err != nil {
		t.Fatalf("StreamMessage openai: %v", err)
	}

	// Verify wire request format & headers.
	if capturedPath != "/v1/chat/completions" {
		t.Errorf("path = %q, want /v1/chat/completions", capturedPath)
	}
	if got := capturedHeaders.Get("Authorization"); got != "Bearer sk-openai-stream-key" {
		t.Errorf("Authorization = %q, want Bearer header", got)
	}
	if got := capturedHeaders.Get("anthropic-version"); got != "" {
		t.Errorf("anthropic-version must be omitted for openai, got %q", got)
	}
	if got := capturedHeaders.Get("x-api-key"); got != "" {
		t.Errorf("x-api-key must be empty in default openai bearer mode, got %q", got)
	}

	// Verify stream_options.include_usage sent.
	so, ok := capturedReq["stream_options"].(map[string]any)
	if !ok || so["include_usage"] != true {
		t.Errorf("stream_options = %#v, want include_usage:true", capturedReq["stream_options"])
	}

	// Verify translated messages: system, user, assistant(tool_calls, no thinking), tool, user.
	msgs, ok := capturedReq["messages"].([]any)
	if !ok || len(msgs) != 5 {
		t.Fatalf("translated messages len = %d (%#v), want 5", len(msgs), capturedReq["messages"])
	}
	if msgs[0].(map[string]any)["role"] != "system" {
		t.Errorf("msg[0] = %#v, want system", msgs[0])
	}
	asstMsg := msgs[2].(map[string]any)
	if asstMsg["role"] != "assistant" || asstMsg["content"] != "Listing hosts first." {
		t.Errorf("msg[2] = %#v", asstMsg)
	}
	asstTCs, ok := asstMsg["tool_calls"].([]any)
	if !ok || len(asstTCs) != 1 {
		t.Fatalf("msg[2].tool_calls = %#v, want 1", asstMsg["tool_calls"])
	}
	tc0 := asstTCs[0].(map[string]any)
	if tc0["id"] != "call_prev_1" || tc0["function"].(map[string]any)["arguments"] != "{}" {
		t.Errorf("msg[2].tool_calls[0] = %#v", tc0)
	}
	toolResMsg := msgs[3].(map[string]any)
	if toolResMsg["role"] != "tool" || toolResMsg["tool_call_id"] != "call_prev_1" || toolResMsg["content"] != `{"hosts":["h-1"]}` {
		t.Errorf("msg[3] = %#v, want tool_result message", toolResMsg)
	}
	if msgs[4].(map[string]any)["role"] != "user" || msgs[4].(map[string]any)["content"] != "Now inspect docker logs." {
		t.Errorf("msg[4] = %#v, want trailing user text", msgs[4])
	}

	// Verify sanitized tool schemas ($schema removed, properties ensured).
	wireTools, ok := capturedReq["tools"].([]any)
	if !ok || len(wireTools) != 2 {
		t.Fatalf("wire tools = %#v, want 2", capturedReq["tools"])
	}
	fn0Params := wireTools[0].(map[string]any)["function"].(map[string]any)["parameters"].(map[string]any)
	if _, hasSchema := fn0Params["$schema"]; hasSchema {
		t.Errorf("tool[0] parameters should strip $schema: %#v", fn0Params)
	}
	fn1Params := wireTools[1].(map[string]any)["function"].(map[string]any)["parameters"].(map[string]any)
	if _, hasProps := fn1Params["properties"]; !hasProps {
		t.Errorf("tool[1] parameters should ensure properties: %#v", fn1Params)
	}

	// Verify streamed callbacks and final StreamResult.
	if strings.Join(thinkingParts, "") != "Checking docker logs." {
		t.Errorf("thinking callbacks = %q", strings.Join(thinkingParts, ""))
	}
	if strings.Join(textParts, "") != "Inspecting container now." {
		t.Errorf("text callbacks = %q", strings.Join(textParts, ""))
	}
	if len(toolStarts) != 2 || toolStarts[0] != "call_logs_1:read_docker_logs" || toolStarts[1] != "call_hosts_2:list_hosts" {
		t.Errorf("toolStarts = %#v", toolStarts)
	}
	if res.Model != "deepseek-reasoner" {
		t.Errorf("Model = %q, want deepseek-reasoner", res.Model)
	}
	if res.StopReason != "tool_use" {
		t.Errorf("StopReason = %q, want tool_use", res.StopReason)
	}
	if res.InputTokens != 321 || res.OutputTokens != 89 {
		t.Errorf("Usage = (%d, %d), want (321, 89)", res.InputTokens, res.OutputTokens)
	}
	if len(res.Content) != 4 {
		t.Fatalf("len(Content) = %d (%+v), want 4", len(res.Content), res.Content)
	}
	if res.Content[0].Type != "thinking" || res.Content[0].Thinking != "Checking docker logs." {
		t.Errorf("block[0] = %+v", res.Content[0])
	}
	if res.Content[1].Type != "text" || res.Content[1].Text != "Inspecting container now." {
		t.Errorf("block[1] = %+v", res.Content[1])
	}
	if res.Content[2].Type != "tool_use" || res.Content[2].ID != "call_logs_1" || res.Content[2].Name != "read_docker_logs" || string(res.Content[2].Input) != `{"host_id":"h-1","tail":100}` {
		t.Errorf("block[2] = %+v (input=%s)", res.Content[2], string(res.Content[2].Input))
	}
	if res.Content[3].Type != "tool_use" || res.Content[3].ID != "call_hosts_2" || res.Content[3].Name != "list_hosts" || string(res.Content[3].Input) != "{}" {
		t.Errorf("block[3] = %+v (input=%s)", res.Content[3], string(res.Content[3].Input))
	}
}

func TestOpenAIStreamOptions400AutoRetry(t *testing.T) {
	t.Parallel()

	t.Run("retries once without stream_options on HTTP 400 mentioning stream_options", func(t *testing.T) {
		t.Parallel()
		var attempts atomic.Int32
		var secondHasStreamOptions bool

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := attempts.Add(1)
			b, _ := io.ReadAll(r.Body)
			var reqMap map[string]any
			_ = json.Unmarshal(b, &reqMap)

			if n == 1 {
				if _, ok := reqMap["stream_options"]; !ok {
					t.Errorf("attempt 1 expected stream_options to be present")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":{"message":"Unknown parameter: 'stream_options' is not supported by this provider","type":"invalid_request_error"}}`)
				return
			}

			_, secondHasStreamOptions = reqMap["stream_options"]
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w,
				`data: {"id":"chatcmpl-retry","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"Recovered!"},"finish_reason":null}]}`+"\n\n"+
					`data: {"id":"chatcmpl-retry","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`+"\n\n"+
					`data: [DONE]`+"\n\n",
			)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     "sk-retry-test",
			APIFormat:  APIFormatOpenAI,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res, err := client.StreamMessage(context.Background(), StreamRequest{
			Model: "gpt-4o",
			Messages: []Message{
				{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hello"}}},
			},
		}, StreamCallbacks{})
		if err != nil {
			t.Fatalf("StreamMessage retry failed: %v", err)
		}
		if attempts.Load() != 2 {
			t.Errorf("attempts = %d, want 2", attempts.Load())
		}
		if secondHasStreamOptions {
			t.Errorf("second attempt must omit stream_options")
		}
		if res.StopReason != "max_tokens" {
			t.Errorf("StopReason = %q, want max_tokens", res.StopReason)
		}
		if len(res.Content) != 1 || res.Content[0].Text != "Recovered!" {
			t.Errorf("Content = %+v", res.Content)
		}
	})

	t.Run("unrelated HTTP 400 does not retry and redacts key", func(t *testing.T) {
		t.Parallel()
		secret := "sk-openai-400-secret"
		var attempts atomic.Int32

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"error":{"message":"invalid model for key %s","type":"invalid_request_error"}}`, secret)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     secret,
			APIFormat:  APIFormatOpenAI,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		_, err = client.StreamMessage(context.Background(), StreamRequest{
			Model: "nonexistent-model",
			Messages: []Message{
				{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hello"}}},
			},
		}, StreamCallbacks{})
		if !errors.Is(err, ErrAPI) {
			t.Fatalf("expected ErrAPI, got %v", err)
		}
		if attempts.Load() != 1 {
			t.Errorf("attempts = %d, want 1", attempts.Load())
		}
		if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "[REDACTED]") {
			t.Errorf("secret redaction failed: %q", err.Error())
		}
	})
}

func TestOpenAIStreamLargePayloadAndContextCancel(t *testing.T) {
	t.Parallel()

	t.Run("single SSE line >150KB", func(t *testing.T) {
		t.Parallel()
		bigText := strings.Repeat("server-log-line-0123456789\n", 6000) // ~162KB
		argJSON, _ := json.Marshal(map[string]string{"content": bigText})
		chunkJSON, _ := json.Marshal(map[string]any{
			"model": "gpt-4o",
			"choices": []map[string]any{
				{
					"index": 0,
					"delta": map[string]any{
						"tool_calls": []map[string]any{
							{
								"index": 0,
								"id":    "call_big",
								"type":  "function",
								"function": map[string]any{
									"name":      "write_compose_file",
									"arguments": string(argJSON),
								},
							},
						},
					},
					"finish_reason": "tool_calls",
				},
			},
		})
		if len(chunkJSON) <= 150*1024 {
			t.Fatalf("expected >150KB chunk, got %d", len(chunkJSON))
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunkJSON)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     "sk-big-openai",
			APIFormat:  APIFormatOpenAI,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res, err := client.StreamMessage(context.Background(), StreamRequest{
			Model: "gpt-4o",
			Messages: []Message{
				{Role: "user", Content: []ContentBlock{{Type: "text", Text: "big"}}},
			},
		}, StreamCallbacks{})
		if err != nil {
			t.Fatalf("StreamMessage large openai payload: %v", err)
		}
		if len(res.Content) != 1 || res.Content[0].Type != "tool_use" {
			t.Fatalf("unexpected content: %+v", res.Content)
		}
		var decoded struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(res.Content[0].Input, &decoded); err != nil || decoded.Content != bigText {
			t.Fatalf("decoded large content mismatch (err=%v, len=%d vs %d)", err, len(decoded.Content), len(bigText))
		}
	})

	t.Run("mid-stream cancellation", func(t *testing.T) {
		t.Parallel()
		firstChunk := make(chan struct{})
		serverDone := make(chan struct{})

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer close(serverDone)
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			fmt.Fprint(w, `data: {"model":"gpt-4o","choices":[{"index":0,"delta":{"content":"part"},"finish_reason":null}]}`+"\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			<-r.Context().Done()
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     "sk-cancel-openai",
			APIFormat:  APIFormatOpenAI,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var once sync.Once
		go func() {
			<-firstChunk
			cancel()
		}()

		_, err = client.StreamMessage(ctx, StreamRequest{
			Model: "gpt-4o",
			Messages: []Message{
				{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hang"}}},
			},
		}, StreamCallbacks{
			OnTextDelta: func(d string) {
				if d == "part" {
					once.Do(func() { close(firstChunk) })
				}
			},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		select {
		case <-serverDone:
		case <-time.After(3 * time.Second):
			t.Fatalf("server handler did not release on cancel")
		}
	})
}

func TestOpenAIStreamFallbackAndMidStreamError(t *testing.T) {
	t.Parallel()

	t.Run("non-streaming JSON 200 fallback", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"model":"gpt-4o","choices":[{"message":{"reasoning_content":"step 1","content":"done","tool_calls":[{"id":"call_1","type":"function","function":{"name":"list_hosts","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":15,"completion_tokens":8}}`)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     "sk-json-fallback",
			APIFormat:  APIFormatOpenAI,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		var gotThink, gotText, gotTool string
		res, err := client.StreamMessage(context.Background(), StreamRequest{
			Model: "gpt-4o",
			Messages: []Message{
				{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hi"}}},
			},
		}, StreamCallbacks{
			OnThinkingDelta: func(d string) { gotThink += d },
			OnTextDelta:     func(d string) { gotText += d },
			OnToolUseStart:  func(id, name string) { gotTool = id + ":" + name },
		})
		if err != nil {
			t.Fatalf("StreamMessage fallback: %v", err)
		}
		if gotThink != "step 1" || gotText != "done" || gotTool != "call_1:list_hosts" {
			t.Errorf("callbacks = (%q, %q, %q)", gotThink, gotText, gotTool)
		}
		if res.StopReason != "tool_use" || res.InputTokens != 15 || res.OutputTokens != 8 || len(res.Content) != 3 {
			t.Errorf("unexpected fallback result: %+v", res)
		}
	})

	t.Run("mid-stream SSE error redacts key", func(t *testing.T) {
		t.Parallel()
		secret := "sk-midstream-secret-77"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"error\":{\"type\":\"rate_limit\",\"message\":\"blocked key %s\"}}\n\n", secret)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     secret,
			APIFormat:  APIFormatOpenAI,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		_, err = client.StreamMessage(context.Background(), StreamRequest{
			Model: "gpt-4o",
			Messages: []Message{
				{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hi"}}},
			},
		}, StreamCallbacks{})
		if !errors.Is(err, ErrAPI) {
			t.Fatalf("expected ErrAPI, got %v", err)
		}
		if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "[REDACTED]") {
			t.Errorf("secret leaked or not redacted: %q", err.Error())
		}
	})
}

func TestOpenAITestConnection(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		var (
			gotPath    string
			gotHeaders http.Header
			gotBody    map[string]any
		)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotHeaders = r.Header.Clone()
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &gotBody)

			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"chatcmpl-test","model":"gpt-4o-2026","choices":[{"index":0,"message":{"role":"assistant","content":"OK."},"finish_reason":"stop"}]}`)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL + "/v1",
			APIKey:     "sk-openai-conn-test",
			APIFormat:  APIFormatOpenAI,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res := client.TestConnection(context.Background(), "gpt-4o")
		if !res.OK {
			t.Fatalf("TestConnection openai failed: %+v", res)
		}
		if gotPath != "/v1/chat/completions" {
			t.Errorf("path = %q, want /v1/chat/completions", gotPath)
		}
		if gotHeaders.Get("Authorization") != "Bearer sk-openai-conn-test" {
			t.Errorf("Authorization = %q", gotHeaders.Get("Authorization"))
		}
		if gotHeaders.Get("anthropic-version") != "" {
			t.Errorf("anthropic-version should be omitted, got %q", gotHeaders.Get("anthropic-version"))
		}
		if res.Model != "gpt-4o-2026" {
			t.Errorf("Model = %q, want gpt-4o-2026", res.Model)
		}
		if !strings.Contains(res.Message, "OK.") {
			t.Errorf("Message = %q, want reply snippet", res.Message)
		}
		if maxTok, ok := gotBody["max_tokens"].(float64); !ok || int(maxTok) != 16 {
			t.Errorf("max_tokens = %#v, want 16", gotBody["max_tokens"])
		}
		if stream, ok := gotBody["stream"].(bool); !ok || stream {
			t.Errorf("stream = %#v, want false", gotBody["stream"])
		}
		msgs := gotBody["messages"].([]any)
		m0 := msgs[0].(map[string]any)
		if m0["role"] != "user" || m0["content"] != "Reply OK." {
			t.Errorf("message[0] = %#v, want user 'Reply OK.'", m0)
		}
	})

	t.Run("failure redacts key", func(t *testing.T) {
		t.Parallel()
		secret := "sk-openai-fail-secret"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"error":{"message":"Incorrect API key provided: %s","type":"invalid_request_error"}}`, secret)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL,
			APIKey:     secret,
			APIFormat:  APIFormatOpenAI,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res := client.TestConnection(context.Background(), "gpt-4o")
		if res.OK {
			t.Fatalf("expected OK=false, got %+v", res)
		}
		if strings.Contains(res.Message, secret) || !strings.Contains(res.Message, "[REDACTED]") {
			t.Errorf("secret redaction failed: %q", res.Message)
		}
	})
}

func TestOpenAIListModelsHeadersAndURL(t *testing.T) {
	t.Parallel()

	t.Run("default bearer and skips anthropic-version", func(t *testing.T) {
		t.Parallel()
		var gotPath string
		var gotHeaders http.Header

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotHeaders = r.Header.Clone()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"gpt-4o","owned_by":"openai"},{"id":"deepseek-reasoner","owned_by":"deepseek"}]}`)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:    srv.URL + "/v1/chat/completions",
			APIKey:     "sk-openai-models",
			APIFormat:  APIFormatOpenAI,
			HTTPClient: srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res := client.ListModels(context.Background())
		if !res.OK {
			t.Fatalf("ListModels openai failed: %+v", res)
		}
		if gotPath != "/v1/models" {
			t.Errorf("path = %q, want /v1/models", gotPath)
		}
		if gotHeaders.Get("Authorization") != "Bearer sk-openai-models" {
			t.Errorf("Authorization = %q", gotHeaders.Get("Authorization"))
		}
		if gotHeaders.Get("x-api-key") != "" {
			t.Errorf("x-api-key must be empty, got %q", gotHeaders.Get("x-api-key"))
		}
		if gotHeaders.Get("anthropic-version") != "" {
			t.Errorf("anthropic-version must be omitted for openai, got %q", gotHeaders.Get("anthropic-version"))
		}
		if len(res.Models) != 2 || res.Models[0].ID != "deepseek-reasoner" || res.Models[1].ID != "gpt-4o" {
			t.Errorf("models = %+v", res.Models)
		}
	})

	t.Run("explicit x-api-key honored and still skips anthropic-version", func(t *testing.T) {
		t.Parallel()
		var gotHeaders http.Header

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotHeaders = r.Header.Clone()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"qwen-max","owned_by":"alibaba"}]}`)
		}))
		defer srv.Close()

		client, err := NewClient(ClientConfig{
			BaseURL:        srv.URL + "/v1",
			APIKey:         "sk-custom-xkey",
			APIFormat:      APIFormatOpenAI,
			AuthHeaderMode: AuthHeaderXAPIKey,
			HTTPClient:     srv.Client(),
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		res := client.ListModels(context.Background())
		if !res.OK || len(res.Models) != 1 || res.Models[0].ID != "qwen-max" {
			t.Fatalf("ListModels x-api-key failed: %+v", res)
		}
		if gotHeaders.Get("x-api-key") != "sk-custom-xkey" {
			t.Errorf("x-api-key = %q, want sk-custom-xkey", gotHeaders.Get("x-api-key"))
		}
		if gotHeaders.Get("Authorization") != "" {
			t.Errorf("Authorization should be empty when x-api-key is explicitly set, got %q", gotHeaders.Get("Authorization"))
		}
		if gotHeaders.Get("anthropic-version") != "" {
			t.Errorf("anthropic-version must be omitted for openai, got %q", gotHeaders.Get("anthropic-version"))
		}
	})
}

func TestOpenAIReasoningEffortFallbackAndThinkTagExtraction(t *testing.T) {
	t.Parallel()
	var seen []map[string]any
	attempt := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, body)
		attempt++
		if attempt == 1 && body["reasoning_effort"] != nil {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"Unsupported parameter: reasoning_effort"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w,
			"data: {\"model\":\"deepseek-r1\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_details\":[{\"summary\":\"A \"}]}}]}\n\n"+
				"data: {\"model\":\"deepseek-r1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"<thi\"}}]}\n\n"+
				"data: {\"model\":\"deepseek-r1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"nk>B</thi\"}}]}\n\n"+
				"data: {\"model\":\"deepseek-r1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"nk>Answer\"},\"finish_reason\":\"stop\"}]}\n\n"+
				"data: [DONE]\n\n",
		)
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:    srv.URL + "/v1",
		APIKey:     "sk-think-test",
		APIFormat:  APIFormatOpenAI,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	var gotThink, gotText strings.Builder
	res, err := client.StreamMessage(context.Background(), StreamRequest{
		Model:          "deepseek-r1",
		ThinkingEffort: ThinkingHigh,
		Messages:       []Message{{Role: "user", Content: []ContentBlock{{Type: "text", Text: "hi"}}}},
	}, StreamCallbacks{
		OnThinkingDelta: func(d string) { gotThink.WriteString(d) },
		OnTextDelta:     func(d string) { gotText.WriteString(d) },
	})
	if err != nil {
		t.Fatalf("StreamMessage: %v", err)
	}
	if len(seen) != 2 || seen[0]["reasoning_effort"] != "high" || seen[1]["reasoning_effort"] != nil {
		t.Fatalf("expected reasoning_effort=high then retry without it, got %+v", seen)
	}
	if gotThink.String() != "A B" || gotText.String() != "Answer" {
		t.Fatalf("gotThink=%q gotText=%q, want 'A B' / 'Answer' (res=%+v)", gotThink.String(), gotText.String(), res)
	}
}
