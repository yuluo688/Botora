package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/httpapi"
	"bothub/internal/store"
	"bothub/internal/tasks"
	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

func TestWorkspaceFilesThroughUI(t *testing.T) {
	if os.Getenv("BOTHUB_E2E") != "1" {
		t.Skip("requires Chromium and built frontend")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	addTestBots(t, db)
	for _, bot := range []string{"b1", "b2"} {
		if err := os.MkdirAll(filepath.Join(dir, "bots", bot, "workspace", "docs"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const content = "first bot fixture\n"
	if err = os.WriteFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.txt"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "bots", "b2", "workspace", "docs", "private.txt"), []byte("other bot"), 0600); err != nil {
		t.Fatal(err)
	}
	manager := browser.New(ctx, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", time.Minute)
	defer manager.Close()
	svc := tasks.New(ctx, db, manager, tasks.Options{Grace: time.Minute})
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
		body, _ := json.Marshal(input)
		req, _ := http.NewRequestWithContext(ctx, method, origin+"/api"+path, bytes.NewReader(body))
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
		if output != nil {
			if e = json.Unmarshal(raw, output); e != nil {
				t.Fatal(e)
			}
		}
	}
	call("POST", "/setup", map[string]string{"password": "fixture-password", "confirm_password": "fixture-password"}, &session, 201)
	call("POST", "/bots/b1/files/directories", map[string]string{"parent": "../b2/workspace/docs", "name": "escaped"}, nil, 400)
	call("POST", "/bots/b1/files/directories", map[string]string{"parent": "docs", "name": "../escaped"}, nil, 400)
	call("POST", "/bots/b1/files/directories", map[string]string{"parent": "docs", "name": "report.txt"}, nil, 409)
	call("POST", "/bots/b99/files/directories", map[string]string{"parent": "", "name": "new"}, nil, 404)
	call("GET", "/bots/b1/files/text?path="+url.QueryEscape("../b2/workspace/docs/private.txt"), nil, nil, 404)
	call("GET", "/bots/b2/files/text?path="+url.QueryEscape("docs/report.txt"), nil, nil, 404)
	call("POST", "/bots/b1/files/text-copy", map[string]string{"path": "../b2/workspace/docs/private.txt", "version": "x", "name": "stolen.txt", "content": "x"}, nil, 400)
	for _, tc := range []struct {
		client       *http.Client
		csrf, source string
		status       int
	}{{http.DefaultClient, "", origin, 401}, {client, "", origin, 403}, {client, session.CSRF, "https://other.invalid", 403}} {
		req, e := http.NewRequestWithContext(ctx, "POST", origin+"/api/bots/b1/files/text-copy", strings.NewReader(`{"path":"docs/report.txt","version":"x","name":"refused.txt","content":"x"}`))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Origin", tc.source)
		req.Header.Set("X-CSRF-Token", tc.csrf)
		res, e := tc.client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		if res.StatusCode != tc.status {
			t.Fatalf("edit auth: got %d want %d", res.StatusCode, tc.status)
		}
	}
	for _, tc := range []struct {
		client       *http.Client
		csrf, source string
		status       int
	}{{http.DefaultClient, "", origin, 401}, {client, "", origin, 403}, {client, session.CSRF, "https://other.invalid", 403}} {
		body := strings.NewReader(`{"parent":"docs","name":"refused"}`)
		req, e := http.NewRequestWithContext(ctx, "POST", origin+"/api/bots/b1/files/directories", body)
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Origin", tc.source)
		req.Header.Set("X-CSRF-Token", tc.csrf)
		res, e := tc.client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		if res.StatusCode != tc.status {
			t.Fatalf("create auth: got %d want %d", res.StatusCode, tc.status)
		}
	}
	upload := func(c *http.Client, path, csrf, source string, data []byte, want int) {
		t.Helper()
		req, e := http.NewRequestWithContext(ctx, "POST", origin+"/api/bots/b1/files?path="+url.QueryEscape(path), bytes.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Origin", source)
		req.Header.Set("X-CSRF-Token", csrf)
		req.Header.Set("Content-Type", "application/octet-stream")
		res, e := c.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("upload %q: got %d want %d: %s", path, res.StatusCode, want, b)
		}
	}
	upload(http.DefaultClient, "docs/anonymous.bin", "", origin, []byte("x"), 401)
	upload(client, "docs/no-csrf.bin", "", origin, []byte("x"), 403)
	upload(client, "docs/wrong-origin.bin", session.CSRF, "https://other.invalid", []byte("x"), 403)
	upload(client, "../b2/workspace/docs/escape.bin", session.CSRF, origin, []byte("x"), 400)
	upload(client, "docs/large.bin", session.CSRF, origin, make([]byte, (8<<20)+1), 413)
	upload(client, "docs/report.txt", session.CSRF, origin, []byte("overwrite"), 409)
	call("GET", "/bots/b1/files/download?path="+url.QueryEscape("../b2/workspace/docs/private.txt"), nil, nil, 404)
	call("GET", "/bots/b1/files/download?path="+url.QueryEscape("docs/private.txt"), nil, nil, 404)
	res, err := http.Get(origin + "/api/bots/b1/files")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatal("unauthenticated list", res.StatusCode)
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)], chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()
	var acceptDialog atomic.Bool
	acceptDialog.Store(true)
	dialogs := make(chan *page.EventJavascriptDialogOpening, 10)
	dialogErrors := make(chan error, 10)
	chromedp.ListenTarget(panel, func(event any) {
		if dialog, ok := event.(*page.EventJavascriptDialogOpening); ok {
			dialogs <- dialog
			go func() { dialogErrors <- chromedp.Run(panel, page.HandleJavaScriptDialog(acceptDialog.Load())) }()
		}
	})
	downloads := t.TempDir()
	input := filepath.Join(t.TempDir(), "upload.bin")
	fixture := []byte{0, 1, 2, 128, 255, 10}
	if err := os.WriteFile(input, fixture, 0600); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(panel, chromedp.EmulateViewport(1440, 900), cdpbrowser.SetDownloadBehavior(cdpbrowser.SetDownloadBehaviorBehaviorAllow).WithDownloadPath(downloads), chromedp.Navigate(origin), chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, "fixture-password"), chromedp.Click(`.login form button`), chromedp.WaitVisible(`.header-inspector`), chromedp.Click(`.header-inspector`), chromedp.Click(`[data-tab="files"]`), chromedp.WaitVisible(`.workspace-files`), chromedp.Click(`//section[contains(@class,'workspace-files')]//button[contains(.,'docs/')]`, chromedp.BySearch), chromedp.WaitVisible(`.workspace-files a[download]`), chromedp.Poll(`document.querySelector('.workspace-files a[download]')?.textContent.includes('report.txt')`, nil), chromedp.Click(`.workspace-files a[download]`)); err != nil {
		t.Fatal(err)
	}
	for {
		data, e := os.ReadFile(filepath.Join(downloads, "report.txt"))
		if e == nil && string(data) == content {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("download mismatch %q %v", data, e)
		case <-time.After(50 * time.Millisecond):
		}
	}
	var text string
	if err := chromedp.Run(panel, chromedp.Text(`.workspace-files`, &text)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "private.txt") {
		t.Fatal("other Bot file visible")
	}
	// Drafts stay in memory, keyed by Bot, through remounts and tab changes.
	if err := chromedp.Run(panel, chromedp.Click(`//li[a[contains(.,'report.txt')]]/button[contains(.,'查看/编辑')]`, chromedp.BySearch), chromedp.WaitVisible(`#workspace-edit-text`), chromedp.SetValue(`#workspace-edit-text`, "unsaved draft"), chromedp.SendKeys(`#workspace-copy-name`, "draft.txt"), chromedp.Poll(`document.querySelector('.workspace-text-editor')?.textContent.includes('有未保存的编辑')`, nil)); err != nil {
		t.Fatal("prepare draft", err)
	}
	if err := chromedp.Run(panel, chromedp.Click(`//nav[contains(@class,'bot-list')]//button[.//strong[text()='Second']]`, chromedp.BySearch)); err != nil {
		t.Fatal("switch bot", err)
	}
	if err := chromedp.Run(panel, chromedp.Click(`[data-tab="files"]`), chromedp.WaitVisible(`.workspace-files`), chromedp.Evaluate(`if (document.querySelector('#workspace-edit-text')) throw new Error('draft leaked to other Bot')`, nil)); err != nil {
		t.Fatal("other bot", err)
	}
	if err := chromedp.Run(panel, chromedp.Click(`//nav[contains(@class,'bot-list')]//button[.//strong[text()='通用助手']]`, chromedp.BySearch), chromedp.Click(`[data-tab="files"]`), chromedp.WaitVisible(`#workspace-edit-text`), chromedp.Poll(`document.querySelector('#workspace-edit-text')?.value === 'unsaved draft' && document.querySelector('#workspace-copy-name')?.value === 'draft.txt' && document.querySelector('.workspace-files')?.textContent.includes('当前位置：docs')`, nil)); err != nil {
		t.Fatal(err)
	}
	acceptDialog.Store(false)
	if err := chromedp.Run(panel, chromedp.Click(`//form[contains(@class,'workspace-text-editor')]//button[contains(.,'关闭编辑')]`, chromedp.BySearch)); err != nil {
		t.Fatal(err)
	}
	if dialog := <-dialogs; dialog.Type != page.DialogTypeConfirm || !strings.Contains(dialog.Message, "丢弃草稿") {
		t.Fatalf("unexpected dialog: %+v", dialog)
	}
	if err := <-dialogErrors; err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(panel, chromedp.Poll(`document.querySelector('#workspace-edit-text')?.value === 'unsaved draft'`, nil)); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(panel, chromedp.Click(`[aria-label="退出登录"]`)); err != nil {
		t.Fatal(err)
	}
	if dialog := <-dialogs; dialog.Type != page.DialogTypeConfirm || !strings.Contains(dialog.Message, "退出登录") {
		t.Fatalf("unexpected logout dialog: %+v", dialog)
	}
	if err := <-dialogErrors; err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(panel, chromedp.Poll(`document.querySelector('#workspace-edit-text')?.value === 'unsaved draft'`, nil)); err != nil {
		t.Fatal(err)
	}
	// Cancel a real browser reload prompt; the editor must remain intact.
	if err := chromedp.Run(panel, chromedp.Evaluate(`setTimeout(() => location.reload(), 0)`, nil)); err != nil {
		t.Fatal(err)
	}
	select {
	case dialog := <-dialogs:
		if dialog.Type != page.DialogTypeBeforeunload {
			t.Fatalf("unexpected reload dialog: %+v", dialog)
		}
	case <-ctx.Done():
		t.Fatal("no beforeunload confirmation")
	}
	if err := <-dialogErrors; err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(panel, chromedp.Poll(`document.querySelector('#workspace-edit-text')?.value === 'unsaved draft'`, nil)); err != nil {
		t.Fatal(err)
	}
	acceptDialog.Store(true)
	if err := chromedp.Run(panel, chromedp.Click(`//form[contains(@class,'workspace-text-editor')]//button[contains(.,'关闭编辑')]`, chromedp.BySearch)); err != nil {
		t.Fatal(err)
	}
	if dialog := <-dialogs; dialog.Type != page.DialogTypeConfirm {
		t.Fatalf("unexpected dialog: %+v", dialog)
	}
	if err := <-dialogErrors; err != nil {
		t.Fatal(err)
	}
	// Delay the save response, switch away and edit again before it returns.
	if err := chromedp.Run(panel, chromedp.Click(`//li[a[contains(.,'report.txt')]]/button[contains(.,'查看/编辑')]`, chromedp.BySearch), chromedp.WaitVisible(`#workspace-edit-text`), chromedp.SetValue(`#workspace-edit-text`, "saved first version"), chromedp.SendKeys(`#workspace-copy-name`, "race.txt"), chromedp.Evaluate(`window.realFetch = window.fetch; window.fetch = async (...args) => { const response = await window.realFetch(...args); if (String(args[0]).includes('/files/text-copy')) await new Promise(resolve => { window.releaseSave = resolve }); return response }`, nil), chromedp.Click(`//form[contains(@class,'workspace-text-editor')]//button[@type='submit']`, chromedp.BySearch), chromedp.Poll(`typeof window.releaseSave === 'function'`, nil), chromedp.Click(`//nav[contains(@class,'bot-list')]//button[.//strong[text()='Second']]`, chromedp.BySearch), chromedp.Click(`//nav[contains(@class,'bot-list')]//button[.//strong[text()='通用助手']]`, chromedp.BySearch), chromedp.Click(`[data-tab="files"]`), chromedp.WaitVisible(`#workspace-edit-text`), chromedp.SetValue(`#workspace-edit-text`, "later unsaved version"), chromedp.Evaluate(`window.releaseSave(); window.fetch = window.realFetch`, nil), chromedp.Sleep(250*time.Millisecond), chromedp.Evaluate(`if (document.querySelector('#workspace-edit-text')?.value !== 'later unsaved version') throw Error('later draft was lost')`, nil)); err != nil {
		t.Fatal("save race", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "race.txt")); err != nil || string(data) != "saved first version" {
		t.Fatalf("race copy: %q %v", data, err)
	}
	if err := chromedp.Run(panel, chromedp.Click(`//form[contains(@class,'workspace-text-editor')]//button[contains(.,'关闭编辑')]`, chromedp.BySearch)); err != nil {
		t.Fatal(err)
	}
	if dialog := <-dialogs; dialog.Type != page.DialogTypeConfirm {
		t.Fatalf("unexpected dialog: %+v", dialog)
	}
	if err := <-dialogErrors; err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(panel, chromedp.Click(`//li[a[contains(.,'report.txt')]]/button[contains(.,'查看/编辑')]`, chromedp.BySearch), chromedp.WaitVisible(`#workspace-edit-text`), chromedp.SetValue(`#workspace-edit-text`, "edited in UI\n"), chromedp.SendKeys(`#workspace-copy-name`, "edited.txt"), chromedp.Click(`//form[contains(@class,'workspace-text-editor')]//button[@type='submit']`, chromedp.BySearch), chromedp.Poll(`document.querySelector('.workspace-files')?.textContent.includes('编辑副本已保存')`, nil)); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "edited.txt")); err != nil || string(data) != "edited in UI\n" {
		t.Fatalf("edited copy %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.txt")); err != nil || string(data) != content {
		t.Fatal("source overwritten", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", "b2", "workspace", "docs", "edited.txt")); !os.IsNotExist(err) {
		t.Fatal("copy in other Bot", err)
	}
	if err := chromedp.Run(panel, chromedp.Click(`//li[a[contains(.,'report.txt')]]/button[contains(.,'查看/编辑')]`, chromedp.BySearch), chromedp.WaitVisible(`#workspace-edit-text`)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.txt"), []byte("concurrent change"), 0600); err != nil {
		t.Fatal(err)
	}
	const unsaved = "中文草稿 📝\nsecond line\n"
	if err := chromedp.Run(panel, chromedp.SetValue(`#workspace-edit-text`, unsaved), chromedp.SendKeys(`#workspace-copy-name`, "stale.txt"), chromedp.Click(`//form[contains(@class,'workspace-text-editor')]//button[@type='submit']`, chromedp.BySearch), chromedp.Poll(`document.querySelector('.workspace-files [role="alert"]')?.textContent.includes('原文件已变化')`, nil), chromedp.Evaluate(`{const e=document.querySelector('#workspace-copy-name'); e.value=''; e.dispatchEvent(new Event('input', {bubbles:true}))}`, nil), chromedp.Click(`//form[contains(@class,'workspace-text-editor')]//button[contains(.,'下载草稿')]`, chromedp.BySearch), chromedp.Poll(`document.querySelector('.workspace-files')?.textContent.includes('已请求浏览器下载草稿')`, nil), chromedp.Evaluate(`if (document.querySelector('#workspace-edit-text')?.value !== '中文草稿 📝\nsecond line\n' || !document.querySelector('.workspace-text-editor')?.textContent.includes('有未保存的编辑')) throw Error('download cleared draft')`, nil)); err != nil {
		t.Fatal(err)
	}
	for {
		data, e := os.ReadFile(filepath.Join(downloads, "report-draft.txt"))
		if e == nil && string(data) == unsaved {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("draft download mismatch %q %v", data, e)
		case <-time.After(50 * time.Millisecond):
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.txt")); err != nil || string(data) != "concurrent change" {
		t.Fatal("draft download changed source", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report-draft.txt")); !os.IsNotExist(err) {
		t.Fatal("draft download wrote workspace", err)
	}
	if err := chromedp.Run(panel, chromedp.Click(`//form[contains(@class,'workspace-text-editor')]//button[contains(.,'关闭编辑')]`, chromedp.BySearch)); err != nil {
		t.Fatal(err)
	}
	if dialog := <-dialogs; dialog.Type != page.DialogTypeConfirm {
		t.Fatalf("unexpected dialog: %+v", dialog)
	}
	if err := <-dialogErrors; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", "b1", "workspace", "docs", "stale.txt")); !os.IsNotExist(err) {
		t.Fatal("stale copy created", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.txt"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Run(panel, chromedp.SendKeys(`#workspace-new-directory`, "reports"), chromedp.Click(`//form[.//input[@id='workspace-new-directory']]//button`, chromedp.BySearch), chromedp.Poll(`document.querySelector('.workspace-files')?.textContent.includes('已创建目录 reports')`, nil), chromedp.Poll(`Array.from(document.querySelectorAll('.workspace-files li button')).some(b => b.textContent.includes('reports/'))`, nil)); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "bots", "b1", "workspace", "docs", "reports")); err != nil || !info.IsDir() {
		t.Fatal("missing created directory", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", "b2", "workspace", "docs", "reports")); !os.IsNotExist(err) {
		t.Fatal("directory appeared in other Bot", err)
	}
	if err := chromedp.Run(panel, chromedp.SendKeys(`#workspace-new-directory`, "reports"), chromedp.Click(`//form[.//input[@id='workspace-new-directory']]//button`, chromedp.BySearch), chromedp.Poll(`document.querySelector('.workspace-files [role="alert"]')?.textContent.includes('不会覆盖')`, nil)); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.txt")); err != nil || string(data) != content {
		t.Fatal("existing file changed", err)
	}
	if err := chromedp.Run(panel, chromedp.SetUploadFiles(`#workspace-upload`, []string{input}), chromedp.Poll(`document.querySelector('.workspace-files')?.textContent.includes('上传完成')`, nil), chromedp.Poll(`Array.from(document.querySelectorAll('.workspace-files a[download]')).some(a => a.textContent.includes('upload.bin'))`, nil)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "upload.bin"))
	if err != nil || !bytes.Equal(data, fixture) {
		t.Fatalf("uploaded bytes %v: %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", "b2", "workspace", "docs", "upload.bin")); !os.IsNotExist(err) {
		t.Fatal("upload leaked to other bot", err)
	}
	if err := chromedp.Run(panel, chromedp.SetUploadFiles(`#workspace-upload`, []string{input}), chromedp.Poll(`document.querySelector('.workspace-files [role="alert"]')?.textContent.includes('不会覆盖')`, nil)); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "upload.bin"))
	if err != nil || !bytes.Equal(data, fixture) {
		t.Fatal("overwrite changed file", err)
	}
	t.Log("real UI downloaded exact UTF-8 draft after source conflict without workspace writes or clearing draft; navigation, stale save, directory and upload regressions passed")
}
