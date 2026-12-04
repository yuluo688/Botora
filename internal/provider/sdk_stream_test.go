package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func TestSDKProvidersStreamRealDeltas(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint, path string
		build                func(Config) (model.ToolCallingChatModel, error)
		first, last          []string
	}{
		{
			name: "anthropic", endpoint: "/v1/messages", path: "/v1/messages", build: NewAnthropic,
			first: []string{
				`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"model-test","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":8,"output_tokens":0}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"先"}}`,
			},
			last: []string{
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"完成"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":4}}`,
				`{"type":"message_stop"}`,
			},
		},
		{
			name: "gemini", endpoint: "/v1beta", path: "/v1beta/models/model-test:streamGenerateContent", build: NewGemini,
			first: []string{`{"candidates":[{"content":{"role":"model","parts":[{"text":"先"}]}}]}`},
			last:  []string{`{"candidates":[{"content":{"role":"model","parts":[{"text":"完成"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":8,"candidatesTokenCount":4,"totalTokenCount":12}}`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			finish := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					t.Errorf("request path %q, want %q", r.URL.Path, tc.path)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				send := func(chunk string) {
					if tc.name == "anthropic" {
						var event struct{ Type string }
						_ = json.Unmarshal([]byte(chunk), &event)
						fmt.Fprintf(w, "event: %s\n", event.Type)
					}
					fmt.Fprintf(w, "data: %s\n\n", chunk)
				}
				for _, chunk := range tc.first {
					send(chunk)
				}
				w.(http.Flusher).Flush()
				select {
				case <-finish:
				case <-r.Context().Done():
					return
				}
				for _, chunk := range tc.last {
					send(chunk)
				}
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cm, err := tc.build(Config{Protocol: tc.name, Endpoint: srv.URL + tc.endpoint, Model: "model-test", APIKey: "k"})
			if err != nil {
				t.Fatal(err)
			}
			var usage *schema.TokenUsage
			ctx = WithUsageRecorder(ctx, func(_ UsageSource, result *schema.TokenUsage) { usage = result })
			stream, err := cm.Stream(ctx, []*schema.Message{schema.UserMessage("测试")})
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			var text strings.Builder
			for text.Len() == 0 {
				chunk, err := stream.Recv()
				if err != nil {
					t.Fatalf("could not receive live chunk: %v", err)
				}
				text.WriteString(chunk.Content)
			}
			if text.String() != "先" {
				t.Fatalf("unexpected incremental reply %q", text.String())
			}
			close(finish)
			for {
				chunk, err := stream.Recv()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				text.WriteString(chunk.Content)
			}
			if text.String() != "先完成" || usage == nil || usage.PromptTokens != 8 || usage.CompletionTokens != 4 {
				t.Fatalf("stream=%q usage=%+v", text.String(), usage)
			}
		})
	}
}
