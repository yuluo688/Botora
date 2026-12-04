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

func TestWorkspaceFileDeliveredThroughChatUI(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium and built frontend")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	content := []byte{0, 1, 2, 128, 255, 10}
	second := []byte("second workspace file\n")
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
		results := map[string]string{}
		for _, item := range req.Input {
			if item.Type == "function_call_output" {
				results[item.CallID] = item.Output
			}
		}
		call := func(id, name, args string) {
			fmt.Fprintf(w, `{"status":"completed","output":[{"type":"function_call","call_id":%q,"name":%q,"arguments":%q}]}`, id, name, args)
		}
		if _, ok := results["list"]; !ok {
			call("list", "list_workspace_files", `{"path":"docs"}`)
			return
		}
		if !strings.Contains(results["list"], "report.bin") {
			t.Errorf("file listing missing: %s", results["list"])
		}
		if _, ok := results["file"]; !ok {
			call("file", "attach_workspace_file", `{"path":"docs/report.bin"}`)
			return
		}
		if !strings.Contains(results["file"], `"prepared_for_reply":true`) {
			t.Errorf("attachment failed: %s", results["file"])
		}
		if _, ok := results["file2"]; !ok {
			call("file2", "attach_workspace_file", `{"path":"docs/second.txt"}`)
			return
		}
		if !strings.Contains(results["file2"], `"prepared_for_reply":true`) {
			t.Errorf("second attachment failed: %s", results["file2"])
		}
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"文件已附上。"}]}]}`)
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
	for _, bot := range []string{"b1", "b2"} {
		if err = os.MkdirAll(filepath.Join(dir, "bots", bot, "workspace", "docs"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "report.bin"), content, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "second.txt"), second, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "bots", "b2", "workspace", "docs", "report.bin"), []byte("other"), 0600); err != nil {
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
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)], chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()
	downloads := t.TempDir()
	if err = chromedp.Do(panel,
		setDeviceMetrics(1440, 900, false), allowDownloads(downloads), chromedp.Navigate(origin), chromedp.WaitVisible(`#password`),
		chromedp.SendKeys(`#password`, "Fixture-Password1!"), chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`#chat-message`), chromedp.SendKeys(`#chat-message`, "把工作区 docs/report.bin 和 docs/second.txt 附给我"),
		chromedp.WaitEnabled(`form.chat-compose .send-button`), chromedp.Click(`form.chat-compose .send-button`),
		pollJS(`document.querySelectorAll('.chat-artifact a[download]').length === 2`), chromedp.Click(`.chat-artifact a[download]`),
	); err != nil {
		t.Fatal(err)
	}
	if err = chromedp.Do(panel,
		chromedp.Click(`.chat-process`),
		pollJS(`document.querySelectorAll('.task-inspector .task-attachment a[download]').length === 2`),
		chromedp.Click(`.task-inspector .task-attachment a[href$="/attachments/1"]`),
	); err != nil {
		t.Fatal(err)
	}
	for {
		data, e := os.ReadFile(filepath.Join(downloads, "second.txt"))
		if e == nil && bytes.Equal(data, second) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("second download mismatch %v %v", data, e)
		case <-time.After(50 * time.Millisecond):
		}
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
	var thread store.Conversation
	call("GET", "/bots/b1/conversation", nil, &thread, 200)
	if len(thread.Turns) != 1 || thread.Turns[0].Attachment == nil || len(thread.Turns[0].Attachments) != 2 {
		t.Fatal("missing task attachment", thread)
	}
	var detail struct {
		Attachments []store.TaskAttachmentInfo `json:"attachments"`
	}
	call("GET", "/tasks/"+thread.Turns[0].TaskID, nil, &detail, 200)
	if len(detail.Attachments) != 2 || detail.Attachments[0].Position != 0 || detail.Attachments[1].Position != 1 ||
		detail.Attachments[0].Name != "report.bin" || detail.Attachments[1].Name != "second.txt" ||
		detail.Attachments[0].Size != int64(len(content)) || detail.Attachments[1].Size != int64(len(second)) {
		t.Fatalf("unexpected task attachment metadata: %+v", detail.Attachments)
	}
	if screenshotDir := os.Getenv("BOTORA_UI_SCREENSHOT_DIR"); screenshotDir != "" {
		capture := func(name string) {
			t.Helper()
			data, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(screenshotDir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := chromedp.Do(panel, setDeviceMetrics(1440, 900, false)); err != nil {
			t.Fatal(err)
		}
		capture("desktop-task-attachment.png")
		if err := chromedp.Do(panel, setDeviceMetrics(390, 844, true),
			chromedp.WaitVisible(`.task-inspector .task-attachment`)); err != nil {
			t.Fatal(err)
		}
		capture("mobile-task-attachment.png")
	}
	call("GET", "/bots/b2/tasks/"+thread.Turns[0].TaskID+"/attachment", nil, nil, 404)
	call("GET", "/bots/b2/tasks/"+thread.Turns[0].TaskID+"/attachments/1", nil, nil, 404)
	call("GET", "/bots/b1/tasks/"+thread.Turns[0].TaskID+"/attachments/2", nil, nil, 404)
	res, err := http.Get(origin + "/api/bots/b1/tasks/" + thread.Turns[0].TaskID + "/attachment")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatal("unauthenticated attachment", res.StatusCode)
	}
	res, err = http.Get(origin + "/api/bots/b1/tasks/" + thread.Turns[0].TaskID + "/attachments/1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatal("unauthenticated second attachment", res.StatusCode)
	}
	t.Logf("two workspace files committed to original conversation; real UI downloaded %d and %d identical bytes; cross-Bot and anonymous access rejected", len(content), len(second))
}
