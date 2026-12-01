package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
)

func probeConfig(s *httptest.Server) Config {
	return Config{Endpoint: s.URL + "/responses", Model: "fixture-model", Protocol: "responses", APIKey: "fake", Timeout: 3 * time.Second, IncludeEncryptedReasoning: true}
}

func TestNormalizeResponsesEndpoint(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"https://models.example/v1", "https://models.example/v1/responses"},
		{" https://models.example/gateway/v1/ ", "https://models.example/gateway/v1/responses"},
		{"https://models.example/v1/responses/", "https://models.example/v1/responses"},
		{"https://models.example/custom/%72esponses", "https://models.example/custom/%72esponses"},
		{"https://models.example/custom%2Ftenant/v1", "https://models.example/custom%2Ftenant/v1/responses"},
		{"http://127.0.0.1:9000/v1", "http://127.0.0.1:9000/v1/responses"},
		{"http://[::1]:9000/v1", "http://[::1]:9000/v1/responses"},
		{"http://models.example/v1", ""},
		{"http://localhost:9000/v1", ""},
		{"https://models.example/v1/chat/completions", ""},
		{"https://user:password@models.example/v1", ""},
		{"https://models.example/v1?token=secret", ""},
		{"https://models.example/v1?", ""},
		{"https://models.example/v1#", ""},
		{"models.example/v1", ""},
	} {
		got, err := NormalizeResponsesEndpoint(tc.input)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("NormalizeResponsesEndpoint(%q) = %q, %v; want %q", tc.input, got, err, tc.want)
		}
	}
}

func TestProbeStatelessHistoryThroughEino(t *testing.T) {
	var rounds atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Store    *bool
			Stream   bool
			Previous string `json:"previous_response_id"`
			Input    []struct {
				Type, Role, Output string
				CallID             string `json:"call_id"`
				ID                 string
				Encrypted          string `json:"encrypted_content"`
			}
			Tools   []json.RawMessage
			Include []string
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "fixture-model" || body.Store == nil || *body.Store || !body.Stream || body.Previous != "" || len(body.Tools) != 2 || len(body.Include) != 1 || r.Header.Get("Authorization") != "Bearer fake" {
			t.Error("invalid stateless request", err)
			w.WriteHeader(400)
			return
		}
		out := func(items ...any) {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, ": keep-alive\r\n\r\nevent: response.output_item.added\r\ndata: {\"type\":\"response.output_item.added\"}\r\n\r\n")
			_, _ = io.WriteString(w, "event: response.completed\r\ndata: {\"type\":\"response.completed\",\r\ndata: \"response\":")
			data, _ := json.Marshal(map[string]any{"status": "completed", "output": items})
			_, _ = w.Write(data)
			_, _ = io.WriteString(w, "}\r\n\r\n")
		}
		call := func(id, name, args string) map[string]string {
			return map[string]string{"type": "function_call", "id": "fc_" + id, "call_id": id, "name": name, "arguments": args}
		}
		switch step := rounds.Add(1); step {
		case 1:
			out(map[string]any{"id": "rs_test", "type": "reasoning", "summary": []any{}, "encrypted_content": "opaque"}, call("call1", "issue_marker", `{"scope":"demo"}`))
		case 2:
			var marker string
			var reasoning, original bool
			for _, item := range body.Input {
				if item.Type == "function_call_output" && item.CallID == "call1" {
					marker = item.Output
				}
				if item.Type == "function_call" && item.CallID == "call1" && item.ID == "fc_call1" {
					original = true
				}
				if item.Type == "reasoning" && item.ID == "rs_test" && item.Encrypted == "opaque" {
					reasoning = true
				}
			}
			if marker == "" || !reasoning || !original {
				t.Error("round two missing exact prior output or paired result")
				w.WriteHeader(400)
				return
			}
			args, _ := json.Marshal(map[string]string{"marker": marker})
			out(call("call2", "verify_marker", string(args)))
		case 3:
			results := map[string]string{}
			for _, item := range body.Input {
				if item.Type == "function_call_output" {
					results[item.CallID] = item.Output
				}
			}
			if results["call1"] == "" || results["call2"] != "VERIFIED" {
				t.Error("incomplete tool history")
				w.WriteHeader(400)
				return
			}
			out(map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "VERIFIED"}}})
		default:
			t.Error("unexpected model request")
			w.WriteHeader(400)
		}
	}))
	defer s.Close()
	if err := Probe(context.Background(), probeConfig(s)); err != nil {
		t.Fatal(err)
	}
}

