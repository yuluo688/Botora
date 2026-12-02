package agent

import (
	"context"
	"database/sql"
	"strings"
	"sync"

	"botora/internal/bus"
	"botora/internal/hooks"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// ToolEndpoint is a normalized tool invocation function receiving raw JSON arguments.
type ToolEndpoint func(ctx context.Context, arguments string) (string, error)

// ToolMiddleware wraps tool invocations inside the native agent loop (e.g. wait notices, live progress).
type ToolMiddleware func(ctx context.Context, toolName string, arguments string, next ToolEndpoint) (string, error)

// LoopOption configures native agent runtime capabilities cleanly without framework bloat.
type LoopOption func(*loopConfig)

type loopConfig struct {
	middlewares        []ToolMiddleware
	hooksReg           *hooks.Registry
	eventBus           *bus.Bus
	readOnlyFn         func(toolName string) bool
	toolProvider       func(ctx context.Context, current []tool.BaseTool) []tool.BaseTool
	toolLookup         func(name string) (tool.BaseTool, bool)
	steeringFn         func() []string
	archiveDB          *sql.DB
	botID              string
	taskID             string
	conversationID     string
	trustLevel         string
	maxParallelReads   int
	maxToolOutputBytes int
	contextBudget      int
}

type loopCfgKey struct{}

// WithLoopOptions binds native runtime options to ctx so callers like RunAssistantWithProgress
// pass hooks, event bus, tool providers, steering, and archive storage cleanly.
func WithLoopOptions(ctx context.Context, opts ...LoopOption) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := loopConfigFromContext(ctx)
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return context.WithValue(ctx, loopCfgKey{}, cfg)
}

func WithToolMiddlewares(mw ...ToolMiddleware) LoopOption {
	return func(c *loopConfig) {
		for _, m := range mw {
			if m != nil {
				c.middlewares = append(c.middlewares, m)
			}
		}
	}
}

func WithRuntimeHooks(reg *hooks.Registry) LoopOption {
	return func(c *loopConfig) { c.hooksReg = reg }
}

func WithRuntimeBus(b *bus.Bus) LoopOption {
	return func(c *loopConfig) { c.eventBus = b }
}

func WithReadOnlyClassifier(fn func(string) bool) LoopOption {
	return func(c *loopConfig) { c.readOnlyFn = fn }
}

func WithToolProvider(fn func(context.Context, []tool.BaseTool) []tool.BaseTool) LoopOption {
	return func(c *loopConfig) { c.toolProvider = fn }
}

func WithToolLookup(fn func(string) (tool.BaseTool, bool)) LoopOption {
	return func(c *loopConfig) { c.toolLookup = fn }
}

func WithSteeringSource(fn func() []string) LoopOption {
	return func(c *loopConfig) { c.steeringFn = fn }
}

func WithArchiveStorage(db *sql.DB, conversationID string, maxToolBytes int) LoopOption {
	return func(c *loopConfig) {
		c.archiveDB = db
		c.conversationID = conversationID
		if maxToolBytes > 0 {
			c.maxToolOutputBytes = maxToolBytes
		}
	}
}

func WithContextBudgetTokens(tokens int) LoopOption {
	return func(c *loopConfig) {
		if tokens > 0 {
			c.contextBudget = tokens
		}
	}
}

func WithTaskIdentity(botID, taskID, trustLevel string) LoopOption {
	return func(c *loopConfig) {
		c.botID = botID
		c.taskID = taskID
		c.trustLevel = trustLevel
	}
}

