package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"github.com/chromedp/chromedp"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestBotWorkspaceSwitchesVerifiedPages(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 to verify multi-page takeover in Chromium")
	}
	ctx, stop := context.WithTimeout(t.Context(), 95*time.Second)
	defer stop()
	const host = "example.org"
	const home, china = "https://" + host + "/", "https://" + host + "/china/"
	const otherHost = "https://example.net/"
	site, roots := scopedHTTPSFixture(t, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><title>Fixture</title><link rel="icon" href="data:,"><main>示例网页 %s</main>`, r.URL.Path)
	}))
	gateway := isolatedHTTPSGateway(t, host, site)
	const password = "Workspace-Fixture1!"
	var rounds atomic.Int32
	parked := make(chan struct{})
	reobserved := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Input []json.RawMessage }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		tool := func(id, name, args string) {
			fmt.Fprintf(w, `{"status":"completed","output":[{"type":"function_call","call_id":%q,"name":%q,"arguments":%q}]}`, id, name, args)
		}
		switch rounds.Add(1) {
		case 1:
			tool("home", "open_public_page", `{"target":"`+home+`"}`)
		case 2:
			tool("china", "open_public_page", `{"target":"`+china+`"}`)
		case 3:
			tool("foreign", "open_public_page", `{"target":"`+otherHost+`"}`)
		case 4:
			if !strings.Contains(string(req.Input[len(req.Input)-1]), "同一主机") {
				t.Error("second host was not refused")
			}
			close(parked)
			<-r.Context().Done()
		case 5:
			tool("inspect", "inspect_public_page", `{}`)
		case 6:
			var out struct {
				Output string `json:"output"`
			}
			var observation struct {
				URL string `json:"observed_url"`
			}
			if json.Unmarshal(req.Input[len(req.Input)-1], &out) != nil || json.Unmarshal([]byte(out.Output), &observation) != nil {
				t.Error("missing real browser observation after handback")
			}
			reobserved <- observation.URL
			tool("receipt", "deliver_public_result", `{"kind":"page","evidence":""}`)
		case 7:
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已核对"}]}]}`)
		default:
			t.Error("unexpected model request")
			w.WriteHeader(400)
		}
	}))
	defer upstream.Close()
	m, err := provider.NewResponses(provider.Config{Protocol: "responses", Endpoint: upstream.URL + "/responses", Model: "workspace-test", APIKey: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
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
				return "", nil, fmt.Errorf("unexpected test host %q", name)
			}
			return gateway, func() {}, nil
		},
		ManualGateway: func() (string, func(), error) { return gateway, func() {}, nil },
		Allocator:     []chromedp.ExecAllocatorOption{testChromiumCertificate(site)},
		AssetRoots:    roots,
	})
	defer br.Close()
	svc := tasks.New(ctx, db, br, tasks.Options{ProductionModel: m, Grace: 4 * time.Second})
	defer svc.Close()
	serve := func(db *store.Store, svc *tasks.Service) (string, *http.Server) {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		origin := "http://" + l.Addr().String()
		srv := &http.Server{Handler: httpapi.NewApplication(db, svc, origin, "", nil)}
		t.Cleanup(func() { _ = srv.Close() })
		go srv.Serve(l)
		return origin, srv
	}
	origin, _ := serve(db, svc)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 60 * time.Second}
	var session struct{ CSRF string }
	call := func(method, path string, input, output any, want int) {
		t.Helper()
		var raw []byte
		if input != nil {
			raw, _ = json.Marshal(input)
		}
		req, err := http.NewRequestWithContext(ctx, method, origin+"/api"+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", session.CSRF)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var body json.RawMessage
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil || res.StatusCode != want {
			t.Fatalf("%s %s: HTTP %d, expected %d: %s (%v)", method, path, res.StatusCode, want, body, err)
		}
		if output != nil && json.Unmarshal(body, output) != nil {
			t.Fatal(string(body))
		}
	}
	const route = "/bots/b1/workspace"
	call("GET", route, nil, nil, 401)
	call("POST", "/setup", map[string]string{"password": password, "confirm_password": password}, &session, 201)
	var task store.Task
	call("POST", "/bots/b1/messages", map[string]string{"text": "比较 " + home + " 与 " + china + "，候选 " + otherHost, "client_request_id": "workspace"}, &task, 202)
	select {
	case <-parked:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var work, other tasks.Workspace
	call("GET", route, nil, &work, 200)
	call("GET", "/bots/b2/workspace", nil, &other, 200)
	if work.Task == nil || work.Task.ID != task.ID || !work.Takeover || len(work.Pages) != 2 || work.Pages[0].URL != home || work.Pages[1].URL != china || !work.Pages[0].ReadOnly || !work.Pages[1].ReadOnly || work.Selected != work.Pages[1].ID || len(other.Pages) != 0 {
		t.Fatal(work, other)
	}
	first, second := work.Pages[0].ID, work.Pages[1].ID
	parent := func(task store.Task) map[string]any {
		return map[string]any{"task_id": task.ID, "version": task.Version}
	}
	call("POST", "/bots/b2/workspace/takeover", parent(*work.Task), nil, 404)
	var claim struct {
		store.Task
		Token string
	}
	call("POST", route+"/takeover", parent(*work.Task), &claim, 200)
	if claim.State != "manual" || claim.Token == "" || svc.Usage().BrowserSessions != 1 {
		t.Fatal(claim.State, svc.Usage())
	}
	hello := map[string]string{"task_id": task.ID, "token": claim.Token}
	dial := func(bot string, client *http.Client) *websocket.Conn {
		t.Helper()
		url := "ws" + strings.TrimPrefix(origin, "http") + "/api/bots/" + bot + "/workspace/control"
		ws, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {origin}}})
		if err != nil {
			t.Fatal(err)
		}
		ws.SetReadLimit(1 << 20)
		if err := wsjson.Write(ctx, ws, hello); err != nil {
			ws.CloseNow()
			t.Fatal(err)
		}
		return ws
	}
	wrong := dial("b2", client)
	_, _, err = wrong.Read(ctx)
	wrong.CloseNow()
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatal("cross-Bot token accepted", err)
	}
	ws := dial("b1", client)
	defer ws.CloseNow()
	type packet struct {
		browser.Frame
		Ack    uint64
		PageID string `json:"selected_page"`
		Notice string
		Web    *browser.ManualState `json:"web"`
	}
	read := func(match func(packet) bool) packet {
		t.Helper()
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		for {
			var p packet
			if err := wsjson.Read(c, ws, &p); err != nil {
				t.Fatal(err)
			}
			if match(p) {
				return p
			}
		}
	}
	ack := func(seq uint64) packet {
		return read(func(p packet) bool { return p.Ack == seq && p.ID == 0 && p.Web == nil })
	}
	frame := func() browser.Frame { return read(func(p packet) bool { return p.ID > 0 }).Frame }
	if p := ack(0); p.PageID != second {
		t.Fatal(p.PageID)
	}
	secondCast := frame()
	switchTo := func(seq uint64, page string) packet {
		t.Helper()
		if err := wsjson.Write(ctx, ws, map[string]any{"seq": seq, "kind": "select_page", "page_id": page}); err != nil {
			t.Fatal(err)
		}
		return ack(seq)
	}
	if p := switchTo(1, "outside"); p.Notice == "" || p.PageID != second {
		t.Fatal("unlisted page selected", p.PageID, p.Notice)
	}
	if p := switchTo(2, first); p.Notice != "" || p.PageID != first {
		t.Fatal("first page did not select", p.PageID, p.Notice)
	}
	firstCast := frame()
	if firstCast.Target == secondCast.Target {
		t.Fatal("page selection did not change the captured Chromium target")
	}
	if p := switchTo(3, second); p.Notice != "" || p.PageID != second {
		t.Fatal("second page did not select", p.PageID, p.Notice)
	}
	secondAgain := frame()
	if secondAgain.Target != secondCast.Target || secondAgain.Viewport == secondCast.Viewport {
		t.Fatal("old frame from the previous cast was not fenced")
	}
	input := func(seq uint64, kind string, f browser.Frame) {
		t.Helper()
		if err := wsjson.Write(ctx, ws, browser.Input{Seq: seq, Kind: kind, Target: f.Target, Navigation: f.Navigation, FrameID: f.ID, Viewport: f.Viewport, X: 120, Y: 180, Delta: 90}); err != nil {
			t.Fatal(err)
		}
	}
	input(4, "scroll", secondCast)
	if p := ack(4); p.Notice == "" {
		t.Fatal("stale frame input was accepted")
	}
	input(5, "tap", secondAgain)
	if p := ack(5); p.Notice != "" {
		t.Fatal("fresh human frame did not accept a click")
	}
	if p := switchTo(6, first); p.Notice != "" || p.PageID != first {
		t.Fatal(p.PageID, p.Notice)
	}
	_ = frame()
	_ = ws.CloseNow()
	call("GET", route, nil, &work, 200)
	if work.Task == nil || work.Task.State != "manual" || work.Selected != first || rounds.Load() != 4 || !work.Release {
		t.Fatal("disconnect resumed the model", work, rounds.Load())
	}
	call("POST", "/bots/b2/workspace/release", parent(claim.Task), nil, 404)
	// Reconnect the same administrator session in the mobile workspace.
	panelURL, err := url.Parse(origin)
	if err != nil {
		t.Fatal(err)
	}
	cookies := jar.Cookies(panelURL)
	if len(cookies) != 1 {
		t.Fatal("missing administrator session")
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	alloc, closeAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer closeAlloc()
	panel, closePanel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closePanel()
	run := func(stage string, actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		step, cancel := context.WithTimeout(panel, 15*time.Second)
		defer cancel()
		if err := chromedp.Do(step, actions...); err != nil {
			current, _ := db.Task(task.ID)
			snapshot, stop := context.WithTimeout(panel, time.Second)
			defer stop()
			status, _ := chromedp.Run(snapshot, chromedp.Evaluate[string](`document.querySelector('.viewer-control-state')?.textContent.trim() || ''`))
			t.Fatalf("mobile workspace %s: %v (task %s: %s, control %s)", stage, err, current.State, current.Message, status)
		}
	}
	// Allocate Chromium with the persistent test context before using step deadlines.
	if err := chromedp.Do(panel, setDeviceMetrics(390, 844, true), setHTTPOnlyCookie(cookies[0].Name, cookies[0].Value, origin), chromedp.Navigate(origin)); err != nil {
		t.Fatal(err)
	}
	run("takeover", chromedp.WaitVisible(`.header-inspector`), chromedp.Click(`.header-inspector`),
		chromedp.WaitVisible(`.bot-screen .workspace-actions .accent:not([disabled])`),
		chromedp.Click(`.bot-screen .workspace-actions .accent`), chromedp.WaitVisible(`.viewer canvas`))
	run("tab selection", chromedp.Click(`.workspace-tabs > span:nth-child(2) > button:first-child`),
		pollJS(`document.querySelector('.workspace-tabs > span:nth-child(2) > button:first-child')?.getAttribute('aria-pressed') === 'true'`),
		chromedp.WaitVisible(`.viewer canvas`), chromedp.Click(`.workspace-tabs > span:first-child > button:first-child`),
		pollJS(`document.querySelector('.workspace-tabs > span:first-child > button:first-child')?.getAttribute('aria-pressed') === 'true'`))
	run("handback", chromedp.WaitVisible(`.viewer canvas`), chromedp.WaitVisible(`.handback .accent:not([disabled])`),
		chromedp.Click(`.handback .accent`), pollJS(`!document.querySelector('.workspace.in-control')`))
	select {
	case address := <-reobserved:
		if address != home {
			t.Fatal("model inspected the wrong page after handback", address)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for {
		updated, err := db.Task(task.ID)
		if err != nil || updated.State == "failed" || updated.State == "interrupted" {
			t.Fatal(updated, err)
		}
		if updated.State == "succeeded" {
			address, err := db.BrowseArtifact(task.ID)
			if err != nil || address != home {
				t.Fatal(address, err)
			}
			t.Logf("one Bot lease; two human tabs switched over WebSocket and in the 390 px UI; stale input rejected, live click accepted; model resumed on %s", address)
			break
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(50 * time.Millisecond)
	}
	work = tasks.Workspace{}
	call("GET", route, nil, &work, 200)
	if work.Task != nil || work.SavedRevision != "" || len(work.Pages) != 0 || work.Takeover {
		t.Fatal("finished public pages were still offered for takeover", work)
	}
	call("POST", route+"/clear", map[string]string{}, nil, 404)
}
