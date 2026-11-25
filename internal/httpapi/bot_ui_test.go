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
