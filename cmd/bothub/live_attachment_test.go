package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"bothub/internal/browser"
	"bothub/internal/httpapi"
	"bothub/internal/store"
	"bothub/internal/tasks"
	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/chromedp"
)

func TestLiveModelTextAttachmentThroughChatUI(t *testing.T) {
	if os.Getenv("BOTHUB_LIVE_ATTACHMENT_E2E") != "1" {
		t.Skip("requires configured real model and Chromium")
	}
	m := configuredLiveModel(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	manager := browser.New(ctx, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", time.Minute)
	defer manager.Close()
	svc := tasks.New(ctx, db, manager, tasks.Options{ProductionModel: m, Grace: time.Minute})
	defer svc.Close()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	server.Config.Handler = httpapi.NewApplication(db, svc, origin, "", nil)
	server.Start()
	defer server.Close()
	// Set up a separate temporary administrator. No real workspace data or
	// credentials are copied to the test service.
	body, _ := json.Marshal(map[string]string{"password": "fixture-password", "confirm_password": "fixture-password"})
	req, _ := http.NewRequestWithContext(ctx, "POST", origin+"/api/setup", bytes.NewReader(body))
	req.Header.Set("Origin", origin)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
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
	const goal = "请生成名为 checklist.md 的 Markdown 文件作为附件供我下载，内容请包含标题“检查清单”和一条事项“核对文件内容”；不要只在聊天中展示。"
	if err := chromedp.Run(panel, cdpbrowser.SetDownloadBehavior(cdpbrowser.SetDownloadBehaviorBehaviorAllow).WithDownloadPath(downloads), chromedp.Navigate(origin), chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, "fixture-password"), chromedp.Click(`.login form button`), chromedp.WaitVisible(`#chat-message`), chromedp.SendKeys(`#chat-message`, goal), chromedp.Click(`.send-button`)); err != nil {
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
			t.Fatal("live model task timed out")
		case <-time.After(250 * time.Millisecond):
		}
	}
	if turn.State != "succeeded" || turn.Attachment == nil {
		t.Fatalf("live model did not deliver a file: state=%s message=%q reply=%q", turn.State, turn.Message, turn.Reply)
	}
	if turn.Attachment.Name != "checklist.md" {
		t.Fatalf("unexpected filename: %q", turn.Attachment.Name)
	}
	file, err := db.ChatAttachment("b1", turn.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(file.Data) || !strings.Contains(string(file.Data), "检查清单") || !strings.Contains(string(file.Data), "核对文件内容") {
		t.Fatalf("file missing requested content: %q", file.Data)
	}
	if err := chromedp.Run(panel, chromedp.WaitVisible(`.chat-artifact a[download]`), chromedp.Poll(`document.querySelector('.chat-artifact a[download]')?.textContent.includes('checklist.md')`, nil), chromedp.Click(`.chat-artifact a[download]`)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(downloads, "checklist.md")
	for {
		data, e := os.ReadFile(path)
		if e == nil && bytes.Equal(data, file.Data) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("download did not match saved file: %v", e)
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Logf("real model state=%s attachment=%s bytes=%d; actual UI downloaded identical UTF-8 bytes", turn.State, turn.Attachment.Name, len(file.Data))
}
