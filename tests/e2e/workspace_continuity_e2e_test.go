package e2e_test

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

	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestWorkspaceDeliveryContinuesAcrossModelSwitchAndRestart(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 to verify workspace continuity with Chromium and local fixtures")
	}
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	const (
		host     = "example.org"
		path     = "/workspace-delivery"
		page     = "https://" + host + path
		first    = "请打开并核对这页公告，附原链接、正文摘录和截图：" + page
		evidence = "周三上午十点开始接受新的登记。"
		reply    = "公告已核对，原链接和摘录见交付。"
		next     = "不用重新打开，刚才交付里的那句话怎么写？"
		last     = "再把公告出处给我，不用再访问。"
		password = "Workspace-Continuity1!"
	)
	front := httptest.NewUnstartedServer(nil)
	origin := "http://" + front.Listener.Addr().String()
	var hits, cssHits, imageHits, scriptHits, dataHits, blockedHits atomic.Int32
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
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Set-Cookie", "document_cookie=not_forwarded; Secure; Path=/")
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
				tool("capture", "capture_public_screenshot", `{}`)
				return
			}
		case 5:
			if input.Type == "function_call_output" && strings.Contains(input.Output, `"captured":true`) {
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
		wantPrompt, wantReply := next, evidence
		if call == 2 {
			wantPrompt, wantReply = last, page
		}
		var sawReceipt, sawFollowup, sawFollowupReply bool
		for i, item := range req.Input {
			if item.Type == "function_call" || item.Type == "function_call_output" {
				t.Error("old tool execution state was replayed into a new task")
			}
			if i >= 2 && item.Role == "assistant" && strings.HasPrefix(item.Content, "[Botora 任务记录") &&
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
		db, err := teststore.OpenWithBot(dir)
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
	setModel := func(revision int, endpoint, modelID, key string) {
		t.Helper()
		initial := responseProviderSettings(endpoint+"/responses", modelID, key)
		initial.Revision = revision
		call("PUT", "/settings", initial, 200, nil)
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
	shot := verified.Screenshot
	before := hits.Load()
	if before == 0 || gateways.Load() != 1 || verified.Browse != page || verified.Evidence != evidence ||
		shot == nil || shot.URL != page || shot.Reopened || shot.Width != browser.PublicWidth || shot.Height != browser.PublicHeight {
		t.Fatal("missing Chromium receipt or current-page screenshot", verified)
	}
	shotPath := bot + "/tasks/" + verified.TaskID + "/screenshot"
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
	if cssHits.Load() != 1 || imageHits.Load() != 1 || scriptHits.Load() != 1 || dataHits.Load() != 1 || blockedHits.Load() != 0 || !near(1160, 40, 22, 54, 87) || !near(1000, 60, 12, 170, 70) {
		if path := os.Getenv("BOTORA_VISUAL_E2E_JPEG"); path != "" {
			_ = os.WriteFile(path, jpegResponse.Body.Bytes(), 0600)
		}
		t.Fatal("JPEG did not show the actual desktop CSS/JS or unapproved requests escaped", cssHits.Load(), imageHits.Load(), scriptHits.Load(), dataHits.Load(), blockedHits.Load(), image.At(1160, 40), image.At(1000, 60))
	}
	call("GET", "/bots/b2/tasks/"+verified.TaskID+"/screenshot", nil, 404, nil)
	savedSession := session
	session = nil
	call("GET", shotPath, nil, 401, nil)
	session = savedSession
	setModel(1, replacement.URL, "replacement", "replacement-fixture-key")
	if changed := submit("follow-up", next, evidence, "succeeded", 2); changed.ID != thread.ID || !reflect.DeepEqual(changed.Turns[0], verified) || changed.Turns[1].Browse != "" {
		t.Fatal("changing the model rewrote the conversation or created a new receipt", changed)
	}
	closeApp()
	closeApp = start()
	defer closeApp()
	if restarted := submit("after-restart", last, page, "succeeded", 3); restarted.ID != thread.ID || !reflect.DeepEqual(restarted.Turns[0], verified) || restarted.Turns[2].Browse != "" {
		t.Fatal("restarting rewrote the conversation or created a new receipt", restarted)
	}
	var workspace tasks.Workspace
	call("GET", bot+"/workspace", nil, 200, &workspace)
	if workspace.Task != nil || workspace.SavedRevision != "" || len(workspace.Pages) != 0 || hits.Load() != before ||
		gateways.Load() != 1 || originalCalls.Load() != 5 || replacementCalls.Load() != 2 || svc.Usage().BrowserSessions != 0 {
		t.Fatalf("unexpected workspace or follow-up navigation: %+v; site requests %d → %d, gateways %d, model calls %d/%d, usage %+v",
			workspace, before, hits.Load(), gateways.Load(), originalCalls.Load(), replacementCalls.Load(), svc.Usage())
	}
	if reopened := call("GET", shotPath, nil, 200, nil); !bytes.Equal(reopened.Body.Bytes(), jpegResponse.Body.Bytes()) {
		t.Fatal("screenshot bytes changed on restart")
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closePanel()
	if err := chromedp.Do(panel, setDeviceMetrics(390, 844, true), chromedp.Navigate(origin),
		chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, password), chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`.bot-sidebar .bot-row`), chromedp.Click(`.bot-sidebar .bot-row`),
		chromedp.WaitVisible(`.chat-log .screenshot-attachment`),
		pollJS(fmt.Sprintf(`(() => { const f = document.querySelector('.chat-log .screenshot-attachment'); const image = f?.querySelector('img'); return image?.naturalWidth === %d && image.naturalHeight === %d && image.getBoundingClientRect().width > image.getBoundingClientRect().height && f.querySelector('.screenshot-preview')?.target === '_blank' && f.querySelector('a[download]')?.href.endsWith('?download=1') && document.documentElement.scrollWidth <= 390 })()`, browser.PublicWidth, browser.PublicHeight))); err != nil {
		t.Fatal("mobile-width chat did not show the captured page and download link", err)
	}
	t.Log("anonymous JS and JSON hydrated the evidence and image; requests carried no cookies/referrers and blocked POST, popups, beacon and asset redirects; attachment survived restart")
}
