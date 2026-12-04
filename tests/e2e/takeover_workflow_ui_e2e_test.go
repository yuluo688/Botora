package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

// Scripted model and loopback site; UI and both Chromium instances are real.
func TestTakeoverWorkflowThroughUI(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium and built UI")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<title>Takeover fixture</title><style>body{margin:0}button{position:absolute;left:20px;top:20px;width:200px;height:100px}</style><button onclick="document.querySelector('main').textContent='human confirmed marker 739'">Confirm</button><main>waiting for human</main>`)
	}))
	defer site.Close()
	var calls atomic.Int32
	observed := make(chan bool, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		tool := func(id, name, args string) {
			fmt.Fprintf(w, `{"status":"completed","output":[{"type":"function_call","call_id":%q,"name":%q,"arguments":%q}]}`, id, name, args)
		}
		switch calls.Add(1) {
		case 1:
			tool("open", "open_browser_workspace", fmt.Sprintf(`{"target":%q}`, site.URL))
		case 2:
			tool("help", "request_browser_takeover", `{"reason":"confirmation","message":"我已打开本地测试页，请你点击 Confirm，然后把浏览器交还给我。"}`)
		default:
			if !bytes.Contains(raw, []byte(`"call_id":"inspect"`)) {
				tool("inspect", "inspect_browser_workspace", `{}`)
				return
			}
			if !bytes.Contains(raw, []byte(`"call_id":"capture"`)) {
				ok := bytes.Contains(raw, []byte("human confirmed marker 739"))
				observed <- ok
				if !ok {
					t.Error("model did not observe human action")
					w.WriteHeader(400)
					return
				}
				tool("capture", "capture_browser_workspace", `{}`)
				return
			}
			if !bytes.Contains(raw, []byte(`\"captured\":true`)) {
				t.Error("screenshot tool did not report success")
				w.WriteHeader(400)
				return
			}
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已看到人工确认并附上截图。"}]}]}`)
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
	body, _ := json.Marshal(map[string]string{"password": "Fixture-Password1!", "confirm_password": "Fixture-Password1!"})
	req, _ := http.NewRequestWithContext(ctx, "POST", origin+"/api/setup", bytes.NewReader(body))
	req.Header.Set("Origin", origin)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatal("setup", res.StatusCode)
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()
	downloads := t.TempDir()
	goal := "打开 " + site.URL + "，请我接管并确认，然后交付截图。"
	run := func(stage string, actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(panel, actions...); err != nil {
			thread, _ := db.Conversation("b1", 0)
			t.Fatalf("%s: %v (model calls %d, turns %+v)", stage, err, calls.Load(), thread.Turns)
		}
	}
	run("sign in",
		chromedp.EmulateViewport(1280, 900), allowDownloads(downloads), chromedp.Navigate(origin),
		chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, "Fixture-Password1!"),
		chromedp.Click(`.login form button[type="submit"]`), chromedp.WaitVisible(`#chat-message`))
	run("request handoff",
		chromedp.SendKeys(`#chat-message`, goal),
		chromedp.WaitVisible(`.send-button:not([disabled])`), chromedp.Click(`.send-button`),
		pollJS(`document.querySelector('.takeover-card button')?.getClientRects().length > 0`, chromedp.WithPollingTimeout(12*time.Second)))
	run("connect control",
		chromedp.Click(`.takeover-card button`),
		pollJS(`document.querySelector('.viewer canvas') && document.querySelector('.view-head')?.textContent.includes('由你控制')`, chromedp.WithPollingTimeout(12*time.Second)))
	thread, err := db.Conversation("b1", 0)
	if err != nil || len(thread.Turns) != 1 || thread.Turns[0].State != "manual" {
		t.Fatal("not manual", thread, err)
	}
	taskID := thread.Turns[0].TaskID
	before := calls.Load()
	if err := chromedp.Do(panel,
		pollJS(`document.querySelector('.workspace').classList.contains('viewer-wide') && document.querySelector('.browser-toolbar') && document.querySelector('.workspace-tabs') && document.querySelector('.browser-layout-toggle')?.getAttribute('aria-pressed') === 'true'`),
		chromedp.Click(`.browser-layout-toggle`),
		pollJS(`!document.querySelector('.workspace').classList.contains('viewer-wide') && document.querySelector('#chat-message')?.getClientRects().length > 0 && document.querySelector('.browser-layout-toggle')?.getAttribute('aria-pressed') === 'false'`),
	); err != nil {
		t.Fatal("return to chat without handback", err)
	}
	current, err := db.Task(taskID)
	if err != nil || current.State != "manual" {
		t.Fatalf("return to chat released control: %+v %v", current, err)
	}
	if err := chromedp.Do(panel, chromedp.Click(`.browser-layout-toggle`), pollJS(`document.querySelector('.workspace').classList.contains('viewer-wide') && document.querySelector('.view-head')?.textContent.includes('由你控制')`)); err != nil {
		t.Fatal("reopen browser", err)
	}
	time.Sleep(250 * time.Millisecond)
	if calls.Load() != before {
		t.Fatal("model continued during takeover")
	}
	if err := chromedp.Do(panel, clickCanvas("canvas", browser.PublicWidth, browser.PublicHeight, 100, 60), chromedp.Sleep(400*time.Millisecond), chromedp.Click(`.handback .accent`)); err != nil {
		t.Fatal("manual action", err)
	}
	select {
	case ok := <-observed:
		if !ok {
			t.Fatal("human action not visible after handback")
		}
	case <-ctx.Done():
		t.Fatal("no resumed observation")
	}
	if err := chromedp.Do(panel, pollJS(`document.querySelector('.chat-bubble.reply')?.textContent.includes('已看到人工确认') && document.querySelector('.screenshot-attachment img')?.naturalWidth > 0`), chromedp.Click(chromedp.Search(`//figure[contains(@class,'screenshot-attachment')]//a[contains(.,'下载截图')]`))); err != nil {
		t.Fatal("delivery UI", err)
	}
	image, err := db.ScreenshotJPEG("b1", taskID)
	if err != nil {
		t.Fatal(err)
	}
	for {
		data, e := os.ReadFile(filepath.Join(downloads, "botora-public-page.jpg"))
		if e == nil && bytes.Equal(data, image) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("download mismatch %v", e)
		case <-time.After(50 * time.Millisecond):
		}
	}
	thread, err = db.Conversation("b1", 0)
	if err != nil || len(thread.Turns) != 1 || thread.Turns[0].State != "succeeded" || !strings.Contains(thread.Turns[0].Reply, "已看到人工确认") {
		t.Fatal("task not delivered", thread, err)
	}
	t.Logf("full browser opened, returned to chat without handback, reopened same control, clicked fixture and handed back; scripted model delivered screenshot; downloaded %d exact bytes", len(image))
}
