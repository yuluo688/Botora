package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bothub/internal/appsettings"
	"bothub/internal/browser"
	"bothub/internal/httpapi"
	"bothub/internal/platform"
	"bothub/internal/store"
	"bothub/internal/tasks"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
)

func TestWorkspaceDeliveryContinuesAcrossModelSwitchAndRestart(t *testing.T) {
	if os.Getenv("BOTHUB_E2E") != "1" {
		t.Skip("set BOTHUB_E2E=1 to verify workspace continuity with Chromium and local fixtures")
	}
	exe, err := platform.BrowserPath(os.Getenv("BOTHUB_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	const (
		host         = "example.org"
		path         = "/workspace-delivery"
		page         = "https://" + host + path
		first        = "请打开并核对这页公告，附原链接和正文摘录：" + page
		evidence     = "周三上午十点开始接受新的登记。"
		reply        = "公告已核对，原链接和摘录见交付。"
		next         = "不用重新打开，刚才交付里的那句话怎么写？"
		last         = "再把公告出处给我，不用再访问。"
		requestShot  = "把刚才那页截给我。"
		shotReply    = "已重新打开并附上公开页面截图。"
		again        = "上次那个页面现在还能截吗？"
		blockedReply = "页面已不再直接可读，未另截一张。"
		gatePrompt   = "再试一下刚才的公告截图。"
		gateReply    = "需要访客验证，未保存截图。"
		password     = "workspace continuity fixture"
	)
	front := httptest.NewUnstartedServer(nil)
	origin := "http://" + front.Listener.Addr().String()
	var hits, redirects, cssHits, imageHits, scriptHits, dataHits, blockedHits atomic.Int32
	var moved, challenge atomic.Bool
	var pngBytes bytes.Buffer
	picture := image.NewRGBA(image.Rect(0, 0, 140, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 140; x++ {
			picture.Set(x, y, color.RGBA{12, 170, 70, 255})
		}
	}
	if err := png.Encode(&pngBytes, picture); err != nil {
		t.Fatal(err)
	}
	site, roots := scopedHTTPSFixture(t, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			switch r.URL.RequestURI() {
			case "/fixture.css", "/fixture.png", "/asset-redirect.png", "/wrong-type.png", "/oversized.png", "/render.js?v=1", "/data.json?view=public":
				if r.Method != http.MethodGet || r.Host != host || r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" || r.Header.Get("Authorization") != "" {
					t.Error("render asset included browser data or was not a scoped GET")
				}
				w.Header().Set("Set-Cookie", "asset_cookie=not_forwarded; Secure; Path=/")
				switch r.URL.Path {
				case "/fixture.css":
					cssHits.Add(1)
					w.Header().Set("Content-Type", "text/css")
					fmt.Fprint(w, `body { margin: 0; background: #163657; color: white } img.hero { position:absolute; top:20px; left:940px }`)
				case "/fixture.png":
					imageHits.Add(1)
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(pngBytes.Bytes())
				case "/render.js":
					scriptHits.Add(1)
					w.Header().Set("Content-Type", "application/javascript")
					fmt.Fprint(w, `document.getElementById('hero').classList.add('hero'); document.querySelector = () => {throw Error('main world')};`)
				case "/data.json":
					dataHits.Add(1)
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprintf(w, `{"body":%q}`, evidence)
				case "/asset-redirect.png":
					http.Redirect(w, r, "/asset-redirect-target.png", http.StatusFound)
				case "/wrong-type.png":
					w.Header().Set("Content-Type", "text/html")
					fmt.Fprint(w, "not an image")
				case "/oversized.png":
					w.Header().Set("Content-Type", "image/png")
					w.Header().Set("Content-Length", "3145728")
				}
				return
			case "/redirected":
				redirects.Add(1)
			default:
				blockedHits.Add(1)
				t.Logf("unexpected render request %s %s", r.Method, r.URL.Path)
			}
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("anonymous document carried credentials")
		}
		if r.Method != http.MethodGet || r.Host != host || r.URL.RequestURI() != path {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		if moved.Load() {
			http.Redirect(w, r, "/redirected", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Set-Cookie", "document_cookie=not_forwarded; Secure; Path=/")
		if challenge.Load() {
			fmt.Fprint(w, "<!doctype html><title>访客验证</title><main><h1>本页不是原公告</h1></main>")
			return
		}
		fmt.Fprint(w, `<!doctype html><title>登记公告</title><link rel="icon" href="data:,"><link rel="stylesheet" href="/fixture.css"><main><h1>登记公告</h1><p id="dynamic"></p><img id="hero" src="/fixture.png"><img src="/never-query.png?q=1"><img src="/never.svg"><img src="/asset-redirect.png"><img src="/wrong-type.png"><img src="/oversized.png"><iframe src="/never-frame"></iframe></main><script>const body=document.getElementById('dynamic'); fetch('/data.json?view=public').then(r=>r.json()).then(j=>body.textContent=j.body); fetch('/never-post',{method:'POST',body:'never'}); window.open('/never-popup'); if (document.cookie.includes('document_cookie')) fetch('/never-cookie'); navigator.sendBeacon('/never-beacon','never');</script><script src="/render.js?v=1"></script>`)
	}))
	gateway := isolatedHTTPSGateway(t, host, site)
	type modelInput struct {
		Model              string
		Store              bool
		PreviousResponseID string `json:"previous_response_id"`
		Input              []struct{ Type, Role, Content, Output string }
	}
	serveModel := func(name, key string, handle func(http.ResponseWriter, modelInput)) *httptest.Server {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req modelInput
			if r.Method != http.MethodPost || r.URL.Path != "/responses" || r.Header.Get("Authorization") != "Bearer "+key ||
				json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != name || req.Store || req.PreviousResponseID != "" || len(req.Input) == 0 {
				t.Errorf("unexpected stateless request for %s", name)
				w.WriteHeader(400)
				return
			}
			handle(w, req)
		}))
		t.Cleanup(server.Close)
		return server
	}
	answer := func(w http.ResponseWriter, text string) {
		writeAssistantOutput(w, map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": text}}})
	}
	var originalCalls, replacementCalls atomic.Int32
	original := serveModel("original", "original-fixture-key", func(w http.ResponseWriter, req modelInput) {
		tool := func(id, name, args string) {
			writeAssistantOutput(w, map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": args})
		}
		input := req.Input[len(req.Input)-1]
		switch originalCalls.Add(1) {
		case 1:
			if input.Role == "user" && input.Content == first {
				answer(w, "我已经看过页面。") // Deliberately false: no tool was called.
				return
			}
		case 2:
			if input.Role == "user" && input.Content == first {
				tool("open", "open_public_page", fmt.Sprintf(`{"target":%q}`, page))
				return
			}
		case 3:
			if input.Type == "function_call_output" && strings.Contains(input.Output, page) && strings.Contains(input.Output, evidence) {
				tool("deliver", "deliver_public_result", fmt.Sprintf(`{"kind":"page","evidence":%q}`, evidence))
				return
			}
		case 4:
			if input.Type == "function_call_output" && strings.Contains(input.Output, page) {
				answer(w, reply)
				return
			}
		}
		t.Error("original model did not receive the submitted message, real Chromium observation, and accepted receipt in order")
		w.WriteHeader(400)
	})
	replacement := serveModel("replacement", "replacement-fixture-key", func(w http.ResponseWriter, req modelInput) {
		call := replacementCalls.Add(1)
		input := req.Input[len(req.Input)-1]
		tool := func(name string, args any) {
			raw, _ := json.Marshal(args)
			writeAssistantOutput(w, map[string]any{"type": "function_call", "call_id": fmt.Sprint(call), "name": name, "arguments": string(raw)})
		}
		if call > 2 {
			switch call {
			case 3, 7, 11:
				if input.Role == "user" && (call == 3 && input.Content == requestShot || call == 7 && input.Content == again || call == 11 && input.Content == gatePrompt) {
					tool("list_saved_public_pages", struct{}{})
					return
				}
			case 4, 8, 12:
				var saved struct{ Pages []store.BrowserPage }
				if json.Unmarshal([]byte(input.Output), &saved) == nil && len(saved.Pages) == 1 && saved.Pages[0].URL == page {
					tool("reopen_saved_public_page", map[string]string{"page_id": saved.Pages[0].ID})
					return
				}
			case 5:
				if strings.Contains(input.Output, page) && strings.Contains(input.Output, `"fresh_reopen":true`) {
					tool("capture_public_screenshot", struct{}{})
					return
				}
			case 6:
				if strings.Contains(input.Output, `"captured":true`) && strings.Contains(input.Output, page) {
					answer(w, shotReply)
					return
				}
			case 9:
				if strings.Contains(input.Output, "重定向") {
					tool("report_blocked", map[string]string{"reason": "unverified", "message": "原公开页面返回跳转。"})
					return
				}
			case 10:
				if input.Output == `{"blocked":true}` {
					answer(w, blockedReply)
					return
				}
			case 13:
				if strings.Contains(input.Output, "访客验证") && !strings.Contains(input.Output, "本页不是原公告") {
					tool("capture_public_screenshot", struct{}{})
					return
				}
			case 14:
				if strings.Contains(input.Output, `"error"`) {
					answer(w, gateReply)
					return
				}
			}
			t.Errorf("unexpected screenshot tool state at step %d: %s", call, input.Output)
			w.WriteHeader(400)
			return
		}
		wantPrompt, wantReply := next, evidence
		if call == 2 {
			wantPrompt, wantReply = last, page
		}
		var sawReceipt, sawFollowup, sawFollowupReply bool
		for i, item := range req.Input {
			if item.Type == "function_call" || item.Type == "function_call_output" {
				t.Error("old tool execution state was replayed into a new task")
			}
			if i >= 2 && item.Role == "assistant" && strings.HasPrefix(item.Content, "[BotHub 任务记录") &&
				strings.Contains(item.Content, page) && strings.Contains(item.Content, evidence) {
				u, a := req.Input[i-2], req.Input[i-1]
				sawReceipt = u.Role == "user" && u.Content == first && a.Role == "assistant" && a.Content == reply
			}
			sawFollowup = sawFollowup || item.Role == "user" && item.Content == next
			sawFollowupReply = sawFollowupReply || item.Role == "assistant" && item.Content == evidence
		}
		if input.Role != "user" || input.Content != wantPrompt || !sawReceipt ||
			(call == 2 && (!sawFollowup || !sawFollowupReply)) {
			t.Error("replacement model did not receive the same conversation's prior delivery and exact follow-up")
			w.WriteHeader(400)
			return
		}
		answer(w, wantReply)
	})

	dir := t.TempDir()
	var handler atomic.Pointer[http.Handler]
	var svc *tasks.Service
	var session *http.Cookie
	var auth struct{ CSRF string }
	var gateways atomic.Int32
	start := func() func() {
		t.Helper()
		db, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		app, opt, err := httpapi.NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
		if err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		br := browser.NewWithConfig(ctx, exe, "", time.Second, browser.ManagerConfig{
			WebGateway: func(name string) (string, func(), error) {
				gateways.Add(1)
				if name != host {
					return "", nil, errors.New("outside isolated test host")
				}
				return gateway, func() {}, nil
			},
			Allocator:  []chromedp.ExecAllocatorOption{testChromiumCertificate(site)},
			AssetRoots: roots,
		})
		service := tasks.New(ctx, db, br, opt)
		svc = service
		h := httpapi.NewApplication(db, service, origin, "", app)
		handler.Store(&h)
		closeApp := sync.OnceFunc(func() {
			service.Close()
			br.Close()
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
		t.Cleanup(closeApp)
		return closeApp
	}
	call := func(method, route string, input any, status int, output any) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequestWithContext(ctx, method, origin+"/api"+route, bytes.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", auth.CSRF)
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		(*handler.Load()).ServeHTTP(w, r)
		if w.Code != status || (output != nil && json.Unmarshal(w.Body.Bytes(), output) != nil) {
			t.Fatalf("%s %s: HTTP %d (want %d): %s", method, route, w.Code, status, w.Body)
		}
		return w
	}
	closeApp := start()
	front.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*handler.Load()).ServeHTTP(w, r) })
	front.Start()
	defer front.Close()
	setup := call("POST", "/setup", map[string]string{"password": password, "confirm_password": password}, 201, &auth)
	session = setup.Result().Cookies()[0]
	setModel := func(revision int, endpoint, model, key string) {
		t.Helper()
		call("PUT", "/settings", appsettings.Settings{Revision: revision, Model: &appsettings.Model{Endpoint: endpoint + "/responses", Name: model, Key: key}}, 200, nil)
	}
	setModel(0, original.URL, "original", "original-fixture-key")
	const bot = "/bots/b1"
	submit := func(key, prompt, expected, state string, count int) store.Conversation {
		t.Helper()
		var job store.Task
		call("POST", bot+"/messages", map[string]string{"client_request_id": key, "text": prompt}, 202, &job)
		if job.Goal != prompt || job.Kind != store.KindChat || job.Site != "" {
			t.Fatal("request was changed before the model saw it", job)
		}
		for ctx.Err() == nil {
			var thread store.Conversation
			call("GET", bot+"/conversation", nil, 200, &thread)
			if len(thread.Turns) == count && thread.Turns[count-1].State != "queued" && thread.Turns[count-1].State != "running" {
				turn := thread.Turns[count-1]
				if turn.TaskID != job.ID || turn.State != state || turn.Prompt != prompt || turn.Reply != expected {
					t.Fatal("unexpected turn", turn)
				}
				return thread
			}
			select {
			case <-ctx.Done():
			case <-time.After(25 * time.Millisecond):
			}
		}
		t.Fatal("timed out waiting for the reply", ctx.Err())
		return store.Conversation{}
	}
	thread := submit("check", first, reply, "succeeded", 1)
	verified := thread.Turns[0]
	var work tasks.Workspace
	call("GET", bot+"/workspace", nil, 200, &work)
	before := hits.Load()
	if before == 0 || gateways.Load() != 1 || verified.Browse != page || verified.Evidence != evidence || work.SavedRevision == "" || len(work.Pages) != 1 || work.Pages[0].URL != page {
		t.Fatal("missing Chromium receipt or saved workspace", verified, work)
	}
	setModel(1, replacement.URL, "replacement", "replacement-fixture-key")
	if changed := submit("follow-up", next, evidence, "succeeded", 2); changed.ID != thread.ID || !reflect.DeepEqual(changed.Turns[0], verified) || changed.Turns[1].Browse != "" {
		t.Fatal("changing the model rewrote the conversation or created a new receipt", changed)
	}
	closeApp()
	closeApp = start() // Reopen SQLite, settings, workers, browser manager and API.
	defer closeApp()
	if restarted := submit("after-restart", last, page, "succeeded", 3); restarted.ID != thread.ID || !reflect.DeepEqual(restarted.Turns[0], verified) || restarted.Turns[2].Browse != "" {
		t.Fatal("restarting rewrote the conversation or created a new receipt", restarted)
	}
	var restored tasks.Workspace
	call("GET", bot+"/workspace", nil, 200, &restored)
	if restored.Task != nil || restored.SavedRevision != work.SavedRevision || restored.Selected != work.Selected || len(restored.Pages) != 1 || restored.Pages[0] != work.Pages[0] ||
		hits.Load() != before || gateways.Load() != 1 || originalCalls.Load() != 4 || replacementCalls.Load() != 2 || svc.Usage().BrowserSessions != 0 {
		t.Fatalf("follow-ups altered or reopened the saved workspace: %+v; site requests %d → %d, browser gateways %d, model calls %d/%d, usage %+v",
			restored, before, hits.Load(), gateways.Load(), originalCalls.Load(), replacementCalls.Load(), svc.Usage())
	}
	t.Log("same conversation and verified receipt after switching Responses endpoints and reopening SQLite; no follow-up navigation or browser session")
	shot := submit("shot", requestShot, shotReply, "succeeded", 4).Turns[3]
	if shot.Browse != "" || shot.Screenshot == nil || shot.Screenshot.URL != page || !shot.Screenshot.Reopened || shot.Screenshot.Width != browser.PublicWidth || shot.Screenshot.Height != browser.PublicHeight || hits.Load() != before+1 {
		t.Fatal("screenshot was not attached as a fresh capture, or was misreported as a browse receipt", shot, hits.Load())
	}
	shotPath := bot + "/tasks/" + shot.TaskID + "/screenshot"
	jpegResponse := call("GET", shotPath+"?download=1", nil, 200, nil)
	image, err := jpeg.Decode(bytes.NewReader(jpegResponse.Body.Bytes()))
	if err != nil || image.Bounds().Dx() != browser.PublicWidth || image.Bounds().Dy() != browser.PublicHeight || jpegResponse.Header().Get("Content-Type") != "image/jpeg" ||
		!strings.HasPrefix(jpegResponse.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal("invalid image download", err, jpegResponse.Header())
	}
	near := func(x, y int, r, g, b uint8) bool {
		c := color.RGBAModel.Convert(image.At(x, y)).(color.RGBA)
		diff := func(a, b uint8) bool { d := int(a) - int(b); return d >= -12 && d <= 12 }
		return diff(c.R, r) && diff(c.G, g) && diff(c.B, b)
	}
	if cssHits.Load() != 2 || imageHits.Load() != 2 || scriptHits.Load() != 2 || dataHits.Load() != 2 || blockedHits.Load() != 0 || !near(1160, 40, 22, 54, 87) || !near(1000, 60, 12, 170, 70) {
		if path := os.Getenv("BOTHUB_VISUAL_E2E_JPEG"); path != "" {
			_ = os.WriteFile(path, jpegResponse.Body.Bytes(), 0600)
		}
		t.Fatal("JPEG did not show the actual desktop CSS/JS or unapproved requests escaped", cssHits.Load(), imageHits.Load(), scriptHits.Load(), dataHits.Load(), blockedHits.Load(), image.At(1160, 40), image.At(1000, 60))
	}
	call("GET", "/bots/b2/tasks/"+shot.TaskID+"/screenshot", nil, 404, nil)
	savedSession := session
	session = nil
	call("GET", shotPath, nil, 401, nil)
	session = savedSession
	closeApp()
	stopLastApp := start()
	defer stopLastApp()
	if reopened := call("GET", shotPath, nil, 200, nil); !bytes.Equal(reopened.Body.Bytes(), jpegResponse.Body.Bytes()) {
		t.Fatal("screenshot bytes changed on restart")
	}
	moved.Store(true)
	failed := submit("moved", again, blockedReply, "failed", 5).Turns[4]
	if failed.Screenshot != nil || redirects.Load() != 0 || hits.Load() != before+2 {
		t.Fatal("reopen followed a redirect or produced a screenshot", failed, hits.Load(), redirects.Load())
	}
	moved.Store(false)
	challenge.Store(true)
	gate := submit("gated", gatePrompt, gateReply, "failed", 6).Turns[5]
	if gate.Screenshot != nil || gate.Browse != "" || hits.Load() != before+3 {
		t.Fatal("verification page was captured or treated as a verified source", gate)
	}
	call("GET", bot+"/tasks/"+gate.TaskID+"/screenshot", nil, 404, nil)
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closePanel()
	if err := chromedp.Run(panel, emulation.SetDeviceMetricsOverride(390, 844, 1, true), chromedp.Navigate(origin),
		chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, password), chromedp.Click(`.login form button`),
		chromedp.WaitVisible(`.chat-log .screenshot-attachment`),
		chromedp.Poll(fmt.Sprintf(`(() => { const f = document.querySelector('.chat-log .screenshot-attachment'); const image = f?.querySelector('img'); return image?.naturalWidth === %d && image.naturalHeight === %d && image.getBoundingClientRect().width > image.getBoundingClientRect().height && f.textContent.includes('不是之前的画面') && f.querySelector('.screenshot-preview')?.target === '_blank' && f.querySelector('a[download]')?.href.endsWith('?download=1') && document.documentElement.scrollWidth <= 390 })()`, browser.PublicWidth, browser.PublicHeight), nil)); err != nil {
		t.Fatal("mobile-width chat did not show the saved capture and download link", err)
	}
	t.Log("anonymous JS and JSON hydrated the evidence and image; requests carried no cookies/referrers and blocked POST, popups, beacon and asset redirects; attachment survived restart")
}
