package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func TestToolHistoryCompactionBothProtocols(t *testing.T) {
	for _, protocol := range []string{"responses", "chat_completions"} {
		t.Run(protocol, func(t *testing.T) {
			requests := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				body, _ := io.ReadAll(r.Body)
				var parsed map[string]any
				if json.Unmarshal(body, &parsed) != nil || strings.Contains(string(body), "old-result-marker") || !strings.Contains(string(body), "latest-result-marker") || !strings.Contains(string(body), "不要重复") || !strings.Contains(string(body), "user-goal-marker") {
					t.Errorf("incorrect compacted request: %s", body)
				}
				if protocol == "responses" {
					fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`)
				} else {
					fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"done"}}]}`)
				}
			}))
			defer s.Close()
			cfg := Config{Endpoint: s.URL + "/responses", Model: "test", Protocol: protocol, APIKey: "synthetic", ContextTokens: 16384}
			var m model.ToolCallingChatModel
			var err error
			if protocol == "responses" {
				m, err = NewResponses(cfg)
			} else {
				cfg.Endpoint = s.URL + "/chat/completions"
				m, err = NewChatCompletions(cfg)
			}
			if err != nil {
				t.Fatal(err)
			}
			call := func(id string) *schema.Message {
				msg := schema.AssistantMessage("", []schema.ToolCall{{ID: id, Type: "function", Function: schema.FunctionCall{Name: "inspect", Arguments: "{}"}}})
				msg.Extra = map[string]any{outputKey: fmt.Sprintf(`[{"type":"function_call","call_id":%q,"name":"inspect","arguments":"{}"}]`, id)}
				return msg
			}
			messages := []*schema.Message{schema.UserMessage("user-goal-marker"), call("old"), schema.ToolMessage("old-result-marker"+strings.Repeat("x", 16000), "old"), call("latest"), schema.ToolMessage("latest-result-marker", "latest")}
			result, err := m.Generate(WithContextBudget(context.Background()), messages)
			if err != nil || result.Content != "done" || requests != 1 {
				t.Fatalf("result=%v err=%v requests=%d", result, err, requests)
			}
			if len(messages) != 5 || !strings.Contains(messages[2].Content, "old-result-marker") {
				t.Fatal("mutated original history")
			}
		})
	}
}

func TestCompactionNeverSplitsOrRemovesLatestExchange(t *testing.T) {
	call := schema.AssistantMessage("", []schema.ToolCall{{ID: "a"}, {ID: "b"}})
	latest := schema.AssistantMessage("", []schema.ToolCall{{ID: "latest"}})
	bad := []*schema.Message{schema.UserMessage("goal"), call, schema.ToolMessage("one", "a"), latest, schema.ToolMessage("last", "latest")}
	if _, ok := compactToolHistory(bad); ok {
		t.Fatal("removed incomplete exchange")
	}
	bad = []*schema.Message{schema.UserMessage("goal"), latest, schema.ToolMessage("last", "latest")}
	if _, ok := compactToolHistory(bad); ok {
		t.Fatal("removed latest exchange")
	}
}
