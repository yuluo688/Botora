package provider

import (
	"context"
	"errors"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type managedRetriesKey struct{}

type nonRetryableError interface {
	NonRetryable() bool
}

func isNonRetryable(err error) bool {
	var response HTTPError
	if errors.As(err, &response) && response.NonRetryableQuotaOrAuth() {
		return true
	}
	var marker nonRetryableError
	return errors.As(err, &marker) && marker.NonRetryable()
}

func retryable(err error) bool {
	if isNonRetryable(err) {
		return false
	}
	var response HTTPError
	if errors.As(err, &response) {
		return response.Status == http.StatusRequestTimeout || response.Status == http.StatusTooManyRequests ||
			(response.Status >= 500 && response.Status != http.StatusNotImplemented && response.Status != http.StatusHTTPVersionNotSupported)
	}
	return errors.Is(err, ErrConnection) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrReadResponse) || errors.Is(err, errIncompleteStream)
}

func retryAfter(err error) time.Duration {
	var response HTTPError
	if errors.As(err, &response) {
		return response.RetryAfter
	}
	return 0
}

func retryModel[T any](ctx context.Context, call func(context.Context) (T, error)) (T, error) {
	const attempts = 3
	var out T
	var err error
	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		out, err = call(ctx)
		if !retryable(err) || attempt+1 == attempts {
			return out, err
		}
		var status HTTPError
		if errors.As(err, &status) && status.Status == modelGatewayTimeoutStatus {
			return out, err
		}
		backoff := (200 * time.Millisecond) << attempt
		backoff += rand.N(backoff / 2)
		delay := max(backoff, retryAfter(err))
		// A long Retry-After should route elsewhere immediately and leave this
		// provider cooling down for the indicated interval.
		if delay > time.Second {
			return out, err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return out, ctx.Err()
		case <-timer.C:
		}
	}
	return out, err
}

var ErrCoolingDown = errors.New("模型提供商正在冷却，请稍后重试")

// IsTransient reports whether a fresh model request may succeed later.
func IsTransient(err error) bool { return retryable(err) || errors.Is(err, ErrCoolingDown) }

type Health struct {
	mu      sync.Mutex
	until   time.Time
	probing bool
}

func (h *Health) acquire() (ok, probe bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.probing || time.Now().Before(h.until) {
		return false, false
	}
	if h.until.IsZero() {
		return true, false
	}
	h.probing = true
	return true, true
}

func (h *Health) complete(probe bool, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if retryable(err) {
		until := time.Now().Add(max(5*time.Second, retryAfter(err)))
		if h.until.Before(until) {
			h.until = until
		}
	} else if probe && !errors.Is(err, context.Canceled) {
		h.until = time.Time{}
	}
	if probe {
		h.probing = false
	}
}

type Candidate struct {
	ID       string
	AuthType string
	Model    model.ToolCallingChatModel
	Health   *Health
}

type resilientModel struct{ candidates []Candidate }

// Resilient routes a single model request through its primary and configured
// backups. A Health object is shared by the models on a particular provider.
func Resilient(primary Candidate, backups ...Candidate) model.ToolCallingChatModel {
	candidates := []Candidate{primary}
	seen := map[string]bool{primary.ID: true}
	for _, backup := range backups {
		if !seen[backup.ID] {
			candidates = append(candidates, backup)
			seen[backup.ID] = true
		}
	}
	return &resilientModel{candidates: candidates}
}

func (m *resilientModel) ContextWindow() int {
	if first, ok := m.candidates[0].Model.(interface{ ContextWindow() int }); ok {
		return first.ContextWindow()
	}
	return DefaultContextTokens
}

func (m *resilientModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound := make([]Candidate, 0, len(m.candidates))
	var firstErr error
	for _, c := range m.candidates {
		var err error
		c.Model, err = c.Model.WithTools(tools)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		bound = append(bound, c)
	}
	if len(bound) == 0 {
		return nil, firstErr
	}
	return &resilientModel{candidates: bound}, nil
}

func canFallback(err error) bool {
	if isNonRetryable(err) {
		return false
	}
	var response HTTPError
	if errors.As(err, &response) && (response.Status == http.StatusUnauthorized || response.Status == http.StatusForbidden || response.Status == http.StatusNotFound) {
		return true
	}
	return retryable(err) || errors.Is(err, ErrContextBudget)
}

