package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/provider"
	"botora/internal/sites"
	"github.com/chromedp/chromedp"
	"github.com/cloudwego/eino/components/tool"
)

func TestWorkspaceSandboxSwitchClearsClosedSession(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		wasDisabled bool
	}{
		{name: "open_browser_workspace", input: `{"target":"https://example.org/","no_sandbox":true}`},
		{name: "search_public_web", input: `{"query":"Botora","index":"bing","no_sandbox":false}`, wasDisabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestAssistant(t)
			// A missing profile directory stops the relaunch before Chromium starts.
			profiles, err := browser.NewDirectWorkspaceProfiles(t.Context(), t.TempDir(), "", "unused", new(browser.Manager))
			if err != nil {
				t.Fatal(err)
			}
			defer profiles.Close()
			a.r.opt.WorkspaceProfiles = profiles
			finished := 0
			session := &browser.ProfileSession{NoSandbox: tc.wasDisabled, Finish: func() error { finished++; return nil }}
			a.workspaceSession, a.r.workspaceSession, a.r.workspaceWeb = session, session, true
			a.s.incBrowser()

			for _, base := range a.tools(a.r.gen) {
				info, err := base.Info(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if info.Name != tc.name {
					continue
				}
				invoke := base.(tool.InvokableTool).InvokableRun
				if tc.name == "open_browser_workspace" {
					out, err := invoke(t.Context(), `{"target":"file:///unavailable","no_sandbox":true}`)
					if err != nil || !strings.Contains(out, "HTTP 或 HTTPS") || finished != 0 {
						t.Fatalf("invalid address disturbed the live session: %s, %v, closes=%d", out, err, finished)
					}
				}
				out, err := invoke(t.Context(), tc.input)
				if err != nil || !strings.Contains(out, "浏览器资料的上层") || finished != 1 {
					t.Fatalf("sandbox switch did not attempt a new launch: %s, %v, closes=%d", out, err, finished)
				}
				if a.workspaceSession != nil || a.r.workspaceSession != nil || a.r.workspaceWeb || a.s.browserActive.Load() != 0 {
					t.Fatal("failed browser relaunch retained the old session or a browser slot")
				}
				return
			}
			t.Fatal("browser tool missing")
		})
	}
}

func TestWorkspaceNavigationFailureReachesBotAsFacts(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	a := newTestAssistant(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer site.Close()
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/bots/b1", 0700); err != nil {
		t.Fatal(err)
	}
	manager := browser.New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	a.s.browser = manager
	a.r.opt.WorkspaceProfiles = profiles
	for _, base := range a.tools(a.r.gen) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if info.Name != "open_browser_workspace" {
			continue
		}
		args, _ := json.Marshal(map[string]string{"target": site.URL + "/?private=not-for-bot"})
		out, err := base.(tool.InvokableTool).InvokableRun(t.Context(), string(args))
		var facts struct {
			Error      string `json:"error"`
			Code       string `json:"code"`
			HTTPStatus int    `json:"http_status"`
		}
		if err != nil || json.Unmarshal([]byte(out), &facts) != nil || facts.Error == "" || facts.Code != "net::ERR_HTTP_RESPONSE_CODE_FAILURE" || facts.HTTPStatus != 403 {
			t.Fatalf("missing actual network facts: %s %v", out, err)
		}
		if strings.Contains(out, "private") || strings.Contains(out, site.URL) || a.r.t.Notice != "" || a.r.t.State != "running" || a.s.browserActive.Load() != 0 {
			t.Fatalf("error leaked a URL, published a preset notice, paused, or retained a slot: %s", out)
		}
		return
	}
	t.Fatal("browser tool missing")
}

func TestSharedWorkspaceTakeoverAndReturn(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct=%t", direct), func(t *testing.T) {
			testSharedWorkspaceTakeoverAndReturn(t, direct)
		})
	}
}

