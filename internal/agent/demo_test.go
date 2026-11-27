package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"botora/internal/browser"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type scriptedModel struct {
	mu    sync.Mutex
	steps []string
	seen  []string
	final string
}

func (m *scriptedModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m *scriptedModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, msg := range messages {
		if msg.Role == schema.Tool {
			m.seen = append(m.seen, msg.Content)
		}
	}
	if len(m.steps) == 0 {
		if m.final != "" {
			return schema.AssistantMessage(m.final, nil), nil
		}
		return schema.AssistantMessage("done", nil), nil
	}
	next := m.steps[0]
	name, args, hasArgs := strings.Cut(next, " ")
	id := next + string(rune('a'+len(m.steps)))
	m.steps = m.steps[1:]
	out := call(id, name)
	if hasArgs {
		out.ToolCalls[0].Function.Arguments = args
	}
	return out, nil
}

func (m *scriptedModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	out, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{out}), nil
}

func TestLiveFixtureUsesObservedStateAndGuardsActions(t *testing.T) {
	for _, tc := range []struct {
		name, bot, want string
		start, confirm  int
		actions         []string
		clicks          int
	}{
		{"cannot claim success", "b1", "", 0, 0, []string{"inspect_page"}, 0},
		{"must observe first", "b1", "", 0, 0, []string{"advance_fixture"}, 0},
		{"cannot click while waiting", "b2", "", 1, 0, []string{"inspect_page", "advance_fixture", "advance_fixture"}, 1},
		{"pause is based on page", "b2", "wait", 1, 0, []string{"inspect_page", "advance_fixture"}, 1},
		{"confirmed page can resume", "b2", "done", 2, 1, []string{"inspect_page", "advance_fixture"}, 1},
		{"cannot overshoot", "b1", "", 2, 0, []string{"inspect_page", "advance_fixture", "advance_fixture"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &scriptedModel{steps: tc.actions}
			state := browser.State{Account: tc.bot, Cookie: "account=" + tc.bot, Count: tc.start, Confirmations: tc.confirm}
			clicks := 0
			got, err := RunLiveFixture(t.Context(), m, tc.bot, 3, func(_ context.Context, name string) (browser.State, error) {
				if name == "advance_fixture" {
					clicks++
					state.Count++
				}
				return state, nil
			})
			if got != tc.want || (err != nil) != (tc.want == "") || clicks != tc.clicks {
				t.Fatalf("got %q (%v), %d clicks; want %q, %d clicks", got, err, clicks, tc.want, tc.clicks)
			}
			for _, result := range m.seen {
				if strings.Contains(result, "cookie") || strings.Contains(result, "account") {
					t.Fatal("tool output exposed the browser isolation markers")
				}
			}
		})
	}
}
