package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

// Ordered execution stages ensure user/plugin hooks never preempt security or policy guards.
const (
	StageSecurity  = 100
	StagePolicy    = 200
	StageExtension = 300
	StageObserver  = 400
)

type Action string

const (
	ActionAllow           Action = "allow"
	ActionDeny            Action = "deny"
	ActionRequireApproval Action = "require_approval"
)

// Decision is returned by BeforeTool interceptors.
type Decision struct {
	Action       Action
	Reason       string
	ArgsOverride map[string]any
}

func Allow() Decision              { return Decision{Action: ActionAllow} }
func Deny(reason string) Decision  { return Decision{Action: ActionDeny, Reason: reason} }
func RequireApproval(r string) Decision {
	return Decision{Action: ActionRequireApproval, Reason: r}
}

type ToolBeforeInput struct {
	TaskID     string
	BotID      string
	ToolName   string
	ReadOnly   bool
	Args       map[string]any
	TrustLevel string
	Depth      int
}

type ToolAfterInput struct {
	TaskID   string
	BotID    string
	ToolName string
	Args     map[string]any
	Result   string
	Err      error
	Duration time.Duration
}

type LLMBeforeInput struct {
	TaskID       string
	BotID        string
	Model        string
	MessageCount int
	ToolCount    int
	PromptChars  int
}

type LLMAfterInput struct {
	TaskID       string
	BotID        string
	Model        string
	FinishReason string
	InputTokens  int64
	OutputTokens int64
	CachedTokens int64
	Err          error
	Duration     time.Duration
}

type ToolInterceptor interface {
	BeforeTool(ctx context.Context, in *ToolBeforeInput) (Decision, error)
	AfterTool(ctx context.Context, in *ToolAfterInput) (string, error)
}

type LLMInterceptor interface {
	BeforeLLM(ctx context.Context, in *LLMBeforeInput) error
	AfterLLM(ctx context.Context, in *LLMAfterInput) error
}

// ToolFuncs adapts inline closures to ToolInterceptor.
type ToolFuncs struct {
	Before func(ctx context.Context, in *ToolBeforeInput) (Decision, error)
	After  func(ctx context.Context, in *ToolAfterInput) (string, error)
}

func (f ToolFuncs) BeforeTool(ctx context.Context, in *ToolBeforeInput) (Decision, error) {
	if f.Before == nil {
		return Allow(), nil
	}
	return f.Before(ctx, in)
}

func (f ToolFuncs) AfterTool(ctx context.Context, in *ToolAfterInput) (string, error) {
	if f.After == nil {
		return in.Result, nil
	}
	return f.After(ctx, in)
}

// LLMFuncs adapts inline closures to LLMInterceptor.
type LLMFuncs struct {
	Before func(ctx context.Context, in *LLMBeforeInput) error
	After  func(ctx context.Context, in *LLMAfterInput) error
}

func (f LLMFuncs) BeforeLLM(ctx context.Context, in *LLMBeforeInput) error {
	if f.Before == nil {
		return nil
	}
	return f.Before(ctx, in)
}

func (f LLMFuncs) AfterLLM(ctx context.Context, in *LLMAfterInput) error {
	if f.After == nil {
		return nil
	}
	return f.After(ctx, in)
}

type registeredToolHook struct {
	id          uint64
	name        string
	stage       int
	failClosed  bool
	interceptor ToolInterceptor
}

type registeredLLMHook struct {
	id          uint64
	name        string
	stage       int
	failClosed  bool
	interceptor LLMInterceptor
}

// Registry runs prioritized interceptors with security fail-closed vs observer isolation.
type Registry struct {
	mu        sync.RWMutex
	nextID    uint64
	toolHooks []registeredToolHook
	llmHooks  []registeredLLMHook
}

func NewRegistry() *Registry {
	return &Registry{}
}

// RegisterTool adds a tool lifecycle hook at the specified priority stage.
// Hooks at StageSecurity/StagePolicy with failClosed=true abort on error; StageObserver isolates errors.
func (r *Registry) RegisterTool(name string, stage int, failClosed bool, h ToolInterceptor) func() {
	if h == nil {
		return func() {}
	}
	r.mu.Lock()
	r.nextID++
	id := r.nextID
	r.toolHooks = append(r.toolHooks, registeredToolHook{
		id:          id,
		name:        name,
		stage:       stage,
		failClosed:  failClosed,
		interceptor: h,
	})
	sort.SliceStable(r.toolHooks, func(i, j int) bool {
		return r.toolHooks[i].stage < r.toolHooks[j].stage
	})
	r.mu.Unlock()

	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for i, item := range r.toolHooks {
			if item.id == id {
				r.toolHooks = append(r.toolHooks[:i], r.toolHooks[i+1:]...)
				break
			}
		}
	}
}

