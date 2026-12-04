package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
)

func TestResilientRetriesTransientHTTPAndSkipsCooldownAcrossModels(t *testing.T) {
	var hits atomic.Int32
	var rateLimited atomic.Bool
	times := make(chan time.Time, 4)
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		times <- time.Now()
		if rateLimited.Load() {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if hits.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"主模型"}]}]}`)
	}))
	defer primary.Close()
	secondary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"备用模型"}}]}`)
	}))
	defer secondary.Close()
	responses, err := NewResponses(probeConfig(primary))
	if err != nil {
		t.Fatal(err)
	}
	chat, err := NewChatCompletions(Config{Endpoint: secondary.URL + "/chat/completions", Model: "backup", Protocol: "chat_completions", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	health := &Health{}
	backup := Candidate{ID: "other", Model: chat, Health: &Health{}}
	m := Resilient(Candidate{ID: "primary", Model: responses, Health: health}, backup)
	msgs := []*schema.Message{schema.UserMessage("测试")}
	if msg, err := m.Generate(t.Context(), msgs); err != nil || msg.Content != "主模型" {
		t.Fatalf("primary failed to recover: %+v, %v", msg, err)
	}
	first, second, third := <-times, <-times, <-times
	if second.Sub(first) < 190*time.Millisecond || third.Sub(second) < 390*time.Millisecond {
		t.Fatalf("retry gaps were %v and %v", second.Sub(first), third.Sub(second))
	}
	rateLimited.Store(true)
	if msg, err := m.Generate(t.Context(), msgs); err != nil || msg.Content != "备用模型" {
		t.Fatalf("did not fall back on 429: %+v, %v", msg, err)
	}
	otherPrimary := Resilient(Candidate{ID: "same provider", Model: responses, Health: health}, backup)
	if msg, err := otherPrimary.Generate(t.Context(), msgs); err != nil || msg.Content != "备用模型" {
		t.Fatalf("provider cooldown not shared: %+v, %v", msg, err)
	}
	if len(times) != 1 {
		t.Fatalf("primary called %d time(s) during rate limit and cooldown, want 1", len(times))
	}
	if health.until.Before(time.Now().Add(29 * time.Second)) {
		t.Fatalf("cooldown did not honor Retry-After: %s", health.until)
	}
}

func TestResilientStreamDoesNotAppendAnotherModelAfterVisibleChunk(t *testing.T) {
	var primaryHits, backupHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		primaryHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"部分回复\"}\n\n")
	}))
	defer primary.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		backupHits.Add(1)
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"备用模型"}]}]}`)
	}))
	defer backup.Close()
	m1, _ := NewResponses(probeConfig(primary))
	m2, _ := NewResponses(probeConfig(backup))
	m := Resilient(Candidate{ID: "primary", Model: m1, Health: &Health{}}, Candidate{ID: "backup", Model: m2, Health: &Health{}})
	stream, err := m.Stream(t.Context(), []*schema.Message{schema.UserMessage("测试")})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	msg, err := stream.Recv()
	if err != nil || msg.Content != "部分回复" {
		t.Fatalf("missing live text: %+v (%v)", msg, err)
	}
	if _, err := stream.Recv(); !errors.Is(err, errIncompleteStream) {
		t.Fatalf("expected a broken stream, got %v", err)
	}
	if primaryHits.Load() != 1 || backupHits.Load() != 0 {
		t.Fatalf("current response was replayed: calls=%d/%d", primaryHits.Load(), backupHits.Load())
	}
}

func TestResponsesFallbackTranslatesForeignToolHistory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Input []map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		found := map[string]bool{}
		for _, item := range in.Input {
			itemType, _ := item["type"].(string)
			if item["call_id"] == "previous-call" {
				found[itemType] = true
			}
			if itemType == "reasoning" {
				t.Error("foreign private reasoning sent to backup")
			}
		}
		if !found["function_call"] || !found["function_call_output"] {
			t.Errorf("portable tool exchange missing: %+v", in.Input)
		}
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"继续"}]}]}`)
	}))
	defer server.Close()
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer primary.Close()
	m1, _ := NewResponses(probeConfig(primary))
	m2, _ := NewResponses(probeConfig(server))
	assistant := schema.AssistantMessage("", []schema.ToolCall{{ID: "previous-call", Type: "function", Function: schema.FunctionCall{Name: "lookup", Arguments: `{}`}}})
	assistant.Extra = map[string]any{outputKey: `[{"type":"reasoning","encrypted_content":"provider-specific"}]`, modelOriginKey: "primary"}
	m := Resilient(Candidate{ID: "primary", Model: m1, Health: &Health{}}, Candidate{ID: "backup", Model: m2, Health: &Health{}})
	msg, err := m.Generate(t.Context(), []*schema.Message{schema.UserMessage("测试"), assistant, schema.ToolMessage("完成", "previous-call")})
	if err != nil || msg.Content != "继续" {
		t.Fatalf("failed to continue with backup after tool result: %+v (%v)", msg, err)
	}
}

func TestChatCompletionsStreamAssemblesToolAndUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || !json.Valid(raw) {
			t.Errorf("invalid request body: %s (%v)", raw, err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"choices":[{"index":0,"delta":{"role":"assistant","content":"查找"}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"lookup","arguments":"{\"key\":"}}]}}]}`,
			`{"choices":[{"index":0,"finish_reason":"tool_calls","delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"value\"}"}}]}}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`,
			`[DONE]`,
		} {
			fmt.Fprintf(w, "data: %s\r\n\r\n", event)
			w.(http.Flusher).Flush()
		}
	}))
	defer server.Close()
	c, err := NewChatCompletions(Config{Endpoint: server.URL + "/chat/completions", Model: "chat", Protocol: "chat_completions", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.WithTools([]*schema.ToolInfo{{Name: "lookup"}})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := m.Stream(t.Context(), []*schema.Message{schema.UserMessage("测试")})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	first, err := stream.Recv()
	if err != nil || first.Content != "查找" || len(first.ToolCalls) != 0 {
		t.Fatalf("unexpected first text chunk: %+v (%v)", first, err)
	}
	last, err := stream.Recv()
	if err != nil || len(last.ToolCalls) != 1 || last.ToolCalls[0].Function.Arguments != `{"key":"value"}` || last.ResponseMeta.Usage.TotalTokens != 14 {
		t.Fatalf("tool call was not fully assembled: %+v (%v)", last, err)
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("unexpected stream termination: %v", err)
	}
}
