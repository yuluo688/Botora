package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"botora/internal/browser"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

type fake struct {
	bot    string
	target int
}

func (f fake) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) { return f, nil }
func (f fake) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	m, err := f.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{m}), nil
}
func (f fake) Generate(ctx context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	last := msgs[len(msgs)-1]
	if last.Role != schema.Tool {
		return call("observe", "inspect_page"), nil
	}
	var state browser.State
	if err := json.Unmarshal([]byte(last.Content), &state); err != nil {
		return nil, err
	}
	if state.Account != f.bot || state.Cookie != "account="+f.bot {
		return nil, errors.New("测试页隔离标记不匹配")
	}
	if f.bot == "b2" && state.Count >= 2 && state.Confirmations == 0 {
		return schema.AssistantMessage("wait", nil), nil
	}
	if state.Count >= f.target {
		return schema.AssistantMessage("done", nil), nil
	}
	if last.ToolCallID == "observe" {
		return call("advance", "advance_fixture"), nil
	}
	return schema.AssistantMessage("continue", nil), nil
}

func call(id, name string) *schema.Message {
	return schema.AssistantMessage("", []schema.ToolCall{{ID: id, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: "{}"}}})
}

func Tick(ctx context.Context, bot, goal string, target int, invoke func(context.Context, string) (browser.State, error)) (string, error) {
	return Execute(ctx, fake{bot, target}, fixtureTools(invoke, func(s browser.State) any { return s }), goal, 4)
}

func fixtureTools(invoke func(context.Context, string) (browser.State, error), view func(browser.State) any) []tool.BaseTool {
	bind := func(name, desc string) Tool {
		return Tool{Name: name, Description: desc, Run: func(ctx context.Context, in string) (string, error) {
			var args map[string]json.RawMessage
			if err := json.Unmarshal([]byte(in), &args); err != nil || args == nil || len(args) != 0 {
				return "", fmt.Errorf("%s 不接受参数", name)
			}
			state, err := invoke(ctx, name)
			if err != nil {
				return "", err
			}
			b, err := json.Marshal(view(state))
			return string(b), err
		}}
	}
	return []tool.BaseTool{bind("inspect_page", "Read the built-in test page counter and confirmation state. No arguments."), bind("advance_fixture", "Click the built-in test page button once and return the new state. No arguments.")}
}

// RunLiveFixture gives a real model only two fixture-specific tools. The user's
// free-form goal and the browser's cookie are never sent to the model.
func RunLiveFixture(ctx context.Context, m model.ToolCallingChatModel, bot string, target int, invoke func(context.Context, string) (browser.State, error)) (string, error) {
	var mu sync.Mutex
	var last browser.State
	var observed bool
	var toolErr error
	guarded := func(ctx context.Context, name string) (state browser.State, err error) {
		mu.Lock()
		defer mu.Unlock()
		if toolErr != nil {
			return state, toolErr
		}
		defer func() { toolErr = err }()
		if name == "advance_fixture" && (!observed || last.Count >= target || fixtureNeedsUser(bot, last)) {
			return state, errors.New("测试按钮不可点击：未观察、已经到达目标或正在等待确认")
		}
		state, err = invoke(ctx, name)
		if err != nil {
			return state, err
		}
		if state.Account != bot || state.Cookie != "account="+bot {
			return state, errors.New("测试页隔离标记不匹配")
		}
		if name == "advance_fixture" && state.Count != last.Count+1 {
			return state, errors.New("测试按钮点击结果与预期不符")
		}
		last, observed = state, true
		return state, nil
	}
	tools := fixtureTools(guarded, func(s browser.State) any {
		return map[string]any{"count": s.Count, "target": target, "needs_confirmation": fixtureNeedsUser(bot, s)}
	})
	prompt := fmt.Sprintf(`Run the fixed browser test for %s. First call inspect_page. If needs_confirmation is true, stop using tools and reply wait. If count is at least target, stop using tools and reply done. Otherwise call advance_fixture once, then check its returned state and follow the same rules. Use one tool per turn, no arguments, no prose between calls. Continue until you must stop.`, bot)
	if _, err := Execute(ctx, m, tools, prompt, target+5); err != nil {
		return "", err
	}
	mu.Lock()
	defer mu.Unlock()
	if toolErr != nil {
		return "", toolErr
	}
	if observed && fixtureNeedsUser(bot, last) {
		return "wait", nil
	}
	if observed && last.Count >= target {
		return "done", nil
	}
	return "", errors.New("模型结束时，浏览器尚未到达目标或确认点")
}

func fixtureNeedsUser(bot string, s browser.State) bool {
	return bot == "b2" && s.Count >= 2 && s.Confirmations == 0
}