func loopConfigFromContext(ctx context.Context, opts ...LoopOption) loopConfig {
	var cfg loopConfig
	if ctx != nil {
		if prev, ok := ctx.Value(loopCfgKey{}).(loopConfig); ok {
			cfg = prev
			if len(prev.middlewares) > 0 {
				cfg.middlewares = append([]ToolMiddleware(nil), prev.middlewares...)
			}
		}
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.maxParallelReads <= 0 {
		cfg.maxParallelReads = 4
	}
	if cfg.maxToolOutputBytes <= 0 {
		cfg.maxToolOutputBytes = 24 * 1024
	}
	return cfg
}

// SteeringQueue provides a lightweight thread-safe mid-turn user/orchestrator directive buffer.
type SteeringQueue struct {
	mu    sync.Mutex
	items []string
}

func (q *SteeringQueue) Push(text string) {
	if q == nil {
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	q.mu.Lock()
	q.items = append(q.items, text)
	q.mu.Unlock()
}

func (q *SteeringQueue) Drain() []string {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return nil
	}
	out := q.items
	q.items = nil
	return out
}

// streamTagScrubber strips internal `<memory-context>...</memory-context>` blocks across streamed chunks
// so leaked internal memory tags never reach the user UI (hermes-agent pattern).
type streamTagScrubber struct {
	buf       strings.Builder
	insideTag bool
}

const (
	memTagOpen  = "<memory-context>"
	memTagClose = "</memory-context>"
)

func (s *streamTagScrubber) Push(chunk string) string {
	if chunk == "" {
		return ""
	}
	s.buf.WriteString(chunk)
	return s.drain(false)
}

func (s *streamTagScrubber) Flush() string {
	return s.drain(true)
}

func (s *streamTagScrubber) drain(eof bool) string {
	var out strings.Builder
	for {
		cur := s.buf.String()
		if cur == "" {
			break
		}
		if s.insideTag {
			idx := strings.Index(cur, memTagClose)
			if idx >= 0 {
				rest := strings.TrimLeft(cur[idx+len(memTagClose):], "\r\n")
				s.buf.Reset()
				s.buf.WriteString(rest)
				s.insideTag = false
				continue
			}
			// Keep potential partial close tag suffix unless EOF.
			if !eof && len(cur) > len(memTagClose) {
				s.buf.Reset()
				s.buf.WriteString(cur[len(cur)-len(memTagClose):])
			} else if eof {
				s.buf.Reset()
			}
			break
		}

		idx := strings.Index(cur, memTagOpen)
		if idx >= 0 {
			out.WriteString(cur[:idx])
			s.buf.Reset()
			s.buf.WriteString(cur[idx+len(memTagOpen):])
			s.insideTag = true
			continue
		}
		if eof {
			out.WriteString(cur)
			s.buf.Reset()
			break
		}
		hold := longestTagPrefixSuffix(cur, memTagOpen)
		emitLen := len(cur) - hold
		if emitLen > 0 {
			out.WriteString(cur[:emitLen])
			s.buf.Reset()
			s.buf.WriteString(cur[emitLen:])
		}
		break
	}
	return out.String()
}

func longestTagPrefixSuffix(text, tag string) int {
	maxCheck := len(tag) - 1
	if len(text) < maxCheck {
		maxCheck = len(text)
	}
	for n := maxCheck; n > 0; n-- {
		if strings.HasSuffix(text, tag[:n]) {
			return n
		}
	}
	return 0
}

// StripMemoryContextTags removes any internal `<memory-context>...</memory-context>` blocks from final text.
func StripMemoryContextTags(text string) string {
	var sc streamTagScrubber
	res := sc.Push(text) + sc.Flush()
	return strings.TrimSpace(res)
}

func cloneMessage(m *schema.Message) *schema.Message {
	if m == nil {
		return nil
	}
	cp := *m
	if len(m.ToolCalls) > 0 {
		cp.ToolCalls = append([]schema.ToolCall(nil), m.ToolCalls...)
	}
	if len(m.UserInputMultiContent) > 0 {
		cp.UserInputMultiContent = append([]schema.MessageInputPart(nil), m.UserInputMultiContent...)
	}
	if len(m.MultiContent) > 0 {
		cp.MultiContent = append([]schema.ChatMessagePart(nil), m.MultiContent...)
	}
	return &cp
}
