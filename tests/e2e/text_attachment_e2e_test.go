package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"github.com/chromedp/chromedp"
)

func TestTextFileDeliveredThroughChatUI(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium and built frontend")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	const content = "# 计划\n\n第一步：检查文件。\n"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
				Output string `json:"output"`
			} `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		for _, item := range req.Input {
			if item.Type == "function_call_output" && item.CallID == "file" {
				if !strings.Contains(item.Output, `"prepared_for_reply":true`) {
					t.Errorf("attachment tool: %s", item.Output)
				}
				fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已准备文件。"}]}]}`)
				return
			}
		}
		args, _ := json.Marshal(map[string]string{"name": "plan.md", "content": content})
		fmt.Fprintf(w, `{"status":"completed","output":[{"type":"function_call","call_id":"file","name":"attach_text_file","arguments":%q}]}`, string(args))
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
	defer db.Close()
	addTestBots(t, db)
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
	var session struct{ CSRF string }
	call := func(method, path string, input, output any, want int) {
		t.Helper()
		data, _ := json.Marshal(input)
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
		if output != nil {
			if e = json.Unmarshal(raw, output); e != nil {
				t.Fatal(e)
			}
		}
	}
	call("POST", "/setup", map[string]string{"password": "Fixture-Password1!", "confirm_password": "Fixture-Password1!"}, &session, 201)
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)], chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()
	downloads := t.TempDir()
	if err := chromedp.Do(panel, setDeviceMetrics(1280, 800, false), allowDownloads(downloads), chromedp.Navigate(origin)); err != nil {
		t.Fatal(err)
	}
	step := func(name string, actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		stepCtx, done := context.WithTimeout(panel, 10*time.Second)
		defer done()
		if err := chromedp.Do(stepCtx, actions...); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	step("打开登录页面", chromedp.WaitVisible(`#password`))
	step("登录并进入对话", chromedp.SendKeys(`#password`, "Fixture-Password1!"), chromedp.Click(`.login form button[type="submit"]`), chromedp.WaitVisible(`#chat-message`))
	step("发送消息",
		chromedp.SendKeys(`#chat-message`, "请把计划写成 Markdown 文件给我"),
		chromedp.WaitEnabled(`form.chat-compose .send-button`),
		chromedp.Click(`form.chat-compose .send-button`),
	)
	step("等待 Markdown 附件", chromedp.WaitVisible(`.chat-artifact a[download]`), pollJS(`document.querySelector('.chat-artifact a[download]')?.textContent.includes('plan.md')`))
	step("下载附件", chromedp.Click(`.chat-artifact a[download]`))
	path := filepath.Join(downloads, "plan.md")
	for {
		data, e := os.ReadFile(path)
		if e == nil && string(data) == content {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("download bytes mismatch: %q %v", data, e)
		case <-time.After(50 * time.Millisecond):
		}
	}
	var thread store.Conversation
	call("GET", "/bots/b1/conversation", nil, &thread, 200)
	if len(thread.Turns) != 1 || thread.Turns[0].Attachment == nil || thread.Turns[0].Attachment.Name != "plan.md" {
		t.Fatalf("attachment missing: %+v", thread.Turns)
	}
	job := thread.Turns[0].TaskID
	call("GET", "/bots/b2/tasks/"+job+"/attachment", nil, nil, 404)
	res, err := http.Get(origin + "/api/bots/b1/tasks/" + job + "/attachment")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("unauthenticated status %d", res.StatusCode)
	}
	t.Logf("chat UI downloaded exact UTF-8 Markdown bytes=%d; cross-Bot and unauthenticated requests rejected", len(content))
}