func (m *resilientModel) run(ctx context.Context, invoke func(context.Context, Candidate) (bool, error)) error {
	ctx = context.WithValue(ctx, managedRetriesKey{}, true)
	var last error
	for _, c := range m.candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		ok, probe := c.Health.acquire()
		if !ok {
			continue
		}
		committed, err := retryModel(ctx, func(ctx context.Context) (bool, error) {
			committed, err := invoke(ctx, c)
			if committed && err != nil {
				// Retry is limited to attempts that produced zero chunks.
				return true, &committedStreamError{err}
			}
			return committed, err
		})
		var streamErr *committedStreamError
		if errors.As(err, &streamErr) {
			err = streamErr.err
		}
		healthErr := err
		if ctx.Err() != nil {
			healthErr = context.Canceled
		}
		c.Health.complete(probe, healthErr)
		if err == nil || committed || ctx.Err() != nil || c.AuthType == AuthTypeChatGPTOAuth || !canFallback(err) {
			return err
		}
		last = err
	}
	if last == nil {
		last = ErrCoolingDown
	}
	return last
}

type committedStreamError struct{ err error }

func (e *committedStreamError) Error() string { return e.err.Error() }

const modelOriginKey = "botora.provider.model_origin"

func tagModelOutput(msg *schema.Message, id string) *schema.Message {
	out := *msg
	out.Extra = maps.Clone(msg.Extra)
	if out.Extra == nil {
		out.Extra = make(map[string]any, 1)
	}
	out.Extra[modelOriginKey] = id
	return &out
}

func normalizeModelHistory(msgs []*schema.Message, id string) []*schema.Message {
	out := append([]*schema.Message(nil), msgs...)
	for i, msg := range out {
		from, _ := msg.Extra[modelOriginKey].(string)
		if msg.Role != schema.Assistant || from == "" || from == id {
			continue
		}
		// Tool IDs and arguments are portable across protocols. Hidden model
		// state, encrypted reasoning and SDK-specific signatures are local.
		copy := *msg
		copy.Extra = nil
		copy.ReasoningContent = ""
		copy.AssistantGenMultiContent = nil
		copy.MultiContent = nil
		copy.ToolCalls = append([]schema.ToolCall(nil), msg.ToolCalls...)
		for i := range copy.ToolCalls {
			copy.ToolCalls[i].Extra = nil
		}
		out[i] = &copy
	}
	return out
}

func (m *resilientModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	var out *schema.Message
	err := m.run(ctx, func(ctx context.Context, c Candidate) (bool, error) {
		msg, err := c.Model.Generate(ctx, normalizeModelHistory(msgs, c.ID), opts...)
		if err == nil {
			if msg == nil {
				return false, errIncompleteStream
			}
			out = tagModelOutput(msg, c.ID)
		}
		return false, err
	})
	return out, err
}

func (m *resilientModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reader, writer := schema.Pipe[*schema.Message](1)
	go func() {
		defer writer.Close()
		err := m.run(ctx, func(ctx context.Context, c Candidate) (bool, error) {
			source, err := c.Model.Stream(ctx, normalizeModelHistory(msgs, c.ID), opts...)
			if err != nil {
				return false, err
			}
			defer source.Close()
			first := true
			var prefix []*schema.Message
			for {
				msg, err := source.Recv()
				if errors.Is(err, io.EOF) && !first {
					return true, nil
				}
				if errors.Is(err, io.EOF) {
					return false, errIncompleteStream
				}
				if err != nil {
					return !first, err
				}
				if msg == nil {
					continue
				}
				if first {
					if msg.Content == "" && len(msg.ToolCalls) == 0 && len(msg.AssistantGenMultiContent) == 0 && len(msg.MultiContent) == 0 {
						prefix = append(prefix, msg)
						continue
					}
					if len(prefix) > 0 {
						prefix[0] = tagModelOutput(prefix[0], c.ID)
						for _, chunk := range prefix {
							if writer.Send(chunk, nil) {
								return true, context.Canceled
							}
						}
						prefix = nil
					} else {
						msg = tagModelOutput(msg, c.ID)
					}
					first = false
				}
				if writer.Send(msg, nil) {
					return true, context.Canceled
				}
			}
		})
		if err != nil {
			writer.Send(nil, err)
		}
	}()
	return reader, nil
}