func TestProbeRejectsInvalidArguments(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"status":"completed","output":[{"type":"function_call","call_id":"bad","name":"issue_marker","arguments":"{\"scope\":\"wrong\"}"}]}`)
	}))
	defer s.Close()
	if err := Probe(context.Background(), probeConfig(s)); err == nil {
		t.Fatal("accepted wrong arguments")
	}
}

func TestResponsesErrors(t *testing.T) {
	msgs := []*schema.Message{schema.UserMessage("hello")}
	t.Run("429", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "secret response body", 429) }))
		defer s.Close()
		m, _ := NewResponses(probeConfig(s))
		_, err := m.Generate(t.Context(), msgs)
		var resp HTTPError
		if !errors.As(err, &resp) || resp.Status != 429 || err.Error() != "Responses API 返回 HTTP 429" {
			t.Fatal(err)
		}
	})
	for _, timeout := range []bool{false, true} {
		name := "cancel"
		if timeout {
			name = "timeout"
		}
		t.Run(name, func(t *testing.T) {
			arrived := make(chan struct{})
			unblock := make(chan struct{})
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				close(arrived)
				select {
				case <-unblock:
				case <-r.Context().Done():
				}
			}))
			defer s.Close()
			defer close(unblock)
			c := probeConfig(s)
			if timeout {
				c.Timeout = 150 * time.Millisecond
			}
			m, _ := NewResponses(c)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, err := m.Generate(ctx, msgs); done <- err }()
			want := context.DeadlineExceeded
			if !timeout {
				select {
				case <-arrived:
				case <-time.After(time.Second):
					t.Fatal("request not received")
				}
				want = context.Canceled
				cancel()
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) {
					t.Fatalf("got %v, want %v", err, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("request did not terminate")
			}
		})
	}
}

func TestHistoryPairsParallelCalls(t *testing.T) {
	a := schema.AssistantMessage("", []schema.ToolCall{{ID: "x"}, {ID: "y"}})
	a.Extra = map[string]any{outputKey: `[{"type":"function_call","call_id":"x"},{"type":"function_call","call_id":"y"}]`}
	x, y := schema.ToolMessage("first", "x"), schema.ToolMessage("second", "y")
	if _, err := history([]*schema.Message{a, y, x}); err != nil {
		t.Fatal(err)
	}
	for _, in := range [][]*schema.Message{{a, x}, {a, x, x}, {x}} {
		if _, err := history(in); err == nil {
			t.Fatal("accepted invalid history")
		}
	}
}

func TestResponsesBudgetsSerializedRequestsAndReadsUsage(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Store  *bool
			Tools  []json.RawMessage
			Output int `json:"max_output_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Store == nil || *in.Store || len(in.Tools) != 1 || in.Output != 4096 {
			t.Error("missing tool schema, output reserve or stateless flag", err)
		}
		calls.Add(1)
		_, _ = io.WriteString(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}],"usage":{"input_tokens":100,"output_tokens":3,"total_tokens":103}}`)
	}))
	defer srv.Close()
	cfg := probeConfig(srv)
	cfg.ContextTokens = 16384
	m, err := NewResponses(cfg)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := m.WithTools([]*schema.ToolInfo{{Name: "public_tool", Desc: strings.Repeat("d", 1800)}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithContextBudget(t.Context())
	msg, err := bound.Generate(ctx, []*schema.Message{schema.UserMessage("请核对这一页")})
	if err != nil || msg.ResponseMeta == nil || msg.ResponseMeta.Usage == nil || msg.ResponseMeta.Usage.PromptTokens != 100 || msg.ResponseMeta.Usage.TotalTokens != 103 {
		t.Fatal("missing provider usage", msg, err)
	}
	previous := schema.AssistantMessage("", []schema.ToolCall{{ID: "a"}})
	previous.Extra = map[string]any{outputKey: `[{"type":"function_call","call_id":"a"}]`}
	_, err = bound.Generate(ctx, []*schema.Message{schema.UserMessage("请核对这一页"), previous, schema.ToolMessage(strings.Repeat(`\"`, 3000), "a")})
	if err != nil || calls.Load() != 2 {
		t.Fatal("bounded observation should fit the provider request", calls.Load(), err)
	}
}

