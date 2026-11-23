package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/httpapi"
	"bothub/internal/store"
	"bothub/internal/tasks"
	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/chromedp"
)

// Explicitly opted in: invokes the configured real model using only synthetic files.
func TestLiveModelMultipleWorkspaceFilesThroughUI(t *testing.T) {
	if os.Getenv("BOTHUB_LIVE_MULTI_ATTACHMENT_E2E") != "1" {
		t.Skip("requires configured real model and Chromium")
	}
	m := configuredLiveModel(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	other, err := db.CreateBot("multi-live-other", "隔离测试 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"alpha.bin": {0, 1, 2, 128, 255, 10}, "beta.txt": []byte("synthetic second file\n")}
	for _, bot := range []string{"b1", other.ID} {
		folder := filepath.Join(dir, "bots", bot, "workspace", "docs")
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		for name, content := range files {
			if bot != "b1" {
				content = []byte("other bot " + name)
			}
			if err := os.WriteFile(filepath.Join(folder, name), content, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	manager := browser.New(ctx, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", time.Minute)
	defer manager.Close()
	svc := tasks.New(ctx, db, manager, tasks.Options{ProductionModel: m, Grace: time.Minute})
	defer svc.Close()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	server.Config.Handler = httpapi.NewApplication(db, svc, origin, "", nil)
	server.Start()
	defer server.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	body, _ := json.Marshal(map[string]string{"password": "fixture-password", "confirm_password": "fixture-password"})
	req, err := http.NewRequestWithContext(ctx, "POST", origin+"/api/setup", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatal("setup status", res.StatusCode)
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)], chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()
	downloads := t.TempDir()
	goal := "请把当前 Bot 工作区中已有的 docs/alpha.bin 和 docs/beta.txt 两个原文件都作为附件发给我下载，不要生成、改写或合并文件。"
	if err = chromedp.Run(panel, chromedp.EmulateViewport(1280, 900), cdpbrowser.SetDownloadBehavior(cdpbrowser.SetDownloadBehaviorBehaviorAllow).WithDownloadPath(downloads), chromedp.Navigate(origin), chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, "fixture-password"), chromedp.Click(`.login form button`), chromedp.WaitVisible(`#chat-message`), chromedp.SendKeys(`#chat-message`, goal), chromedp.Click(`.send-button`)); err != nil {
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
			if turn.State == "succeeded" || turn.State == "failed" || turn.State == "interrupted" || turn.State == "cancelled" {
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("live model task timed out")
		case <-time.After(250 * time.Millisecond):
		}
	}
	if turn.State != "succeeded" || turn.Prompt != goal || len(turn.Attachments) != 2 {
		t.Fatalf("model did not deliver two requested files: state=%s reply=%q message=%q attachments=%+v", turn.State, turn.Reply, turn.Message, turn.Attachments)
	}
	task, err := db.Task(turn.TaskID)
	if err != nil || task.BotID != "b1" {
		t.Fatal("wrong task owner", task, err)
	}
	seen := map[string]bool{}
	for i, meta := range turn.Attachments {
		want, ok := files[meta.Name]
		if !ok || seen[meta.Name] {
			t.Fatalf("unexpected or duplicate attachment: %+v", meta)
		}
		seen[meta.Name] = true
		file, err := db.ChatAttachmentAt("b1", turn.TaskID, i)
		if err != nil || file.Name != meta.Name || !bytes.Equal(file.Data, want) {
			t.Fatalf("saved file %d: %q %v", i, file.Name, err)
		}
		if _, err = db.ChatAttachmentAt(other.ID, turn.TaskID, i); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("cross-Bot storage access %d: %v", i, err)
		}
		path := fmt.Sprintf("/api/bots/%s/tasks/%s/attachments/%d", other.ID, turn.TaskID, i)
		res, err = client.Get(origin + path)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Fatalf("cross-Bot HTTP %d: %d", i, res.StatusCode)
		}
		res, err = http.Get(fmt.Sprintf("%s/api/bots/b1/tasks/%s/attachments/%d", origin, turn.TaskID, i))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 401 {
			t.Fatalf("anonymous HTTP %d: %d", i, res.StatusCode)
		}
	}
	if err := chromedp.Run(panel, chromedp.Poll(`document.querySelectorAll('.chat-artifact a[download]').length === 2`, nil)); err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		selector := fmt.Sprintf(`//div[contains(@class,'chat-artifact')]/a[contains(.,'%s')]`, name)
		if err := chromedp.Run(panel, chromedp.Click(selector, chromedp.BySearch)); err != nil {
			t.Fatal(err)
		}
		for {
			data, e := os.ReadFile(filepath.Join(downloads, name))
			if e == nil && bytes.Equal(data, want) {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatalf("download %s mismatch: %v", name, e)
			case <-time.After(50 * time.Millisecond):
			}
		}
		original, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", name))
		if err != nil || !bytes.Equal(original, want) {
			t.Fatal("source modified", name, err)
		}
		otherData, err := os.ReadFile(filepath.Join(dir, "bots", other.ID, "workspace", "docs", name))
		if err != nil || string(otherData) != "other bot "+name {
			t.Fatal("other bot file changed", name, err)
		}
	}
	t.Logf("real model delivered two distinct workspace files in one b1 task; actual UI downloads matched %d and %d bytes; both cross-Bot and anonymous indexed requests rejected", len(files["alpha.bin"]), len(files["beta.txt"]))
}
