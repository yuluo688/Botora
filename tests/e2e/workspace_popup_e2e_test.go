package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestHumanPopupThroughWorkspaceWebsocket(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/popup" {
			fmt.Fprint(w, `<title>Human popup</title><p>human selected popup</p>`)
			return
		}
		fmt.Fprint(w, `<title>Parent</title><button style="position:absolute;left:20px;top:20px;width:200px;height:100px" onclick="window.open('/popup?secret=hidden','_blank')">Open popup</button>`)
	}))
	defer site.Close()
	var calls atomic.Int32
	observed := make(chan bool, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := new(bytes.Buffer)
		_, _ = body.ReadFrom(r.Body)
		tcall := func(id, name, args string) {
			fmt.Fprintf(w, `{"status":"completed","output":[{"type":"function_call","call_id":%q,"name":%q,"arguments":%q}]}`, id, name, args)
		}
		switch calls.Add(1) {
		case 1:
			tcall("open", "open_browser_workspace", `{"target":"`+site.URL+`"}`)
		case 2:
			tcall("help", "request_browser_takeover", `{"reason":"confirmation","message":"请在当前测试页完成确认后交还。"}`)
		default:
			if !strings.Contains(body.String(), `"call_id":"inspect"`) {
				tcall("inspect", "inspect_browser_workspace", `{}`)
				return
			}
			observed <- strings.Contains(body.String(), "human selected popup")
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`)
		}
	}))
	defer upstream.Close()
	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Protocol: "responses", Model: "test", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	manager := browser.New(ctx, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Minute)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	svc := tasks.New(ctx, db, manager, tasks.Options{ProductionModel: m, WorkspaceProfiles: profiles, Grace: time.Minute})
	defer svc.Close()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	server.Config.Handler = httpapi.NewApplication(db, svc, origin, "", nil)
	server.Start()
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	var session struct{ CSRF string }
	call := func(method, path string, input, output any, want int) {
		t.Helper()
		data, _ := json.Marshal(input)
		req, err := http.NewRequestWithContext(ctx, method, origin+"/api"+path, bytes.NewReader(data))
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
		var raw json.RawMessage
		if err := json.NewDecoder(res.Body).Decode(&raw); err != nil || res.StatusCode != want {
			t.Fatalf("%s %s: HTTP %d %s %v", method, path, res.StatusCode, raw, err)
		}
		if output != nil {
			if err := json.Unmarshal(raw, output); err != nil {
				t.Fatal(err)
			}
		}
	}
	call("POST", "/setup", map[string]string{"password": "Fixture-Password1!", "confirm_password": "Fixture-Password1!"}, &session, 201)
	var task store.Task
	call("POST", "/bots/b1/messages", map[string]string{"text": "打开 " + site.URL + " 并等待接管", "client_request_id": "popup-test"}, &task, 202)
	var work tasks.Workspace
	for {
		call("GET", "/bots/b1/workspace", nil, &work, 200)
		if work.Task != nil && work.Task.State == "waiting_user" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("task did not request takeover")
		case <-time.After(50 * time.Millisecond):
		}
	}
	var claim struct {
		store.Task
		Token string
	}
	call("POST", "/bots/b1/workspace/takeover", map[string]any{"task_id": task.ID, "version": work.Task.Version}, &claim, 200)
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(origin, "http")+"/api/bots/b1/workspace/control", &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {origin}}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(2 << 20)
	if err := wsjson.Write(ctx, ws, map[string]string{"task_id": task.ID, "token": claim.Token}); err != nil {
		t.Fatal(err)
	}
	type packet struct {
		browser.Frame
		Ack    uint64                `json:"ack"`
		PageID string                `json:"selected_page"`
		Notice string                `json:"notice"`
		Pages  []tasks.WorkspacePage `json:"workspace_pages"`
	}
	read := func(match func(packet) bool) packet {
		t.Helper()
		for {
			var p packet
			if err := wsjson.Read(ctx, ws, &p); err != nil {
				t.Fatal(err)
			}
			if match(p) {
				return p
			}
		}
	}
	first := read(func(p packet) bool { return p.PageID != "" })
	f := read(func(p packet) bool { return p.ID != 0 }).Frame
	if err := wsjson.Write(ctx, ws, browser.Input{Seq: 1, Kind: "tap", Target: f.Target, Navigation: f.Navigation, FrameID: f.ID, Viewport: f.Viewport, X: 80, Y: 60}); err != nil {
		t.Fatal(err)
	}
	if p := read(func(p packet) bool { return p.Ack == 1 }); p.Notice != "" {
		t.Fatal(p.Notice)
	}
	p := read(func(p packet) bool {
		for _, tab := range p.Pages {
			if strings.HasSuffix(tab.URL, "/popup") {
				return true
			}
		}
		return false
	})
	var popup string
	for _, tab := range p.Pages {
		if strings.HasSuffix(tab.URL, "/popup") {
			popup = tab.ID
		}
		if strings.Contains(tab.URL, "secret") {
			t.Fatal("secret leaked", tab.URL)
		}
	}
	if popup == "" || popup == first.PageID {
		t.Fatal("popup missing")
	}
	if err := wsjson.Write(ctx, ws, map[string]any{"seq": 2, "kind": "select_page", "page_id": "outside"}); err != nil {
		t.Fatal(err)
	}
	if p := read(func(p packet) bool { return p.Ack == 2 }); p.Notice == "" || p.PageID != first.PageID {
		t.Fatal("unknown page accepted", p)
	}
	if err := wsjson.Write(ctx, ws, map[string]any{"seq": 3, "kind": "select_page", "page_id": popup}); err != nil {
		t.Fatal(err)
	}
	if p := read(func(p packet) bool { return p.Ack == 3 }); p.Notice != "" || p.PageID != popup {
		t.Fatal("popup selection failed", p)
	}
	_ = read(func(p packet) bool { return p.ID != 0 })
	if err := wsjson.Write(ctx, ws, map[string]any{"seq": 4, "kind": "close_page", "page_id": popup}); err != nil {
		t.Fatal(err)
	}
	if p := read(func(p packet) bool { return p.Ack == 4 }); p.Notice != "" || p.PageID != first.PageID {
		t.Fatal("closing selected tab did not return to parent", p)
	}
	f = read(func(p packet) bool { return p.ID != 0 }).Frame
	if err := wsjson.Write(ctx, ws, browser.Input{Seq: 5, Kind: "tap", Target: f.Target, Navigation: f.Navigation, FrameID: f.ID, Viewport: f.Viewport, X: 80, Y: 60}); err != nil {
		t.Fatal(err)
	}
	if p := read(func(p packet) bool { return p.Ack == 5 }); p.Notice != "" {
		t.Fatal(p.Notice)
	}
	p = read(func(p packet) bool {
		for _, tab := range p.Pages {
			if strings.HasSuffix(tab.URL, "/popup") && tab.ID != popup {
				return true
			}
		}
		return false
	})
	for _, tab := range p.Pages {
		if strings.HasSuffix(tab.URL, "/popup") && tab.ID != popup {
			popup = tab.ID
			break
		}
	}
	if err := wsjson.Write(ctx, ws, map[string]any{"seq": 6, "kind": "select_page", "page_id": popup}); err != nil {
		t.Fatal(err)
	}
	if p := read(func(p packet) bool { return p.Ack == 6 }); p.Notice != "" || p.PageID != popup {
		t.Fatal(p)
	}
	_ = read(func(p packet) bool { return p.ID != 0 })
	// Closing the original tab must not tear down the profile or popup.
	if err := wsjson.Write(ctx, ws, map[string]any{"seq": 7, "kind": "close_page", "page_id": first.PageID}); err != nil {
		t.Fatal(err)
	}
	if p := read(func(p packet) bool { return p.Ack == 7 }); p.Notice != "" || p.PageID != popup {
		t.Fatal("closing parent failed", p)
	}
	if err := wsjson.Write(ctx, ws, map[string]any{"seq": 8, "kind": "close_page", "page_id": popup}); err != nil {
		t.Fatal(err)
	}
	if p := read(func(p packet) bool { return p.Ack == 8 }); p.Notice == "" || p.PageID != popup {
		t.Fatal("last tab was closed", p)
	}
	call("POST", "/bots/b1/workspace/release", map[string]any{"task_id": task.ID, "version": claim.Version}, nil, 200)
	select {
	case ok := <-observed:
		if !ok {
			t.Fatal("model did not receive selected popup after handback")
		}
	case <-ctx.Done():
		t.Fatal("model did not resume")
	}
}
