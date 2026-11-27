package httpapi

import (
	"bothub/internal/store"
	"encoding/json"
	"testing"
)

func TestBotUIEndpointsRequireSessionAndCSRF(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin = "http://127.0.0.1:8792"
	h := New(db, nil, origin)
	login := webCall(h, "POST", origin, "/api/setup", `{"password":"ui-test-password","confirm_password":"ui-test-password"}`, nil, "")
	if login.Code != 201 {
		t.Fatal("setup", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	var session struct{ CSRF string }
	if err = json.Unmarshal(login.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct{ method, path, body string }{{"PATCH", "/api/bots/b1/ui", `{"pinned":true}`}, {"DELETE", "/api/bots/b1", ""}, {"DELETE", "/api/bots/b1/messages/no-task/user", ""}} {
		if w := webCall(h, target.method, origin, target.path, target.body, cookie, ""); w.Code != 403 {
			t.Fatal("mutation without CSRF", target.path, w.Code)
		}
	}
	create := `{"name":"外观测试","role":"","client_request_id":"ui-create","appearance":{"color":"mint","shape":"flower","style":"flat","eyes":"wink","followState":false}}`
	w := webCall(h, "POST", origin, "/api/bots", create, cookie, session.CSRF)
	if w.Code != 201 {
		t.Fatal("create", w.Code, w.Body.String())
	}
	var b store.Bot
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if b.Appearance.Eyes != "wink" || b.Appearance.Style != "flat" || b.Appearance.FollowState == nil || *b.Appearance.FollowState {
		t.Fatal("appearance omitted", b)
	}
	if w = webCall(h, "PATCH", origin, "/api/bots/"+b.ID+"/ui", `{"pinned":true}`, cookie, session.CSRF); w.Code != 200 {
		t.Fatal("pin", w.Code)
	}
	if w = webCall(h, "PATCH", origin, "/api/bots/"+b.ID+"/ui", `{"appearance":{"color":"invalid"}}`, cookie, session.CSRF); w.Code != 400 {
		t.Fatal("invalid appearance accepted", w.Code)
	}
	if w = webCall(h, "DELETE", origin, "/api/bots/"+b.ID, "", cookie, session.CSRF); w.Code != 200 {
		t.Fatal("remove", w.Code, w.Body.String())
	}
	if w = webCall(h, "GET", origin, "/api/bots/"+b.ID+"/conversation", "", cookie, session.CSRF); w.Code != 404 {
		t.Fatal("removed conversation still visible", w.Code)
	}
	if w = webCall(h, "GET", origin, "/api/bots/removed", "", cookie, session.CSRF); w.Code == 200 {
		t.Fatal("recycle bin listing endpoint should be removed", w.Code)
	}
	if w = webCall(h, "POST", origin, "/api/bots/"+b.ID+"/restore", "{}", cookie, session.CSRF); w.Code == 200 {
		t.Fatal("recycle bin restore endpoint should be removed", w.Code)
	}
}

func TestBotMemoryEndpoints(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin = "http://127.0.0.1:8792"
	h := New(db, nil, origin)
	login := webCall(h, "POST", origin, "/api/setup", `{"password":"ui-test-password","confirm_password":"ui-test-password"}`, nil, "")
	if login.Code != 201 {
		t.Fatal("setup", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	var session struct{ CSRF string }
	if err = json.Unmarshal(login.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot("mem-http", "记忆 HTTP 测试", "", store.DefaultBotAppearance())
	if err != nil {
		t.Fatal(err)
	}

	for _, target := range []struct{ method, body string }{
		{"PUT", `{"text":"偏好简短回答"}`},
		{"DELETE", ""},
	} {
		if w := webCall(h, target.method, origin, "/api/bots/"+b.ID+"/memory", target.body, cookie, ""); w.Code != 403 {
			t.Fatalf("%s without CSRF: got %d want 403", target.method, w.Code)
		}
	}

	if w := webCall(h, "PUT", origin, "/api/bots/"+b.ID+"/memory", `{"text":"  偏好简短回答  "}`, cookie, session.CSRF); w.Code != 200 {
		t.Fatalf("PUT memory: got %d (%s)", w.Code, w.Body.String())
	}
	w := webCall(h, "GET", origin, "/api/bots/"+b.ID+"/memory", "", cookie, "")
	if w.Code != 200 {
		t.Fatalf("GET memory: got %d (%s)", w.Code, w.Body.String())
	}
	var got struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Text != "偏好简短回答" {
		t.Fatalf("GET memory text = %q, want %q", got.Text, "偏好简短回答")
	}

	if w = webCall(h, "DELETE", origin, "/api/bots/"+b.ID+"/memory", "", cookie, session.CSRF); w.Code != 204 {
		t.Fatalf("DELETE memory: got %d (%s)", w.Code, w.Body.String())
	}
	w = webCall(h, "GET", origin, "/api/bots/"+b.ID+"/memory", "", cookie, "")
	if w.Code != 200 {
		t.Fatalf("GET memory after delete: got %d (%s)", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Text != "" {
		t.Fatalf("expected cleared memory after DELETE, got %q", got.Text)
	}

	if _, err := db.ArchiveBot(b.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct{ method, body string }{
		{"GET", ""},
		{"PUT", `{"text":"ignored"}`},
		{"DELETE", ""},
	} {
		if w := webCall(h, target.method, origin, "/api/bots/"+b.ID+"/memory", target.body, cookie, session.CSRF); w.Code != 404 {
			t.Fatalf("%s on archived bot: got %d want 404", target.method, w.Code)
		}
	}
}

func TestCreateBotAutoGeneratesRoleRandomAppearanceAndWelcome(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin = "http://127.0.0.1:8792"
	h := New(db, nil, origin)
	login := webCall(h, "POST", origin, "/api/setup", `{"password":"ui-test-password","confirm_password":"ui-test-password"}`, nil, "")
	if login.Code != 201 {
		t.Fatal("setup", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	var session struct{ CSRF string }
	if err = json.Unmarshal(login.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}

	reqBody := `{"name":"运维诊断官","role":"","client_request_id":"auto-bot-1"}`
	w := webCall(h, "POST", origin, "/api/bots", reqBody, cookie, session.CSRF)
	if w.Code != 201 {
		t.Fatalf("create bot: got %d (%s)", w.Code, w.Body.String())
	}
	var created, retry store.Bot
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Role == "" {
		t.Fatalf("expected auto-generated role, got empty in %+v", created)
	}
	if !created.Appearance.Valid() {
		t.Fatalf("expected valid randomized appearance, got %+v", created.Appearance)
	}

	// Retry with same client_request_id and omitted appearance/empty role stays idempotent.
	wRetry := webCall(h, "POST", origin, "/api/bots", reqBody, cookie, session.CSRF)
	if wRetry.Code != 201 {
		t.Fatalf("retry create bot: got %d (%s)", wRetry.Code, wRetry.Body.String())
	}
	if err := json.Unmarshal(wRetry.Body.Bytes(), &retry); err != nil {
		t.Fatal(err)
	}
	if retry.ID != created.ID || retry.Role != created.Role || !retry.Appearance.Equal(created.Appearance) {
		t.Fatalf("retry mismatch: created=%+v retry=%+v", created, retry)
	}

	// Different name with same client_request_id must conflict.
	if wConflict := webCall(h, "POST", origin, "/api/bots", `{"name":"其他名字","role":"","client_request_id":"auto-bot-1"}`, cookie, session.CSRF); wConflict.Code != 409 {
		t.Fatalf("expected 409 conflict for reused client_request_id, got %d", wConflict.Code)
	}

	// Proactive welcome message exists immediately in the new Bot's conversation.
	wConv := webCall(h, "GET", origin, "/api/bots/"+created.ID+"/conversation", "", cookie, "")
	if wConv.Code != 200 {
		t.Fatalf("get conversation: got %d (%s)", wConv.Code, wConv.Body.String())
	}
	var conv store.Conversation
	if err := json.Unmarshal(wConv.Body.Bytes(), &conv); err != nil {
		t.Fatal(err)
	}
	if len(conv.Turns) != 1 || conv.Turns[0].Prompt != "" || conv.Turns[0].Reply == "" {
		t.Fatalf("expected proactive assistant welcome turn, got %+v", conv.Turns)
	}
}
