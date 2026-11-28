package live_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestLiveModelWorkspaceAttachmentThroughChatUI(t *testing.T) {
	if os.Getenv("BOTORA_LIVE_WORKSPACE_ATTACHMENT_E2E") != "1" {
		t.Skip("requires configured real model and Chromium")
	}
	m := configuredLiveModel(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	other, err := db.CreateBot("workspace-live-other", "隔离测试 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	content := []byte{0, 1, 2, 3, 128, 255, 10, 13, 66, 79, 84}
	for _, bot := range []string{"b1", other.ID} {
		if err = os.MkdirAll(filepath.Join(dir, "bots", bot, "workspace", "docs"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	input := filepath.Join(t.TempDir(), "report.bin")
	if err = os.WriteFile(input, content, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "bots", other.ID, "workspace", "docs", "report.bin"), []byte("different bot data"), 0600); err != nil {
		t.Fatal(err)
	}
	manager := browser.New(ctx, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Minute)
	defer manager.Close()
	svc := tasks.New(ctx, db, manager, tasks.Options{ProductionModel: m, Grace: time.Minute})
	defer svc.Close()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	server.Config.Handler = httpapi.NewApplication(db, svc, origin, "", nil)
	server.Start()
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	var auth struct{ CSRF string }
	body, _ := json.Marshal(map[string]string{"password": "Fixture-Password1!", "confirm_password": "Fixture-Password1!"})
	req, _ := http.NewRequestWithContext(ctx, "POST", origin+"/api/setup", bytes.NewReader(body))
	req.Header.Set("Origin", origin)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.NewDecoder(res.Body).Decode(&auth); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatalf("setup status %d", res.StatusCode)
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)], chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()
	downloads := t.TempDir()
	goal := "请把当前 Bot 工作区里已有的 docs/report.bin 原文件作为附件发给我下载，不要自己生成或改写文件。"
	if err = chromedp.Do(panel,
		chromedp.EmulateViewport(1280, 900),
		allowDownloads(downloads),
		chromedp.Navigate(origin),
		chromedp.WaitVisible(`#password`),
		chromedp.SendKeys(`#password`, "Fixture-Password1!"),
		chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`.header-inspector`),
		evalVoid(`if (document.querySelector('.header-inspector')?.getAttribute('aria-expanded') !== 'true') document.querySelector('.header-inspector')?.click()`),
		chromedp.Click(`[data-tab="files"]`),
		chromedp.WaitVisible(`.workspace-files`),
		chromedp.Click(chromedp.Search(`//div[contains(@class,'file-list-panel')]//button[normalize-space(.)='docs']`)),
		pollJS(`document.querySelector('.file-breadcrumb button:last-of-type')?.textContent.trim() === 'docs' && !document.querySelector('#workspace-upload')?.disabled`),
		chromedp.SetUploadFiles(`#workspace-upload`, []string{input}),
		pollJS(`document.querySelector('.workspace-files')?.textContent.includes('上传完成')`),
		pollJS(`Array.from(document.querySelectorAll('.workspace-files a[download]')).some(a => a.textContent.includes('report.bin'))`),
	); err != nil {
		t.Fatal(err)
	}
	uploaded, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.bin"))
	if err != nil || !bytes.Equal(uploaded, content) {
		t.Fatalf("UI upload differs from local input: %v %v", uploaded, err)
	}
	if err = chromedp.Do(panel, chromedp.WaitVisible(`#chat-message`), chromedp.SendKeys(`#chat-message`, goal), chromedp.Click(`.send-button`)); err != nil {
		t.Fatal(err)
	}
	var turn store.ChatTurn
	for {
		thread, e := db.Conversation("b1", 0)
		if e != nil {
			t.Fatal(e)
		}
		if len(thread.Turns) > 0 {
			turn = thread.Turns[0]
			if turn.State == "succeeded" || turn.State == "failed" || turn.State == "interrupted" {
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("model task timed out")
		case <-time.After(250 * time.Millisecond):
		}
	}
	if turn.State != "succeeded" || turn.Attachment == nil || turn.Attachment.Name != "report.bin" {
		t.Fatalf("model did not deliver requested file: state=%s message=%q reply=%q attachment=%+v", turn.State, turn.Message, turn.Reply, turn.Attachment)
	}
	task, err := db.Task(turn.TaskID)
	if err != nil || task.BotID != "b1" {
		t.Fatal("wrong task ownership", task, err)
	}
	file, err := db.ChatAttachment("b1", turn.TaskID)
	if err != nil || !bytes.Equal(file.Data, content) {
		t.Fatalf("wrong saved bytes %v %v", file.Data, err)
	}
	if _, err = db.ChatAttachment(other.ID, turn.TaskID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-Bot access: %v", err)
	}
	res, err = client.Get(origin + "/api/bots/" + other.ID + "/tasks/" + turn.TaskID + "/attachment")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatal("cross-Bot HTTP status", res.StatusCode)
	}
	res, err = http.Get(origin + "/api/bots/b1/tasks/" + turn.TaskID + "/attachment")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatal("anonymous HTTP status", res.StatusCode)
	}
	if err = chromedp.Do(panel, chromedp.WaitVisible(`.chat-artifact a[download]`), pollJS(`document.querySelector('.chat-artifact a[download]')?.textContent.includes('report.bin')`), chromedp.Click(`.chat-artifact a[download]`)); err != nil {
		t.Fatal(err)
	}
	for {
		data, e := os.ReadFile(filepath.Join(downloads, "report.bin"))
		if e == nil && bytes.Equal(data, content) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("download mismatch %v %v", data, e)
		case <-time.After(50 * time.Millisecond):
		}
	}
	if original, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.bin")); err != nil || !bytes.Equal(original, content) {
		t.Fatal("source changed", err)
	}
	if otherFile, err := os.ReadFile(filepath.Join(dir, "bots", other.ID, "workspace", "docs", "report.bin")); err != nil || string(otherFile) != "different bot data" {
		t.Fatal("other Bot file changed", err)
	}
	if !strings.Contains(turn.Prompt, "docs/report.bin") {
		t.Fatal("attachment not in requested conversation turn")
	}
	t.Logf("real UI uploaded %d binary bytes; real model delivered uploaded file to owning task; UI download matched; other Bot file unchanged and cross-Bot/anonymous attachment requests rejected", len(content))
}
