package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"botora/internal/agent"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

func TestNormalizeAnthropicAndGeminiEndpoints(t *testing.T) {
	anthropicCases := []struct {
		in   string
		want string
	}{
		{"https://api.anthropic.com", "https://api.anthropic.com/v1/messages"},
		{"https://api.anthropic.com/", "https://api.anthropic.com/v1/messages"},
		{"https://api.anthropic.com/v1", "https://api.anthropic.com/v1/messages"},
		{"https://api.anthropic.com/v1/messages", "https://api.anthropic.com/v1/messages"},
		{"https://relay.example.com/claude", "https://relay.example.com/claude/v1/messages"},
		{"https://relay.example.com/claude/v1", "https://relay.example.com/claude/v1/messages"},
		{"https://relay.example.com/custom/messages", "https://relay.example.com/custom/messages"},
	}
	for _, tc := range anthropicCases {
		got, err := NormalizeEndpoint(tc.in, "anthropic")
		if err != nil {
			t.Fatalf("NormalizeEndpoint(%q, anthropic) unexpected err: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeEndpoint(%q, anthropic) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if _, err := NormalizeEndpoint("https://api.openai.com/v1/chat/completions", "anthropic"); err == nil {
		t.Fatal("expected anthropic normalization to reject chat/completions endpoint")
	}

	geminiCases := []struct {
		in   string
		want string
	}{
		{"https://generativelanguage.googleapis.com", "https://generativelanguage.googleapis.com/v1beta"},
		{"https://generativelanguage.googleapis.com/v1beta", "https://generativelanguage.googleapis.com/v1beta"},
		{"https://generativelanguage.googleapis.com/v1", "https://generativelanguage.googleapis.com/v1"},
		{"https://generativelanguage.googleapis.com/v1beta/models", "https://generativelanguage.googleapis.com/v1beta"},
		{"https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:generateContent", "https://generativelanguage.googleapis.com/v1beta"},
		{"https://relay.example.com/gemini", "https://relay.example.com/gemini/v1beta"},
		{"https://relay.example.com/gemini/v1", "https://relay.example.com/gemini/v1"},
	}
	for _, tc := range geminiCases {
		got, err := NormalizeEndpoint(tc.in, "gemini")
		if err != nil {
			t.Fatalf("NormalizeEndpoint(%q, gemini) unexpected err: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeEndpoint(%q, gemini) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if _, err := NormalizeEndpoint("https://api.anthropic.com/v1/messages", "gemini"); err == nil {
		t.Fatal("expected gemini normalization to reject /messages endpoint")
	}
}

func TestAnthropicToolLoopBudgetAndProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			if r.Header.Get("x-api-key") != "anth-key" || r.Header.Get("anthropic-version") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]string{{"id": "claude-sonnet-4-5"}},
			})
		case r.Method == http.MethodPost && (r.URL.Path == "/v1/messages" || r.URL.Path == "/custom/messages"):
			if r.Header.Get("x-api-key") == "bad-key" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"invalid api key"}}`))
				return
			}
			var body struct {
				Messages []struct {
					Role    string            `json:"role"`
					Content []json.RawMessage `json:"content"`
				} `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			hasToolResult := false
			for _, msg := range body.Messages {
				for _, raw := range msg.Content {
					if strings.Contains(string(raw), `"tool_result"`) {
						hasToolResult = true
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			if !hasToolResult {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":          "msg_1",
					"type":        "message",
					"role":        "assistant",
					"model":       "claude-sonnet-4-5",
					"stop_reason": "tool_use",
					"content": []map[string]any{{
						"type":  "tool_use",
						"id":    "toolu_1",
						"name":  "echo_tool",
						"input": map[string]string{"text": "hi"},
					}},
					"usage": map[string]int{"input_tokens": 12, "output_tokens": 8, "cache_read_input_tokens": 15, "cache_creation_input_tokens": 5},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg_2",
				"type":        "message",
				"role":        "assistant",
				"model":       "claude-sonnet-4-5",
				"stop_reason": "end_turn",
				"content":     []map[string]any{{"type": "text", "text": "ECHO:hi"}},
				"usage":       map[string]int{"input_tokens": 20, "output_tokens": 5},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	res, err := ProbeModels(t.Context(), srv.URL, "anthropic", "anth-key")
	if err != nil {
		t.Fatalf("ProbeModels anthropic failed: %v", err)
	}
	if res.NormalizedEndpoint != srv.URL+"/v1/messages" || len(res.Models) != 1 || res.Models[0] != "claude-sonnet-4-5" {
		t.Fatalf("unexpected probe result: %+v", res)
	}

	cm, err := NewAnthropic(Config{
		Endpoint:        srv.URL + "/custom/messages",
		Protocol:        "anthropic",
		Model:           "claude-sonnet-4-5",
		APIKey:          "anth-key",
		ContextTokens:   16384,
		ReasoningEffort: "low",
	})
	if err != nil {
		t.Fatalf("NewAnthropic failed: %v", err)
	}
	echo := agent.Tool{
		Name:        "echo_tool",
		Description: "Echo input text.",
		Params:      map[string]*schema.ParameterInfo{"text": {Type: schema.String, Required: true}},
		Run: func(_ context.Context, raw string) (string, error) {
			var in struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal([]byte(raw), &in); err != nil {
				return "", err
			}
			return "got:" + in.Text, nil
		},
	}
	var calls, input, output, total int
	ctx := WithUsageRecorder(WithContextBudget(t.Context()), func(_ UsageSource, usage *schema.TokenUsage) {
		calls++
		if usage != nil {
			input += usage.PromptTokens
			output += usage.CompletionTokens
			total += usage.TotalTokens
		}
	})
	out, err := agent.Execute(ctx, cm, []tool.BaseTool{echo}, "Use echo_tool with hi", 4)
	if err != nil {
		t.Fatalf("agent.Execute anthropic failed: %v", err)
	}
	if !strings.Contains(out, "ECHO:hi") {
		t.Fatalf("unexpected anthropic reply: %q", out)
	}
	if calls != 2 || input != 52 || output != 13 || total != 65 {
		t.Fatalf("Anthropic usage including cache: calls=%d input=%d output=%d total=%d", calls, input, output, total)
	}

	emptyBound, err := cm.WithTools(nil)
	if err != nil || emptyBound == nil {
		t.Fatalf("WithTools(nil) failed: %v", err)
	}

	_, err = cm.Generate(WithContextBudget(t.Context()), []*schema.Message{schema.UserMessage(strings.Repeat("x", 20000))})
	if !errors.Is(err, ErrContextBudget) {
		t.Fatalf("expected ErrContextBudget, got %v", err)
	}

	badCM, err := NewAnthropic(Config{
		Endpoint: srv.URL + "/v1/messages",
		Protocol: "anthropic",
		Model:    "claude-sonnet-4-5",
		APIKey:   "bad-key",
	})
	if err != nil {
		t.Fatalf("NewAnthropic bad-key setup failed: %v", err)
	}
	_, err = badCM.Generate(t.Context(), []*schema.Message{schema.UserMessage("hello")})
	var httpErr HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 401 {
		t.Fatalf("expected 401 HTTPError, got %v", err)
	}
}

func TestGeminiToolLoopBudgetAndProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta/models":
			if r.Header.Get("x-goog-api-key") != "gem-key" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{
						"name":                       "models/gemini-2.5-flash",
						"supportedGenerationMethods": []string{"generateContent"},
					},
					{
						"name":                       "models/text-embedding-004",
						"supportedGenerationMethods": []string{"embedContent"},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1beta/models/gemini-2.5-flash:generateContent":
			if r.Header.Get("x-goog-api-key") == "bad-key" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{"code": 401, "message": "unauthorized", "status": "UNAUTHENTICATED"},
				})
				return
			}
			var body struct {
				Contents []struct {
					Role  string `json:"role"`
					Parts []struct {
						FunctionResponse *struct {
							Name     string         `json:"name"`
							Response map[string]any `json:"response"`
						} `json:"functionResponse"`
					} `json:"parts"`
				} `json:"contents"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			hasToolResp := false
			for _, c := range body.Contents {
				for _, p := range c.Parts {
					if p.FunctionResponse != nil {
						hasToolResp = true
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			if !hasToolResp {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"candidates": []map[string]any{{
						"finishReason": "STOP",
						"content": map[string]any{
							"role": "model",
							"parts": []map[string]any{{
								"functionCall": map[string]any{
									"name": "echo_tool",
									"args": map[string]any{"text": "hi"},
								},
							}},
						},
					}},
					"usageMetadata": map[string]int{"promptTokenCount": 10, "candidatesTokenCount": 5, "totalTokenCount": 15},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{{
					"finishReason": "STOP",
					"content": map[string]any{
						"role":  "model",
						"parts": []map[string]any{{"text": "GEMINI:hi"}},
					},
				}},
				"usageMetadata": map[string]int{"promptTokenCount": 20, "candidatesTokenCount": 6, "thoughtsTokenCount": 4, "totalTokenCount": 30},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	res, err := ProbeModels(t.Context(), srv.URL, "gemini", "gem-key")
	if err != nil {
		t.Fatalf("ProbeModels gemini failed: %v", err)
	}
	if res.NormalizedEndpoint != srv.URL+"/v1beta" || len(res.Models) != 1 || res.Models[0] != "gemini-2.5-flash" {
		t.Fatalf("unexpected gemini probe result: %+v", res)
	}

	cm, err := NewGemini(Config{
		Endpoint:        srv.URL + "/v1beta",
		Protocol:        "gemini",
		Model:           "gemini-2.5-flash",
		APIKey:          "gem-key",
		ContextTokens:   16384,
		ReasoningEffort: "medium",
	})
	if err != nil {
		t.Fatalf("NewGemini failed: %v", err)
	}
	echo := agent.Tool{
		Name:        "echo_tool",
		Description: "Echo input text.",
		Params:      map[string]*schema.ParameterInfo{"text": {Type: schema.String, Required: true}},
		Run: func(_ context.Context, raw string) (string, error) {
			var in struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal([]byte(raw), &in); err != nil {
				return "", err
			}
			return "got:" + in.Text, nil
		},
	}
	var calls, input, output, total int
	ctx := WithUsageRecorder(WithContextBudget(t.Context()), func(_ UsageSource, usage *schema.TokenUsage) {
		calls++
		if usage != nil {
			input += usage.PromptTokens
			output += usage.CompletionTokens
			total += usage.TotalTokens
		}
	})
	out, err := agent.Execute(ctx, cm, []tool.BaseTool{echo}, "Use echo_tool with hi", 4)
	if err != nil {
		t.Fatalf("agent.Execute gemini failed: %v", err)
	}
	if !strings.Contains(out, "GEMINI:hi") {
		t.Fatalf("unexpected gemini reply: %q", out)
	}
	if calls != 2 || input != 30 || output != 15 || total != 45 {
		t.Fatalf("Gemini usage including thinking: calls=%d input=%d output=%d total=%d", calls, input, output, total)
	}

	emptyBound, err := cm.WithTools(nil)
	if err != nil || emptyBound == nil {
		t.Fatalf("gemini WithTools(nil) failed: %v", err)
	}

	_, err = cm.Generate(WithContextBudget(t.Context()), []*schema.Message{schema.UserMessage(strings.Repeat("y", 20000))})
	if !errors.Is(err, ErrContextBudget) {
		t.Fatalf("expected ErrContextBudget for gemini, got %v", err)
	}

	badCM, err := NewGemini(Config{
		Endpoint: srv.URL + "/v1beta",
		Protocol: "gemini",
		Model:    "gemini-2.5-flash",
		APIKey:   "bad-key",
	})
	if err != nil {
		t.Fatalf("NewGemini bad-key setup failed: %v", err)
	}
	_, err = badCM.Generate(t.Context(), []*schema.Message{schema.UserMessage("hello")})
	var httpErr HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 401 {
		t.Fatalf("expected 401 HTTPError for gemini, got %v", err)
	}
}

func TestConversationSingleSystemMessageAnthropicAndGemini(t *testing.T) {
	conv := agent.Conversation{
		Role:              "数据分析师",
		Memory:            "用列表回复",
		GroupSystemPrompt: "群聊「数据组」",
		OlderHistory:      true,
		Runtime:           "服务恢复继续",
		RuntimeAfterGoal:  true,
	}
	scheduleTool := agent.Tool{
		Name:        "create_botora_schedule",
		Description: "schedule",
		Run:         func(context.Context, string) (string, error) { return `{}`, nil },
	}

	t.Run("anthropic", func(t *testing.T) {
		var sawSystem, sawMessages int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				System []struct {
					Text string `json:"text"`
				} `json:"system"`
				Messages []struct {
					Role    string `json:"role"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			sawSystem = len(body.System)
			sawMessages = len(body.Messages)
			var sysText strings.Builder
			for _, s := range body.System {
				sysText.WriteString(s.Text)
			}
			for _, want := range []string{"数据分析师", "用列表回复", "群聊「数据组」", "read_older_conversation"} {
				if !strings.Contains(sysText.String(), want) {
					t.Errorf("anthropic system missing %q", want)
				}
			}
			if strings.Contains(sysText.String(), "服务恢复继续") || strings.Contains(sysText.String(), "当前服务时间：") {
				t.Errorf("anthropic system leaked dynamic runtime: %s", sysText.String())
			}
			var userText strings.Builder
			for _, msg := range body.Messages {
				if msg.Role != "user" && msg.Role != "assistant" {
					t.Errorf("anthropic messages[] contained invalid role %q", msg.Role)
				}
				for _, part := range msg.Content {
					userText.WriteString(part.Text)
				}
			}
			if !strings.Contains(userText.String(), "服务恢复继续") || !strings.Contains(userText.String(), "当前服务时间：") {
				t.Errorf("anthropic messages[] missing runtime context: %s", userText.String())
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg_1",
				"type":        "message",
				"role":        "assistant",
				"model":       "claude-sonnet-4-5",
				"stop_reason": "end_turn",
				"content":     []map[string]any{{"type": "text", "text": "ANTHROPIC_OK"}},
				"usage":       map[string]int{"input_tokens": 10, "output_tokens": 4},
			})
		}))
		defer srv.Close()

		cm, err := NewAnthropic(Config{
			Endpoint: srv.URL + "/v1/messages",
			Protocol: "anthropic",
			Model:    "claude-sonnet-4-5",
			APIKey:   "anth-key",
		})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := agent.RunAssistant(t.Context(), cm, conv, "分析本季度数据", []tool.BaseTool{scheduleTool})
		if err != nil || reply != "ANTHROPIC_OK" || sawSystem != 1 || sawMessages < 2 {
			t.Fatalf("reply=%q err=%v sawSystem=%d sawMessages=%d", reply, err, sawSystem, sawMessages)
		}
	})

	t.Run("gemini", func(t *testing.T) {
		var sawContents int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				SystemInstruction struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"systemInstruction"`
				Contents []struct {
					Role  string `json:"role"`
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"contents"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			sawContents = len(body.Contents)
			var sysText strings.Builder
			for _, p := range body.SystemInstruction.Parts {
				sysText.WriteString(p.Text)
			}
			for _, want := range []string{"数据分析师", "用列表回复", "群聊「数据组」", "read_older_conversation"} {
				if !strings.Contains(sysText.String(), want) {
					t.Errorf("gemini systemInstruction missing %q", want)
				}
			}
			if strings.Contains(sysText.String(), "服务恢复继续") || strings.Contains(sysText.String(), "当前服务时间：") {
				t.Errorf("gemini systemInstruction leaked dynamic runtime: %s", sysText.String())
			}
			var userText strings.Builder
			for _, content := range body.Contents {
				if content.Role != "user" && content.Role != "model" {
					t.Errorf("gemini contents[] contained invalid role %q", content.Role)
				}
				for _, part := range content.Parts {
					userText.WriteString(part.Text)
				}
			}
			if !strings.Contains(userText.String(), "服务恢复继续") || !strings.Contains(userText.String(), "当前服务时间：") {
				t.Errorf("gemini contents[] missing runtime context: %s", userText.String())
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{{
					"finishReason": "STOP",
					"content": map[string]any{
						"role":  "model",
						"parts": []map[string]any{{"text": "GEMINI_OK"}},
					},
				}},
				"usageMetadata": map[string]int{"promptTokenCount": 10, "candidatesTokenCount": 4, "totalTokenCount": 14},
			})
		}))
		defer srv.Close()

		cm, err := NewGemini(Config{
			Endpoint: srv.URL + "/v1beta",
			Protocol: "gemini",
			Model:    "gemini-2.5-flash",
			APIKey:   "gem-key",
		})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := agent.RunAssistant(t.Context(), cm, conv, "分析本季度数据", []tool.BaseTool{scheduleTool})
		if err != nil || reply != "GEMINI_OK" || sawContents < 2 {
			t.Fatalf("reply=%q err=%v sawContents=%d", reply, err, sawContents)
		}
	})
}