func testSharedWorkspaceTakeoverAndReturn(t *testing.T, direct bool) {
	a := newTestAssistant(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/popup" {
			fmt.Fprint(w, `<title>Popup</title><p>Popup page</p><button onclick="document.querySelector('p').textContent='Changed by human'">Change</button><button onclick="window.open('/human-popup?secret=hidden','_blank')">Human popup</button>`)
			return
		}
		if r.URL.Path == "/human-popup" {
			fmt.Fprint(w, `<title>Human popup</title><p>Human opened this page</p><button onclick="document.querySelector('p').textContent='Changed by human'">Change</button>`)
			return
		}
		fmt.Fprint(w, `<title>Fixture</title><main><p>Original page</p><button onclick="document.querySelector('p').textContent='Changed by human';document.querySelector('#move').style.marginLeft='100px'">Change</button><button id="move">Moving</button><button id="dialog" onclick="alert('fixture dialog')">Alert</button><button id="popup" onclick="window.open('/popup','_blank')">Popup</button><input type="password"></main>`)
	}))
	defer site.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "example.org:443" {
			http.Error(w, "denied", 403)
			return
		}
		remote, err := net.DialTimeout("tcp", site.Listener.Addr().String(), time.Second)
		if err != nil {
			return
		}
		defer remote.Close()
		local, wire, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer local.Close()
		_, _ = wire.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		if wire.Flush() != nil {
			return
		}
		done := make(chan struct{})
		go func() { _, _ = io.Copy(remote, wire.Reader); _ = remote.Close(); close(done) }()
		_, _ = io.Copy(local, remote)
		_ = local.Close()
		<-done
	}))
	defer proxy.Close()
	allocator := []chromedp.ExecAllocatorOption{chromedp.Flag("ignore-certificate-errors", true)}
	if direct {
		// Route the normal workspace launch through the test's TLS fixture.
		allocator = append(allocator, chromedp.Flag("proxy-server", proxy.URL))
	}
	manager := browser.NewWithConfig(ctx, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "", time.Second, browser.ManagerConfig{Allocator: allocator})
	defer manager.Close()
	// The Bot directory is owned by the test store, not a host browser profile.
	dir := t.TempDir()
	if err := os.MkdirAll(dir+`/bots/b1`, 0700); err != nil {
		t.Fatal(err)
	}
	newProfiles := browser.NewWorkspaceProfiles
	if direct {
		newProfiles = browser.NewDirectWorkspaceProfiles
	}
	profiles, err := newProfiles(ctx, dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), proxy.URL, manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	a.s.browser = manager
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.ctx, a.r.cancel, a.r.wake = ctx, cancel, make(chan struct{}, 1)
	a.r.opt = &Options{WorkspaceProfiles: profiles, Grace: time.Minute}
	siteTarget, _ := sites.PublicWeb("https://example.org/")
	a.allowed[siteTarget.URL] = siteTarget
	defer a.close()
	if _, err := a.openWorkspace(ctx, browserWorkspaceOpenInput{Target: "https://example.org/"}); err != nil {
		t.Fatal(err)
	}
	vision := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []struct {
				Content []struct {
					Type     string `json:"type"`
					ImageURL string `json:"image_url"`
				} `json:"content"`
			} `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Input) != 1 || len(body.Input[0].Content) != 2 || !strings.HasPrefix(body.Input[0].Content[1].ImageURL, "data:image/jpeg;base64,") {
			t.Error("vision image missing", err)
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"fixture view"}]}]}`)
	}))
	defer vision.Close()
	model, err := provider.NewResponses(provider.Config{Endpoint: vision.URL + "/v1/responses", Protocol: "responses", Model: "test", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	a.r.opt.ProductionModel = model
	seen, err := a.seeWorkspace(ctx, map[string]string{"question": "描述页面"})
	if err != nil || seen.(map[string]any)["untrusted_visual_observation"] != "fixture view" {
		t.Fatalf("vision tool failed: %v %v", seen, err)
	}
	result, err := a.evaluateWorkspace(ctx, map[string]string{"expression": "document.title"})
	if err != nil || result.(map[string]any)["untrusted_result"] != "Fixture" {
		t.Fatalf("page evaluation failed: %v %v", result, err)
	}
	if _, err := a.pointerWorkspace(ctx, map[string]string{"action": "move", "x": "10", "y": "10", "end_x": "0", "end_y": "0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.screenshotWorkspace(ctx, nil); err != nil || a.screenshot == nil || !a.screenshot.Workspace || len(a.screenshot.JPEG) == 0 {
		t.Fatalf("workspace screenshot failed: %+v %v", a.screenshot, err)
	}
	a.screenshot = nil
	if _, err := a.openWorkspace(ctx, browserWorkspaceOpenInput{Target: "https://example.org/login?next=account"}); err != nil {
		t.Fatalf("login URL with query was rejected: %v", err)
	}
	if _, err := a.screenshotWorkspace(ctx, nil); err != nil || a.screenshot.URL != "https://example.org/login" {
		t.Fatalf("login page screenshot failed or retained query: %+v %v", a.screenshot, err)
	}
	a.screenshot = nil
	stale := a.workspaceView.Elements[1]
	staleArgs := map[string]string{"x": fmt.Sprint(stale.X), "y": fmt.Sprint(stale.Y), "observation_id": a.workspaceObservation}
	firstControl := a.workspaceView.Elements[0]
	if err := a.workspaceSession.ClickWorkspace(ctx, firstControl.X, firstControl.Y); err != nil {
		t.Fatal(err)
	}
	if _, err := a.clickWorkspace(ctx, staleArgs); err == nil {
		t.Fatal("stale moved element was clicked")
	}
	if _, err := a.inspectWorkspace(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.clickWorkspace(ctx, staleArgs); err == nil {
		t.Fatal("expired observation token was accepted")
	}
	if _, err := a.clickWorkspace(ctx, map[string]string{"x": "1", "y": "1", "observation_id": a.workspaceObservation}); err == nil {
		t.Fatal("unobserved coordinates were accepted")
	}
	if _, err := a.historyWorkspace(ctx, map[string]string{"action": "reload"}); err != nil {
		t.Fatal(err)
	}
	for _, e := range a.workspaceView.Elements {
		if e.Label == "Alert" {
			result, err := a.clickWorkspace(ctx, map[string]string{"x": fmt.Sprint(e.X), "y": fmt.Sprint(e.Y), "observation_id": a.workspaceObservation})
			if err != nil {
				t.Fatal(result, err)
			}
			if _, err := a.dialogWorkspace(ctx, map[string]string{"action": "accept", "text": ""}); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if _, err := a.inspectWorkspace(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var popupButton browser.WorkspaceElement
	for _, e := range a.workspaceView.Elements {
		if e.Label == "Popup" {
			popupButton = e
		}
	}
	if popupButton.ID == "" {
		t.Fatal("popup button missing")
	}
	if _, err := a.clickWorkspace(ctx, map[string]string{"x": fmt.Sprint(popupButton.X), "y": fmt.Sprint(popupButton.Y), "observation_id": a.workspaceObservation}); err != nil {
		t.Fatal(err)
	}
	var popupID string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		result, err := a.listWorkspaceTabs(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tab := range result.(map[string]any)["tabs"].([]browser.WorkspaceTab) {
			if strings.HasSuffix(tab.URL, "/popup") {
				popupID = tab.ID
			}
		}
		if popupID != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if popupID == "" {
		t.Fatal("popup not found")
	}
	if _, err := a.selectWorkspaceTab(ctx, map[string]string{"id": popupID}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.workspaceView.Text, "Popup page") {
		t.Fatal("did not switch to popup", a.workspaceView)
	}
	if _, err := a.closeWorkspaceTab(ctx, map[string]string{"id": popupID}); err != nil {
		t.Fatal("bot close selected tab:", err)
	}
	if !strings.Contains(a.workspaceView.Text, "Original page") {
		t.Fatal("bot fallback was not observed", a.workspaceView)
	}
	for _, e := range a.workspaceView.Elements {
		if e.Label == "Popup" {
			popupButton = e
		}
	}
	if _, err := a.clickWorkspace(ctx, map[string]string{"x": fmt.Sprint(popupButton.X), "y": fmt.Sprint(popupButton.Y), "observation_id": a.workspaceObservation}); err != nil {
		t.Fatal(err)
	}
	popupID = ""
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		result, err := a.listWorkspaceTabs(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tab := range result.(map[string]any)["tabs"].([]browser.WorkspaceTab) {
			if strings.HasSuffix(tab.URL, "/popup") {
				popupID = tab.ID
			}
		}
		if popupID != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if popupID == "" {
		t.Fatal("second popup missing")
	}
	if _, err := a.selectWorkspaceTab(ctx, map[string]string{"id": popupID}); err != nil {
		t.Fatal(err)
	}
	var oldTool tool.InvokableTool
	for _, base := range a.tools(a.r.gen) {
		info, err := base.Info(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if info.Name == "click_browser_workspace" {
			oldTool = base.(tool.InvokableTool)
		}
	}
	if oldTool == nil {
		t.Fatal("workspace click tool missing")
	}
	if _, err := a.requestWorkspaceTakeover(ctx, map[string]string{"reason": "confirmation", "message": "我已打开当前页面，请确认这一步后交还。"}); err != nil {
		t.Fatal(err)
	}
	task, token, err := a.s.TakeoverBot("b1", a.r.t.ID, a.r.t.Version, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oldTool.InvokableRun(ctx, `{"x":"1","y":"1"}`); err != errFenced {
		t.Fatalf("old bot generation was not fenced: %v", err)
	}
	control, err := a.s.ConnectBot(ctx, "b1", task.ID, "owner", token)
	if err != nil {
		t.Fatal(err)
	}
	if control.page != a.workspaceSession.Page || !control.InteractiveWeb() {
		t.Fatal("takeover did not attach to the same interactive page")
	}
	var parentID string
	for _, tab := range a.r.pages {
		if tab.ID != popupID {
			parentID = tab.ID
		}
	}
	if parentID == "" {
		t.Fatal("parent tab missing during takeover")
	}
	if err := a.s.SelectControlPage(control, 1, parentID); err != nil {
		t.Fatal("human switch to parent:", err)
	}
	if control.page != a.workspaceSession.Page || a.r.focus != parentID {
		t.Fatal("human switch did not update selected page")
	}
	if err := a.s.SelectControlPage(control, 2, popupID); err != nil {
		t.Fatal("human switch back to popup:", err)
	}
	if control.page != a.workspaceSession.Page || a.r.focus != popupID {
		t.Fatal("human switch did not return to popup")
	}
	view, err := control.page.ObserveWorkspace(ctx)
	if err != nil || len(view.Elements) == 0 {
		t.Fatal(view, err)
	}
	var popupControl browser.WorkspaceElement
	for _, e := range view.Elements {
		if e.Label == "Human popup" {
			popupControl = e
		}
	}
	if popupControl.ID == "" {
		t.Fatal("human popup button missing")
	}
	var frame *browser.Frame
	select {
	case frame = <-control.Frames():
	case <-time.After(5 * time.Second):
		t.Fatal("no control frame")
	}
	if err := a.s.Input(control, browser.Input{Seq: 3, Kind: "tap", Target: frame.Target, Navigation: frame.Navigation, FrameID: frame.ID, Viewport: frame.Viewport, X: popupControl.X, Y: popupControl.Y}); err != nil {
		t.Fatal("human input:", err)
	}
	var humanID string
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pages, err := a.s.RefreshControlTabs(control)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pages {
			if strings.HasSuffix(p.URL, "/human-popup") {
				humanID = p.ID
			}
			if strings.Contains(p.URL, "secret") {
				t.Fatal("popup URL leaked query", p.URL)
			}
		}
		if humanID != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if humanID == "" {
		t.Fatal("human popup not discovered")
	}
	if control.PageID() != popupID {
		t.Fatal("discovery changed the active capture")
	}
	if err := a.s.SelectControlPage(control, 4, humanID); err != nil {
		t.Fatal("switch human popup:", err)
	}
	view, err = control.page.ObserveWorkspace(ctx)
	if err != nil || !strings.Contains(view.Text, "Human opened this page") {
		t.Fatal("wrong popup", view, err)
	}
	if _, err := oldTool.InvokableRun(ctx, `{"x":"1","y":"1"}`); err != errFenced {
		t.Fatalf("bot not fenced during human popup: %v", err)
	}
	if err := a.s.CloseControlPage(control, 5, humanID); err != nil {
		t.Fatal("close selected popup:", err)
	}
	if control.PageID() == humanID || control.page != a.workspaceSession.Page {
		t.Fatal("closing selected tab did not switch capture")
	}
	view, err = control.page.ObserveWorkspace(ctx)
	if err != nil || len(view.Elements) == 0 {
		t.Fatal("fallback unavailable", view, err)
	}
	var change browser.WorkspaceElement
	for _, e := range view.Elements {
		if e.Label == "Change" {
			change = e
		}
	}
	if change.ID == "" {
		t.Fatal("fallback change button missing")
	}
	if err := control.page.ClickWorkspace(ctx, change.X, change.Y); err != nil {
		t.Fatal(err)
	}
	returned, err := a.s.ReleaseBot("b1", task.ID, task.Version, "owner")
	if err != nil || returned.State != "running" {
		t.Fatal(returned, err)
	}
	if a.r.workspaceHandbacks != 1 {
		t.Fatalf("successful handback count = %d", a.r.workspaceHandbacks)
	}
	view, err = a.workspaceSession.ObserveWorkspace(ctx)
	if err != nil || !strings.Contains(view.Text, "Changed by human") {
		t.Fatal("agent did not receive the same page", view, err)
	}
	if _, err := a.clickWorkspace(ctx, staleArgs); err == nil {
		t.Fatal("observation from before handover remained usable")
	}
	// End the task without closing its page; idle takeover must attach to
	// exactly that page, and release must return it for the next task.
	a.s.ctx = ctx
	a.s.opt.Store(a.r.opt)
	a.s.idleBrowsers = make(map[string]*browser.ProfileSession)
	a.s.lease = nil
	delete(a.s.active, a.r.t.ID)
	page := a.workspaceSession.Page
	a.close()
	a.workspaceSession = nil
	if err := a.s.db.AddSession("idle-owner", "csrf", time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	workspace, err := a.s.Workspace("b1", "idle-owner")
	if err != nil || workspace.SavedRevision != liveWorkspaceRevision || !workspace.Takeover {
		t.Fatal(workspace, err)
	}
	token, err = a.s.TakeoverSavedWorkspace(ctx, "b1", liveWorkspaceRevision, "idle-owner")
	if err != nil {
		t.Fatal(err)
	}
	control, err = a.s.ConnectSavedWorkspace(ctx, "b1", liveWorkspaceRevision, "idle-owner", token)
	if err != nil || control.page != page {
		t.Fatal("idle takeover changed browser page", err)
	}
	if err := a.s.ReleaseSavedWorkspace(ctx, "b1", liveWorkspaceRevision, "idle-owner"); err != nil {
		t.Fatal(err)
	}
	if a.s.idleBrowsers["b1"] == nil || a.s.idleBrowsers["b1"].Page != page {
		t.Fatal("release lost live page")
	}
	if _, err := page.ObserveWorkspace(ctx); err != nil {
		t.Fatalf("page unusable after handback: %v", err)
	}
	_ = a.s.idleBrowsers["b1"].Finish()
	a.s.decBrowser()
	a.s.takeIdleWorkspaceLocked("b1")
}

func TestOpenWorkspaceReusesRetainedIdleBrowser(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<title>Page %s</title><p>%s</p>`, r.URL.Path, r.URL.Path)
	}))
	defer site.Close()

	a1 := newTestAssistant(t)
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/bots/b1", 0700); err != nil {
		t.Fatal(err)
	}
	manager := browser.New(ctx, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()

	a1.s.ctx, a1.s.browser = ctx, manager
	a1.s.active = map[string]*run{a1.r.t.ID: a1.r}
	a1.r.ctx, a1.r.cancel = context.WithCancel(ctx)
	a1.r.opt = &Options{WorkspaceProfiles: profiles, WorkspaceIdleTTL: time.Minute, WorkspaceIdleMax: 1}
	a1.s.opt.Store(a1.r.opt)
	if _, err := a1.openWorkspace(ctx, browserWorkspaceOpenInput{Target: site.URL + "/first", NoSandbox: new(true)}); err != nil {
		t.Fatal(err)
	}
	if !a1.workspaceSession.NoSandbox {
		t.Fatal("browser did not start in the requested mode")
	}
	firstPage := a1.workspaceSession.Page
	a1.close()
	delete(a1.s.active, a1.r.t.ID)

	// New assistant turn on the same bot calling openWorkspace directly must reuse firstPage.
	a2 := &assistantRun{
		s: a1.s,
		r: &run{t: a1.r.t, ctx: ctx, gen: 1, opt: a1.r.opt},
	}
	a2.s.active[a2.r.t.ID] = a2.r
	defer func() {
		a2.close()
		delete(a2.s.active, a2.r.t.ID)
		if idle := a2.s.takeIdleWorkspaceLocked("b1"); idle != nil {
			_ = idle.Finish()
			a2.s.decBrowser()
		}
	}()
	if _, err := a2.openWorkspace(ctx, browserWorkspaceOpenInput{Target: site.URL + "/second"}); err != nil {
		t.Fatal(err)
	}
	if a2.workspaceSession == nil || a2.workspaceSession.Page != firstPage || !a2.workspaceSession.NoSandbox || a2.s.Usage().BrowserSessions != 1 {
		t.Fatalf("expected retained page reuse with 1 browser session, got session=%v usage=%+v", a2.workspaceSession, a2.s.Usage())
	}
	if !strings.Contains(a2.workspaceView.Text, "/second") {
		t.Fatalf("reused browser did not navigate: %+v", a2.workspaceView)
	}
}