func TestWithReasoningEffortOverridesPerRequestAcrossProtocols(t *testing.T) {
	t.Run("responses", func(t *testing.T) {
		var efforts []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Reasoning *struct {
					Effort string `json:"effort"`
				} `json:"reasoning"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			if in.Reasoning != nil {
				efforts = append(efforts, in.Reasoning.Effort)
			} else {
				efforts = append(efforts, "")
			}
			_, _ = io.WriteString(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}]}`)
		}))
		defer srv.Close()
		cfg := probeConfig(srv)
		cfg.ReasoningEffort = "low"
		m, err := NewResponses(cfg)
		if err != nil {
			t.Fatal(err)
		}
		msgs := []*schema.Message{schema.UserMessage("hi")}
		if _, err := m.Generate(WithReasoningEffort(t.Context(), "high"), msgs); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Generate(WithReasoningEffort(t.Context(), ""), msgs); err != nil {
			t.Fatal(err)
		}
		if len(efforts) != 2 || efforts[0] != "high" || efforts[1] != "" {
			t.Fatalf("unexpected responses efforts: %+v", efforts)
		}
	})

	t.Run("chat_completions", func(t *testing.T) {
		var efforts []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Effort string `json:"reasoning_effort"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			efforts = append(efforts, in.Effort)
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`)
		}))
		defer srv.Close()
		m, err := NewChatCompletions(Config{Endpoint: srv.URL + "/chat/completions", Protocol: "chat_completions", Model: "m", APIKey: "k", ReasoningEffort: "low"})
		if err != nil {
			t.Fatal(err)
		}
		msgs := []*schema.Message{schema.UserMessage("hi")}
		if _, err := m.Generate(WithReasoningEffort(t.Context(), "xhigh"), msgs); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Generate(WithReasoningEffort(t.Context(), ""), msgs); err != nil {
			t.Fatal(err)
		}
		if len(efforts) != 2 || efforts[0] != "xhigh" || efforts[1] != "" {
			t.Fatalf("unexpected chat_completions efforts: %+v", efforts)
		}
	})

	t.Run("anthropic", func(t *testing.T) {
		var budgets []int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Thinking *struct {
					Type   string `json:"type"`
					Budget int    `json:"budget_tokens"`
				} `json:"thinking"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			if in.Thinking != nil {
				budgets = append(budgets, in.Thinking.Budget)
			} else {
				budgets = append(budgets, -1)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
		}))
		defer srv.Close()
		m, err := NewAnthropic(Config{Endpoint: srv.URL + "/v1/messages", Protocol: "anthropic", Model: "claude-sonnet-4-5", APIKey: "k", ReasoningEffort: "low"})
		if err != nil {
			t.Fatal(err)
		}
		msgs := []*schema.Message{schema.UserMessage("hi")}
		if _, err := m.Generate(WithReasoningEffort(t.Context(), "high"), msgs); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Generate(WithReasoningEffort(t.Context(), ""), msgs); err != nil {
			t.Fatal(err)
		}
		if len(budgets) != 2 || budgets[0] != 4096 || budgets[1] != -1 {
			t.Fatalf("unexpected anthropic thinking budgets: %+v", budgets)
		}
	})

	t.Run("gemini", func(t *testing.T) {
		var budgets []int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				GenerationConfig *struct {
					ThinkingConfig *struct {
						Budget *int `json:"thinkingBudget"`
					} `json:"thinkingConfig"`
				} `json:"generationConfig"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			if in.GenerationConfig != nil && in.GenerationConfig.ThinkingConfig != nil && in.GenerationConfig.ThinkingConfig.Budget != nil {
				budgets = append(budgets, *in.GenerationConfig.ThinkingConfig.Budget)
			} else {
				budgets = append(budgets, -1)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"OK"}]},"finishReason":"STOP"}]}`)
		}))
		defer srv.Close()
		m, err := NewGemini(Config{Endpoint: srv.URL + "/v1beta", Protocol: "gemini", Model: "gemini-2.5-flash", APIKey: "k", ReasoningEffort: "low"})
		if err != nil {
			t.Fatal(err)
		}
		msgs := []*schema.Message{schema.UserMessage("hi")}
		if _, err := m.Generate(WithReasoningEffort(t.Context(), "medium"), msgs); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Generate(WithReasoningEffort(t.Context(), ""), msgs); err != nil {
			t.Fatal(err)
		}
		if len(budgets) != 2 || budgets[0] != 2048 || budgets[1] != -1 {
			t.Fatalf("unexpected gemini thinking budgets: %+v", budgets)
		}
	})
}
