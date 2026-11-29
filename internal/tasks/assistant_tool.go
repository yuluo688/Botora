package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"
)

var errTaskWaiting = errors.New("任务正在等待用户。可继续读取和核对，修改操作请等待用户回应")

func (a *assistantRun) toolReady(ctx context.Context, gen uint64, name string) error {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.r.gen != gen || ctx.Err() != nil {
		return errFenced
	}
	if a.r.t.State == "running" {
		return nil
	}
	if a.r.t.State != "waiting_user" || a.r.t.PendingInput == nil {
		return errFenced
	}
	// While an input or approval is pending, read-only work can continue
	// without granting the pending action or using a manually controlled page.
	switch name {
	case "get_host_status", "host_list", "host_glob", "host_grep", "host_read",
		"list_workspace_files", "read_workspace_text", "read_older_conversation", "search_conversation",
		"list_collaborator_bots", "inspect_browser_workspace", "list_browser_tabs", "see_browser_workspace",
		"get_delegated_task":
		return nil
	default:
		return errTaskWaiting
	}
}

func toolWaitResult(err error) (string, error) {
	if !errors.Is(err, errTaskWaiting) {
		return "", err
	}
	data, marshalErr := json.Marshal(map[string]string{"error": err.Error()})
	return string(data), marshalErr
}

type gatedTypedTool[In any] struct {
	run      *assistantRun
	gen      uint64
	info     *schema.ToolInfo
	required []string
	fn       func(context.Context, In) (any, error)
}

func (t *gatedTypedTool[In]) Info(_ context.Context) (*schema.ToolInfo, error) {
	return t.info, nil
}

func (t *gatedTypedTool[In]) InvokableRun(ctx context.Context, raw string, _ ...tool.Option) (string, error) {
	a := t.run
	a.r.gate.Lock()
	defer a.r.gate.Unlock()
	if err := a.toolReady(ctx, t.gen, t.info.Name); err != nil {
		return toolWaitResult(err)
	}
	a.calls++

	var input In
	if len(raw) > 512<<10 {
		return `{"error":"工具参数格式无效或过大"}`, nil
	}
	rawBody := strings.TrimSpace(raw)
	if rawBody == "" {
		rawBody = "{}"
	}
	var rawMap map[string]json.RawMessage
	if json.Unmarshal([]byte(rawBody), &rawMap) != nil || rawMap == nil {
		return `{"error":"工具参数格式无效或过大"}`, nil
	}
	for _, key := range t.required {
		if _, ok := rawMap[key]; !ok {
			return `{"error":"缺少必需的工具参数"}`, nil
		}
	}
	dec := json.NewDecoder(strings.NewReader(rawBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return `{"error":"包含未定义的参数字段或类型无效"}`, nil
	}

	result, err := t.fn(ctx, input)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		a.reportToolFailure(t.info.Name, rawBody, err)
		result = map[string]any{"error": err.Error()}
	} else {
		a.recordToolTaint(t.info.Name, rawBody, result)
		result = wrapUntrustedToolResult(t.info.Name, rawBody, result)
	}
	b, err := json.Marshal(result)
	return string(b), err
}

func newGatedTool[In any](a *assistantRun, gen uint64, name, description string, fn func(context.Context, In) (any, error)) tool.BaseTool {
	info, err := toolutils.GoStruct2ToolInfo[In](name, description)
	if err != nil {
		info = &schema.ToolInfo{Name: name, Desc: description}
	}
	var required []string
	if info.ParamsOneOf != nil {
		if js, sErr := info.ParamsOneOf.ToJSONSchema(); sErr == nil && js != nil {
			required = js.Required
		}
	}
	return &gatedTypedTool[In]{run: a, gen: gen, info: info, required: required, fn: fn}
}
