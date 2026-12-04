package live_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

// Opt-in: sends only a synthetic public-page task to the configured model.
func TestLivePublicScreenshotThroughUI(t *testing.T) {
	if os.Getenv("BOTORA_LIVE_PUBLIC_UI_E2E") != "1" {
		t.Skip("requires configured model, public network and Chromium")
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
	other, err := db.CreateBot("public-ui-other", "Other", "")
	if err != nil {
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
	body, _ := json.Marshal(map[string]string{"password": "Fixture-Password1!", "confirm_password": "Fixture-Password1!"})
	req, err := http.NewRequestWithContext(ctx, "POST", origin+"/api/setup", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatal("setup", res.StatusCode)
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)], chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()
	downloads := t.TempDir()
	const goal = "打开 https://example.com/，读取页面标题和正文，截取当前页面并附在回复中。不要操作其他网站。"
	if err := chromedp.Do(panel, chromedp.EmulateViewport(1280, 900), allowDownloads(downloads), chromedp.Navigate(origin), chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, "Fixture-Password1!"), chromedp.Click(`.login form button[type="submit"]`), chromedp.WaitVisible(`#chat-message`), chromedp.SendKeys(`#chat-message`, goal), chromedp.Click(`.send-button`)); err != nil {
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
			if turn.State == "succeeded" || turn.State == "failed" || turn.State == "interrupted" || turn.State == "cancelled" || turn.State == "waiting_user" {
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("task timeout")
		case <-time.After(250 * time.Millisecond):
		}
	}
	if turn.State != "succeeded" || turn.Prompt != goal || turn.Screenshot == nil {
		t.Fatalf("task did not deliver screenshot: state=%s message=%q reply=%q", turn.State, turn.Message, turn.Reply)
	}
	shotURL, err := url.Parse(turn.Screenshot.URL)
	if err != nil || shotURL.Hostname() != "example.com" {
		t.Fatalf("unexpected screenshot origin: %q %v", turn.Screenshot.URL, err)
	}
	if job, err := db.Task(turn.TaskID); err != nil || job.BotID != "b1" {
		t.Fatalf("wrong task ownership: %+v %v", job, err)
	}
	image, err := db.ScreenshotJPEG("b1", turn.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(image)); err != nil {
		t.Fatal("invalid jpeg", err)
	}
	if _, err := db.ScreenshotJPEG(other.ID, turn.TaskID); err == nil {
		t.Fatal("cross-bot screenshot available")
	}
	res, err = http.Get(origin + "/api/bots/b1/tasks/" + turn.TaskID + "/screenshot")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatal("anonymous screenshot status", res.StatusCode)
	}
	if err := chromedp.Do(panel, pollJS(`document.querySelector('.screenshot-attachment img')?.naturalWidth > 0`), pollJS(`document.querySelector('.chat-bubble.reply')?.textContent.length > 0`), chromedp.Click(chromedp.Search(`//figure[contains(@class,'screenshot-attachment')]//a[contains(.,'下载截图')]`))); err != nil {
		t.Fatal(err)
	}
	for {
		data, e := os.ReadFile(filepath.Join(downloads, "botora-browser-screen.jpg"))
		if e == nil && bytes.Equal(data, image) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("download mismatch: %v", e)
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Logf("real model via UI: task succeeded; JPEG preview rendered, downloaded bytes match stored screenshot (%d bytes); owner and anonymous isolation checked", len(image))
}
