package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"botora/internal/i18n"
	"botora/internal/store"
)

func TestLocaleEndpointPersistenceAndErrorLocalization(t *testing.T) {
	prevDefault := i18n.DefaultLocale()
	t.Cleanup(func() { i18n.SetDefaultLocale(prevDefault) })

	const origin = "http://127.0.0.1:8787"
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var notified []i18n.Locale
	h := NewApplication(db, nil, origin, "", nil, ApplicationOptions{
		OnLocaleChange: func(loc i18n.Locale) {
			notified = append(notified, loc)
		},
	})

	// Uninitialized error should follow X-Botora-Locale request header.
	for _, loc := range []i18n.Locale{i18n.En, i18n.Ja, i18n.ZhTW, i18n.ZhCN} {
		req := httptest.NewRequest(http.MethodPost, origin+"/api/session", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set(i18n.HeaderName, string(loc))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var problem struct {
			Message string `json:"message"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil {
			t.Fatalf("locale %s invalid JSON error: %v (%s)", loc, err, w.Body.String())
		}
		if loc != i18n.ZhCN && problem.Message == "" {
			t.Fatalf("locale %s returned empty error message", loc)
		}
	}

	setupResp := webCall(h, http.MethodPost, origin, "/api/setup", `{"password":"Abcdef1!","confirm_password":"Abcdef1!"}`, nil, "")
	if setupResp.Code != http.StatusCreated {
		t.Fatalf("setup failed: %d %s", setupResp.Code, setupResp.Body.String())
	}
	var sessionPayload struct {
		CSRF string `json:"csrf"`
	}
	if err := json.Unmarshal(setupResp.Body.Bytes(), &sessionPayload); err != nil {
		t.Fatal(err)
	}
	sessCookie := setupResp.Result().Cookies()[0]

	// Invalid locale preference is rejected.
	if bad := webCall(h, http.MethodPut, origin, "/api/locale", `{"locale":"fr-FR"}`, sessCookie, sessionPayload.CSRF); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported locale, got %d %s", bad.Code, bad.Body.String())
	}

	// Explicit locales update DB, cookie, default locale, and OnLocaleChange callback.
	for _, want := range []i18n.Locale{i18n.En, i18n.Ja, i18n.ZhTW} {
		w := webCall(h, http.MethodPut, origin, "/api/locale", `{"locale":"`+string(want)+`"}`, sessCookie, sessionPayload.CSRF)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT /api/locale (%s) = %d %s", want, w.Code, w.Body.String())
		}
		var out struct {
			Locale   string `json:"locale"`
			Resolved string `json:"resolved"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Locale != string(want) || out.Resolved != string(want) {
			t.Fatalf("unexpected locale response for %s: %+v", want, out)
		}
		saved, err := db.UILocale()
		if err != nil || saved != string(want) {
			t.Fatalf("db.UILocale() = (%q, %v), want %q", saved, err, want)
		}
		var cookieVal string
		for _, c := range w.Result().Cookies() {
			if c.Name == i18n.CookieName {
				cookieVal = c.Value
			}
		}
		if cookieVal != string(want) {
			t.Fatalf("expected %s=%s cookie, got %q", i18n.CookieName, want, cookieVal)
		}
	}

	// "system" resolves using Accept-Language when available.
	authedReq := func(method, path, body string) *http.Request {
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", sessionPayload.CSRF)
		r.AddCookie(sessCookie)
		return r
	}

	req := authedReq(http.MethodPut, "/api/locale", `{"locale":"system"}`)
	req.Header.Set("Accept-Language", "ja-JP,en;q=0.8")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /api/locale (system) = %d %s", w.Code, w.Body.String())
	}
	var sysOut struct {
		Locale   string `json:"locale"`
		Resolved string `json:"resolved"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &sysOut); err != nil {
		t.Fatal(err)
	}
	if sysOut.Locale != i18n.PreferenceSystem || sysOut.Resolved != string(i18n.Ja) {
		t.Fatalf("unexpected system response: %+v", sysOut)
	}
	if saved, err := db.UILocale(); err != nil || saved != i18n.PreferenceSystem {
		t.Fatalf("expected saved preference 'system', got %q (%v)", saved, err)
	}
	if len(notified) != 4 || notified[0] != i18n.En || notified[1] != i18n.Ja || notified[2] != i18n.ZhTW || notified[3] != i18n.Ja {
		t.Fatalf("unexpected OnLocaleChange history: %+v", notified)
	}

	// Bot creation uses request locale when generating default role.
	botReq := authedReq(http.MethodPost, "/api/bots", `{"name":"Frontend Assistant","role":"","client_request_id":"req-en-1"}`)
	botReq.Header.Set(i18n.HeaderName, string(i18n.En))
	botResp := httptest.NewRecorder()
	h.ServeHTTP(botResp, botReq)
	if botResp.Code != http.StatusCreated {
		t.Fatalf("POST /api/bots = %d %s", botResp.Code, botResp.Body.String())
	}
	var created store.Bot
	if err := json.Unmarshal(botResp.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	wantRole := store.GenerateDefaultRoleForLocale("Frontend Assistant", i18n.En)
	if created.Role != wantRole {
		t.Fatalf("bot role = %q, want %q", created.Role, wantRole)
	}
}
