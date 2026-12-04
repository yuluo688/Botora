package provider

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"botora/internal/limits"
	"github.com/cloudwego/eino/schema"
)

func TestModelImageBase64CapacityLimitAcrossProtocols(t *testing.T) {
	if limits.Default().ModelImageBase64MaxBytes != 24<<20 {
		t.Fatalf("ModelImageBase64MaxBytes = %d, want 24 MiB", limits.Default().ModelImageBase64MaxBytes)
	}

	const customMax = 128
	okRaw := strings.Repeat("a", 96) // base64 length = 128
	okB64 := base64.StdEncoding.EncodeToString([]byte(okRaw))
	overRaw := strings.Repeat("a", 97) // base64 length = 132 > 128
	overB64 := base64.StdEncoding.EncodeToString([]byte(overRaw))

	makeMsg := func(b64 string) []*schema.Message {
		return []*schema.Message{{
			Role: schema.User,
			UserInputMultiContent: []schema.MessageInputPart{
				{Type: schema.ChatMessagePartTypeText, Text: "inspect"},
				{
					Type: schema.ChatMessagePartTypeImageURL,
					Image: &schema.MessageInputImage{
						MessagePartCommon: schema.MessagePartCommon{
							Base64Data: &b64,
							MIMEType:   "image/png",
						},
					},
				},
			},
		}}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "responses"):
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`)
		case strings.Contains(r.URL.Path, "chat/completions"):
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}]}`)
		case strings.Contains(r.URL.Path, "messages"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg_1",
				"type":        "message",
				"role":        "assistant",
				"model":       "claude",
				"stop_reason": "end_turn",
				"content":     []map[string]any{{"type": "text", "text": "ok"}},
			})
		case strings.Contains(r.URL.Path, "generateContent"):
			fmt.Fprint(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	for _, proto := range []string{"responses", "chat_completions", "anthropic", "gemini"} {
		t.Run(proto, func(t *testing.T) {
			endpoint := srv.URL
			switch proto {
			case "responses":
				endpoint = srv.URL + "/v1/responses"
			case "chat_completions":
				endpoint = srv.URL + "/v1/chat/completions"
			case "anthropic":
				endpoint = srv.URL + "/v1/messages"
			case "gemini":
				endpoint = srv.URL + "/v1beta"
			}
			cfg := Config{
				Endpoint:            endpoint,
				Protocol:            proto,
				Model:               "gemini-2.5-flash",
				APIKey:              "test",
				MaxImageBase64Bytes: customMax,
			}
			var generate func([]*schema.Message) (*schema.Message, error)
			switch proto {
			case "responses":
				m, err := NewResponses(cfg)
				if err != nil {
					t.Fatal(err)
				}
				generate = func(msgs []*schema.Message) (*schema.Message, error) { return m.Generate(t.Context(), msgs) }
			case "chat_completions":
				m, err := NewChatCompletions(cfg)
				if err != nil {
					t.Fatal(err)
				}
				generate = func(msgs []*schema.Message) (*schema.Message, error) { return m.Generate(t.Context(), msgs) }
			case "anthropic":
				m, err := NewAnthropic(cfg)
				if err != nil {
					t.Fatal(err)
				}
				generate = func(msgs []*schema.Message) (*schema.Message, error) { return m.Generate(t.Context(), msgs) }
			case "gemini":
				m, err := NewGemini(cfg)
				if err != nil {
					t.Fatal(err)
				}
				generate = func(msgs []*schema.Message) (*schema.Message, error) { return m.Generate(t.Context(), msgs) }
			}

			out, err := generate(makeMsg(okB64))
			if err != nil || out.Content != "ok" {
				t.Fatalf("%s failed within image cap (%d decoded bytes): out=%v err=%v", proto, customMax, out, err)
			}
			if _, err := generate(makeMsg(overB64)); err == nil {
				t.Fatalf("%s accepted oversized image (%d > %d)", proto, customMax+1, customMax)
			}
		})
	}
}
