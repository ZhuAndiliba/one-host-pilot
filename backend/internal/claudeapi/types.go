// Package claudeapi provides a zero-dependency Go standard library client for
// the Anthropic Messages Streaming API and OpenAI Chat Completions Streaming
// API, supporting official endpoints and custom compatible relays/proxies
// (e.g. new-api, OneAPI, DeepSeek, Ollama).
package claudeapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const (
	// DefaultBaseURL is the official Anthropic API root URL.
	DefaultBaseURL = "https://api.anthropic.com"

	// DefaultOpenAIBaseURL is the official OpenAI API v1 root URL.
	DefaultOpenAIBaseURL = "https://api.openai.com/v1"

	// DefaultModel is the canonical default Claude model identifier.
	DefaultModel = "claude-sonnet-4-6"

	// DefaultTimeout is the default per-request timeout for streaming calls.
	DefaultTimeout = 120 * time.Second

	// DefaultMaxTokens is used when StreamRequest.MaxTokens is zero or negative.
	DefaultMaxTokens = 8192

	// AnthropicVersion is sent in the anthropic-version header on Anthropic requests.
	AnthropicVersion = "2023-06-01"

	// APIFormatAnthropic selects Anthropic Messages API (/v1/messages).
	APIFormatAnthropic = "anthropic"
	// APIFormatOpenAI selects OpenAI Chat Completions API (/v1/chat/completions).
	APIFormatOpenAI = "openai"

	// AuthHeaderXAPIKey sends the API key via the "x-api-key" HTTP header.
	AuthHeaderXAPIKey = "x-api-key"
	// AuthHeaderBearer sends the API key via "Authorization: Bearer <key>".
	AuthHeaderBearer = "bearer"

	// Thinking effort levels mapped by ThinkingBudget.
	ThinkingOff    = "off"
	ThinkingLow    = "low"
	ThinkingMedium = "medium"
	ThinkingHigh   = "high"
	ThinkingMax    = "max"
)

var (
	// ErrInvalidConfig indicates invalid client configuration or request parameters.
	ErrInvalidConfig = errors.New("claudeapi: invalid config")

	// ErrAPI indicates an upstream HTTP or SSE API error returned by Anthropic or a relay.
	ErrAPI = errors.New("claudeapi: api error")
)

// APIError describes a structured error returned by the upstream API (either a
// non-2xx HTTP response or an SSE error event).
type APIError struct {
	StatusCode int
	Type       string
	Message    string
}

func (e *APIError) Error() string {
	if e == nil {
		return ErrAPI.Error()
	}
	switch {
	case e.StatusCode > 0 && e.Type != "" && e.Message != "":
		return fmt.Sprintf("claudeapi: HTTP %d (%s): %s", e.StatusCode, e.Type, e.Message)
	case e.StatusCode > 0 && e.Message != "":
		return fmt.Sprintf("claudeapi: HTTP %d: %s", e.StatusCode, e.Message)
	case e.Type != "" && e.Message != "":
		return fmt.Sprintf("claudeapi: %s: %s", e.Type, e.Message)
	case e.Message != "":
		return fmt.Sprintf("claudeapi: %s", e.Message)
	case e.StatusCode > 0:
		return fmt.Sprintf("claudeapi: HTTP %d", e.StatusCode)
	default:
		return ErrAPI.Error()
	}
}

func (e *APIError) Unwrap() error {
	return ErrAPI
}

// ClientConfig configures a Client instance.
type ClientConfig struct {
	BaseURL        string
	APIKey         string
	APIFormat      string        // "anthropic" or "openai", default "anthropic"
	AuthHeaderMode string        // "x-api-key" or "bearer" (default "x-api-key" for anthropic, "bearer" for openai)
	Timeout        time.Duration // default 120 * time.Second
	HTTPClient     *http.Client  // optional override for tests
}

