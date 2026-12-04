package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type stubTokenSource struct {
	token       atomic.Value
	refreshErr  error
	refreshCall atomic.Int32
}

func newStubTokenSource(initial string, refreshErr error) *stubTokenSource {
	ts := &stubTokenSource{refreshErr: refreshErr}
	ts.token.Store(initial)
	return ts
}

func (s *stubTokenSource) Token(context.Context) (string, error) {
	v, _ := s.token.Load().(string)
	return v, nil
}

func (s *stubTokenSource) RefreshOnUnauthorized(_ context.Context, _ string) (string, error) {
	s.refreshCall.Add(1)
	if s.refreshErr != nil {
		return "", s.refreshErr
	}
	s.token.Store("fresh-access-token")
	return "fresh-access-token", nil
}

func TestResponsesChatGPTOAuthRestrictionsAndRefresh(t *testing.T) {
	t.Parallel()

	var authHeaders []string
	var capturedBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		authHeaders = append(authHeaders, auth)
		if auth == "Bearer stale-access-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_token"}}`))
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&capturedBody); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"delta\":\"ok\"}\n\n")
		_, _ = fmt.Fprint(w, "event: response.completed\ndata: {\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok\"}]}]}}\n\n")
	}))
	defer server.Close()

	ts := newStubTokenSource("stale-access-token", nil)
	mdl, err := NewResponses(Config{
		Endpoint:      server.URL + "/v1/responses",
		Model:         "gpt-5-codex",
		Protocol:      "responses",
		AuthType:      AuthTypeChatGPTOAuth,
		TokenSource:   ts,
		ContextTokens: 65536,
	})
	if err != nil {
		t.Fatalf("NewResponses: %v", err)
	}

	msgs := []*schema.Message{
		schema.SystemMessage("You are Botora."),
		schema.UserMessage("Hi"),
		schema.SystemMessage("Compaction note."),
		schema.UserMessage("Continue"),
	}
	reader, err := mdl.Stream(WithContextBudget(context.Background()), msgs)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	defer reader.Close()
	for {
		_, err := reader.Recv()
		if err != nil {
			break
		}
	}

	if got := ts.refreshCall.Load(); got != 1 {
		t.Fatalf("expected 1 unauthorized refresh, got %d", got)
	}
	if !slices.Equal(authHeaders, []string{"Bearer stale-access-token", "Bearer fresh-access-token"}) {
		t.Fatalf("unexpected auth headers sequence: %#v", authHeaders)
	}
	if capturedBody["instructions"] != "You are Botora." {
		t.Fatalf("expected top-level instructions, got %#v", capturedBody["instructions"])
	}
	if _, exists := capturedBody["max_output_tokens"]; exists {
		t.Fatalf("max_output_tokens must be omitted for chatgpt_oauth")
	}
	input, _ := capturedBody["input"].([]any)
	if len(input) != 3 {
		t.Fatalf("expected 3 input items after moving leading system msg to instructions, got %d", len(input))
	}
	midSys, _ := input[1].(map[string]any)
	if midSys["role"] != "developer" {
		t.Fatalf("expected mid-conversation system role mapped to developer, got %#v", midSys["role"])
	}
}

func TestResponsesChatGPTOAuthSSEErrorParsing(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: error\ndata: {\"error\":{\"code\":\"subscription_sharing_usage_limit_exceeded\",\"param\":\"plan\"}}\n\n")
	}))
	defer server.Close()

	mdl, err := NewResponses(Config{
		Endpoint:    server.URL + "/v1/responses",
		Model:       "gpt-5",
		Protocol:    "responses",
		AuthType:    AuthTypeChatGPTOAuth,
		TokenSource: newStubTokenSource("tok", nil),
	})
	if err != nil {
		t.Fatalf("NewResponses: %v", err)
	}
	_, err = mdl.Generate(context.Background(), []*schema.Message{schema.UserMessage("hi")})
	var httpErr HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("expected HTTPError, got %v", err)
	}
	if httpErr.Status != http.StatusTooManyRequests || httpErr.Code != "subscription_sharing_usage_limit_exceeded" || httpErr.Param != "plan" {
		t.Fatalf("unexpected HTTPError fields: %+v", httpErr)
	}
	if retryable(err) {
		t.Fatalf("quota exceeded error must not be retryable")
	}
}

func TestProbeChatGPTModelsFiltersVisibilityAndRefreshes401(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer expired" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_token"}}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"models": [
				{"slug": "gpt-5.3-codex", "display_name": "GPT-5.3 Codex", "visibility": "list"},
				{"slug": "internal-hidden", "display_name": "Hidden", "visibility": "hide"},
				{"slug": "gpt-5.2", "display_name": "GPT-5.2", "visibility": "list"}
			]
		}`))
	}))
	defer server.Close()

	ts := newStubTokenSource("expired", nil)
	res, err := ProbeChatGPTModelsWithSource(context.Background(), ts, server.URL+"/v1/models")
	if err != nil {
		t.Fatalf("ProbeChatGPTModelsWithSource: %v", err)
	}
	want := []ModelSummary{
		{ID: "gpt-5.3-codex", DisplayName: "GPT-5.3 Codex"},
		{ID: "gpt-5.2", DisplayName: "GPT-5.2"},
	}
	if !slices.Equal(res.Models, want) {
		t.Fatalf("got models %#v, want %#v", res.Models, want)
	}
}

type failingChatModel struct{ err error }

func (f failingChatModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return nil, f.err
}

func (f failingChatModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, f.err
}

func (f failingChatModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return f, nil
}

type panicIfCalledModel struct{}

func (panicIfCalledModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	panic("paid API key backup model must never be called after chatgpt_oauth failure")
}

func (panicIfCalledModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	panic("paid API key backup model must never be called after chatgpt_oauth failure")
}

func (p panicIfCalledModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return p, nil
}

func TestResilientDoesNotFallbackFromChatGPTOAuth(t *testing.T) {
	t.Parallel()

	primaryErr := HTTPError{
		Status:   http.StatusTooManyRequests,
		Protocol: "Responses",
		Code:     "subscription_sharing_usage_limit_exceeded",
		AuthType: AuthTypeChatGPTOAuth,
	}
	rm := Resilient(
		Candidate{ID: "oauth:gpt-5", AuthType: AuthTypeChatGPTOAuth, Model: failingChatModel{err: primaryErr}, Health: &Health{}},
		Candidate{ID: "apikey:gpt-4.1", AuthType: AuthTypeAPIKey, Model: panicIfCalledModel{}, Health: &Health{}},
	)
	_, err := rm.Generate(context.Background(), []*schema.Message{schema.UserMessage("hi")})
	if !errors.Is(err, primaryErr) {
		t.Fatalf("expected primary ChatGPT OAuth error without paid fallback, got %v", err)
	}
}
