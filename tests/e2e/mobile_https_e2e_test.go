package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/provider"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/cdproto/cdp"
	cdpinput "github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

func TestMobileWorkspaceBehindHTTPSProxy(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test HTTPS/WSS with Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	const host = "example.org"
	const otherHost = "example.net"
	const otherPage = "https://" + otherHost + "/human-only"
	const page = "https://" + host + "/mobile-trial"
	const goal = "核对这份接管验收页面 " + page
	const evidence = "这是隔离接管验收页面的核对正文。"
	const reply = "明确交还后重新核对了页面。"
	const manualInput = "hand-input-only"
	const cookieValue = "manual-cookie-only"
	var posts, crossSite atomic.Int32
	site, _ := scopedHTTPSFixture(t, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == host && r.URL.Path == "/manual-result" && r.Method == http.MethodPost {
			if r.FormValue("value") != manualInput {
				t.Error("manual field input did not reach the site")
			}
			posts.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "manual", Value: cookieValue, Path: "/", Secure: true, HttpOnly: true})
			http.Redirect(w, r, "/manual-result?origin=manual", http.StatusSeeOther)
			return
		}
		if r.Host == host && r.URL.RequestURI() == "/manual-result?origin=manual" && r.Method == http.MethodGet {
			if !strings.Contains(r.Header.Get("Cookie"), cookieValue) {
				t.Error("manual session cookie did not persist")
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<title>人工提交</title>
<main><a href=%q style="position:absolute;inset:180px auto auto 0;width:400px;height:60px">继续浏览另一站</a></main>
<script>
if (!sessionStorage.didSubmit) {
  sessionStorage.didSubmit = '1';
  alert('提交完成');
}
document.body.style.background = '#26be5e';
</script>`, otherPage)
			return
		}
		if r.Method != "GET" || r.Host != host || r.URL.RequestURI() != "/mobile-trial" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><title>隔离接管验收</title><main><h1>隔离接管验收</h1><p>%s</p></main><div id="manual-form"></div><script>document.querySelector('#manual-form').innerHTML = '<form method="post" action="/manual-result?origin=manual" style="position:absolute;inset:180px auto auto 0"><input aria-label="test" name="value" style="width:420px;height:70px"><button style="width:240px;height:70px">提交</button></form>';</script>`, evidence)
	}))
	otherSite, _ := scopedHTTPSFixture(t, otherHost, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != otherHost || r.URL.Path != "/human-only" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Cookie") != "" {
			t.Error("form cookies crossed sites")
		}
		crossSite.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<title>跨站接管</title><main><p>另一个站点，仅在人工浏览器打开。</p></main>`)
	}))
	gateway := isolatedHTTPSHosts(t, map[string]*httptest.Server{host: site, otherHost: otherSite})
	var rounds atomic.Int32
	parked := make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Input []json.RawMessage }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Input) == 0 {
			t.Error("missing model input")
			w.WriteHeader(400)
			return
		}
		tool := func(id, name, args string) {
			writeAssistantOutput(w, map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": args})
		}
		switch rounds.Add(1) {
		case 1:
			tool("open", "open_browser_workspace", fmt.Sprintf(`{"target":%q}`, page))
		case 2:
			tool("takeover", "request_browser_takeover", `{"reason":"confirmation","message":"请接管页面并完成操作。"}`)
		case 3:
			close(parked)
			writeAssistantOutput(w, map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "请接管页面并完成操作。"}}})
		case 4:
			var originalGoal, handback bool
			for _, raw := range req.Input {
				var msg struct{ Role, Content string }
				if err := json.Unmarshal(raw, &msg); err != nil || msg.Role != "user" {
					continue
				}
				originalGoal = originalGoal || msg.Content == goal
				handback = handback || (originalGoal && strings.HasPrefix(msg.Content, "<runtime>") && strings.Contains(msg.Content, "人工已在本任务中交还同一浏览器"))
			}
			if !handback {
				t.Error("the unchanged goal must precede the separate handback runtime message")
			}
			tool("inspect", "inspect_browser_workspace", `{}`)
		case 5:
			var output struct{ Output string }
			if err := json.Unmarshal(req.Input[len(req.Input)-1], &output); err != nil || !strings.Contains(output.Output, otherPage) {
				t.Error("missing fresh Chromium observation after handback", output.Output)
			}
			writeAssistantOutput(w, map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": reply}}})
		default:
			t.Error("unexpected model call")
			w.WriteHeader(400)
		}
	}))
	defer model.Close()
	m, err := provider.NewResponses(provider.Config{Protocol: "responses", Endpoint: model.URL + "/responses", Model: "mobile-https-test", APIKey: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	br := browser.NewWithConfig(ctx, exe, gateway, time.Second, browser.ManagerConfig{
		Allocator: []chromedp.ExecAllocatorOption{testChromiumCertificate(site, otherSite)},
	})
	defer br.Close()
	profiles, err := browser.NewWorkspaceProfiles(ctx, dir, exe, gateway, br)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	svc := tasks.New(ctx, db, br, tasks.Options{ProductionModel: m, WorkspaceProfiles: profiles})
	defer svc.Close()

	// Chromium talks only to the TLS reverse proxy. The real application
	// serves plain HTTP on a separate loopback listener, as in deployment.
	const setupToken, password = "isolated-setup-token", "Mobile-Transport1!"
	type clientConnKey struct{}
	streams := make(chan net.Conn, 2)
	front := httptest.NewUnstartedServer(nil)
	origin := "https://" + front.Listener.Addr().String()
	back := httptest.NewServer(httpapi.NewApplication(db, svc, origin, setupToken, nil))
	defer back.Close()
	target, _ := url.Parse(back.URL)
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
		r.SetXForwarded()
	}}
	front.Config.ConnContext = func(c context.Context, conn net.Conn) context.Context {
		return context.WithValue(c, clientConnKey{}, conn)
	}
	front.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/b1/workspace/control" && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			select {
			case streams <- r.Context().Value(clientConnKey{}).(net.Conn):
			case <-ctx.Done():
				return
			}
		}
		proxy.ServeHTTP(w, r)
	})
	front.StartTLS()
	defer front.Close()

	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true), testChromiumCertificate(front))
	alloc, closeAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer closeAlloc()
	panel, closePanel := newZhCNPanel(t, alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closePanel()
	run := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(panel, actions...); err != nil {
			t.Fatal(err)
		}
	}
	capture := func(name string) {
		t.Helper()
		if dir := os.Getenv("BOTORA_UI_SCREENSHOT_DIR"); dir != "" {
			png, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), png, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	stream := func() net.Conn {
		t.Helper()
		select {
		case c := <-streams:
			return c
		case <-ctx.Done():
			t.Fatal("no WSS upgrade at proxy")
			return nil
		}
	}
	run(setDeviceMetrics(390, 844, true), chromedp.Navigate(origin+"/#setup="+setupToken),
		chromedp.WaitVisible(`#setup-password`), chromedp.SendKeys(`#setup-password`, password), chromedp.SendKeys(`#confirm-password`, password),
		chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`.bot-sidebar .bot-row`), chromedp.Click(`.bot-sidebar .bot-row`), chromedp.WaitVisible(`#chat-message`))
	cookies, err := chromedp.Run(panel, func(c context.Context, t *chromedp.Target) ([]*network.Cookie, error) {
		res, err := cdp.Call(c, t, network.GetCookies, network.GetCookiesParams{URLs: []string{origin}})
		return res.Cookies, err
	})
	if err != nil {
		t.Fatal(err)
	}
	var sessionCookie *network.Cookie
	for _, c := range cookies {
		if c.Name == "botora_session" {
			sessionCookie = c
			break
		}
	}
	if sessionCookie == nil || !sessionCookie.Secure || !sessionCookie.HTTPOnly || sessionCookie.SameSite != network.CookieSameSiteStrict {
		t.Fatalf("HTTPS session cookie was not Secure, HttpOnly and SameSite=Strict: %+v", cookies)
	}
	run(chromedp.SendKeys(`#chat-message`, goal),
		chromedp.WaitVisible(`.chat-compose button[type=submit]:not([disabled])`),
		chromedp.Click(`.chat-compose button[type=submit]`))
	select {
	case <-parked:
	case <-ctx.Done():
		conv, _ := db.Conversation("b1", 0)
		t.Fatalf("the model did not open a page for takeover (rounds=%d turns=%+v)", rounds.Load(), conv.Turns)
	}
	run(chromedp.Click(`.header-inspector`), chromedp.WaitVisible(`.bot-screen img`),
		pollJS(`document.querySelector('.bot-screen img')?.naturalWidth > 0`))
	run(chromedp.Click(`.bot-screen .workspace-actions .accent`))
	run(chromedp.WaitVisible(`.viewer canvas`))
	first := stream()
	// On desktop, the same public stream can use the main area without
	// recycling the control lease or stretching its coordinate space.
	run(setDeviceMetrics(1280, 820, false),
		chromedp.WaitVisible(`.browser-layout-toggle[aria-pressed="false"]`),
		chromedp.Click(`.browser-layout-toggle[aria-pressed="false"]`),
		pollJS(`(() => { const c = document.querySelector('.viewer canvas'); const r = c.getBoundingClientRect(); return r.width > 600 && Math.abs(r.width/r.height - 16/9) < .02 && !!document.querySelector('.viewer-wide') })()`))
	run(chromedp.Click(`.browser-layout-toggle[aria-pressed="true"]`),
		setDeviceMetrics(390, 844, true))
	returnToControl := chromedp.Search(`//header[contains(@class,'chat-head')]//button[normalize-space(.)='返回接管']`)
	run(chromedp.WaitVisible(returnToControl), chromedp.Click(returnToControl),
		pollJS(`(() => { const c = document.querySelector('.viewer canvas'); const r = c.getBoundingClientRect(); return c.width === 960 && c.height === 540 && r.width > 0 && r.width <= 390 && Math.abs(r.width/r.height - 16/9) < .02 })()`))
	work, err := svc.Workspace("b1", "")
	if err != nil || work.Task == nil || work.Task.State != "manual" {
		t.Fatal("HTTPS takeover did not pause the task", err)
	}
	tap := func(x, y float64) chromedp.Action[chromedp.Void] {
		return chromedp.Func(func(c context.Context, t *chromedp.Target) error {
			p, err := chromedp.Evaluate[struct {
				X, Y   float64
				Target string
			}](fmt.Sprintf(`(() => {
				const el = document.querySelector('.viewer canvas')
				el.scrollIntoView({block:'center'})
				const r = el.getBoundingClientRect()
				const x = r.left + r.width * %f / %d
				const y = r.top + r.height * %f / %d
				return {x, y, target: document.elementFromPoint(x, y)?.tagName || ''}
			})()`, x, browser.PublicWidth, y, browser.PublicHeight))(c, t)
			if err != nil {
				return err
			}
			if p.Target != "CANVAS" {
				return fmt.Errorf("remote touch at %.1f, %.1f hits %q instead of the takeover canvas", p.X, p.Y, p.Target)
			}
			_, err = cdp.Call(c, t, cdpinput.DispatchTouchEvent, cdpinput.DispatchTouchEventParams{
				Type:        cdpinput.DispatchTouchEventTypeTouchStart,
				TouchPoints: []*cdpinput.TouchPoint{{X: p.X, Y: p.Y}},
			})
			return err
		})
	}
	lift := cdpDo(cdpinput.DispatchTouchEvent, cdpinput.DispatchTouchEventParams{
		Type:        cdpinput.DispatchTouchEventTypeTouchEnd,
		TouchPoints: []*cdpinput.TouchPoint{},
	})
	run(chromedp.WaitVisible(`.browser-toolbar`))
	run(chromedp.Click(`.viewer-tool-text`), chromedp.WaitVisible(`.input-row input`),
		pollJS(`document.querySelector('.viewer .controls').getBoundingClientRect().bottom <= document.querySelector('.viewer-tool-text').getBoundingClientRect().top`))
	run(tap(120, 200), lift, chromedp.SendKeys(`.input-row input`, manualInput), chromedp.Click(`.input-row button`))
	run(tap(495, 205), lift, chromedp.WaitVisible(`.browser-dialog`),
		pollJS(`document.querySelector('.browser-address input')?.value.endsWith('/manual-result?origin=manual')`),
		chromedp.Click(`.browser-dialog .accent`), chromedp.WaitNotPresent(`.browser-dialog`))
	if posts.Load() != 1 {
		t.Fatal("manual JS form did not submit exactly once", posts.Load())
	}
	// The dialog-close packet can arrive before the first refreshed canvas frame.
	// Wait for the fixture's post-alert color to reach the displayed frame.
	run(pollJS(`(() => {
		const canvas = document.querySelector('.viewer canvas')
		const [r, g, b] = canvas.getContext('2d').getImageData(Math.floor(canvas.width * .8), Math.floor(canvas.height * .5), 1, 1).data
		return r < 80 && g > 150 && b > 50 && b < 140
	})()`))
	run(tap(95, 200), lift, pollJS(`document.querySelector('.browser-address input')?.value === `+fmt.Sprintf("%q", otherPage)))
	if crossSite.Load() != 1 {
		t.Fatal("manual cross-site link did not navigate", crossSite.Load())
	}
	run(chromedp.Click(`.browser-buttons button[aria-label="后退"]`), pollJS(`document.querySelector('.browser-address input')?.value.endsWith('/manual-result?origin=manual')`),
		chromedp.Click(`.browser-buttons button[aria-label="前进"]`), pollJS(`document.querySelector('.browser-address input')?.value === `+fmt.Sprintf("%q", otherPage)))
	capture("botora-mobile-takeover.png")
	id, version := work.Task.ID, work.Task.Version
	// Drop the actual TLS connection, not just the displayed canvas.
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	run(pollJS(`document.querySelector('.view-head strong')?.textContent.includes('连接中断 · 任务仍暂停')`),
		chromedp.WaitNotVisible(`.viewer canvas`), chromedp.WaitNotPresent(`.save-frame`),
		chromedp.WaitVisible(`.viewer-reconnect-card .reconnect-button`))
	paused := func() {
		t.Helper()
		task, err := db.Task(id)
		if err != nil || task.State != "manual" || task.Version != version || rounds.Load() != 3 {
			t.Fatalf("automation advanced without handback: state=%s version=%d model_calls=%d err=%v", task.State, task.Version, rounds.Load(), err)
		}
	}
	// Wait for server-side disconnect cleanup before trying the new stream.
	for {
		events, err := db.Events(id, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) > 0 && events[len(events)-1].Type == "control_disconnected" {
			break
		}
		select {
		case <-time.After(30 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("server did not detect dropped WSS stream")
		}
	}
	paused()
	capture("botora-mobile-disconnected.png")
	t.Log("390 px Chromium via loopback HTTPS proxy: setup + Secure session, WSS frame, TLS connection dropped; server recorded disconnect and task stayed paused (model calls: 3)")
	run(chromedp.Click(`.reconnect-button`), chromedp.WaitVisible(`.viewer canvas`))
	if second := stream(); first == second {
		t.Fatal("reconnect did not use a new TLS connection")
	}
	paused()
	run(pollJS(`document.querySelector('.browser-address input')?.value === ` + fmt.Sprintf("%q", otherPage)))
	run(chromedp.Click(`.control-row .accent`), chromedp.WaitNotPresent(`.viewer`),
		chromedp.Click(`[aria-label="返回对话"]`), chromedp.WaitVisible(`.chat-compose`),
		pollJS(`document.querySelector('.chat-bubble.reply p')?.textContent === `+fmt.Sprintf("%q", reply)))
	task, err := db.Task(id)
	if err != nil || task.State != "succeeded" || rounds.Load() != 5 {
		t.Fatal("explicit handback did not finish the original task", task.State, rounds.Load(), err)
	}
	t.Log("mobile tap, text, JS form POST, dialog, cross-site navigation and history worked; reconnect preserved the browser page and handback resumed Eino after a fresh inspection")
}
