package e2e_test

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
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/limits"
	"botora/internal/store"
	"botora/internal/tasks"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

func TestWorkspaceFilesThroughUI(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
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
	manager := browser.New(ctx, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Minute)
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
	call("POST", "/setup", map[string]string{"password": "Fixture-Password1!", "confirm_password": "Fixture-Password1!"}, &session, 201)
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
	// A body makes the transport send the declared length before waiting for 100 Continue.
	oversizeBody := io.NopCloser(strings.NewReader("x"))
	oversizeReq, e := http.NewRequestWithContext(ctx, "POST", origin+"/api/bots/b1/files?path="+url.QueryEscape("docs/large.bin"), oversizeBody)
	if e != nil {
		t.Fatal(e)
	}
	oversizeReq.ContentLength = limits.Default().WorkspaceFileMaxBytes + 1
	oversizeReq.Header.Set("Origin", origin)
	oversizeReq.Header.Set("X-CSRF-Token", session.CSRF)
	oversizeReq.Header.Set("Content-Type", "application/octet-stream")
	oversizeReq.Header.Set("Expect", "100-continue")
	if oversizeRes, err := client.Do(oversizeReq); err != nil {
		t.Fatal(err)
	} else {
		oversizeRes.Body.Close()
		if oversizeRes.StatusCode != 413 {
			t.Fatalf("oversize upload: got %d want 413", oversizeRes.StatusCode)
		}
	}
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
	dialogs := make(chan *page.EventJavascriptDialogOpening, 10)
	dialogErrors := make(chan error, 10)
	_ = chromedp.Listen(panel, func(event any) {
		if dialog, ok := event.(*page.EventJavascriptDialogOpening); ok {
			dialogs <- dialog
			go func() { dialogErrors <- chromedp.Do(panel, handleJSDialog(false)) }()
		}
	})
	downloads := t.TempDir()
	input := filepath.Join(t.TempDir(), "upload.bin")
	fixture := []byte{0, 1, 2, 128, 255, 10}
	if err := os.WriteFile(input, fixture, 0600); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(panel, chromedp.EmulateViewport(1440, 900), allowDownloads(downloads), chromedp.Navigate(origin), chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, "Fixture-Password1!"), chromedp.Click(`.login form button[type="submit"]`), chromedp.WaitVisible(`.header-inspector`), evalVoid(`if (document.querySelector('.header-inspector')?.getAttribute('aria-expanded') !== 'true') document.querySelector('.header-inspector')?.click()`), chromedp.WaitVisible(`[data-tab="files"]`), chromedp.Click(`[data-tab="files"]`), chromedp.WaitVisible(`.workspace-files`), chromedp.Click(chromedp.Search(`//section[contains(@class,'workspace-files')]//button[normalize-space(.)='docs']`)), chromedp.WaitVisible(chromedp.Search(`//section[contains(@class,'workspace-files')]//button[normalize-space(.)='report.txt']`)), chromedp.Click(chromedp.Search(`//section[contains(@class,'workspace-files')]//button[normalize-space(.)='report.txt']`)), chromedp.WaitVisible(`.file-preview a[download]`), chromedp.Click(`.file-preview a[download]`)); err != nil {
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
	text, err := chromedp.Run(panel, chromedp.Text(`.workspace-files`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "private.txt") {
		t.Fatal("other Bot file visible")
	}
	// Drafts stay in memory, keyed by Bot, through remounts and tab changes.
	if err := chromedp.Do(panel, chromedp.Click(chromedp.Search(`//div[contains(@class,'file-preview')]//footer//button[contains(.,'编辑副本')]`)), chromedp.WaitVisible(`#workspace-edit-text`), chromedp.SetValue(`#workspace-edit-text`, "unsaved draft"), chromedp.SendKeys(`#workspace-copy-name`, "draft.txt"), pollJS(`document.querySelector('.workspace-text-editor')?.textContent.includes('有未保存的编辑')`)); err != nil {
		t.Fatal("prepare draft", err)
	}
	if err := chromedp.Do(panel, chromedp.Click(chromedp.Search(`//nav[contains(@class,'bot-list')]//button[.//strong[text()='Second']]`))); err != nil {
		t.Fatal("switch bot", err)
	}
	if err := chromedp.Do(panel, chromedp.Click(`[data-tab="files"]`), chromedp.WaitVisible(`.workspace-files`), evalVoid(`if (document.querySelector('#workspace-edit-text')) throw new Error('draft leaked to other Bot')`)); err != nil {
		t.Fatal("other bot", err)
	}
	if err := chromedp.Do(panel, chromedp.Click(chromedp.Search(`//nav[contains(@class,'bot-list')]//button[.//strong[text()='通用助手']]`)), chromedp.Click(`[data-tab="files"]`), chromedp.WaitVisible(`#workspace-edit-text`), pollJS(`document.querySelector('#workspace-edit-text')?.value === 'unsaved draft' && document.querySelector('#workspace-copy-name')?.value === 'draft.txt' && document.querySelector('.file-breadcrumb')?.textContent.includes('docs')`)); err != nil {
		t.Fatal(err)
	}
	closeDraft := func(choice string) {
		t.Helper()
		if err := chromedp.Do(panel,
			chromedp.Click(`.workspace-text-editor [aria-label="关闭编辑"]`),
			chromedp.WaitVisible(`.confirm-dialog[open]`),
			pollJS(`document.querySelector('.confirm-dialog[open] h2')?.textContent === '丢弃文件草稿'`),
			chromedp.Click(chromedp.Search(`//dialog[@open and contains(@class,'confirm-dialog')]//footer/button[normalize-space(.)='`+choice+`']`)),
			chromedp.WaitNotPresent(`.confirm-dialog`),
		); err != nil {
			t.Fatal(err)
		}
	}
	closeDraft("取消")
	if err := chromedp.Do(panel, pollJS(`document.querySelector('#workspace-edit-text')?.value === 'unsaved draft'`)); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(panel, chromedp.Click(`[aria-label="账户操作"]`),
		chromedp.Click(chromedp.Search(`//button[@role="menuitem" and contains(.,"退出登录")]`)),
		chromedp.WaitVisible(`.confirm-dialog[open]`),
		pollJS(`document.querySelector('.confirm-dialog[open] h2')?.textContent === '退出登录？'`),
		chromedp.Click(chromedp.Search(`//dialog[@open and contains(@class,'confirm-dialog')]//footer/button[normalize-space(.)='取消']`)),
		chromedp.WaitNotPresent(`.confirm-dialog`)); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(panel, pollJS(`document.querySelector('#workspace-edit-text')?.value === 'unsaved draft'`)); err != nil {
		t.Fatal(err)
	}
	// Cancel a real browser reload prompt; the editor must remain intact.
	if err := chromedp.Do(panel, evalVoid(`setTimeout(() => location.reload(), 0)`)); err != nil {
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
	if err := chromedp.Do(panel, pollJS(`document.querySelector('#workspace-edit-text')?.value === 'unsaved draft'`)); err != nil {
		t.Fatal(err)
	}
	closeDraft("丢弃草稿")
	// Delay the save response, switch away and edit again before it returns.
	runRace := func(step string, actions ...chromedp.Action[chromedp.Void]) {
		if err := chromedp.Do(panel, actions...); err != nil {
			t.Fatalf("save race (%s): %v", step, err)
		}
	}
	runRace("open-editor",
		chromedp.Click(chromedp.Search(`//section[contains(@class,'workspace-files')]//button[normalize-space(.)='report.txt']`)),
		chromedp.WaitVisible(chromedp.Search(`//div[contains(@class,'file-preview')]//footer//button[contains(.,'编辑副本')]`)),
		chromedp.Click(chromedp.Search(`//div[contains(@class,'file-preview')]//footer//button[contains(.,'编辑副本')]`)),
		chromedp.WaitVisible(`#workspace-edit-text`),
		chromedp.SetValue(`#workspace-edit-text`, "saved first version"),
		chromedp.SendKeys(`#workspace-copy-name`, "race.txt"),
		evalVoid(`window.realFetch = window.fetch; window.fetch = async (...args) => { const response = await window.realFetch(...args); if (String(args[0]).includes('/files/text-copy')) await new Promise(resolve => { window.releaseSave = resolve }); return response }`),
	)
	runRace("submit-and-switch",
		chromedp.Click(chromedp.Search(`//form[contains(@class,'workspace-text-editor')]//button[@type='submit']`)),
		pollJS(`typeof window.releaseSave === 'function'`),
		chromedp.Click(chromedp.Search(`//nav[contains(@class,'bot-list')]//button[.//strong[text()='Second']]`)),
		chromedp.Click(chromedp.Search(`//nav[contains(@class,'bot-list')]//button[.//strong[text()='通用助手']]`)),
		chromedp.Click(`[data-tab="files"]`),
		chromedp.WaitVisible(`#workspace-edit-text`),
		chromedp.SetValue(`#workspace-edit-text`, "later unsaved version"),
		evalVoid(`window.releaseSave(); window.fetch = window.realFetch`),
		chromedp.Sleep(250*time.Millisecond),
		evalVoid(`if (document.querySelector('#workspace-edit-text')?.value !== 'later unsaved version') throw Error('later draft was lost')`),
	)
	if data, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "race.txt")); err != nil || string(data) != "saved first version" {
		t.Fatalf("race copy: %q %v", data, err)
	}
	closeDraft("丢弃草稿")
	if err := chromedp.Do(panel, chromedp.Click(chromedp.Search(`//section[contains(@class,'workspace-files')]//button[normalize-space(.)='report.txt']`)), chromedp.WaitVisible(chromedp.Search(`//div[contains(@class,'file-preview')]//footer//button[contains(.,'编辑副本')]`)), chromedp.Click(chromedp.Search(`//div[contains(@class,'file-preview')]//footer//button[contains(.,'编辑副本')]`)), chromedp.WaitVisible(`#workspace-edit-text`), chromedp.SetValue(`#workspace-edit-text`, "edited in UI\n"), chromedp.SendKeys(`#workspace-copy-name`, "edited.txt"), chromedp.Click(chromedp.Search(`//form[contains(@class,'workspace-text-editor')]//button[@type='submit']`)), pollJS(`document.querySelector('.workspace-files')?.textContent.includes('编辑副本已保存')`)); err != nil {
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
	if err := chromedp.Do(panel, chromedp.Click(chromedp.Search(`//div[contains(@class,'file-preview')]//footer//button[contains(.,'编辑副本')]`)), chromedp.WaitVisible(`#workspace-edit-text`)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.txt"), []byte("concurrent change"), 0600); err != nil {
		t.Fatal(err)
	}
	const unsaved = "中文草稿 📝\nsecond line\n"
	if err := chromedp.Do(panel, chromedp.SetValue(`#workspace-edit-text`, unsaved), chromedp.SendKeys(`#workspace-copy-name`, "stale.txt"), chromedp.Click(chromedp.Search(`//form[contains(@class,'workspace-text-editor')]//button[@type='submit']`)), pollJS(`document.querySelector('.workspace-files [role="alert"]')?.textContent.includes('原文件已变化')`), evalVoid(`{const e=document.querySelector('#workspace-copy-name'); e.value=''; e.dispatchEvent(new Event('input', {bubbles:true}))}`), chromedp.Click(chromedp.Search(`//form[contains(@class,'workspace-text-editor')]//button[contains(.,'下载草稿')]`)), pollJS(`document.querySelector('.workspace-files')?.textContent.includes('已请求浏览器下载草稿')`), evalVoid(`if (document.querySelector('#workspace-edit-text')?.value !== '中文草稿 📝\nsecond line\n' || !document.querySelector('.workspace-text-editor')?.textContent.includes('有未保存的编辑')) throw Error('download cleared draft')`)); err != nil {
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
	closeDraft("丢弃草稿")
	if _, err := os.Stat(filepath.Join(dir, "bots", "b1", "workspace", "docs", "stale.txt")); !os.IsNotExist(err) {
		t.Fatal("stale copy created", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.txt"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(panel, chromedp.Click(chromedp.Search(`//div[contains(@class,'workspace-actions')]//button[contains(.,'新建目录')]`)), chromedp.WaitVisible(`#workspace-new-directory`), chromedp.SendKeys(`#workspace-new-directory`, "reports"), chromedp.Click(chromedp.Search(`//form[.//input[@id='workspace-new-directory']]//button[@type='submit']`)), pollJS(`document.querySelector('.workspace-files')?.textContent.includes('已创建目录 reports')`), pollJS(`Array.from(document.querySelectorAll('.workspace-files .file-list-panel li button')).some(b => b.textContent.trim() === 'reports')`)); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "bots", "b1", "workspace", "docs", "reports")); err != nil || !info.IsDir() {
		t.Fatal("missing created directory", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", "b2", "workspace", "docs", "reports")); !os.IsNotExist(err) {
		t.Fatal("directory appeared in other Bot", err)
	}
	if err := chromedp.Do(panel, chromedp.SendKeys(`#workspace-new-directory`, "reports"), chromedp.Click(chromedp.Search(`//form[.//input[@id='workspace-new-directory']]//button[@type='submit']`)), pollJS(`document.querySelector('.workspace-files [role="alert"]')?.textContent.includes('不会覆盖')`)); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.txt")); err != nil || string(data) != content {
		t.Fatal("existing file changed", err)
	}
	if err := chromedp.Do(panel, chromedp.SetUploadFiles(`#workspace-upload`, []string{input}), pollJS(`document.querySelector('.workspace-files')?.textContent.includes('上传完成')`), pollJS(`Array.from(document.querySelectorAll('.workspace-files a[download]')).some(a => a.textContent.includes('upload.bin'))`)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "upload.bin"))
	if err != nil || !bytes.Equal(data, fixture) {
		t.Fatalf("uploaded bytes %v: %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", "b2", "workspace", "docs", "upload.bin")); !os.IsNotExist(err) {
		t.Fatal("upload leaked to other bot", err)
	}
	if err := chromedp.Do(panel, chromedp.SetUploadFiles(`#workspace-upload`, []string{input}), pollJS(`document.querySelector('.workspace-files [role="alert"]')?.textContent.includes('不会覆盖')`)); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "upload.bin"))
	if err != nil || !bytes.Equal(data, fixture) {
		t.Fatal("overwrite changed file", err)
	}
	t.Log("real UI downloaded exact UTF-8 draft after source conflict without workspace writes or clearing draft; navigation, stale save, directory and upload regressions passed")
}
