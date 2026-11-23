package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/httpapi"
	"bothub/internal/platform"
	"bothub/internal/provider"
	"bothub/internal/store"
	"bothub/internal/tasks"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestAuthorizedLoginReadContinuesOriginalTask(t *testing.T) {
	testAuthorizedLoginRead(t, false, "")
}

func TestScopedLoginRendersDiscoveredArticle(t *testing.T) {
	testAuthorizedLoginRead(t, true, "")
}

func TestScopedLoginOffersConsentAfterForbidden(t *testing.T) {
	testAuthorizedLoginRead(t, true, "forbidden")
}

func TestScopedLoginStopsOnLogoutAndExpiry(t *testing.T) {
	for _, stop := range []string{"logout", "expiry"} {
		t.Run(stop, func(t *testing.T) { testAuthorizedLoginRead(t, true, stop) })
	}
}

func testAuthorizedLoginRead(t *testing.T, dynamic bool, stop string) {
	t.Helper()
	if os.Getenv("BOTHUB_LOGIN_E2E") != "1" {
		t.Skip("set BOTHUB_LOGIN_E2E=1 for the isolated Chromium login workflow")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	const host = "example.org"
	const entry = "https://" + host + "/account-access"
	const listing = "https://" + host + "/discover"
	const targetPath = "/reports/article"
	const target = "https://" + host + targetPath
	const password, cookie = "fixture-human-password", "fixture-secret-session-token"
	const evidence = "本次隔离报告编号是二百零六。"
	const hidden = "hidden-and-outside-approved-section"
	var loginPages, logins, anonymous, authenticated, hydrated, unexpected atomic.Int32
	var limited atomic.Bool
	modelHasBody, modelCancelled := make(chan struct{}), make(chan struct{})
	site, roots := scopedHTTPSFixture(t, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.Host != host {
			unexpected.Add(1)
			http.Error(w, "unexpected host", 403)
			return
		}
		switch {
		case dynamic && r.Method == "GET" && r.URL.RequestURI() == "/discover":
			fmt.Fprintf(w, `<title>公开发现</title><main><a href=%q>隔离报告候选</a></main>`, target)
		case r.Method == "GET" && r.URL.RequestURI() == "/account-access":
			loginPages.Add(1)
			fmt.Fprint(w, `<form method="post"><input name="password" type="password" style="position:absolute;left:30px;top:35px;width:220px;height:35px"><button style="position:absolute;left:30px;top:95px;width:130px;height:35px">Sign in</button></form>`)
		case r.Method == "POST" && r.URL.RequestURI() == "/account-access" && r.FormValue("password") == password:
			logins.Add(1)
			cookiePath := targetPath
			if dynamic {
				cookiePath = "/"
				http.SetCookie(w, &http.Cookie{Name: "fixture_api", Value: "fixture-api-only-secret", Path: "/read-data/", Secure: true, HttpOnly: true, MaxAge: 60})
			}
			http.SetCookie(w, &http.Cookie{Name: "fixture_auth", Value: cookie, Path: cookiePath, Secure: true, HttpOnly: true, MaxAge: 60, SameSite: http.SameSiteStrictMode})
			http.SetCookie(w, &http.Cookie{Name: "fixture_other", Value: "must-not-copy", Path: "/", Secure: true})
			http.Redirect(w, r, "/welcome", 303)
		case r.Method == "GET" && r.URL.RequestURI() == "/welcome":
			fmt.Fprint(w, `<h1>Signed in; ready for handback</h1>`)
		case r.Method == "GET" && r.URL.RequestURI() == targetPath:
			c, err := r.Cookie("fixture_auth")
			if err != nil || c.Value != cookie {
				anonymous.Add(1)
				if limited.Load() {
					http.Error(w, "Too Many Requests", 429)
				} else if stop == "forbidden" {
					http.Error(w, "Forbidden", 403)
				} else if dynamic {
					http.Error(w, "Sign-in required", 401)
				} else {
					http.Redirect(w, r, "/account-access", 302)
				}
				return
			}
			authenticated.Add(1)
			if _, err := r.Cookie("fixture_other"); err != http.ErrNoCookie {
				t.Error("non-HttpOnly cookie crossed handback")
			}
			if dynamic {
				if _, err := r.Cookie("fixture_api"); err != http.ErrNoCookie {
					t.Error("API-scoped cookie reached the document")
				}
				http.SetCookie(w, &http.Cookie{Name: "fixture_new", Value: "ignore-new-cookie", Secure: true, Path: "/"})
				fmt.Fprintf(w, `<title>Test report</title><aside>%s</aside><main id="report"><h1>隔离报告正文标题不作证据</h1><p hidden>%s</p><p>正文标签<span aria-hidden="true">hidden-aria-content</span></p><form><p>form-content-never-release</p></form><p id="body" class="skeleton" aria-busy="true">加载中，等待指定正文返回</p></main><script src="/report.js"></script>`, hidden, hidden)
				return
			}
			fmt.Fprintf(w, `<title>Test report</title><aside>%s</aside><main id="report"><h1>隔离报告</h1><p>%s</p><p hidden>%s</p></main><img src="/other"><script>fetch('/other',{method:'POST'});document.querySelector('main').append('unexpected-script')</script>`, hidden, evidence, hidden)
		case dynamic && r.Method == "GET" && r.URL.RequestURI() == "/report.js":
			if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
				t.Error("script received credentials or referrer")
			}
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, `if(document.cookie) throw Error('cookie in Chromium');
			 document.cookie='renderer=must-not-send;Secure;path=/';
			 fetch('/read-data/write',{method:'POST'}).catch(()=>{}); fetch('/outside-data').catch(()=>{});
			 fetch('/read-data/redirect').catch(()=>{}); window.open('/never-popup');
			 setTimeout(async()=>{const r=await fetch('/read-data/body?part=1');const p=document.querySelector('#body');p.textContent=(await r.json()).text;p.removeAttribute('aria-busy');p.classList.remove('skeleton')},980);`)
		case dynamic && r.Method == "GET" && r.URL.RequestURI() == "/read-data/body?part=1":
			if r.Header.Get("Cookie") != "fixture_auth="+cookie+"; fixture_api=fixture-api-only-secret" && r.Header.Get("Cookie") != "fixture_api=fixture-api-only-secret; fixture_auth="+cookie {
				t.Error("JSON did not receive only the valid matching cookies")
			}
			if r.Header.Get("Referer") != "" {
				t.Error("private referrer reached JSON request")
			}
			hydrated.Add(1)
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]string{"text": evidence})
		case dynamic && r.Method == "GET" && r.URL.RequestURI() == "/read-data/redirect":
			http.Redirect(w, r, "/redirect-must-not-follow", 302)
		case r.URL.RequestURI() == "/favicon.ico":
			http.NotFound(w, r) // may be requested by the manual login browser
		default:
			unexpected.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	proxy := isolatedHTTPSGateway(t, host, site)
	var resumed atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var payload struct {
			Input []map[string]any
			Tools []struct{ Name string }
		}
		if json.Unmarshal(raw, &payload) != nil {
			t.Error("invalid model request")
			w.WriteHeader(400)
			return
		}
		for _, forbidden := range []string{password, cookie, "fixture_auth", "must-not-copy", hidden, "unexpected-script", "fixture-api-only-secret", "form-content-never-release", "hidden-aria-content", "等待指定正文返回"} {
			if bytes.Contains(raw, []byte(forbidden)) {
				t.Error("out-of-scope data reached model")
			}
		}
		var prompt, step, output string
		var authorized bool
		for _, msg := range payload.Input {
			if msg["role"] == "system" {
				content, _ := msg["content"].(string)
				authorized = authorized || strings.Contains(content, "管理员已授权本任务")
			}
			if msg["role"] == "user" {
				prompt, _ = msg["content"].(string)
			}
			if msg["type"] == "function_call_output" {
				step, _ = msg["call_id"].(string)
				output, _ = msg["output"].(string)
			}
		}
		tool := func(id, name string, args map[string]string) {
			b, _ := json.Marshal(args)
			writeAssistantOutput(w, map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": string(b)})
		}
		message := func() {
			writeAssistantOutput(w, map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "已处理"}}})
		}
		if authorized {
			for _, tool := range payload.Tools {
				switch tool.Name {
				case "inspect_authorized_page", "deliver_authorized_result", "report_blocked":
				default:
					t.Error("unexpected tool after handback", tool.Name)
				}
			}
			original := target
			if dynamic {
				original = listing
			}
			if prompt != "原任务 "+original || authenticated.Load() != 1 || (dynamic && hydrated.Load() != 1) {
				t.Error("handoff was not fenced to the verified original task")
			}
			switch step {
			case "":
				resumed.Add(1)
				tool("read", "inspect_authorized_page", map[string]string{})
			case "read":
				if !strings.Contains(output, evidence) || !strings.Contains(output, target) {
					t.Error("missing scoped Chromium observation", output)
				}
				if stop == "logout" || stop == "expiry" {
					close(modelHasBody)
					select {
					case <-r.Context().Done():
						close(modelCancelled)
					case <-ctx.Done():
					}
					return
				}
				if dynamic {
					tool("heading", "deliver_authorized_result", map[string]string{"summary": "报告已核对。", "evidence": "隔离报告正文标题不作证据"})
					return
				}
				tool("deliver", "deliver_authorized_result", map[string]string{"summary": "报告已核对。", "evidence": evidence})
			case "heading":
				if !strings.Contains(output, `"error"`) {
					t.Error("heading alone accepted as body evidence")
				}
				tool("deliver", "deliver_authorized_result", map[string]string{"summary": "报告已核对。", "evidence": evidence})
			case "deliver":
				if !strings.Contains(output, `"verified":true`) {
					t.Error("unverified delivery", output)
				}
				message()
			default:
				t.Error("unexpected authorized tool", step)
				w.WriteHeader(400)
			}
			return
		}
		for _, tool := range payload.Tools {
			if strings.Contains(tool.Name, "authorized_") {
				t.Error("authorized tool exposed outside the handback")
			}
		}
		if strings.Contains(string(raw), evidence) {
			t.Error("private delivery was reused in another model run")
		}
		switch step {
		case "":
			if dynamic {
				tool("discover", "open_public_page", map[string]string{"target": listing})
			} else {
				tool("open", "open_public_page", map[string]string{"target": target})
			}
		case "discover":
			var observed struct {
				Links []struct{ ID, URL string }
			}
			if err := json.Unmarshal([]byte(output), &observed); err != nil || len(observed.Links) != 1 || observed.Links[0].URL != target {
				t.Error("did not discover candidate on the public page", output)
				w.WriteHeader(400)
				return
			}
			tool("open", "open_public_page", map[string]string{"target": observed.Links[0].ID})
		case "open":
			if !strings.Contains(output, "未读取正文") {
				t.Error("site did not register the normal login gate", output)
			}
			if limited.Load() {
				if strings.Contains(output, "human_login_available") || !strings.Contains(output, "HTTP 429") {
					t.Error("rate limit was treated as login", output)
				}
				message()
				return
			}
			if dynamic && stop == "forbidden" && (!strings.Contains(output, `"login_requirement_unconfirmed":true`) || !strings.Contains(output, `"human_login_available":true`)) {
				t.Error("scoped 403 must offer an uncertain option", output)
			}
			if dynamic && (!strings.Contains(output, `"human_login_available":true`) || !strings.Contains(output, target)) {
				t.Error("401 did not report a scoped login option", output)
			}
			if strings.HasPrefix(prompt, "原任务 ") {
				tool("pause", "request_human_login", map[string]string{})
			} else {
				message()
			}
		default:
			t.Error("model kept running before authorization", step)
			w.WriteHeader(400)
		}
	}))
	defer model.Close()
	m, err := provider.NewResponses(provider.Config{Endpoint: model.URL + "/responses", Protocol: "responses", Model: "isolated-test", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := platform.BrowserPath(os.Getenv("BOTHUB_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	addTestBots(t, db)
	br := browser.NewWithConfig(ctx, exe, "", time.Second, browser.ManagerConfig{
		WebGateway: func(name string) (string, func(), error) {
			if name != host {
				return "", nil, fmt.Errorf("unexpected fixture hostname %q", name)
			}
			return proxy, func() {}, nil
		},
		Allocator:  []chromedp.ExecAllocatorOption{testChromiumCertificate(site)},
		AssetRoots: roots,
	})
	defer br.Close()
	profiles, err := browser.NewLoginProfiles(ctx, dir, exe, proxy, host, br)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	options := tasks.Options{ProductionModel: m, LoginProfiles: profiles, LoginURL: entry, LoginReadURL: target, LoginReadSelector: "#report"}
	if dynamic {
		options.LoginReadURL, options.LoginReadPath, options.LoginReadJSON = "", "/reports/", "/read-data/"
	}
	svc := tasks.New(ctx, db, br, options)
	defer svc.Close()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	server.Config.Handler = httpapi.NewApplication(db, svc, origin, "", nil)
	server.Start()
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	var session struct{ CSRF string }
	call := func(method, path string, in, out any, want int) string {
		t.Helper()
		var data []byte
		if in != nil {
			data, _ = json.Marshal(in)
		}
		req, _ := http.NewRequestWithContext(ctx, method, server.URL+"/api"+path, bytes.NewReader(data))
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", session.CSRF)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != want || (out != nil && json.Unmarshal(body, out) != nil) {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.StatusCode, want, body)
		}
		return string(body)
	}
	admin := "fixture bothub admin pass"
	call("POST", "/setup", map[string]string{"password": admin, "confirm_password": admin}, &session, 201)
	submit := func(bot, key, prompt string) store.Task {
		var job store.Task
		start := target
		if dynamic {
			start = listing
		}
		call("POST", "/bots/"+bot+"/messages", map[string]string{"text": prompt + " " + start, "client_request_id": key}, &job, 202)
		if job.BotID != bot || job.Kind != store.KindChat || job.Site != "" {
			t.Fatal("wrong task routing", job)
		}
		return job
	}
	await := func(job store.Task, state string) store.Task {
		t.Helper()
		deadline, stop := context.WithTimeout(ctx, 19*time.Second)
		defer stop()
		for deadline.Err() == nil {
			value, err := db.Task(job.ID)
			if err != nil || value.State == state {
				if err != nil {
					t.Fatal(err)
				}
				return value
			}
			switch value.State {
			case "succeeded", "failed", "interrupted", "cancelled":
				t.Fatalf("%s: got %s (%s), want %s", job.BotID, value.State, value.Message, state)
			}
			select {
			case <-deadline.Done():
			case <-time.After(50 * time.Millisecond):
			}
		}
		t.Fatalf("%s did not reach %s", job.BotID, state)
		return store.Task{}
	}
	const workspace = "/bots/b1/workspace"
	job := await(submit("b1", "original", "原任务"), "waiting_user")
	var work, other tasks.Workspace
	call("GET", workspace, nil, &work, 200)
	call("GET", "/bots/b2/workspace", nil, &other, 200)
	if work.Task == nil || work.Task.ID != job.ID || work.LoginRead != target || !work.Takeover || work.Release || len(work.Pages) != 1 || work.Pages[0].ReadOnly || other.LoginRead != "" || len(other.Pages) != 0 {
		t.Fatal("unexpected workspace scope", work, other)
	}
	call("GET", "/tasks/"+job.ID+"/screen", nil, nil, 204)
	call("POST", workspace+"/authorize-login-read", map[string]any{"task_id": job.ID, "version": job.Version}, nil, 409)
	call("POST", "/bots/b2/workspace/authorize-login-read", map[string]any{"task_id": job.ID, "version": job.Version}, nil, 404)
	// A takeover token alone is not consent. Without an active control stream
	// the resumed model and the protected endpoint must remain untouched.
	var claim struct {
		store.Task
		Token string
	}
	call("POST", workspace+"/takeover", map[string]any{"task_id": job.ID, "version": job.Version}, &claim, 200)
	call("POST", workspace+"/authorize-login-read", map[string]any{"task_id": job.ID, "version": claim.Version}, nil, 409)
	wrong, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(origin, "http")+"/api/bots/b2/workspace/control", &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {origin}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, wrong, map[string]string{"task_id": job.ID, "token": claim.Token}); err != nil {
		_ = wrong.CloseNow()
		t.Fatal(err)
	}
	wrongCtx, stopWrong := context.WithTimeout(ctx, 4*time.Second)
	_, _, err = wrong.Read(wrongCtx)
	stopWrong()
	_ = wrong.CloseNow()
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatal("cross-Bot control accepted", err)
	}
	if resumed.Load() != 0 || authenticated.Load() != 0 {
		t.Fatal("resumed before explicit consent")
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)], chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	alloc, stopAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer stopAlloc()
	panel, stopPanel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer stopPanel()
	u, _ := url.Parse(origin)
	adminCookie := jar.Cookies(u)[0]
	if err := chromedp.Run(panel, emulation.SetDeviceMetricsOverride(390, 844, 1, true), network.SetCookie(adminCookie.Name, adminCookie.Value).WithURL(origin).WithHTTPOnly(true), chromedp.Navigate(origin)); err != nil {
		t.Fatal(err)
	}
	runPanel := func(actions ...chromedp.Action) {
		t.Helper()
		guard, stop := context.WithTimeout(panel, 10*time.Second)
		defer stop()
		if err := chromedp.Run(guard, actions...); err != nil {
			t.Fatal(err)
		}
	}
	clickPage := func(x, y float64) chromedp.ActionFunc {
		return func(c context.Context) error {
			var pt [2]float64
			script := fmt.Sprintf(`(() => { const el = document.querySelector('.viewer canvas'); el.scrollIntoView({block:'center'}); const r = el.getBoundingClientRect(); return [r.left+r.width*%f/520,r.top+r.height*%f/760] })()`, x, y)
			if err := chromedp.Evaluate(script, &pt).Do(c); err != nil {
				return err
			}
			return chromedp.MouseClickXY(pt[0], pt[1]).Do(c)
		}
	}
	runPanel(chromedp.WaitVisible(`.chat-login`), chromedp.Click(`.chat-login`), chromedp.WaitVisible(`.viewer canvas`), chromedp.WaitNotPresent(`.save-frame`))
	manual := await(job, "manual")
	current := map[string]any{"task_id": job.ID, "version": manual.Version}
	altCookie := &http.Cookie{Name: adminCookie.Name, Value: store.ID()}
	altOwner := sha256.Sum256([]byte(altCookie.Value))
	altCSRF := store.ID()
	if err := db.AddSession(fmt.Sprintf("%x", altOwner), altCSRF, time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(current)
	unauthorized, _ := http.NewRequestWithContext(ctx, "POST", origin+"/api"+workspace+"/authorize-login-read", bytes.NewReader(data))
	unauthorized.AddCookie(altCookie)
	unauthorized.Header.Set("Origin", origin)
	unauthorized.Header.Set("X-CSRF-Token", altCSRF)
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(unauthorized)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 409 {
		t.Fatal("different administrator session consent status", res.StatusCode)
	}
	call("POST", workspace+"/release", current, nil, 409)
	call("POST", "/tasks/"+job.ID+"/release", map[string]any{"version": manual.Version}, nil, 409)
	call("POST", workspace+"/authorize-login-read", map[string]any{"task_id": job.ID, "version": job.Version}, nil, 409)
	call("POST", workspace+"/authorize-login-read", map[string]any{"task_id": job.ID, "version": manual.Version, "url": entry}, nil, 400)
	runPanel(clickPage(100, 52), chromedp.SendKeys(`.viewer input[type=password]`, password), chromedp.Click(`.viewer .input-row button`), clickPage(85, 112))
	for wait := time.Now().Add(4 * time.Second); logins.Load() == 0 && time.Now().Before(wait); time.Sleep(30 * time.Millisecond) {
	}
	if logins.Load() != 1 || authenticated.Load() != 0 || resumed.Load() != 0 {
		t.Fatal("manual login was not completed separately from authorization")
	}
	if stop == "expiry" {
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(adminCookie.Value)))
		if err := db.DeleteSession(hash); err != nil {
			t.Fatal(err)
		}
		if err := db.AddSession(hash, session.CSRF, time.Now().Add(5*time.Second).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	runPanel(chromedp.Click(`.authorize-login-read`), chromedp.WaitNotPresent(`.viewer`))
	if stop == "logout" || stop == "expiry" {
		select {
		case <-modelHasBody:
		case <-time.After(8 * time.Second):
			t.Fatal("never reached the resumed model call")
		}
		if stop == "logout" {
			call("DELETE", "/session", nil, nil, 204)
		}
		result := await(job, "interrupted")
		select {
		case <-modelCancelled:
		case <-time.After(8 * time.Second):
			t.Fatal("revocation did not cancel in-flight model request")
		}
		if reply, err := db.ChatReply(result.ID); err != nil || reply != "" || resumed.Load() != 1 || authenticated.Load() != 1 || unexpected.Load() != 0 {
			t.Fatal("revoked authorization delivered a result or made another authenticated request", err)
		}
		return
	}
	result := await(job, "succeeded")
	runPanel(chromedp.WaitVisible(`.chat-artifact a[href="` + target + `"]`))
	call("POST", workspace+"/authorize-login-read", current, nil, 409)
	if reply, err := db.ChatReply(result.ID); err != nil || !strings.Contains(reply, evidence) || !strings.Contains(reply, target) {
		t.Fatal("scoped result was not delivered on the original task", reply, err)
	}
	if artifact, err := db.BrowseArtifact(result.ID); err != nil || artifact != "" {
		t.Fatal("private read promoted to a public artifact", artifact, err)
	}
	call("POST", "/tasks/"+job.ID+"/handoff", map[string]string{"bot_id": "b2", "goal": "复查"}, nil, 409)
	for _, next := range []store.Task{submit("b1", "same-bot-next", "同一 Bot 后续"), submit("b2", "other-bot", "另一个 Bot")} {
		await(next, "failed")
	}
	for end := time.Now().Add(4 * time.Second); svc.Usage().BrowserSessions != 0 && time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
	}
	if resumed.Load() != 1 || authenticated.Load() != 1 || anonymous.Load() != 3 || loginPages.Load() != 1 || unexpected.Load() != 0 || svc.Usage().BrowserSessions != 0 {
		t.Fatalf("unexpected counts: resumed=%d authenticated=%d anonymous=%d login pages=%d unexpected requests=%d usage=%+v", resumed.Load(), authenticated.Load(), anonymous.Load(), loginPages.Load(), unexpected.Load(), svc.Usage())
	}
	for _, path := range []string{"/tasks/" + job.ID, "/bots/b1/conversation", workspace} {
		data := call("GET", path, nil, nil, 200)
		if strings.Contains(data, password) || strings.Contains(data, cookie) {
			t.Fatal("credential appeared in", path)
		}
	}
	if dynamic {
		limited.Store(true)
		await(submit("b1", "rate-limit", "429 不触发登录"), "failed")
		if loginPages.Load() != 1 {
			t.Fatal("rate limiting must not start a login session")
		}
	}
	t.Logf("390 px Vue → human sign-in and explicit consent → one authenticated document, %d scoped JSON read, original Eino delivery; no private result reused in either Bot", hydrated.Load())
}
