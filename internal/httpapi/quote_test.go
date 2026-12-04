package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func TestHTTPQuotedChatAndGroupMessagesStaySeparatedFromBody(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const session = "012345678901234567890123456789012345678901234567"
	const csrf = "csrf-quote"

	var mu sync.Mutex
	var upstreamBodies []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		upstreamBodies = append(upstreamBodies, string(raw))
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{map[string]any{
				"type":    "message",
				"role":    "assistant",
				"content": []any{map[string]string{"type": "output_text", "text": "收到引用并已回复"}},
			}},
		})
	}))
	defer upstream.Close()

	m, err := provider.NewResponses(provider.Config{
		Endpoint:      upstream.URL + "/responses",
		Model:         "quote-test",
		Protocol:      "responses",
		APIKey:        "key",
		ContextTokens: 16384,
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("b2-init", "技术专家", "后端"); err != nil {
		t.Fatal(err)
	}
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", nil)

	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cookie, Value: session})
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", csrf)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Invalid quote is rejected with 400.
	if rec := doJSON("POST", "/api/bots/b1/messages", `{"text":"问题","client_request_id":"bad-q","quote":{"text":"   "}}`); rec.Code != 400 {
		t.Fatalf("expected 400 for blank quote, got %d: %s", rec.Code, rec.Body.String())
	}

	// Send quoted message in 1-on-1 chat.
	payload := `{"text":"展开说说第二点","client_request_id":"q-chat-1","quote":{"text":"这是很长的原消息内容","role":"assistant","sender_name":"Bot 01","task_id":"prev-t"}}`
	rec := doJSON("POST", "/api/bots/b1/messages", payload)
	if rec.Code != 202 {
		t.Fatalf("expected 202, got %d: %s", rec.Code, rec.Body.String())
	}
	var createdTask store.Task
	if err := json.Unmarshal(rec.Body.Bytes(), &createdTask); err != nil {
		t.Fatal(err)
	}
	if createdTask.Goal != "展开说说第二点" {
		t.Fatalf("expected clean task goal, got %q", createdTask.Goal)
	}

	// Conversation exposes structured quote separately from prompt.
	convRec := doJSON("GET", "/api/bots/b1/conversation", "")
	if convRec.Code != 200 {
		t.Fatalf("expected 200 conversation, got %d", convRec.Code)
	}
	var conv store.Conversation
	if err := json.Unmarshal(convRec.Body.Bytes(), &conv); err != nil {
		t.Fatal(err)
	}
	if len(conv.Turns) != 1 || conv.Turns[0].Prompt != "展开说说第二点" || conv.Turns[0].Quote == nil || conv.Turns[0].Quote.Text != "这是很长的原消息内容" {
		t.Fatalf("unexpected conversation turn: %+v", conv.Turns)
	}

	// Task detail events must not leak raw message_quote JSON.
	taskRec := doJSON("GET", "/api/tasks/"+createdTask.ID, "")
	if taskRec.Code != 200 {
		t.Fatalf("expected 200 task detail, got %d", taskRec.Code)
	}
	if bytes.Contains(taskRec.Body.Bytes(), []byte("message_quote")) {
		t.Fatalf("message_quote leaked into task detail events: %s", taskRec.Body.String())
	}

	// Group chat message with quote does not merge quote into body or trigger mentions from quote.
	grp, err := db.CreateGroup("grp-http-q", "评审群", "", "mention", 1, []string{"b1", "b2"})
	if err != nil {
		t.Fatal(err)
	}
	grpRec := doJSON("POST", "/api/groups/"+grp.ID+"/messages", `{"text":"同意这个结论","client_request_id":"grp-q-1","quote":{"text":"请 @技术专家 看看","role":"bot","sender_name":"Bot 01","message_id":99}}`)
	if grpRec.Code != 202 {
		t.Fatalf("expected 202 group message, got %d: %s", grpRec.Code, grpRec.Body.String())
	}
	var grpResp struct {
		Message store.GroupMessage `json:"message"`
	}
	if err := json.Unmarshal(grpRec.Body.Bytes(), &grpResp); err != nil {
		t.Fatal(err)
	}
	if grpResp.Message.Body != "同意这个结论" || grpResp.Message.Quote == nil || grpResp.Message.Quote.Text != "请 @技术专家 看看" {
		t.Fatalf("unexpected group message response: %+v", grpResp.Message)
	}

	// Wait for both chat and group model calls to verify quote context reaches the LLM.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		t1, _ := db.Task(createdTask.ID)
		gConv, _ := db.GroupConversation(grp.ID, 0)
		if t1.State == "succeeded" && gConv.Group.ActiveRun == nil && len(gConv.Messages) >= 2 && gConv.Messages[1].State == "succeeded" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	mu.Lock()
	joined := strings.Join(upstreamBodies, "\n---\n")
	mu.Unlock()
	if !strings.Contains(joined, "这是很长的原消息内容") || !strings.Contains(joined, "展开说说第二点") {
		t.Fatalf("expected 1-on-1 model request to carry quote context and prompt, got:\n%s", joined)
	}
	if !strings.Contains(joined, "请 @技术专家 看看") || !strings.Contains(joined, "同意这个结论") {
		t.Fatalf("expected group model request to carry quote context and body, got:\n%s", joined)
	}
}
