package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
	mcpproto "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

func TestChatRendersLiveModelAndToolOnDesktopAndMobile(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to check live chat in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	allowTool, finishTool, finishReply := make(chan struct{}), make(chan struct{}), make(chan struct{})
	mcp := mcpserver.NewMCPServer("streaming-check", "1.0.0")
	mcp.AddTool(mcpproto.NewTool("read_status", mcpproto.WithDescription("Read a synthetic status record")),
		func(ctx context.Context, _ mcpproto.CallToolRequest) (*mcpproto.CallToolResult, error) {
			select {
			case <-finishTool:
				return mcpproto.NewToolResultText("STATUS_OK"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
	mcpHTTP := httptest.NewServer(mcpserver.NewStreamableHTTPServer(mcp))
	defer mcpHTTP.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Stream bool
			Input  []struct{ Type, Output string }
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || !input.Stream {
			t.Errorf("expected streaming request: %v", err)
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(raw string) {
			fmt.Fprintf(w, "data: %s\n\n", raw)
			w.(http.Flusher).Flush()
		}
		for _, item := range input.Input {
			if item.Type != "function_call_output" {
				continue
			}
			if !strings.Contains(item.Output, "STATUS_OK") {
				t.Errorf("tool did not supply its real result: %s", item.Output)
				return
			}
			send(`{"type":"response.output_text.delta","delta":"最终结果"}`)
			select {
			case <-finishReply:
			case <-r.Context().Done():
				return
			}
			send(`{"type":"response.output_text.delta","delta":"已确认。"}`)
			send(`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"最终结果已确认。"}]}]}}`)
			return
		}
		send(`{"type":"response.output_text.delta","delta":"正在读取状态"}`)
		select {
		case <-allowTool:
		case <-r.Context().Done():
			return
		}
		send(`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"正在读取状态"}]},{"type":"function_call","call_id":"status-1","name":"mcp__read__read_status","arguments":"{}"}]}}`)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mcpIDs := []string{"read"}
	if _, err := db.UpdateBotExtensions("b1", &mcpIDs, nil); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	origin := "http://" + l.Addr().String()
	initial := responseProviderSettings(upstream.URL+"/responses", "stream", "synthetic")
	initial.MCPServers = []appsettings.MCPServer{{
		ID: "read", Name: "测试状态读取", Enabled: true, Transport: "streamable_http", URL: mcpHTTP.URL + "/mcp", SkipConfirmation: true,
	}}
	settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin, initial, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(ctx, db, nil, opt)
	defer svc.Close()
	srv := &http.Server{Handler: httpapi.NewApplication(db, svc, origin, "", settings)}
	defer srv.Close()
	go srv.Serve(l)
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closePanel()
	run := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(panel, actions...); err != nil {
			pageText, _ := chromedp.Run(panel, chromedp.Evaluate[string](`document.querySelector('.single-chat')?.innerText ?? document.body.innerText`))
			thread, _ := db.Conversation("b1", 0)
			t.Fatalf("%v, page: %q, turns: %+v", err, pageText, thread.Turns)
		}
	}
	capture := func(name string) {
		t.Helper()
		if out := os.Getenv("BOTORA_UI_SCREENSHOT_DIR"); out != "" {
			png, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(out, name), png, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	const password = "Synthetic-Test1!"
	waitFor := func(expr string) chromedp.Action[chromedp.Void] {
		return pollJS(expr, chromedp.WithPollingTimeout(8*time.Second))
	}
	const visibleFits = `(() => {
		const item = document.querySelector('.chat-bubble[aria-busy="true"]') || document.querySelector('.bot-live-status[data-state="running"]');
		const rect = item?.getBoundingClientRect();
		return rect?.width > 0 && rect.left >= 0 && rect.right <= innerWidth + 1 &&
			item.scrollWidth <= item.clientWidth + 1 && document.documentElement.scrollWidth <= innerWidth;
	})()`
	run(setDeviceMetrics(1440, 900, false), chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`), chromedp.SendKeys(`#setup-password`, password),
		chromedp.SendKeys(`#confirm-password`, password), chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`#chat-message`), waitFor(`!document.querySelector('#chat-message').disabled`),
		chromedp.SendKeys(`#chat-message`, "请读取合成状态"),
		waitFor(`!document.querySelector('.send-button').disabled`), chromedp.Click(`.send-button`))
	run(waitFor(`document.querySelector('.chat-bubble[aria-busy="true"]')?.textContent.trim() === '正在读取状态'`))
	run(waitFor(visibleFits))
	capture("chat-stream-desktop.png")
	close(allowTool)
	run(waitFor(`document.querySelector('.bot-live-status[data-state="running"]')?.textContent.includes('正在调用工具 mcp__read__read_status')`), waitFor(visibleFits),
		setDeviceMetrics(390, 844, true), waitFor(visibleFits))
	capture("chat-stream-tool-mobile.png")
	close(finishTool)
	run(waitFor(`document.querySelector('.chat-bubble[aria-busy="true"]')?.textContent.trim() === '最终结果'`), waitFor(visibleFits))
	capture("chat-stream-mobile.png")
	close(finishReply)
	run(waitFor(`!document.querySelector('.chat-bubble[aria-busy="true"]') && Array.from(document.querySelectorAll('.chat-bubble.reply')).some(el => el.textContent.trim() === '最终结果已确认。')`))
}
