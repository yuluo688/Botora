package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/httpapi"
	"bothub/internal/platform"
	"bothub/internal/store"
	"bothub/internal/tasks"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestBrowserLoginThroughWorkspace(t *testing.T) {
	if os.Getenv("BOTHUB_LOGIN_E2E") != "1" {
		t.Skip("set BOTHUB_LOGIN_E2E=1 to test with Chromium and an isolated login form")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	const host, secret = "login.bothub.test", "fixture-only-test-password"
	const entry = "http://" + host + "/login"
	const password = "local test administrator"
	observations := make(chan bool, 12)
	// Inject a test-only proxy and profile family. The CLI and its production
	// gateway never allow this loopback server or this non-HTTPS URL.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != host || r.Host != host {
			http.Error(w, "not the test host", 403)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch {
		case r.Method == "POST" && r.URL.Path == "/login":
			if r.FormValue("password") != secret {
				http.Error(w, "fixture login denied", 403)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "fixture_session", Value: "accepted", Path: "/", MaxAge: 3600, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/account", http.StatusSeeOther)
		case r.Method == "GET" && (r.URL.Path == "/login" || r.URL.Path == "/account"):
			c, err := r.Cookie("fixture_session")
			signedIn := err == nil && c.Value == "accepted"
			observations <- signedIn
			if signedIn {
				fmt.Fprint(w, `<html><body><h1>Signed in to the isolated test account</h1></body></html>`)
			} else {
				fmt.Fprint(w, `<html><body><form method="post" action="/login"><input name="password" type="password" aria-label="Test password" style="position:absolute;left:30px;top:35px;width:220px;height:35px"><button style="position:absolute;left:30px;top:95px;width:130px;height:35px">Sign in</button></form></body></html>`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer proxy.Close()
	exe, err := platform.BrowserPath(os.Getenv("BOTHUB_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	type instance struct {
		*store.Store
		*tasks.Service
		origin string
		client *http.Client
		csrf   string
		close  func()
	}
	open := func(enabled bool) *instance {
		t.Helper()
		db, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		br := browser.New(ctx, exe, "", time.Second)
		profiles, err := browser.NewProfiles(ctx, dir, exe, proxy.URL, br)
		if err != nil {
			t.Fatal(err)
		}
		opt := tasks.Options{Grace: 4 * time.Second}
		if enabled {
			opt.LoginProfiles, opt.LoginURL = profiles, entry
		}
		svc := tasks.New(ctx, db, br, opt)
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		origin := "http://" + l.Addr().String()
		server := &http.Server{Handler: httpapi.NewApplication(db, svc, origin, "", nil)}
		go server.Serve(l)
		jar, _ := cookiejar.New(nil)
		return &instance{db, svc, origin, &http.Client{Jar: jar, Timeout: 12 * time.Second}, "", sync.OnceFunc(func() {
			_ = server.Close()
			svc.Close()
			profiles.Close()
			br.Close()
			_ = db.Close()
		})}
	}
	call := func(a *instance, method, path string, in, out any, status int) string {
		t.Helper()
		var data []byte
		if in != nil {
			data, _ = json.Marshal(in)
		}
		r, err := http.NewRequestWithContext(ctx, method, a.origin+"/api"+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Origin", a.origin)
		r.Header.Set("X-CSRF-Token", a.csrf)
		res, err := a.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s %s: got %d, want %d (%v), %s", method, path, res.StatusCode, status, err, body)
		}
		if out != nil && json.Unmarshal(body, out) != nil {
			t.Fatal("invalid response", path)
		}
		return string(body)
	}
	login := func(a *instance, setup bool) {
		t.Helper()
		var session struct{ CSRF string }
		if setup {
			call(a, "POST", "/setup", map[string]string{"password": password, "confirm_password": password}, &session, 201)
		} else {
			call(a, "POST", "/session", map[string]string{"password": password}, &session, 200)
		}
		a.csrf = session.CSRF
	}
	verifyCookie := func(want bool) {
		t.Helper()
		deadline := time.NewTimer(8 * time.Second)
		defer deadline.Stop()
		select {
		case got := <-observations:
			if got != want {
				t.Fatalf("test site saw an authenticated cookie: %t, want %t", got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-deadline.C:
			t.Fatal("no login page request at the isolated site")
		}
	}
	a := open(false)
	defer a.close()
	login(a, true)
	addTestBots(t, a.Store)
	const route = "/bots/b1/workspace"
	call(a, "POST", route+"/login", map[string]string{"client_request_id": "disabled"}, nil, 409)
	a.close()
	a = open(true)
	defer a.close()
	call(a, "POST", route+"/login", map[string]string{"client_request_id": "anonymous"}, nil, 401)
	login(a, false)
	call(a, "POST", route+"/login", map[string]string{"client_request_id": "override", "url": "https://example.com/"}, nil, 400)
	call(a, "POST", route+"/login", map[string]string{"client_request_id": "extra", "password": "not-a-chat-field"}, nil, 400)
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	alloc, stopAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer stopAlloc()
	panel, stopPanel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer stopPanel()
	originURL, _ := url.Parse(a.origin)
	adminCookies := a.client.Jar.Cookies(originURL)
	if len(adminCookies) != 1 {
		t.Fatal("expected one BotHub session cookie")
	}
	runPanel := func(actions ...chromedp.Action) error {
		deadline, cancel := context.WithTimeout(panel, 10*time.Second)
		defer cancel()
		return chromedp.Run(deadline, actions...)
	}
	if err := chromedp.Run(panel, emulation.SetDeviceMetricsOverride(390, 844, 1, true),
		network.SetCookie(adminCookies[0].Name, adminCookies[0].Value).WithURL(a.origin).WithHTTPOnly(true), chromedp.Navigate(a.origin)); err != nil {
		t.Fatal("starting the panel:", err)
	}
	if err := runPanel(chromedp.WaitVisible(`.header-inspector`), chromedp.Click(`.header-inspector`),
		chromedp.WaitVisible(`.workspace-login`), chromedp.Click(`.workspace-login`),
		chromedp.WaitVisible(`.task-inspector .detail`)); err != nil {
		t.Fatal("starting login from the 390 px workspace:", err)
	}
	verifyCookie(false)
	if err := runPanel(chromedp.WaitVisible(`.task-inspector .detail button.accent`)); err != nil {
		var detail string
		_ = runPanel(chromedp.Text(`.task-inspector .detail`, &detail))
		t.Fatal("waiting for the login takeover:", err, detail)
	}
	var first tasks.Workspace
	call(a, "GET", route, nil, &first, 200)
	if first.Task == nil || first.Task.State != "waiting_user" || len(first.Pages) != 1 || first.Pages[0].ReadOnly || first.Pages[0].URL != "" {
		t.Fatal("unexpected waiting login session", first)
	}
	call(a, "GET", "/tasks/"+first.Task.ID+"/screen", nil, nil, 204)
	var other tasks.Workspace
	call(a, "GET", "/bots/b2/workspace", nil, &other, 200)
	if other.Task != nil || len(other.Pages) != 0 {
		t.Fatal("another Bot listed the private session", other)
	}
	clickPage := func(x, y float64) chromedp.ActionFunc {
		return func(c context.Context) error {
			var pt [2]float64
			script := fmt.Sprintf(`(() => { const el = document.querySelector('.viewer canvas'); el.scrollIntoView({block:'center'}); const r = el.getBoundingClientRect(); return [r.left+r.width*%f/520, r.top+r.height*%f/760] })()`, x, y)
			if err := chromedp.Evaluate(script, &pt).Do(c); err != nil {
				return err
			}
			return chromedp.MouseClickXY(pt[0], pt[1]).Do(c)
		}
	}
	if err := runPanel(chromedp.Click(`.task-inspector .detail button.accent`),
		chromedp.WaitVisible(`.viewer canvas`), chromedp.WaitNotPresent(`.save-frame`), clickPage(100, 52),
		chromedp.SendKeys(`.viewer input[type=password]`, secret), chromedp.Click(`.viewer .input-row button`), clickPage(85, 112)); err != nil {
		t.Fatal("submitting the ordinary form through the workspace canvas:", err)
	}
	verifyCookie(true)
	if err := runPanel(chromedp.Click(`.control-row .accent`), chromedp.WaitVisible(`.workspace-login`)); err != nil {
		t.Fatal("saving the first Bot's profile:", err)
	}
	if job, err := a.Task(first.Task.ID); err != nil || job.State != "succeeded" || a.Usage().BrowserSessions != 0 {
		t.Fatal("handback did not close Chromium before reporting completion", job, err, a.Usage())
	}
	t.Log("390 px workspace: normal form POST authenticated; handback closed the login browser")
	stopPanel()
	a.close()
	b := open(true)
	defer b.close()
	login(b, false)
	review := func(bot, other string, signedIn bool) {
		t.Helper()
		path := "/bots/" + bot + "/workspace"
		var job, same store.Task
		key := map[string]string{"client_request_id": "reopen-" + bot}
		call(b, "POST", path+"/login", key, &job, 202)
		call(b, "POST", path+"/login", key, &same, 202)
		if same.ID != job.ID {
			t.Fatal("duplicate login task")
		}
		verifyCookie(signedIn)
		var work tasks.Workspace
		for {
			work = tasks.Workspace{}
			call(b, "GET", path, nil, &work, 200)
			if work.Task != nil && work.Task.ID == job.ID && work.Takeover {
				break
			}
			select {
			case <-time.After(60 * time.Millisecond):
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		var claim struct {
			store.Task
			Token string `json:"token"`
		}
		call(b, "POST", path+"/takeover", map[string]any{"task_id": job.ID, "version": work.Task.Version}, &claim, 200)
		dial := func(target string, client *http.Client) *websocket.Conn {
			t.Helper()
			url := "ws" + strings.TrimPrefix(b.origin, "http") + "/api/bots/" + target + "/workspace/control"
			ws, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {b.origin}}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ws.CloseNow() })
			ws.SetReadLimit(1 << 20)
			if err := wsjson.Write(ctx, ws, map[string]string{"token": claim.Token, "task_id": job.ID}); err != nil {
				t.Fatal(err)
			}
			return ws
		}
		denied := func(ws *websocket.Conn) {
			t.Helper()
			wait, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			defer ws.CloseNow()
			if _, _, err := ws.Read(wait); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatal("unauthorized control stream was not denied", err)
			}
		}
		denied(dial(other, b.client))
		if signedIn {
			jar, _ := cookiejar.New(nil)
			alt := *b
			alt.client = &http.Client{Jar: jar, Timeout: 5 * time.Second}
			secret := store.ID()
			if err := b.AddSession(fmt.Sprintf("%x", sha256.Sum256([]byte(secret))), store.ID(), time.Now().Add(time.Minute).Unix()); err != nil {
				t.Fatal(err)
			}
			endpoint, _ := url.Parse(b.origin)
			alt.client.Jar.SetCookies(endpoint, []*http.Cookie{{Name: adminCookies[0].Name, Value: secret, Path: "/"}})
			denied(dial(bot, alt.client))
		}
		ws := dial(bot, b.client)
		defer ws.CloseNow()
		wait, stop := context.WithTimeout(ctx, 6*time.Second)
		defer stop()
		var frame browser.Frame
		for frame.ID == 0 {
			if err := wsjson.Read(wait, ws, &frame); err != nil {
				t.Fatal("no private frame on authorized connection", err)
			}
		}
		var result store.Task
		call(b, "POST", path+"/release", map[string]any{"task_id": job.ID, "version": claim.Version}, &result, 200)
		if result.State != "succeeded" {
			t.Fatal(result)
		}
	}
	review("b1", "b2", true)
	review("b2", "b1", false)
	for _, path := range []string{"/tasks/" + first.Task.ID, "/bots/b1/conversation", route} {
		if data := call(b, "GET", path, nil, nil, 200); strings.Contains(data, secret) || strings.Contains(data, "fixture_session") {
			t.Fatal("site credentials leaked to", path)
		}
	}
	t.Log("after app and SQLite restart: b1 authenticated, b2 anonymous; cross-Bot and cross-session control rejected; no credentials in task, workspace or chat")
}
