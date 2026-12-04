package provider

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
)

const completedResponseFrame = "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"OK\"}]}],\"usage\":{\"input_tokens\":10,\"output_tokens\":1,\"total_tokens\":11}}}\n\n"

func TestResponsesStreamReadsTerminalWithoutWaitingForClose(t *testing.T) {
	closed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Stream bool }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Stream || !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			t.Error("missing stream:true or the SSE Accept header", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, completedResponseFrame)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(closed)
	}))
	defer server.Close()
	m, err := NewResponses(probeConfig(server))
	if err != nil {
		t.Fatal(err)
	}
	var recorded *schema.TokenUsage
	ctx := WithUsageRecorder(t.Context(), func(_ UsageSource, usage *schema.TokenUsage) { recorded = usage })
	stream, err := m.Stream(ctx, []*schema.Message{schema.UserMessage("hello")})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	msg, err := stream.Recv()
	if err != nil || msg.Content != "OK" || recorded == nil || recorded.TotalTokens != 11 || msg.ResponseMeta.Usage != recorded {
		t.Fatalf("response or usage missing: %+v, %v", msg, err)
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected only the complete response, received %v", err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("terminal frame did not close the HTTP response body")
	}
}

func TestResponsesStreamRejectsUnfinishedOrInvalidResultsWithoutReplay(t *testing.T) {
	for _, tc := range []struct {
		name, frames string
		want         error
	}{
		{"early EOF", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n", ErrIncompleteResponse},
		{"done without terminal", "data: [DONE]\n\n", ErrIncompleteResponse},
		{"unstructured error event", "event: error\ndata: upstream private error\n\n", ErrIncompleteResponse},
		{"upstream failed", "data: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":\"upstream private error\"}}\n\n", ErrIncompleteResponse},
		{"incomplete", "data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\"}}\n\n", ErrIncompleteResponse},
		{"missing response", "data: {\"type\":\"response.completed\"}\n\n", ErrInvalidResponse},
		{"mismatched terminal status", "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"incomplete\"}}\n\n", ErrInvalidResponse},
		{"invalid JSON", "data: {upstream private error}\n\n", ErrInvalidResponse},
		{"invalid tool call", "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"function_call\",\"call_id\":\"bad\",\"name\":\"unregistered\",\"arguments\":\"{}\"}]}}\n\n", ErrInvalidToolCall},
		{"oversized frame", "data: " + strings.Repeat("x", maxResponsesEventBytes) + "\n\n", ErrResponseTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tc.frames)
			}))
			defer server.Close()
			m, err := NewResponses(probeConfig(server))
			if err != nil {
				t.Fatal(err)
			}
			msg, err := m.Generate(t.Context(), []*schema.Message{schema.UserMessage("hello")})
			if !errors.Is(err, tc.want) || msg != nil || calls.Load() != 1 || strings.Contains(err.Error(), "upstream private error") {
				t.Fatalf("got %+v, %v (%d requests), want %v from one request", msg, err, calls.Load(), tc.want)
			}
		})
	}
}

func TestResponsesDeadlineExtendsOnlyForSuccessfulSSEHeaders(t *testing.T) {
	const initial = 200 * time.Millisecond
	const stream = 650 * time.Millisecond
	for _, tc := range []struct {
		name, mediaType string
		finishAfter     time.Duration
		stage           RequestStage
		wantTimeout     time.Duration
	}{
		{name: "SSE completes beyond initial deadline", mediaType: "text/event-stream", finishAfter: 350 * time.Millisecond},
		{name: "no headers", stage: StageWaitResponse, wantTimeout: initial},
		{name: "JSON fallback", mediaType: "application/json", stage: StageReadResponse, wantTimeout: initial},
		{name: "stalled SSE", mediaType: "text/event-stream", stage: StageReadResponse, wantTimeout: stream},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if tc.mediaType != "" {
					w.Header().Set("Content-Type", tc.mediaType)
					w.(http.Flusher).Flush()
				}
				if tc.finishAfter == 0 {
					if tc.wantTimeout == stream {
						ticker := time.NewTicker(80 * time.Millisecond)
						defer ticker.Stop()
						for {
							select {
							case <-r.Context().Done():
								return
							case <-ticker.C:
								_, _ = io.WriteString(w, ": keep-alive\n\n")
								w.(http.Flusher).Flush()
							}
						}
					}
					<-r.Context().Done()
					return
				}
				select {
				case <-time.After(tc.finishAfter):
					_, _ = io.WriteString(w, completedResponseFrame)
				case <-r.Context().Done():
				}
			}))
			defer server.Close()
			config := probeConfig(server)
			config.Timeout, config.StreamTimeout = initial, stream
			m, err := NewResponses(config)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := m.Generate(t.Context(), []*schema.Message{schema.UserMessage("hello")})
			if tc.wantTimeout == 0 {
				if err != nil || msg.Content != "OK" {
					t.Fatalf("expected successful streamed response, received %+v, %v", msg, err)
				}
				return
			}
			var timeout RequestTimeoutError
			if !errors.As(err, &timeout) || timeout.Timeout != tc.wantTimeout || timeout.Stage != tc.stage {
				t.Fatalf("expected stage %v with timeout %v, got %+v, %v", tc.stage, tc.wantTimeout, timeout, err)
			}
		})
	}
}

func TestResponsesAcceptsSSEWithoutContentTypeHeader(t *testing.T) {
	const ssePayload = "event: response.output_text.delta\ndata: {\"delta\":\"OK\"}\n\n" + completedResponseFrame
	for _, ct := range []string{"", "text/plain; charset=utf-8"} {
		t.Run("ct="+ct, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if ct != "" {
					w.Header().Set("Content-Type", ct)
				} else {
					w.Header()["Content-Type"] = nil
				}
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, ssePayload)
			}))
			defer server.Close()

			m, err := NewResponses(probeConfig(server))
			if err != nil {
				t.Fatal(err)
			}
			msg, err := m.Generate(t.Context(), []*schema.Message{schema.UserMessage("hello")})
			if err != nil || msg.Content != "OK" {
				t.Fatalf("Generate got %+v, %v", msg, err)
			}

			sr, err := m.Stream(t.Context(), []*schema.Message{schema.UserMessage("hello")})
			if err != nil {
				t.Fatal(err)
			}
			defer sr.Close()
			var got strings.Builder
			for {
				chunk, err := sr.Recv()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if chunk != nil {
					got.WriteString(chunk.Content)
				}
			}
			if got.String() != "OK" {
				t.Fatalf("Stream got %q, want OK", got.String())
			}
		})
	}
}
