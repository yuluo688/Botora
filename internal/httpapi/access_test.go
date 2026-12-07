package httpapi

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/store"
	"botora/internal/tailscale"
	"botora/internal/tasks"
)

func TestRemoteAccessSettingsAndRouting(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const origin = "http://127.0.0.1:8787"
	settings, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()

	server := &http.Server{Addr: "127.0.0.1:8787"}
	defer server.Close()
	h := NewApplication(db, svc, origin, "", settings, ApplicationOptions{Server: server})

	request := func(method, target, peer, forwardedProto string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, target, nil)
		r.RemoteAddr = peer
		if forwardedProto != "" {
			r.Header.Set("X-Forwarded-Proto", forwardedProto)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s from %s: got %d want %d: %s", method, target, peer, w.Code, want, w.Body.String())
		}
		return w
	}
	const peer = "192.168.1.40:54321"
	const proxy = "127.0.0.1:54321"
	const lanIP = "http://192.168.1.20:8796"
	const lanHost = "http://botora.home:8796"
	const publicIP = "http://203.0.113.42:18796"
	const publicHTTPS = "https://203.0.113.42"

	request(http.MethodGet, publicIP+"/api/setup", peer, "", http.StatusForbidden)
	request(http.MethodGet, origin+"/api/setup", proxy, "", http.StatusOK)
	setup := webCall(h, http.MethodPost, origin, "/api/setup", "{\"password\":\"Abcdef1!\",\"confirm_password\":\"Abcdef1!\"}", nil, "")
	if setup.Code != http.StatusCreated {
		t.Fatalf("setup: %d %s", setup.Code, setup.Body.String())
	}
	cookie := setup.Result().Cookies()[0]
	var session struct{ CSRF string }
	if err := json.Unmarshal(setup.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	initial := webCall(h, http.MethodGet, origin, "/api/settings", "", cookie, "")
	if !strings.Contains(initial.Body.String(), "\"remote_access\":{\"local_only\":true,\"require_https\":false}") {
		t.Fatalf("unexpected default access policy: %s", initial.Body.String())
	}

	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	access := appsettings.RemoteAccess{
		Listen:  held.Addr().String(),
		Origins: []string{lanIP, lanHost + "/", publicIP, publicHTTPS, "https://botora.home:8796"},
	}
	save := func(revision int, csrf string, want int) {
		t.Helper()
		body, err := json.Marshal(appsettings.Settings{Revision: revision, RemoteAccess: &access})
		if err != nil {
			t.Fatal(err)
		}
		w := webCall(h, http.MethodPut, origin, "/api/settings", string(body), cookie, csrf)
		if w.Code != want {
			t.Fatalf("save access policy: got %d want %d: %s", w.Code, want, w.Body.String())
		}
	}
	save(0, "", http.StatusForbidden)
	save(0, session.CSRF, http.StatusBadRequest)
	request(http.MethodGet, publicIP+"/api/setup", peer, "", http.StatusForbidden)
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	save(0, session.CSRF, http.StatusOK)

	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get("http://" + access.Listen + "/api/setup")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("extra listener returned %d", resp.StatusCode)
	}
	for _, target := range []string{lanIP, lanHost, publicIP, publicHTTPS} {
		request(http.MethodGet, target+"/api/setup", peer, "", http.StatusOK)
	}
	request(http.MethodGet, publicIP+"/api/settings", peer, "", http.StatusUnauthorized)
	request(http.MethodGet, "http://other.home:8796/api/setup", peer, "", http.StatusForbidden)
	request(http.MethodGet, origin+"/api/setup", peer, "", http.StatusForbidden)

	access.RequireHTTPS = true
	save(1, session.CSRF, http.StatusOK)
	request(http.MethodGet, publicIP+"/api/setup", peer, "https", http.StatusForbidden)
	redirect := request(http.MethodGet, lanHost+"/api/setup?test=1", peer, "", http.StatusTemporaryRedirect)
	if target := redirect.Header().Get("Location"); target != "https://botora.home:8796/api/setup?test=1" {
		t.Fatalf("HTTPS redirect target: %q", target)
	}
	request(http.MethodPost, lanHost+"/api/session", peer, "", http.StatusForbidden)
	request(http.MethodGet, publicHTTPS+"/api/setup", peer, "", http.StatusOK)
	request(http.MethodGet, "http://203.0.113.42/api/setup", proxy, "https", http.StatusOK)
	request(http.MethodGet, origin+"/api/setup", proxy, "", http.StatusOK)
	if resp, err := client.Get("http://" + access.Listen + "/api/setup"); err == nil {
		resp.Body.Close()
		t.Fatal("HTTP direct listener is still accepting connections under HTTPS-only policy")
	}

	access.LocalOnly = true
	save(2, session.CSRF, http.StatusOK)
	request(http.MethodGet, publicHTTPS+"/api/setup", peer, "", http.StatusForbidden)
	request(http.MethodGet, "http://203.0.113.42/api/setup", proxy, "https", http.StatusForbidden)
	request(http.MethodGet, origin+"/api/setup", proxy, "", http.StatusOK)
	saved, exists, err := settings.vault.Load()
	if err != nil || !exists || saved.RemoteAccess == nil || !saved.RemoteAccess.LocalOnly || !saved.RemoteAccess.RequireHTTPS {
		t.Fatalf("remote policy did not persist: exists=%v, policy=%+v, error=%v", exists, saved.RemoteAccess, err)
	}
}

