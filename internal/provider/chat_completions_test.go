package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestChatCompletionsToolRoundTrip(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Effort   string `json:"reasoning_effort"`
			Messages []json.RawMessage
			Tools    []json.RawMessage
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer synthetic" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "test" || body.Effort != "high" || len(body.Tools) != 1 {
			t.Error("incorrect chat completions request")
			w.WriteHeader(400)
			return
		}
		if calls.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"call1","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"test\"}"}}]}}]}`)
			return
		}
		joined := string(body.Messages[len(body.Messages)-1])
		previous := string(body.Messages[len(body.Messages)-2])
		if !strings.Contains(joined, `"tool_call_id":"call1"`) || !strings.Contains(previous, `"tool_calls"`) {
			t.Error("tool history was not paired", previous, joined)
		}
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"done"}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`)
	}))
	defer s.Close()
	endpoint, err := NormalizeEndpoint(s.URL+"/v1", "chat_completions")
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewChatCompletions(Config{Endpoint: endpoint, Protocol: "chat_completions", Model: "test", APIKey: "synthetic", ReasoningEffort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	bound, err := m.WithTools([]*schema.ToolInfo{{Name: "lookup", Desc: "lookup"}})
	if err != nil {
		t.Fatal(err)
	}
	first, err := bound.Generate(context.Background(), []*schema.Message{schema.UserMessage("test")})
	if err != nil || len(first.ToolCalls) != 1 {
		t.Fatal(first, err)
	}
	second, err := bound.Generate(context.Background(), []*schema.Message{schema.UserMessage("test"), first, schema.ToolMessage("found", "call1")})
	if err != nil || second.Content != "done" || second.ResponseMeta.Usage.TotalTokens != 12 {
		t.Fatal(second, err)
	}
}

func TestChatCompletionsRejectsUnsafeAndInvalidResults(t *testing.T) {
	for _, address := range []string{"http://example.org/v1", "https://user:pass@example.org/v1", "https://example.org/v1?key=secret", "https://example.org/v1/responses"} {
		if _, err := NormalizeEndpoint(address, "chat_completions"); err == nil {
			t.Fatal("accepted", address)
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"bad","type":"function","function":{"name":"not_allowed","arguments":"{}"}}]}}]}`)
	}))
	defer s.Close()
	m, err := NewChatCompletions(Config{Endpoint: s.URL + "/chat/completions", Protocol: "chat_completions", Model: "test", APIKey: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Generate(context.Background(), []*schema.Message{schema.UserMessage("test")}); err == nil {
		t.Fatal("accepted unknown tool")
	}
}
