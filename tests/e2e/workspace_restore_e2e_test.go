package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/httpapi"
	"bothub/internal/provider"
	"bothub/internal/store"
	"bothub/internal/tasks"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

func TestWorkspaceRestoreAfterServiceRestart(t *testing.T) {
	if os.Getenv("BOTHUB_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	var visits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visits.Add(1)
		fmt.Fprint(w, `<title>fixture</title><p>restore fixture</p>`)
	}))
	defer site.Close()
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var name, args string
		switch calls.Add(1) {
		case 1:
			name, args = "open_browser_workspace", fmt.Sprintf(`{"target":%q}`, site.URL+"/")
		case 2:
			name, args = "evaluate_browser_workspace", `{"expression":"localStorage.setItem('persisted','yes'); window.open('/?token=secret','_blank')"}`
		case 3:
			name, args = "list_browser_tabs", `{}`
		default:
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}]}`)
			return
		}
		fmt.Fprintf(w, `{"status":"completed","output":[{"type":"function_call","call_id":%q,"name":%q,"arguments":%q}]}`, fmt.Sprint(calls.Load()), name, args)
	}))
	defer upstream.Close()
	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Protocol: "responses", Model: "test", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	start := func() (*browser.Manager, *browser.Profiles, *tasks.Service) {
		manager := browser.New(ctx, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", time.Minute)
		profiles, e := browser.NewDirectWorkspaceProfiles(ctx, dir, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", manager)
		if e != nil {
			t.Fatal(e)
		}
		return manager, profiles, tasks.New(ctx, db, manager, tasks.Options{ProductionModel: m, WorkspaceProfiles: profiles, Grace: time.Minute})
	}
	manager, profiles, svc := start()
	job, err := db.SubmitMessage("b1", "restore-e2e", "open "+site.URL, true, "")
	if err != nil {
		t.Fatal(err)
	}
	for {
		task, e := db.Task(job.ID)
		if e != nil {
			t.Fatal(e)
		}
		if task.State == "succeeded" {
			break
		}
		if task.State == "failed" {
			t.Fatal(task)
		}
		select {
		case <-ctx.Done():
			t.Fatal("timeout")
		case <-time.After(50 * time.Millisecond):
		}
	}
	svc.Close()
	profiles.Close()
	manager.Close()
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	manager, profiles, svc = start()
	defer manager.Close()
	defer profiles.Close()
	defer svc.Close()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	server.Config.Handler = httpapi.NewApplication(db, svc, origin, "", nil)
	server.Start()
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 60 * time.Second}
	var session struct{ CSRF string }
	call := func(method, path string, body any, out any, want int) {
		t.Helper()
		data, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, origin+"/api"+path, bytes.NewReader(data))
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", session.CSRF)
		res, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, raw)
		}
		if out != nil {
			if e = json.Unmarshal(raw, out); e != nil {
				t.Fatal(e)
			}
		}
	}
	call("POST", "/setup", map[string]string{"password": "fixture-password", "confirm_password": "fixture-password"}, &session, 201)
	var work tasks.Workspace
	call("GET", "/bots/b1/workspace", nil, &work, 200)
	if work.Restore == nil || len(work.Restore.Origins) != 1 || work.Restore.Origins[0] != site.URL+"/" {
		t.Fatalf("candidates: %+v", work.Restore)
	}
	before := visits.Load()
	unauth, err := http.Post(origin+"/api/bots/b1/workspace/restore", "application/json", strings.NewReader(`{"revision":"`+work.Restore.Revision+`","confirm":true}`))
	if err != nil {
		t.Fatal(err)
	}
	unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated restore: %d", unauth.StatusCode)
	}
	call("POST", "/bots/b1/workspace/restore", map[string]any{"revision": work.Restore.Revision, "confirm": false}, nil, 400)
	if visits.Load() != before {
		t.Fatal("restore without confirmation made request")
	}
	call("POST", "/bots/b1/workspace/restore", map[string]any{"revision": strings.Repeat("0", 48), "confirm": true}, nil, 409)
	// Drive the actual Vue application in a separate Chrome session, including
	// the native confirmation dialog rather than stubbing window.confirm.
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)], chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()
	var accept atomic.Bool
	dialogs := make(chan string, 2)
	dialogErrors := make(chan error, 2)
	_ = chromedp.Listen(panel, func(event any) {
		if dialog, ok := event.(*page.EventJavascriptDialogOpening); ok {
			dialogs <- dialog.Message
			go func() { dialogErrors <- chromedp.Do(panel, handleJSDialog(accept.Load())) }()
		}
	})
	run := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if e := chromedp.Do(panel, actions...); e != nil {
			t.Fatal(e)
		}
	}
	run(chromedp.Navigate(origin), chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, "fixture-password"), chromedp.Click(`.login form button`), chromedp.WaitVisible(`.header-inspector`), chromedp.Click(`.header-inspector`), chromedp.WaitVisible(`.bot-screen`), chromedp.WaitVisible(chromedp.Search(`//button[contains(.,'重新打开这些标签')]`)))
	panelText, err := chromedp.Run(panel, chromedp.Text(`.bot-screen`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(panelText, site.URL+"/") || !strings.Contains(panelText, "表单、历史和实时状态不会恢复") {
		t.Fatalf("restore candidates not clear in UI: %s", panelText)
	}
	if visits.Load() != before {
		t.Fatal("UI accessed site before confirmation")
	}
	clickRestore := func() {
		t.Helper()
		run(chromedp.Click(chromedp.Search(`//button[contains(.,'重新打开这些标签')]`)))
		select {
		case message := <-dialogs:
			if !strings.Contains(message, "重新访问") {
				t.Fatalf("unexpected confirmation: %s", message)
			}
		case <-ctx.Done():
			t.Fatal("confirmation not displayed")
		}
		select {
		case e := <-dialogErrors:
			if e != nil {
				t.Fatal(e)
			}
		case <-ctx.Done():
			t.Fatal("dialog did not close")
		}
	}
	clickRestore()
	if visits.Load() != before {
		t.Fatal("cancelled confirmation accessed the site")
	}
	accept.Store(true)
	clickRestore()
	run(chromedp.WaitVisible(chromedp.Search(`//button[contains(.,'接管浏览器')]`)), chromedp.Click(chromedp.Search(`//button[contains(.,'接管浏览器')]`)), chromedp.WaitVisible(`canvas[aria-label="当前接管画面"]`), pollJS(`document.querySelector('.view-head')?.textContent.includes('由你控制')`))
	modelCallsBeforeScreenshot := calls.Load()
	downloads := t.TempDir()
	run(allowDownloads(downloads))
	accept.Store(false)
	run(chromedp.Click(chromedp.Search(`//div[contains(@class,'view-head')]//button[contains(.,'更多')]`)),
		chromedp.WaitVisible(`.save-frame`),
		chromedp.Click(`.save-frame`))
	select {
	case message := <-dialogs:
		if !strings.Contains(message, "可能包含登录") {
			t.Fatal("missing screenshot privacy warning", message)
		}
	case <-ctx.Done():
		t.Fatal("screenshot confirmation missing")
	}
	if err := <-dialogErrors; err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(downloads); err != nil || len(files) != 0 {
		t.Fatalf("cancelled screenshot downloaded: %v %v", files, err)
	}
	accept.Store(true)
	run(chromedp.Click(`.save-frame`))
	select {
	case <-dialogs:
	case <-ctx.Done():
		t.Fatal("screenshot confirmation missing")
	}
	if err := <-dialogErrors; err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(downloads, "bothub-browser-screen.jpg")
	var image []byte
	for {
		image, err = os.ReadFile(path)
		if err == nil {
			if _, e := jpeg.DecodeConfig(bytes.NewReader(image)); e == nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("screenshot not downloaded")
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Logf("manual screenshot downloaded as JPEG (%d bytes); cancellation saved nothing", len(image))
	thread, err := db.Conversation("b1", 0)
	if err != nil || calls.Load() != modelCallsBeforeScreenshot || len(thread.Turns) != 1 || thread.Turns[0].Screenshot != nil {
		t.Fatalf("manual download invoked model or changed conversation: calls=%d turns=%+v err=%v", calls.Load(), thread.Turns, err)
	}
	t.Logf("confirmation cancelled without requests; accepted restore and received control canvas, visits=%d", visits.Load()-before)
	work = tasks.Workspace{}
	call("GET", "/bots/b1/workspace", nil, &work, 200)
	// The API client is a different authenticated session from the browser;
	// it must not be allowed to release the browser's control lease.
	if work.SavedState != "manual" || work.Release || work.Restore != nil || visits.Load() <= before {
		t.Fatalf("restore not live: %+v visits=%d", work, visits.Load())
	}
	run(chromedp.WaitVisible(`.browser-toolbar input[aria-label="浏览器地址"]`), pollJS(`document.querySelector('input[aria-label="浏览器地址"]')?.value.startsWith('http://127.0.0.1:')`), chromedp.Click(chromedp.Search(`//footer[contains(@class,'handback')]//button[contains(.,'交还 Bot')]`)), chromedp.WaitVisible(chromedp.Search(`//button[contains(.,'接管浏览器')]`)))
	work = tasks.Workspace{}
	call("GET", "/bots/b1/workspace", nil, &work, 200)
	if !work.Takeover || work.SavedState != "saved" {
		t.Fatalf("handback failed: %+v", work)
	}
	t.Log("restored browser was returned and remains available for takeover")
}
