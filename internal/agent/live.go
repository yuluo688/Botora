package agent

import "context"

// LiveOutput represents streamed or finalized text and tool activity sent to UI listeners.
type LiveOutput struct {
	Reset bool
	Text  string
	Tool  string
}

type liveOutputKey struct{}

// WithLiveOutput attaches a listener that receives incremental model output and tool start events.
func WithLiveOutput(ctx context.Context, fn func(LiveOutput)) context.Context {
	if ctx == nil || fn == nil {
		return ctx
	}
	return context.WithValue(ctx, liveOutputKey{}, fn)
}

// WithoutLiveCallbacks detaches inherited UI streaming/step-text callbacks from child contexts
// (such as nested cross-Bot consultations).
func WithoutLiveCallbacks(ctx context.Context) context.Context {
	if ctx == nil {
		return nil
	}
	ctx = context.WithValue(ctx, liveOutputKey{}, (func(LiveOutput))(nil))
	return context.WithValue(ctx, stepTextKey{}, (func(string))(nil))
}

func liveOutputCallbackFromContext(ctx context.Context) func(LiveOutput) {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(liveOutputKey{}).(func(LiveOutput))
	return fn
}

// LiveToolMiddleware emits LiveOutput{Tool: toolName} before tool execution.
func LiveToolMiddleware(emit func(LiveOutput)) ToolMiddleware {
	return func(ctx context.Context, toolName, arguments string, next ToolEndpoint) (string, error) {
		if emit != nil && ctx.Err() == nil {
			emit(LiveOutput{Tool: toolName})
		}
		return next(ctx, arguments)
	}
}
