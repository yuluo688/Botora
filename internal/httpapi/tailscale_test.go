package httpapi

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"botora/internal/appsettings"
	"botora/internal/store"
	"botora/internal/tailscale"
	"botora/internal/tasks"
)

func TestTailscaleDynamicOriginsAndPerRequestCookieSecurity(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const localOrigin = "http://127.0.0.1:8792"
	settings, opts, err := NewApplicationSettings(db, dir, localOrigin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()

	const setupTok = "tailscale-setup-token"
	// Supply the runtime snapshot for the simulated Tailscale endpoints.
	hApiTestSnap := tailscale.RuntimeSnapshot{
		AllowedOrigins: []string{
			localOrigin,
			"http://100.64.20.1:8792",
			"https://botora.tail9.ts.net",
			"http://botora.tail9.ts.net",
		},
		ClientServeOn: true,
	}
	settings.SetTailscaleRuntime(hApiTestSnap)
	apiDirect := &API{db: db, tasks: svc, origin: localOrigin, setupToken: setupTok, settings: settings, baseOrigins: []string{localOrigin, "http://100.64.20.1:8792"}}
	apiDirect.rebuildOrigins()
	apiDirect.setDynamicOrigins(hApiTestSnap.AllowedOrigins)
	handler := newAPI(apiDirect)

	// 1. Setup status enforces setup token for remote Tailscale / proxied Serve / tsnet requests.
	reqLocal := httptest.NewRequest(http.MethodGet, localOrigin+"/api/setup", nil)
	reqLocal.RemoteAddr = "127.0.0.1:4444"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, reqLocal)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"setup_link_required":false`) {
		t.Fatalf("local setup status unexpected: %d %s", rec.Code, rec.Body.String())
	}

	reqCGNAT := httptest.NewRequest(http.MethodGet, "http://100.64.20.1:8792/api/setup", nil)
	reqCGNAT.RemoteAddr = "100.64.20.99:4444"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqCGNAT)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"setup_link_required":true`) {
		t.Fatalf("CGNAT setup status unexpected: %d %s", rec.Code, rec.Body.String())
	}

	reqServe := httptest.NewRequest(http.MethodGet, "https://botora.tail9.ts.net/api/setup", nil)
	reqServe.RemoteAddr = "127.0.0.1:4444"
	reqServe.Header.Set("X-Forwarded-For", "100.64.20.99")
	reqServe.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqServe)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"setup_link_required":true`) {
		t.Fatalf("tailscale serve setup status unexpected: %d %s", rec.Code, rec.Body.String())
	}

	// Setup over Tailscale fails without setup_token, succeeds with setup_token.
	badSetup := httptest.NewRequest(http.MethodPost, "http://100.64.20.1:8792/api/setup", strings.NewReader(`{"password":"Abcdef1!","confirm_password":"Abcdef1!"}`))
	badSetup.RemoteAddr = "100.64.20.99:4444"
	badSetup.Header.Set("Origin", "http://100.64.20.1:8792")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, badSetup)
	if rec.Code != 403 {
		t.Fatalf("remote Tailscale setup without token succeeded: %d %s", rec.Code, rec.Body.String())
	}

	goodSetup := httptest.NewRequest(http.MethodPost, "http://100.64.20.1:8792/api/setup", strings.NewReader(`{"password":"Abcdef1!","confirm_password":"Abcdef1!","setup_token":"`+setupTok+`"}`))
	goodSetup.RemoteAddr = "100.64.20.99:4444"
	goodSetup.Header.Set("Origin", "http://100.64.20.1:8792")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, goodSetup)
	if rec.Code != 201 {
		t.Fatalf("remote Tailscale setup with token failed: %d %s", rec.Code, rec.Body.String())
	}
	cgnatCookies := rec.Result().Cookies()
	if len(cgnatCookies) != 1 || cgnatCookies[0].Secure {
		t.Fatalf("http://100.64.20.1:8792 cookie must not set Secure=true: %+v", cgnatCookies)
	}

	// 2. Unauthorized origin still gets 403.
	evilLogin := httptest.NewRequest(http.MethodPost, localOrigin+"/api/session", strings.NewReader(`{"password":"Abcdef1!"}`))
	evilLogin.RemoteAddr = "127.0.0.1:4444"
	evilLogin.Header.Set("Origin", "http://192.168.1.50:8792")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, evilLogin)
	if rec.Code != 403 {
		t.Fatalf("LAN HTTP origin should be forbidden, got %d", rec.Code)
	}

	// 3. Login over Tailscale Serve HTTPS sets Secure=true cookie.
	httpsLogin := httptest.NewRequest(http.MethodPost, "https://botora.tail9.ts.net/api/session", strings.NewReader(`{"password":"Abcdef1!"}`))
	httpsLogin.RemoteAddr = "127.0.0.1:4444"
	httpsLogin.Header.Set("Origin", "https://botora.tail9.ts.net")
	httpsLogin.Header.Set("X-Forwarded-Proto", "https")
	httpsLogin.Header.Set("X-Forwarded-For", "100.64.9.8")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httpsLogin)
	if rec.Code != 200 {
		t.Fatalf("HTTPS tailscale login failed: %d %s", rec.Code, rec.Body.String())
	}
	httpsCookies := rec.Result().Cookies()
	if len(httpsCookies) != 1 || !httpsCookies[0].Secure {
		t.Fatalf("HTTPS login must set Secure=true cookie: %+v", httpsCookies)
	}

	// 4. Dual HTTP/HTTPS tsnet context: HTTP :80 sets Secure=false; HTTPS :443 sets Secure=true.
	tsHTTPReq := httptest.NewRequest(http.MethodPost, "http://botora.tail9.ts.net/api/session", strings.NewReader(`{"password":"Abcdef1!"}`)).
		WithContext(tailscale.WithTSNetContext(t.Context()))
	tsHTTPReq.TLS = nil
	tsHTTPReq.RemoteAddr = "100.64.9.9:5555"
	tsHTTPReq.Header.Set("Origin", "http://botora.tail9.ts.net")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, tsHTTPReq)
	httpCookies := rec.Result().Cookies()
	if rec.Code != 200 || len(httpCookies) != 1 || httpCookies[0].Secure {
		t.Fatalf("tsnet HTTP cookie mismatch: code=%d cookies=%+v", rec.Code, httpCookies)
	}

	tsTLSReq := httptest.NewRequest(http.MethodPost, "https://botora.tail9.ts.net/api/session", strings.NewReader(`{"password":"Abcdef1!"}`)).
		WithContext(tailscale.WithTSNetContext(t.Context()))
	tsTLSReq.TLS = &tls.ConnectionState{}
	tsTLSReq.RemoteAddr = "100.64.9.9:5556"
	tsTLSReq.Header.Set("Origin", "https://botora.tail9.ts.net")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, tsTLSReq)
	if rec.Code != 200 || len(rec.Result().Cookies()) != 1 || !rec.Result().Cookies()[0].Secure {
		t.Fatalf("tsnet HTTPS cookie mismatch: code=%d cookies=%+v", rec.Code, rec.Result().Cookies())
	}
	tlsCookies := rec.Result().Cookies()
	if tlsCookies[0].Name == httpCookies[0].Name {
		t.Fatal("HTTP and HTTPS logins must not overwrite each other's cookies on the same Tailscale hostname")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	httpURL, _ := url.Parse("http://botora.tail9.ts.net:8796")
	httpsURL, _ := url.Parse("https://botora.tail9.ts.net")
	jar.SetCookies(httpsURL, tlsCookies)
	jar.SetCookies(httpURL, httpCookies)
	for _, tc := range []struct {
		origin *url.URL
		token  string
	}{
		{httpURL, httpCookies[0].Value},
		{httpsURL, tlsCookies[0].Value},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.origin.String()+"/api/session", nil)
		for _, c := range jar.Cookies(tc.origin) {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		cookies := rec.Result().Cookies()
		if rec.Code != 200 || len(cookies) != 1 || cookies[0].Value != tc.token {
			t.Fatalf("cookie-only session did not match %s login (HTTP %d)", tc.origin.Scheme, rec.Code)
		}
	}
}

func TestTailscaleSettingsValidationSecretPreservationAndConfigManaged(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const origin = "http://127.0.0.1:8792"
	settings, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{
		Tailscale: &tailscale.Config{
			Mode:     tailscale.ModeOff,
			Hostname: "botora-node",
			AuthKey:  "tskey-auth-initial",
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tsMgr := tailscale.NewManager(t.Context(), dir, "127.0.0.1:8792", origin, false)
	defer tsMgr.Close()
	settings.SetTailscale(tsMgr)

	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()

	h := NewApplication(db, svc, origin, "", settings, ApplicationOptions{Tailscale: tsMgr})
	setupResp := webCall(h, http.MethodPost, origin, "/api/setup", `{"password":"Web1!Pass","confirm_password":"Web1!Pass"}`, nil, "")
	if setupResp.Code != 201 {
		t.Fatalf("setup failed: %d %s", setupResp.Code, setupResp.Body.String())
	}
	cookie := setupResp.Result().Cookies()[0]
	var sess struct {
		CSRF string `json:"csrf"`
	}
	if err := json.Unmarshal(setupResp.Body.Bytes(), &sess); err != nil {
		t.Fatal(err)
	}

	// GET /api/settings/tailscale returns disabled state cleanly.
	stResp := webCall(h, http.MethodGet, origin, "/api/settings/tailscale", "", cookie, "")
	if stResp.Code != 200 || !strings.Contains(stResp.Body.String(), `"state":"disabled"`) {
		t.Fatalf("unexpected tailscale status: %d %s", stResp.Code, stResp.Body.String())
	}

	// Partial PUT /api/settings omitting tailscale keeps existing tailscale settings + encrypted auth_key intact.
	w := webCall(h, http.MethodPut, origin, "/api/settings", `{"revision":0,"token_usage_enabled":false}`, cookie, sess.CSRF)
	if w.Code != 200 {
		t.Fatalf("partial PUT /api/settings failed: %d %s", w.Code, w.Body.String())
	}
	var res struct {
		Settings appsettings.Settings `json:"settings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Settings.Tailscale == nil || !res.Settings.Tailscale.HasAuthKey || res.Settings.Tailscale.AuthKey != "" {
		t.Fatalf("partial PUT lost or exposed auth key: %+v", res.Settings.Tailscale)
	}

	// Clear auth_key explicitly via clear_auth_key=true.
	w = webCall(h, http.MethodPut, origin, "/api/settings", `{"revision":1,"tailscale":{"mode":"off","clear_auth_key":true}}`, cookie, sess.CSRF)
	if w.Code != 200 {
		t.Fatalf("clear_auth_key PUT failed: %d %s", w.Code, w.Body.String())
	}
	var res2 struct {
		Settings appsettings.Settings `json:"settings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res2); err != nil {
		t.Fatal(err)
	}
	if res2.Settings.Tailscale == nil || res2.Settings.Tailscale.HasAuthKey {
		t.Fatalf("clear_auth_key did not clear key: %+v", res2.Settings.Tailscale)
	}

	// Invalid Tailscale config returns 400 and does not mutate revision or vault.
	w = webCall(h, http.MethodPut, origin, "/api/settings", `{"revision":2,"tailscale":{"mode":"client","client_direct":false,"client_serve":false}}`, cookie, sess.CSRF)
	if w.Code != 400 {
		t.Fatalf("expected 400 on invalid client config, got %d %s", w.Code, w.Body.String())
	}

	// ConfigManaged mode rejects Tailscale edits with 400 while allowing unrelated settings edits.
	managedMgr := tailscale.NewManager(t.Context(), dir, "127.0.0.1:8792", origin, true)
	defer managedMgr.Close()
	settings.SetTailscale(managedMgr)
	w = webCall(h, http.MethodPut, origin, "/api/settings", `{"revision":2,"tailscale":{"mode":"tsnet","hostname":"override"}}`, cookie, sess.CSRF)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"tailscale_config_managed"`) {
		t.Fatalf("expected 400 tailscale_config_managed, got %d %s", w.Code, w.Body.String())
	}
	w = webCall(h, http.MethodPut, origin, "/api/settings", `{"revision":2,"tailscale":{"mode":"off"},"token_usage_enabled":true}`, cookie, sess.CSRF)
	if w.Code != 200 {
		t.Fatalf("expected non-tailscale edit under ConfigManaged to succeed, got %d %s", w.Code, w.Body.String())
	}
}
