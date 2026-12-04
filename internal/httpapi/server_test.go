package httpapi

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"botora/internal/store"
)

func TestPanelStaticAndUnauthenticatedAPI(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	h := NewApplication(nil, nil, origin, "", nil)
	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest("GET", origin+"/", nil))
	if _, err := fs.Stat(assets, "ui/dist/index.html"); err == nil {
		if page.Code != 200 || !strings.Contains(page.Body.String(), "<title>Botora</title>") || !strings.Contains(page.Body.String(), "/assets/") {
			t.Fatalf("embedded panel unavailable: %d", page.Code)
		}
	} else if page.Code != 503 {
		t.Fatalf("expected build instructions, got %d", page.Code)
	}
	for _, path := range []string{"/api/bots", "/api/tasks/t/control", "/api/events"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", origin+path, nil))
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"request_id"`) {
			t.Fatalf("%s: expected structured 401", path)
		}
	}
}

func TestPasswordValidation(t *testing.T) {
	const minLength = "Abcdef1!"
	maxBytes := "Ab1!xy" + strings.Repeat("界", 22)
	for _, tc := range []struct {
		name, password string
		valid          bool
	}{
		{"eight characters", minLength, true},
		{"seven characters", "Abcde1!", false},
		{"missing uppercase", "abcdef1!", false},
		{"missing lowercase", "ABCDEF1!", false},
		{"missing digit", "Abcdefg!", false},
		{"missing symbol", "Abcdef12", false},
		{"space alone is not a symbol", "Abcde1  ", false},
		{"Unicode categories", "Àà９🔒用户密码", true},
		{"72 bytes", maxBytes, true},
		{"over 72 bytes", maxBytes + "z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validatePassword(tc.password); (err == nil) != tc.valid {
				t.Fatalf("valid = %t, want %t (error %v)", err == nil, tc.valid, err)
			}
		})
	}
}

func TestLoginAcceptsEightCharacterPasswordAcrossOrigins(t *testing.T) {
	hash, err := HashPassword("Abcdef1!")
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.SetPassword(hash); err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{"http://127.0.0.1:8787", "https://botora.example.test"} {
		h := NewApplication(db, nil, origin, "", nil)
		w := webCall(h, http.MethodPost, origin, "/api/session", `{"password":"Abcdef1!","new_password":"Abcdef2!","confirm_password":"Abcdef2!"}`, nil, "")
		if w.Code != http.StatusBadRequest || len(w.Result().Cookies()) != 0 {
			t.Fatalf("%s: login accepted password change fields: %d", origin, w.Code)
		}
		w = webCall(h, http.MethodPost, origin, "/api/session", `{"password":"Abcdef1!"}`, nil, "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"password_minimum":8`) {
			t.Fatalf("%s: login did not use the 8-character policy: %d %s", origin, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"chat_open":false`) || strings.Contains(w.Body.String(), `"public_browsing"`) {
			t.Fatal("default login advertises a missing browser or a retired site setting")
		}
	}
}

func TestLoginSeparatesWrongPasswordAndUninitializedState(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h := NewApplication(db, nil, origin, "", nil)

	uninit := webCall(h, http.MethodPost, origin, "/api/session", `{"password":"Abcdef1!"}`, nil, "")
	if uninit.Code != http.StatusConflict ||
		!strings.Contains(uninit.Body.String(), `"code":"setup_required"`) ||
		!strings.Contains(uninit.Body.String(), `"message":"尚未设置管理员密码，请先完成首次初始化"`) {
		t.Fatalf("uninitialized login unexpected: %d %s", uninit.Code, uninit.Body.String())
	}

	hash, err := HashPassword("Abcdef1!")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetPassword(hash); err != nil {
		t.Fatal(err)
	}

	wrong := webCall(h, http.MethodPost, origin, "/api/session", `{"password":"Wrong1!Pass"}`, nil, "")
	if wrong.Code != http.StatusUnauthorized ||
		!strings.Contains(wrong.Body.String(), `"code":"invalid_login"`) ||
		!strings.Contains(wrong.Body.String(), `"message":"密码错误"`) ||
		strings.Contains(wrong.Body.String(), "尚未设置管理员密码") {
		t.Fatalf("wrong password login unexpected: %d %s", wrong.Code, wrong.Body.String())
	}
}

func TestSessionCookieRenewalAndRevocation(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h := NewApplication(db, nil, origin, "", nil)

	readSession := func(w *httptest.ResponseRecorder, status int) (*http.Cookie, string) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("session response: got %d want %d: %s", w.Code, status, w.Body.String())
		}
		var payload struct {
			Token json.RawMessage `json:"token"`
			CSRF  string          `json:"csrf"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil || payload.Token != nil || payload.CSRF == "" {
			t.Fatalf("invalid session response: %s (%v)", w.Body.String(), err)
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Secure ||
			cookies[0].Name != cookie || cookies[0].SameSite != http.SameSiteStrictMode ||
			cookies[0].MaxAge != int(sessionDuration.Seconds()) || len(cookies[0].Value) != 48 {
			t.Fatalf("unexpected HTTP session cookie: %+v", cookies)
		}
		return cookies[0], payload.CSRF
	}

	setupResp := webCall(h, http.MethodPost, origin, "/api/setup", `{"password":"Abcdef1!","confirm_password":"Abcdef1!"}`, nil, "")
	initialCookie, initialCSRF := readSession(setupResp, http.StatusCreated)

	// A short valid session is renewed through the same cookie-only API as a browser.
	if _, err := db.DB().Exec("UPDATE auth_sessions SET expires=? WHERE token_hash=?", time.Now().Add(time.Minute).Unix(), digest(initialCookie.Value)); err != nil {
		t.Fatal(err)
	}
	sessionResp := webCall(h, http.MethodGet, origin, "/api/session", "", initialCookie, "")
	refreshed, refreshedCSRF := readSession(sessionResp, http.StatusOK)
	if refreshed.Value != initialCookie.Value || refreshedCSRF != initialCSRF {
		t.Fatal("refresh changed the session identity")
	}
	if extended, err := db.SessionDeadline(digest(initialCookie.Value)); err != nil || !extended.After(time.Now().Add(29*24*time.Hour)) {
		t.Fatalf("GET /api/session did not extend session deadline: %v %v", extended, err)
	}

	bearer := httptest.NewRequest(http.MethodGet, origin+"/api/session", nil)
	bearer.Header.Set("Authorization", "Bearer "+initialCookie.Value)
	rejected := httptest.NewRecorder()
	h.ServeHTTP(rejected, bearer)
	if rejected.Code != http.StatusUnauthorized {
		t.Fatalf("accepted a session without its cookie: %d", rejected.Code)
	}

	const botBody = `{"name":"助手","role":"","client_request_id":"req-1"}`
	if w := webCall(h, http.MethodPost, origin, "/api/bots", botBody, initialCookie, ""); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", w.Code)
	}
	if w := webCall(h, http.MethodPost, "https://wrong.example", "/api/bots", botBody, initialCookie, initialCSRF); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on wrong origin, got %d", w.Code)
	}
	if w := webCall(h, http.MethodPost, origin, "/api/bots", botBody, initialCookie, initialCSRF); w.Code != http.StatusCreated {
		t.Fatalf("expected 201 with valid session and CSRF, got %d %s", w.Code, w.Body.String())
	}

	pwResp := webCall(h, http.MethodPut, origin, "/api/password", `{"current_password":"Abcdef1!","new_password":"Abcdef2@","confirm_password":"Abcdef2@"}`, initialCookie, initialCSRF)
	rotated, rotatedCSRF := readSession(pwResp, http.StatusOK)
	if rotated.Value == initialCookie.Value || rotatedCSRF == initialCSRF {
		t.Fatal("password change did not rotate the session")
	}
	if w := webCall(h, http.MethodGet, origin, "/api/session", "", initialCookie, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("old session remained valid after password change: %d", w.Code)
	}
	if w := webCall(h, http.MethodGet, origin, "/api/session", "", rotated, ""); w.Code != http.StatusOK {
		t.Fatalf("new session rejected after password change: %d", w.Code)
	}
	if w := webCall(h, http.MethodDelete, origin, "/api/session", "", rotated, rotatedCSRF); w.Code != http.StatusNoContent {
		t.Fatalf("logout failed: %d %s", w.Code, w.Body.String())
	}
	if w := webCall(h, http.MethodGet, origin, "/api/session", "", rotated, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("session remained valid after logout: %d", w.Code)
	}
}
