package agent_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"bothub/internal/agent"
	"bothub/internal/provider"
	"github.com/cloudwego/eino/components/tool"
)

func TestLongAssistantRunContinuesWithoutRepeatingTools(t *testing.T) {
	var requests, actions atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		step := requests.Add(1)
		if step == 4 && (!strings.Contains(string(body), "不要重复") || !strings.Contains(string(body), "result-3")) {
			t.Errorf("compacted request missing safety note or latest observation")
		}
		if step <= 3 {
			fmt.Fprintf(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"call-%d","type":"function","function":{"name":"observe","arguments":"{}"}}]}}]}`, step)
			return
		}
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"completed"}}]}`)
	}))
	defer s.Close()
	m, err := provider.NewChatCompletions(provider.Config{Endpoint: s.URL + "/chat/completions", Protocol: "chat_completions", Model: "test", APIKey: "synthetic", ContextTokens: 16384})
	if err != nil {
		t.Fatal(err)
	}
	observe := agent.Tool{Name: "observe", Description: "observe", Run: func(context.Context, string) (string, error) {
		return fmt.Sprintf("result-%d %s", actions.Add(1), strings.Repeat("x", 6000)), nil
	}}
	result, err := agent.RunAssistant(provider.WithContextBudget(context.Background()), m, agent.Conversation{}, "观察后回答", []tool.BaseTool{observe})
	if err != nil || result != "completed" || actions.Load() != 3 || requests.Load() != 4 {
		t.Fatalf("result=%q error=%v actions=%d requests=%d", result, err, actions.Load(), requests.Load())
	}
}
