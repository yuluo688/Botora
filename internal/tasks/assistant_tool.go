package tasks

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"
)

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
	a.s.mu.Lock()
	current := a.r.gen == t.gen && a.r.t.State == "running" && ctx.Err() == nil
	a.s.mu.Unlock()
	if !current {
		return "", errFenced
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
		result = map[string]any{"error": err.Error()}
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
