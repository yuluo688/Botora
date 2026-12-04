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
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"github.com/chromedp/chromedp"
)

func TestBrowserDownloadDeliveredToOriginalConversation(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium and built frontend")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	const content = "downloaded fixture bytes\n"
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file" {
			w.Header().Set("Content-Disposition", `attachment; filename="report.txt"`)
			fmt.Fprint(w, content)
			return
		}
		fmt.Fprint(w, `<title>Download</title><a href="/file">Download</a>`)
	}))
	defer site.Close()
	var polls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Input []struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
				Output string `json:"output"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		results := map[string]string{}
		for _, item := range request.Input {
			if item.Type == "function_call_output" {
				results[item.CallID] = item.Output
			}
		}
		call := func(id, name, args string) {
			fmt.Fprintf(w, `{"status":"completed","output":[{"type":"function_call","call_id":%q,"name":%q,"arguments":%q}]}`, id, name, args)
		}
		if _, ok := results["open"]; !ok {
			call("open", "open_browser_workspace", fmt.Sprintf(`{"target":%q}`, site.URL))
			return
		}
		if _, ok := results["download"]; !ok {
			call("download", "open_browser_workspace", fmt.Sprintf(`{"target":%q}`, site.URL+"/file"))
			return
		}
		var latest string
		for i := int(polls.Load()); i >= 1; i-- {
			if v, ok := results[fmt.Sprintf("list%d", i)]; ok {
				latest = v
				break
			}
		}
		if latest != "" {
			var listing struct {
				Downloads []struct {
					ID        string `json:"id"`
					Completed bool   `json:"completed"`
				} `json:"tracked_downloads"`
			}
			_ = json.Unmarshal([]byte(latest), &listing)
			for _, d := range listing.Downloads {
				if d.Completed {
					if result, ok := results["attach"]; ok {
						if !strings.Contains(result, `"attached_on_reply":true`) {
							t.Errorf("attachment failed: %s", result)
						}
						fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"文件已附上"}]}]}`)
						return
					}
					call("attach", "attach_browser_download", fmt.Sprintf(`{"id":%q}`, d.ID))
					return
				}
			}
		}
		if polls.Load() > 20 {
			t.Error("download never completed")
			w.WriteHeader(500)
			return
		}
		time.Sleep(100 * time.Millisecond)
		call(fmt.Sprintf("list%d", polls.Add(1)), "list_browser_downloads", `{}`)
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
	if err = os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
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
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	var session struct{ CSRF string }
	call := func(method, path string, input, output any, want int) {
		t.Helper()
		body, _ := json.Marshal(input)
		req, _ := http.NewRequestWithContext(ctx, method, origin+"/api"+path, bytes.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", session.CSRF)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s status=%d body=%s", method, path, res.StatusCode, raw)
		}
		if output != nil {
			if err := json.Unmarshal(raw, output); err != nil {
				t.Fatal(err)
			}
		}
	}
	call("POST", "/setup", map[string]string{"password": "Fixture-Password1!", "confirm_password": "Fixture-Password1!"}, &session, 201)
	var job store.Task
	call("POST", "/bots/b1/messages", map[string]string{"text": "下载 " + site.URL + " 的文件并交给我", "client_request_id": "download-e2e"}, &job, 202)
	var thread store.Conversation
	for {
		call("GET", "/bots/b1/conversation", nil, &thread, 200)
		if len(thread.Turns) > 0 && thread.Turns[0].State == "succeeded" {
			break
		}
		if len(thread.Turns) > 0 && thread.Turns[0].State == "failed" {
			t.Fatal(thread.Turns[0])
		}
		select {
		case <-ctx.Done():
			t.Fatal("task timed out")
		case <-time.After(50 * time.Millisecond):
		}
	}
	turn := thread.Turns[0]
	if turn.TaskID != job.ID || turn.Attachment == nil || turn.Attachment.Name != "report.txt" || turn.Attachment.Size != int64(len(content)) {
		t.Fatalf("incorrect attachment metadata: %+v", turn)
	}
	path := "/bots/b1/tasks/" + job.ID + "/attachment"
	res, err := client.Get(origin + "/api" + path)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || string(data) != content || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("bad download: %d %q %v", res.StatusCode, data, res.Header)
	}
	call("GET", "/bots/b2/tasks/"+job.ID+"/attachment", nil, nil, 404)
	plain, err := http.Get(origin + "/api" + path)
	if err != nil {
		t.Fatal(err)
	}
	plain.Body.Close()
	if plain.StatusCode != 401 {
		t.Fatal("unauthenticated download", plain.StatusCode)
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)], chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()
	if err := chromedp.Do(panel, setDeviceMetrics(1280, 800, false), chromedp.Navigate(origin), chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, "Fixture-Password1!"), chromedp.Click(`.login form button[type="submit"]`), chromedp.WaitVisible(`.chat-artifact a[download]`), pollJS(`document.querySelector('.chat-artifact a[download]')?.textContent.includes('report.txt')`)); err != nil {
		t.Fatal("UI did not display attachment:", err)
	}
	uiData, err := chromedp.Run(panel, chromedp.Evaluate[string](`fetch(document.querySelector('.chat-artifact a[download]').href).then(r => r.text())`, chromedp.EvalAwaitPromise))
	if err != nil {
		t.Fatal("UI did not display attachment:", err)
	}
	if uiData != content {
		t.Fatalf("UI link returned wrong bytes: %q", uiData)
	}
}
