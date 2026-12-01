package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"botora/internal/appsettings"
	"botora/internal/store"
	"botora/internal/tasks"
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
	const inactiveImage = "unavailable-test-image"
	settings, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{Patches: true, DesktopImage: inactiveImage}, nil)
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
	call("POST", "/api/setup", `{"password":"Abcdef12","confirm_password":"Abcdef12"}`, 400, nil, "")
	const setup = `{"password":"Web1!Old","confirm_password":"Web1!Old"}`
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
	for _, field := range []string{"production_model", "public_browsing", "preview_proxy"} {
		call("PUT", "/api/settings", `{"`+field+`":null}`, 400, session, info.CSRF)
	}
	initial := appsettings.Settings{
		Providers: []appsettings.ModelProvider{{
			ID: "p1", Name: "测试提供商", Protocol: "responses",
			Endpoint: "https://models.example/v1", Key: "secret-model-123",
			Models: []appsettings.ProviderModel{{ID: "test"}},
		}},
		DefaultProvider: "p1", DefaultModel: "test",
		XAccount: "1234", XToken: "secret-x-123", Patches: true, DesktopImage: inactiveImage,
	}
	payload := func(s appsettings.Settings) string {
		t.Helper()
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	redacted := func(w *httptest.ResponseRecorder) {
		t.Helper()
		body := w.Body.String()
		if strings.Contains(body, "secret-") || strings.Contains(body, "api_key") || strings.Contains(body, "x_user_token") {
			t.Fatal("settings response exposed a credential")
		}
	}
	save := func(s appsettings.Settings, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := call("PUT", "/api/settings", payload(s), want, session, info.CSRF)
		redacted(w)
		return w
	}
	saved := save(initial, 200)
	if !strings.Contains(saved.Body.String(), `"endpoint":"https://models.example/v1/responses"`) ||
		!strings.Contains(saved.Body.String(), `"has_key":true`) {
		t.Fatal("save did not complete the Responses URL or report a stored key")
	}
	redacted(call("GET", "/api/settings", "", 200, session, ""))
	if !svc.ChatEnabled() || !svc.WorkspaceEnabled() || svc.DesktopEnabled() || svc.XAccount() != "1234" {
		t.Fatal("save did not update the active app")
	}
	save(initial, 409)
	initial.Revision++
	p := &initial.Providers[0]
	p.Key, initial.XToken = "", ""
	p.Endpoint = "https://other.example/v1"
	save(initial, 400)
	p.Endpoint = "https://models.example/v1/"
	p.Models = []appsettings.ProviderModel{{ID: "test-v2"}}
	initial.DefaultModel = "test-v2"
	save(initial, 200)

	sealed, err := db.AppSettings()
	if err != nil || strings.Contains(sealed, "secret-") || strings.Contains(sealed, "providers") {
		t.Fatal("settings were not sealed at rest", err)
	}
	reloaded, _, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	selected := reloaded.current.FindModel("p1", "test-v2")
	if selected == nil || selected.Key != "secret-model-123" || selected.Endpoint != "https://models.example/v1/responses" ||
		reloaded.current.XToken != "secret-x-123" || !reloaded.current.Patches || reloaded.current.DesktopImage != inactiveImage {
		t.Fatal("saved settings did not reload with the normalized endpoint and retained values")
	}

	initial.Revision++
	p.Protocol = "chat_completions"
	p.Models = []appsettings.ProviderModel{{ID: "a"}, {ID: "b", ContextTokens: 131072, Effort: "bogus"}}
	initial.DefaultModel = "b"
	save(initial, 400)
	p.Models[1].Effort = "xhigh"
	save(initial, 400) // Changing protocol here changes the endpoint and requires a key.
	p.Key = "secret-chat"
	save(initial, 200)
	initial.Revision++
	p.Key = ""
	p.Endpoint = "https://models.example/v1/chat/completions"
	initial.DefaultModel = "a"
	initial.BackupModel = &appsettings.ModelReference{ProviderID: "p1", ModelID: "missing"}
	save(initial, 400)
	initial.BackupModel.ModelID = "a"
	save(initial, 400)
	initial.BackupModel.ModelID = "b"
	save(initial, 200)

	reloaded, optReloaded, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	selected = reloaded.current.FindModel("p1", "b")
	if selected == nil || selected.Key != "secret-chat" || selected.Effort != "xhigh" || selected.ContextTokens != 131072 ||
		reloaded.current.BackupModel == nil || *reloaded.current.BackupModel != *initial.BackupModel ||
		len(optReloaded.Models) != 2 || optReloaded.DefaultProviderID != "p1" || optReloaded.DefaultModelID != "a" ||
		optReloaded.ProductionModel != optReloaded.Models[tasks.ModelKey("p1", "a")] {
		t.Fatal("multiple model configs or default selection did not persist")
	}
	w = call("PUT", "/api/password", `{"current_password":"Web1!Old","new_password":"Abcdef12","confirm_password":"Abcdef12"}`, 400, session, info.CSRF)
	if !strings.Contains(w.Body.String(), `"code":"invalid_password"`) || len(w.Result().Cookies()) != 0 {
		t.Fatalf("weak password did not return a validation error: %s", w.Body.String())
	}
	call("GET", "/api/session", "", 200, session, "")
	// A fresh API avoids waiting for the password change rate limit.
	h = NewApplication(db, svc, origin, "", settings)
	call("PUT", "/api/password", `{"current_password":"Web1!Old","new_password":"Web2!New","confirm_password":"Web2!New"}`, 200, session, info.CSRF)
	call("GET", "/api/session", "", 401, session, "")
	call("POST", "/api/session", `{"password":"Web2!New"}`, 200, nil, "")
}

