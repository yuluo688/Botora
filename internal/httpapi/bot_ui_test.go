package httpapi

import (
	"botora/internal/store"
	"botora/internal/teststore"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBotUIEndpointsRequireSessionAndCSRF(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin = "http://127.0.0.1:8792"
	h := NewApplication(db, nil, origin, "", nil)
	login := webCall(h, "POST", origin, "/api/setup", `{"password":"Ui-Test1!","confirm_password":"Ui-Test1!"}`, nil, "")
	if login.Code != 201 {
		t.Fatal("setup", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	var session struct{ CSRF string }
	if err = json.Unmarshal(login.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct{ method, path, body string }{{"PATCH", "/api/bots/b1/ui", `{"pinned":true}`}, {"DELETE", "/api/bots/b1", ""}, {"DELETE", "/api/bots/b1/messages/no-task/user", ""}, {"POST", "/api/bots/b1/messages/no-task/regenerate", ""}} {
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

func TestCustomBotAndGroupAvatarHTTPFlow(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin = "http://127.0.0.1:8792"
	h := NewApplication(db, nil, origin, "", nil)

	setup := webCall(h, "POST", origin, "/api/setup", `{"password":"Ui-Test1!","confirm_password":"Ui-Test1!"}`, nil, "")
	if setup.Code != 201 {
		t.Fatal("setup", setup.Code)
	}
	sessionCookie := setup.Result().Cookies()[0]
	var session struct{ CSRF string }
	_ = json.Unmarshal(setup.Body.Bytes(), &session)

	uploadAvatar := func(c *http.Cookie, csrf, contentType string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", origin+"/api/avatars?name=avatar.png", bytes.NewReader(body))
		if c != nil {
			req.AddCookie(c)
		}
		req.Header.Set("Origin", origin)
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Unsupported media type rejected.
	if w := uploadAvatar(sessionCookie, session.CSRF, "image/svg+xml", []byte("<svg/>")); w.Code != 415 {
		t.Fatalf("expected 415 for svg upload, got %d", w.Code)
	}

	pngPayload := samplePNGBytes(16, 16)
	upBot := uploadAvatar(sessionCookie, session.CSRF, "image/png", pngPayload)
	if upBot.Code != 201 {
		t.Fatalf("upload bot avatar failed: %d %s", upBot.Code, upBot.Body.String())
	}
	var botImg store.ChatImageInfo
	_ = json.Unmarshal(upBot.Body.Bytes(), &botImg)
	if !store.ValidMediaID(botImg.ID) {
		t.Fatalf("expected 48-hex avatar ID, got %q", botImg.ID)
	}

	// Create Bot with custom avatar.
	createBotPayload := `{"name":"自定义头像Bot","role":"","client_request_id":"avatar-bot-1","appearance":{"color":"blue","shape":"square","style":"volume","eyes":"round","imageId":"` + botImg.ID + `"}}`
	wCreateBot := webCall(h, "POST", origin, "/api/bots", createBotPayload, sessionCookie, session.CSRF)
	if wCreateBot.Code != 201 {
		t.Fatalf("create bot with avatar failed: %d %s", wCreateBot.Code, wCreateBot.Body.String())
	}
	var createdBot store.Bot
	_ = json.Unmarshal(wCreateBot.Body.Bytes(), &createdBot)
	if createdBot.Appearance.ImageID != botImg.ID {
		t.Fatalf("expected bot imageId=%s, got %+v", botImg.ID, createdBot.Appearance)
	}

	// Second authenticated session can fetch bound avatar image.
	login2 := webCall(h, "POST", origin, "/api/session", `{"password":"Ui-Test1!"}`, nil, "")
	if login2.Code != 200 {
		t.Fatalf("second login failed: %d", login2.Code)
	}
	cookie2 := login2.Result().Cookies()[0]
	wGetAvatar := webCall(h, "GET", origin, "/api/avatars/"+botImg.ID, "", cookie2, "")
	if wGetAvatar.Code != 200 || wGetAvatar.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("get bound avatar from second session failed: %d ct=%s", wGetAvatar.Code, wGetAvatar.Header().Get("Content-Type"))
	}

	// Upload group avatar and create group with it.
	upGrp := uploadAvatar(sessionCookie, session.CSRF, "image/png", pngPayload)
	if upGrp.Code != 201 {
		t.Fatalf("upload group avatar failed: %d %s", upGrp.Code, upGrp.Body.String())
	}
	var grpImg store.ChatImageInfo
	_ = json.Unmarshal(upGrp.Body.Bytes(), &grpImg)

	createGrpPayload := `{"name":"自定义群头像","topic":"视觉统一","mode":"discuss","max_rounds":0,"member_ids":["b1","` + createdBot.ID + `"],"avatar_image_id":"` + grpImg.ID + `","client_request_id":"avatar-grp-1"}`
	wCreateGrp := webCall(h, "POST", origin, "/api/groups", createGrpPayload, sessionCookie, session.CSRF)
	if wCreateGrp.Code != 201 {
		t.Fatalf("create group with avatar failed: %d %s", wCreateGrp.Code, wCreateGrp.Body.String())
	}
	var createdGrp store.ChatGroup
	_ = json.Unmarshal(wCreateGrp.Body.Bytes(), &createdGrp)
	if createdGrp.AvatarImageID != grpImg.ID {
		t.Fatalf("expected group avatar_image_id=%s, got %+v", grpImg.ID, createdGrp)
	}

	// Clearing bot avatar returns preset and removes old image.
	wClearBot := webCall(h, "PATCH", origin, "/api/bots/"+createdBot.ID+"/ui", `{"appearance":{"color":"mint","shape":"cat","style":"volume","eyes":"wink"}}`, sessionCookie, session.CSRF)
	if wClearBot.Code != 200 {
		t.Fatalf("clear bot avatar failed: %d %s", wClearBot.Code, wClearBot.Body.String())
	}
	if wGone := webCall(h, "GET", origin, "/api/avatars/"+botImg.ID, "", cookie2, ""); wGone.Code != 404 {
		t.Fatalf("expected cleared bot avatar to return 404, got %d", wGone.Code)
	}

	// Clearing group avatar via PATCH /api/groups/{group} returns empty avatar_image_id and removes image.
	clearGrpPayload := `{"name":"自定义群头像","topic":"恢复默认","mode":"mention","max_rounds":0,"member_ids":["b1","` + createdBot.ID + `"],"avatar_image_id":""}`
	wClearGrp := webCall(h, "PATCH", origin, "/api/groups/"+createdGrp.ID, clearGrpPayload, sessionCookie, session.CSRF)
	if wClearGrp.Code != 200 {
		t.Fatalf("clear group avatar failed: %d %s", wClearGrp.Code, wClearGrp.Body.String())
	}
	var clearedGrp store.ChatGroup
	_ = json.Unmarshal(wClearGrp.Body.Bytes(), &clearedGrp)
	if clearedGrp.AvatarImageID != "" {
		t.Fatalf("expected cleared group avatar_image_id='', got %q", clearedGrp.AvatarImageID)
	}
	if wGone := webCall(h, "GET", origin, "/api/avatars/"+grpImg.ID, "", cookie2, ""); wGone.Code != 404 {
		t.Fatalf("expected cleared group avatar to return 404, got %d", wGone.Code)
	}

	// Invalid / unknown image ID returns 409 conflict with clear message.
	unknownID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if wBad := webCall(h, "PATCH", origin, "/api/groups/"+createdGrp.ID+"/ui", `{"avatar_image_id":"`+unknownID+`"}`, sessionCookie, session.CSRF); wBad.Code != 409 {
		t.Fatalf("expected 409 for unknown avatar_image_id, got %d (%s)", wBad.Code, wBad.Body.String())
	}
}

func TestCreateBotAutoGeneratesRoleRandomAppearanceAndWelcome(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin = "http://127.0.0.1:8792"
	h := NewApplication(db, nil, origin, "", nil)
	login := webCall(h, "POST", origin, "/api/setup", `{"password":"Ui-Test1!","confirm_password":"Ui-Test1!"}`, nil, "")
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