// RegisterLLM adds an LLM turn lifecycle hook at the specified priority stage.
func (r *Registry) RegisterLLM(name string, stage int, failClosed bool, h LLMInterceptor) func() {
	if h == nil {
		return func() {}
	}
	r.mu.Lock()
	r.nextID++
	id := r.nextID
	r.llmHooks = append(r.llmHooks, registeredLLMHook{
		id:          id,
		name:        name,
		stage:       stage,
		failClosed:  failClosed,
		interceptor: h,
	})
	sort.SliceStable(r.llmHooks, func(i, j int) bool {
		return r.llmHooks[i].stage < r.llmHooks[j].stage
	})
	r.mu.Unlock()

	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		for i, item := range r.llmHooks {
			if item.id == id {
				r.llmHooks = append(r.llmHooks[:i], r.llmHooks[i+1:]...)
				break
			}
		}
	}
}

func (r *Registry) RunBeforeTool(ctx context.Context, in *ToolBeforeInput) (Decision, error) {
	if r == nil || in == nil {
		return Allow(), nil
	}
	r.mu.RLock()
	hooks := append([]registeredToolHook(nil), r.toolHooks...)
	r.mu.RUnlock()

	for _, h := range hooks {
		if ctx.Err() != nil {
			return Deny("上下文已取消"), ctx.Err()
		}
		dec, err := invokeBeforeToolSafely(ctx, h.interceptor, in)
		if err != nil {
			if h.failClosed || h.stage <= StagePolicy {
				return Deny("工具前置策略检查失败: " + err.Error()), err
			}
			continue
		}
		if len(dec.ArgsOverride) > 0 {
			in.Args = cloneMap(dec.ArgsOverride)
		}
		switch dec.Action {
		case ActionDeny, ActionRequireApproval:
			return dec, nil
		}
	}
	return Allow(), nil
}

func (r *Registry) RunAfterTool(ctx context.Context, in *ToolAfterInput) (string, error) {
	if r == nil || in == nil {
		return "", nil
	}
	r.mu.RLock()
	hooks := append([]registeredToolHook(nil), r.toolHooks...)
	r.mu.RUnlock()

	cur := in.Result
	for _, h := range hooks {
		if ctx.Err() != nil {
			break
		}
		next, err := invokeAfterToolSafely(ctx, h.interceptor, &ToolAfterInput{
			TaskID:   in.TaskID,
			BotID:    in.BotID,
			ToolName: in.ToolName,
			Args:     in.Args,
			Result:   cur,
			Err:      in.Err,
			Duration: in.Duration,
		})
		if err != nil {
			if h.failClosed || h.stage <= StagePolicy {
				return cur, err
			}
			continue
		}
		cur = next
	}
	return cur, nil
}

func (r *Registry) RunBeforeLLM(ctx context.Context, in *LLMBeforeInput) error {
	if r == nil || in == nil {
		return nil
	}
	r.mu.RLock()
	hooks := append([]registeredLLMHook(nil), r.llmHooks...)
	r.mu.RUnlock()

	for _, h := range hooks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := invokeBeforeLLMSafely(ctx, h.interceptor, in)
		if err != nil && (h.failClosed || h.stage <= StagePolicy) {
			return err
		}
	}
	return nil
}

func (r *Registry) RunAfterLLM(ctx context.Context, in *LLMAfterInput) {
	if r == nil || in == nil {
		return
	}
	r.mu.RLock()
	hooks := append([]registeredLLMHook(nil), r.llmHooks...)
	r.mu.RUnlock()

	for _, h := range hooks {
		_ = invokeAfterLLMSafely(ctx, h.interceptor, in)
	}
}

func invokeBeforeToolSafely(ctx context.Context, h ToolInterceptor, in *ToolBeforeInput) (dec Decision, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("hook panic recovered")
		}
	}()
	return h.BeforeTool(ctx, in)
}

func invokeAfterToolSafely(ctx context.Context, h ToolInterceptor, in *ToolAfterInput) (out string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("hook panic recovered")
		}
	}()
	return h.AfterTool(ctx, in)
}

func invokeBeforeLLMSafely(ctx context.Context, h LLMInterceptor, in *LLMBeforeInput) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("hook panic recovered")
		}
	}()
	return h.BeforeLLM(ctx, in)
}

func invokeAfterLLMSafely(ctx context.Context, h LLMInterceptor, in *LLMAfterInput) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("hook panic recovered")
		}
	}()
	return h.AfterLLM(ctx, in)
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		cp := make(map[string]any, len(src))
		for k, v := range src {
			cp[k] = v
		}
		return cp
	}
	var dst map[string]any
	if err := json.Unmarshal(raw, &dst); err != nil {
		cp := make(map[string]any, len(src))
		for k, v := range src {
			cp[k] = v
		}
		return cp
	}
	return dst
}
