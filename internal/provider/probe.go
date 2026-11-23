package provider

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"bothub/internal/agent"
	"bothub/internal/store"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// Probe exposes two synthetic tools only. No host, browser or user data is sent.
func Probe(ctx context.Context, c Config) error {
	m, err := NewResponses(c)
	if err != nil {
		return err
	}
	secret := store.ID()
	var mu sync.Mutex
	issued, verified := false, false
	param := func(name string) map[string]*schema.ParameterInfo {
		return map[string]*schema.ParameterInfo{name: {Type: schema.String, Required: true}}
	}
	readOne := func(raw, k string) (string, bool) {
		var in map[string]string
		err := json.Unmarshal([]byte(raw), &in)
		v, ok := in[k]
		return v, err == nil && ok && len(in) == 1
	}
	a := agent.Tool{Name: "issue_marker", Description: "Issue a synthetic random marker; input scope must be demo.", Params: param("scope"), Run: func(_ context.Context, raw string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if scope, ok := readOne(raw, "scope"); !ok || scope != "demo" || issued {
			return "", errors.New("issue_marker 参数或调用次数无效")
		}
		issued = true
		return secret, nil
	}}
	b := agent.Tool{Name: "verify_marker", Description: "Verify the exact marker returned by issue_marker in the previous round.", Params: param("marker"), Run: func(_ context.Context, raw string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if marker, ok := readOne(raw, "marker"); !ok || !issued || verified || marker != secret {
			return "", errors.New("verify_marker 没有收到上一轮的原始值")
		}
		verified = true
		return "VERIFIED", nil
	}}
	out, err := agent.Execute(ctx, m, []tool.BaseTool{a, b}, "Call issue_marker with scope 'demo'. After receiving its result, call verify_marker in a separate turn with that exact returned string. After the verification tool succeeds, reply with the word VERIFIED.", 5)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	if !verified || !strings.Contains(out, "VERIFIED") {
		return errors.New("模型没有完成两轮匹配的工具调用")
	}
	return nil
}