func TestAccessPolicyAppliesToTailscale(t *testing.T) {
	api := &API{}
	saved := appsettings.Settings{
		RemoteAccess: &appsettings.RemoteAccess{RequireHTTPS: true},
		Tailscale: &tailscale.Config{
			Mode: tailscale.ModeClient,
		},
	}
	if api.activeTailscale(saved).Enabled() {
		t.Fatal("HTTPS-only policy left the HTTP-only client mode enabled")
	}
	saved.Tailscale.ClientServe = new(true)
	if effective := api.activeTailscale(saved); !effective.Enabled() || effective.ClientDirectEnabled() || !effective.ClientServeEnabled() {
		t.Fatalf("HTTPS-only policy did not select Serve: %+v", effective)
	}
	saved.Tailscale = &tailscale.Config{Mode: tailscale.ModeTSNet, TSNetHTTPS: new(true)}
	if effective := api.activeTailscale(saved); !effective.Enabled() || effective.TSNetHTTPEnabled() || !effective.TSNetHTTPSEnabled() {
		t.Fatalf("HTTPS-only policy did not select the embedded TLS listener: %+v", effective)
	}
	saved.RemoteAccess.LocalOnly = true
	if api.activeTailscale(saved).Enabled() {
		t.Fatal("local-only policy left a Tailscale endpoint enabled")
	}
}

func TestRemoteAccessBootstrapAllowsInitialSetup(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const localOrigin = "http://127.0.0.1:8787"
	const publicHost = "203.0.113.42:18787"
	const publicOrigin = "http://" + publicHost
	const token = "test-bootstrap-token"

	settings, opts, err := NewApplicationSettings(db, dir, localOrigin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()

	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	if err := reserved.Close(); err != nil {
		t.Fatal(err)
	}
	bootstrap := &appsettings.RemoteAccess{Listen: address, Origins: []string{publicOrigin}}
	server := &http.Server{Addr: "127.0.0.1:8787"}
	defer server.Close()
	h := NewApplication(db, svc, localOrigin, token, settings, ApplicationOptions{Server: server, StartupRemoteAccess: bootstrap})

	// The final setup request runs the production bcrypt cost, including under -race.
	client := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	setupRequest := func(method, body string, want int) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, "http://"+address+"/api/setup", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = publicHost
		req.Header.Set("Origin", publicOrigin)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			resp.Body.Close()
			t.Fatalf("%s /api/setup got %d, want %d", method, resp.StatusCode, want)
		}
		return resp
	}
	resp := setupRequest(http.MethodGet, "", http.StatusOK)
	var status struct {
		Required          bool
		SetupLinkRequired bool `json:"setup_link_required"`
	}
	err = json.NewDecoder(resp.Body).Decode(&status)
	resp.Body.Close()
	if err != nil || !status.Required || !status.SetupLinkRequired {
		t.Fatalf("unexpected initial setup status: %+v, %v", status, err)
	}
	setupRequest(http.MethodPost, "{\"password\":\"Abcdef1!\",\"confirm_password\":\"Abcdef1!\"}", http.StatusForbidden).Body.Close()
	resp = setupRequest(http.MethodPost, "{\"password\":\"Abcdef1!\",\"confirm_password\":\"Abcdef1!\",\"setup_token\":\""+token+"\"}", http.StatusCreated)
	var session struct{ CSRF string }
	err = json.NewDecoder(resp.Body).Decode(&session)
	resp.Body.Close()
	cookies := resp.Cookies()
	if err != nil || len(cookies) != 1 || cookies[0].Secure {
		t.Fatalf("unexpected HTTP session: cookies=%d, error=%v", len(cookies), err)
	}

	closed := webCall(h, http.MethodPut, localOrigin, "/api/settings", "{\"revision\":0,\"remote_access\":{\"local_only\":true}}", cookies[0], session.CSRF)
	if closed.Code != http.StatusOK {
		t.Fatalf("disable direct access: %d %s", closed.Code, closed.Body.String())
	}
	reopened, _, err := NewApplicationSettings(db, dir, localOrigin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	restartedServer := &http.Server{Addr: "127.0.0.1:8787"}
	defer restartedServer.Close()
	restarted := NewApplication(db, svc, localOrigin, "", reopened, ApplicationOptions{Server: restartedServer, StartupRemoteAccess: bootstrap})
	r := httptest.NewRequest(http.MethodGet, publicOrigin+"/api/setup", nil)
	r.RemoteAddr = "198.51.100.20:12345"
	w := httptest.NewRecorder()
	restarted.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("startup config overrode the saved local-only policy: %d %s", w.Code, w.Body.String())
	}
}

