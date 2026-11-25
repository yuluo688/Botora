package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bothub/internal/appsettings"
	"bothub/internal/store"
	"bothub/internal/tasks"
)

func webCall(h http.Handler, method, origin, path, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	r.Header.Set("X-CSRF-Token", csrf)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestWebSetupAndSettings(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin = "http://127.0.0.1:8792"
	const legacyImage = "unavailable-legacy-image"
	settings, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{Patches: true, DesktopImage: legacyImage}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", settings)
	call := func(method, path, body string, want int, session *http.Cookie, csrf string) *httptest.ResponseRecorder {
		t.Helper()
		w := webCall(h, method, origin, path, body, session, csrf)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	if w := call("GET", "/api/setup", "", 200, nil, ""); !strings.Contains(w.Body.String(), `"required":true`) {
		t.Fatal(w.Body)
	}
	call("GET", "/api/settings", "", 401, nil, "")
	call("PUT", "/api/settings", "{}", 401, nil, "")
	short := `{"password":"too few","confirm_password":"too few"}`
	call("POST", "/api/setup", short, 400, nil, "")
	const setup = `{"password":"first web password","confirm_password":"first web password"}`
	for _, other := range []struct{ origin, remote string }{{"https://elsewhere.example", "127.0.0.1:12345"}, {origin, "192.0.2.9:12345"}} {
		r := httptest.NewRequest("POST", origin+"/api/setup", strings.NewReader(setup))
		r.Header.Set("Origin", other.origin)
		r.RemoteAddr = other.remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("setup accepted untrusted request: %d", w.Code)
		}
	}
	w := call("POST", "/api/setup", setup, 201, nil, "")
	session := w.Result().Cookies()[0]
	var info struct{ CSRF string }
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil || !session.HttpOnly {
		t.Fatalf("no authenticated browser session: %v", err)
	}
	call("POST", "/api/setup", setup, 409, nil, "")
	call("PUT", "/api/settings", "{}", 403, session, "")
	if w := call("GET", "/api/setup", "", 200, nil, ""); !strings.Contains(w.Body.String(), `"required":false`) {
		t.Fatal("setup should be permanently closed", w.Body)
	}
	const data = `{"production_model":{"endpoint":"https://models.example/v1","model":"test","api_key":"secret-model-123"},"public_browsing":true,"preview_proxy":"127.0.0.1:7890","x_account_id":"1234","x_user_token":"secret-x-123","workspace_patches":true,"desktop_image":"` + legacyImage + `"}`
	redacted := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if strings.Contains(w.Body.String(), "secret-") || strings.Contains(w.Body.String(), "api_key") || strings.Contains(w.Body.String(), "x_user_token") {
			t.Fatal("settings response exposed a credential")
		}
	}
	saved := call("PUT", "/api/settings", data, 200, session, info.CSRF)
	redacted(saved)
	if !strings.Contains(saved.Body.String(), `"endpoint":"https://models.example/v1/responses"`) {
		t.Fatal("save did not complete the Responses URL")
	}
	redacted(call("GET", "/api/settings", "", 200, session, ""))
	if !svc.ChatEnabled() || !svc.WorkspaceEnabled() || svc.DesktopEnabled() || svc.XAccount() != "1234" {
		t.Fatal("save did not update the active app")
	}
	call("PUT", "/api/settings", data, 409, session, info.CSRF)
	call("PUT", "/api/settings", `{"revision":1,"production_model":{"endpoint":"https://other.example/v1","model":"test"}}`, 400, session, info.CSRF)
	redacted(call("PUT", "/api/settings", `{"revision":1,"production_model":{"endpoint":"https://models.example/v1/","model":"test-v2"},"x_account_id":"1234","workspace_patches":true,"desktop_image":"`+legacyImage+`"}`, 200, session, info.CSRF))
	sealed, err := db.AppSettings()
	if err != nil || strings.Contains(sealed, "secret-") || strings.Contains(sealed, "production_model") {
		t.Fatal("settings were not sealed at rest", err)
	}
	reloaded, _, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil || reloaded.current.Model.Name != "test-v2" || reloaded.current.Model.Key != "secret-model-123" || reloaded.current.XToken != "secret-x-123" {
		t.Fatal("saved settings did not reload with retained keys", err)
	}
	if reloaded.current.Model.Endpoint != "https://models.example/v1/responses" || !reloaded.current.Patches || reloaded.current.DesktopImage != legacyImage || reloaded.current.PreviewProxy != "127.0.0.1:7890" || !reloaded.current.Browse {
		t.Fatal("saved settings did not reload with the normalized endpoint and preserved workspace settings")
	}
	call("PUT", "/api/settings", `{"revision":2,"production_model":{"endpoint":"https://models.example/v1","protocol":"chat_completions","model":"a","models":["a","b"],"reasoning_effort":"high"}}`, 400, session, info.CSRF)
	redacted(call("PUT", "/api/settings", `{"revision":2,"production_model":{"endpoint":"https://models.example/v1","protocol":"chat_completions","model":"a","models":["a","b"],"reasoning_effort":"high","api_key":"secret-chat"}}`, 200, session, info.CSRF))
	redacted(call("PUT", "/api/settings", `{"revision":3,"production_model":{"endpoint":"https://models.example/v1/chat/completions","protocol":"chat_completions","model":"b","models":["a","b"],"reasoning_effort":"xhigh"}}`, 200, session, info.CSRF))
	reloaded, _, err = NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil || reloaded.current.Model.Name != "b" || reloaded.current.Model.Key != "secret-chat" || reloaded.current.Model.Effort != "xhigh" || len(reloaded.current.Model.Models) != 2 {
		t.Fatal("multiple models or secret not preserved", err)
	}
	call("PUT", "/api/settings", `{"revision":4,"providers":[{"id":"p1","name":"Custom","protocol":"responses","endpoint":"https://models.example/v1","api_key":"secret-prov","models":[{"id":"gpt-5.4","reasoning_effort":"bogus"}]}],"default_provider_id":"p1","default_model_id":"gpt-5.4"}`, 400, session, info.CSRF)
	redacted(call("PUT", "/api/settings", `{"revision":4,"providers":[{"id":"p1","name":"Custom","protocol":"responses","endpoint":"https://models.example/v1","api_key":"secret-prov","models":[{"id":"gpt-5.4","context_tokens":131072,"reasoning_effort":"high"}]}],"default_provider_id":"p1","default_model_id":"gpt-5.4"}`, 200, session, info.CSRF))
	reloaded, optReloaded, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil || reloaded.current.Model == nil || reloaded.current.Model.Effort != "high" || optReloaded.Models["p1\x00gpt-5.4"] == nil {
		t.Fatalf("provider reasoning_effort did not persist or compile: model=%+v err=%v", reloaded.current.Model, err)
	}
	call("PUT", "/api/password", `{"current_password":"first web password","new_password":"a newer web password","confirm_password":"a newer web password"}`, 200, session, info.CSRF)
	call("GET", "/api/session", "", 401, session, "")
	call("POST", "/api/session", `{"password":"a newer web password"}`, 200, nil, "")
}

