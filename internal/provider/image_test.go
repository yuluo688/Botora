package provider

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestVisionWireFormats(t *testing.T) {
	for _, protocol := range []string{"responses", "chat_completions"} {
		t.Run(protocol, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				key, imageType := "input", "input_image"
				if protocol == "chat_completions" {
					key, imageType = "messages", "image_url"
				}
				entries := body[key].([]any)
				content := entries[0].(map[string]any)["content"].([]any)
				part := content[1].(map[string]any)
				if part["type"] != imageType || !strings.Contains(fmt.Sprint(part["image_url"]), "data:image/jpeg;base64,") {
					t.Error("image missing or wrong format", part)
				}
				if protocol == "responses" {
					fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"visible"}]}]}`)
				} else {
					fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"visible"}}]}`)
				}
			}))
			defer s.Close()
			data := base64.StdEncoding.EncodeToString([]byte("jpeg fixture"))
			msg := &schema.Message{Role: schema.User, UserInputMultiContent: []schema.MessageInputPart{{Type: schema.ChatMessagePartTypeText, Text: "look"}, {Type: schema.ChatMessagePartTypeImageURL, Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{Base64Data: &data, MIMEType: "image/jpeg"}}}}}
			cfg := Config{Endpoint: s.URL + "/v1/" + protocol, Protocol: protocol, Model: "vision", APIKey: "test"}
			if protocol == "responses" {
				m, err := NewResponses(cfg)
				if err != nil {
					t.Fatal(err)
				}
				out, err := m.Generate(t.Context(), []*schema.Message{msg})
				if err != nil || out.Content != "visible" {
					t.Fatal(out, err)
				}
			} else {
				cfg.Endpoint = s.URL + "/v1/chat/completions"
				m, err := NewChatCompletions(cfg)
				if err != nil {
					t.Fatal(err)
				}
				out, err := m.Generate(t.Context(), []*schema.Message{msg})
				if err != nil || out.Content != "visible" {
					t.Fatal(out, err)
				}
			}
		})
	}
}