func TestHTTPSSetupLinkAndPasswordPolicy(t *testing.T) {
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
	const valid = `{"password":"Https1!X","confirm_password":"Https1!X"`
	call("/api/setup", valid+`}`, 403)
	call("/api/setup", `{"password":"shortone","confirm_password":"shortone","setup_token":"`+token+`"}`, 400)
	if w := call("/api/setup", valid+`,"setup_token":"`+token+`"}`, 201); !w.Result().Cookies()[0].Secure {
		t.Fatal("HTTPS cookie must be secure")
	}
	call("/api/setup", valid+`,"setup_token":"`+token+`"}`, 409)
}

func TestUnreadableSettingsCanBeReplacedByAdmin(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault := appsettings.NewVault(db, dir)
	initial := appsettings.Settings{Revision: 3, Patches: true}
	if err := vault.Save(initial, false); err != nil {
		t.Fatal(err)
	}
	sealed, err := db.AppSettings()
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext[len(ciphertext)-1] ^= 1
	unreadable := base64.StdEncoding.EncodeToString(ciphertext)
	if err := db.SaveAppSettings(unreadable, false); err != nil {
		t.Fatal(err)
	}

	const origin = "http://127.0.0.1:8787"
	settings, options, err := NewApplicationSettings(db, dir, origin, initial, nil)
	if err != nil {
		t.Fatal(err)
	}
	if stored, err := db.AppSettings(); err != nil || stored != unreadable {
		t.Fatal("starting changed unreadable settings", err)
	}
	svc := tasks.New(t.Context(), db, nil, options)
	defer svc.Close()
	if svc.ChatEnabled() || svc.WorkspaceEnabled() {
		t.Fatal("features were enabled without readable settings")
	}
	h := NewApplication(db, svc, origin, "", settings)
	if w := webCall(h, "GET", origin, "/api/settings", "", nil, ""); w.Code != 401 {
		t.Fatal("settings must still require authentication", w.Code)
	}
	w := webCall(h, "POST", origin, "/api/setup", `{"password":"Fixture1!","confirm_password":"Fixture1!"}`, nil, "")
	var session struct{ CSRF string }
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &session) != nil {
		t.Fatalf("setup failed: %d", w.Code)
	}
	cookie := w.Result().Cookies()[0]
	if w := webCall(h, "GET", origin, "/api/settings", "", cookie, ""); w.Code != 200 ||
		!strings.Contains(w.Body.String(), settingsUnavailable) || !strings.Contains(w.Body.String(), `"revision":0`) {
		t.Fatal("administrator did not receive the settings notice", w.Body.String())
	}
	const replacement = `{"revision":0,"providers":[{"id":"p1","name":"测试提供商","protocol":"responses","endpoint":"https://models.example/v1","api_key":"test-key","models":[{"id":"test-model"}]}],"default_provider_id":"p1","default_model_id":"test-model"}`
	w = webCall(h, "PUT", origin, "/api/settings", replacement, cookie, session.CSRF)
	if w.Code != 200 || strings.Contains(w.Body.String(), settingsUnavailable) || !svc.ChatEnabled() {
		t.Fatal("saving a new configuration did not restore model access", w.Body.String())
	}
	saved, ok, err := vault.Load()
	if err != nil || !ok || saved.Revision != 1 || saved.FindModel(saved.DefaultProvider, saved.DefaultModel) == nil {
		t.Fatal("new settings could not be loaded", err)
	}
}