func TestHTTPSSetupLinkAndPasswordUpgrade(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin, token = "https://bot.example", "synthetic-one-time-setup-token"
	h := NewApplication(db, nil, origin, token, nil)
	call := func(path, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := webCall(h, "POST", origin, path, body, nil, "")
		if w.Code != code {
			t.Fatalf("%s: got %d, want %d (%s)", path, w.Code, code, w.Body.String())
		}
		return w
	}
	const valid = `{"password":"good new https password","confirm_password":"good new https password"`
	call("/api/setup", valid+`}`, 403)
	call("/api/setup", `{"password":"shortone","confirm_password":"shortone","setup_token":"`+token+`"}`, 400)
	if w := call("/api/setup", valid+`,"setup_token":"`+token+`"}`, 201); !w.Result().Cookies()[0].Secure {
		t.Fatal("HTTPS cookie must be secure")
	}
	call("/api/setup", valid+`,"setup_token":"`+token+`"}`, 409)
	legacy, err := HashPassword("shortone", "http://127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetPassword(legacy); err != nil {
		t.Fatal(err)
	}
	call("/api/session", `{"password":"shortone"}`, 403)
	// Instantiate a fresh API to exercise the upgrade without waiting for login throttling.
	h = NewApplication(db, nil, origin, token, nil)
	call("/api/session", `{"password":"shortone","new_password":"a long enough password","confirm_password":"a long enough password"}`, 200)
}