func TestDefaultHTTPAccessRequiresSameOriginAndSetupCode(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const local = "http://127.0.0.1:8787"
	const alias = "http://localhost:8787"
	const publicIP = "http://203.0.113.42:18787"
	const domain = "http://botora.example.test:8787"
	const remotePeer = "198.51.100.20:54321"
	const localPeer = "127.0.0.1:54321"
	const token = "test-default-setup-code"

	settings, opts, err := NewApplicationSettings(db, dir, local, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()
	server := &http.Server{Addr: ":8787"}
	defer server.Close()
	h := NewApplication(db, svc, local, token, settings, ApplicationOptions{Server: server})

	var cookie *http.Cookie
	request := func(method, address, peer, origin, csrf, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, address, strings.NewReader(body))
		r.RemoteAddr = peer
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, address, w.Code, status, w.Body.String())
		}
		return w
	}

	status := request(http.MethodGet, publicIP+"/api/setup", remotePeer, "", "", "", http.StatusOK)
	if !strings.Contains(status.Body.String(), "\"setup_link_required\":true") {
		t.Fatalf("public setup did not require an initialization code: %s", status.Body.String())
	}
	localStatus := request(http.MethodGet, alias+"/api/setup", localPeer, "", "", "", http.StatusOK)
	if !strings.Contains(localStatus.Body.String(), "\"setup_link_required\":false") {
		t.Fatalf("local setup is unexpectedly gated: %s", localStatus.Body.String())
	}
	request(http.MethodGet, domain+"/api/setup", remotePeer, "", "", "", http.StatusOK)
	request(http.MethodPost, publicIP+"/api/setup", remotePeer, publicIP, "",
		"{\"password\":\"Abcdef1!\",\"confirm_password\":\"Abcdef1!\"}", http.StatusForbidden)
	body := "{\"password\":\"Abcdef1!\",\"confirm_password\":\"Abcdef1!\",\"setup_token\":\"" + token + "\"}"
	request(http.MethodPost, publicIP+"/api/setup", remotePeer, local, "", body, http.StatusForbidden)
	created := request(http.MethodPost, publicIP+"/api/setup", remotePeer, publicIP, "", body, http.StatusCreated)
	cookies := created.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Secure {
		t.Fatal("default HTTP initialization must issue one HTTP session cookie")
	}
	cookie = cookies[0]
	var session struct{ CSRF string }
	if err := json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, domain+"/api/session", remotePeer, publicIP, "",
		"{\"password\":\"Abcdef1!\"}", http.StatusForbidden)
	request(http.MethodPost, domain+"/api/session", remotePeer, domain, "",
		"{\"password\":\"Abcdef1!\"}", http.StatusOK)

	force := "{\"revision\":0,\"remote_access\":{\"require_https\":true}}"
	request(http.MethodPut, publicIP+"/api/settings", remotePeer, domain, session.CSRF, force, http.StatusForbidden)
	request(http.MethodPut, publicIP+"/api/settings", remotePeer, publicIP, "", force, http.StatusForbidden)
	request(http.MethodPut, publicIP+"/api/settings", remotePeer, publicIP, session.CSRF, force, http.StatusOK)
	request(http.MethodGet, publicIP+"/api/setup", remotePeer, "", "", "", http.StatusForbidden)
	request(http.MethodGet, "https://botora.example.test:8787/api/setup", remotePeer, "", "", "", http.StatusOK)

	localOnly := "{\"revision\":1,\"remote_access\":{\"local_only\":true}}"
	request(http.MethodPut, local+"/api/settings", localPeer, local, session.CSRF, localOnly, http.StatusOK)
	request(http.MethodGet, domain+"/api/setup", remotePeer, "", "", "", http.StatusForbidden)
	request(http.MethodGet, local+"/api/setup", remotePeer, "", "", "", http.StatusForbidden)
	request(http.MethodGet, local+"/api/setup", localPeer, "", "", "", http.StatusOK)
}