// ToolDef defines a tool exposed to Claude in the Anthropic Messages API.
type ToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// ContentBlock represents an Anthropic Messages API content block.
// Supported types: "thinking", "text", "tool_use", "tool_result".
type ContentBlock struct {
	Type string `json:"type"`

	// "thinking" block fields
	Thinking  string `json:"thinking,omitempty"`
	Signature string `json:"signature,omitempty"`

	// "text" block fields
	Text string `json:"text,omitempty"`

	// "tool_use" block fields
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`

	// "tool_result" block fields
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
}

// MarshalJSON ensures each Anthropic content block type emits its exact required
// wire fields (e.g. non-omitted "text", "content", and "{}" default for empty
// tool_use inputs) without leaking unrelated fields from other block variants.
func (b ContentBlock) MarshalJSON() ([]byte, error) {
	switch b.Type {
	case "thinking":
		type thinkingWire struct {
			Type      string `json:"type"`
			Thinking  string `json:"thinking"`
			Signature string `json:"signature,omitempty"`
		}
		return json.Marshal(thinkingWire{
			Type:      "thinking",
			Thinking:  b.Thinking,
			Signature: b.Signature,
		})
	case "text":
		type textWire struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		return json.Marshal(textWire{
			Type: "text",
			Text: b.Text,
		})
	case "tool_use":
		rawInput := bytes.TrimSpace(b.Input)
		if len(rawInput) == 0 || bytes.Equal(rawInput, []byte("null")) {
			rawInput = json.RawMessage("{}")
		}
		type toolUseWire struct {
			Type  string          `json:"type"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		return json.Marshal(toolUseWire{
			Type:  "tool_use",
			ID:    b.ID,
			Name:  b.Name,
			Input: rawInput,
		})
	case "tool_result":
		type toolResultWire struct {
			Type      string `json:"type"`
			ToolUseID string `json:"tool_use_id"`
			Content   string `json:"content"`
			IsError   bool   `json:"is_error,omitempty"`
		}
		return json.Marshal(toolResultWire{
			Type:      "tool_result",
			ToolUseID: b.ToolUseID,
			Content:   b.Content,
			IsError:   b.IsError,
		})
	default:
		type contentBlockAlias ContentBlock
		return json.Marshal(contentBlockAlias(b))
	}
}

// Message represents a single conversation turn ("user" or "assistant").
type Message struct {
	Role    string         `json:"role"`
	Content []ContentBlock `json:"content"`
}

// StreamRequest contains all parameters for a streaming Messages API call.
type StreamRequest struct {
	Model          string
	System         string
	Messages       []Message
	Tools          []ToolDef
	MaxTokens      int    // default 8192
	ThinkingEffort string // "off" | "low" | "medium" | "high" | "max"
}

// StreamCallbacks receives real-time incremental deltas as SSE events arrive.
// Any nil callback is safely ignored.
type StreamCallbacks struct {
	OnThinkingDelta func(delta string)
	OnTextDelta     func(delta string)
	OnToolUseStart  func(id, name string)
}

// StreamResult holds the assembled content blocks, stop reason, model, and token
// usage from a completed streaming turn.
type StreamResult struct {
	Content      []ContentBlock
	StopReason   string
	InputTokens  int
	OutputTokens int
	Model        string
}

// TestResult reports the outcome of a live connectivity check against the
// configured Messages API endpoint.
type TestResult struct {
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs"`
	Model     string `json:"model"`
	Message   string `json:"message"`
}

// ModelInfo describes a model returned by GET /v1/models on official Anthropic
// or compatible relays (e.g. new-api, OneAPI).
type ModelInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName,omitempty"`
	OwnedBy     string `json:"ownedBy,omitempty"`
}

// ListModelsResult reports the outcome of fetching available models from the
// configured API endpoint.
type ListModelsResult struct {
	OK      bool        `json:"ok"`
	Models  []ModelInfo `json:"models"`
	Message string      `json:"message,omitempty"`
}
