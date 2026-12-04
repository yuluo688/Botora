package e2e_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/provider"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestBotCreatesReminderThroughChatUI(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test routine reminders in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	const request = "创建一个定时任务，8秒后提醒我任务完毕"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Input []struct {
				Type    string          `json:"type"`
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
				CallID  string          `json:"call_id"`
				Output  string          `json:"output"`
			} `json:"input"`
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var requested, hasScheduleTool bool
		for _, tool := range in.Tools {
			hasScheduleTool = hasScheduleTool || tool.Name == "create_botora_schedule"
		}
		for _, item := range in.Input {
			requested = requested || item.Role == "user" && strings.Contains(string(item.Content), request)
			if item.Type == "function_call_output" && item.CallID == "schedule" {
				var receipt struct{ ID string }
				if err := json.Unmarshal([]byte(item.Output), &receipt); err != nil || receipt.ID == "" {
					t.Errorf("schedule tool did not return a persisted ID: %s", item.Output)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				writeAssistantOutput(w, map[string]any{"type": "message", "role": "assistant", "content": []any{
					map[string]string{"type": "output_text", "text": "已创建定时提醒。"},
				}})
				return
			}
		}
		if !requested || !hasScheduleTool {
			t.Error("chat request or native schedule tool missing")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		writeAssistantOutput(w, map[string]any{
			"type": "function_call", "call_id": "schedule", "name": "create_botora_schedule",
			"arguments": `{"name":"验收提醒","goal":"任务完毕","kind":"reminder","schedule":"once","delay_seconds":8}`,
		})
	}))
	defer upstream.Close()
	model, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Protocol: "responses", Model: "test", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := tasks.New(ctx, db, nil, tasks.Options{ProductionModel: model})
	defer svc.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + listener.Addr().String()
	server := &http.Server{Handler: httpapi.NewApplication(db, svc, origin, "", nil)}
	defer server.Close()
	go server.Serve(listener)

	options := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	allocator, stop := chromedp.NewExecAllocator(ctx, options...)
	defer stop()
	panel, closePanel := chromedp.NewContext(allocator)
	defer closePanel()
	run := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(panel, actions...); err != nil {
			t.Fatal(err)
		}
	}
	capture := func(name string) {
		t.Helper()
		if dir := os.Getenv("BOTORA_UI_SCREENSHOT_DIR"); dir != "" {
			png, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name+".png"), png, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	const password = "Synthetic-Test1!"
	const routineNav = `.global-rail [aria-label="全部定时任务"]`
	const viewFits = `document.documentElement.scrollWidth <= innerWidth &&
		document.querySelector('.global-hub-body').scrollWidth <= document.querySelector('.global-hub-body').clientWidth`
	run(setDeviceMetrics(1440, 900, false), chromedp.Navigate(origin), chromedp.WaitVisible("#setup-password"),
		chromedp.SendKeys("#setup-password", password), chromedp.SendKeys("#confirm-password", password),
		chromedp.Click(`.login form button[type="submit"]`), chromedp.WaitVisible(routineNav), chromedp.Click(routineNav),
		pollJS(`document.querySelector('.global-routines .global-hub-empty')?.textContent.includes('在 Bot 对话中') &&
			!document.querySelector('.global-routines form, .routine-create') && `+viewFits))
	capture("routine-bot-only-desktop")
	run(setDeviceMetrics(390, 844, true),
		pollJS(`innerWidth === 390 && !document.querySelector('.global-routines form, .routine-create') && `+viewFits))
	capture("routine-bot-only-mobile")
	run(setDeviceMetrics(1440, 900, false), chromedp.Click(`.global-rail [aria-label="对话"]`),
		chromedp.WaitVisible(`#chat-message`), chromedp.SendKeys(`#chat-message`, request),
		chromedp.WaitEnabled(`form.chat-compose .send-button`), chromedp.Click(`form.chat-compose .send-button`),
		pollJS(`document.querySelector('.chat-bubble.reply')?.textContent.includes('已创建定时提醒')`))
	if err := svc.ApplySettings(tasks.Options{}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	run(chromedp.Click(routineNav), pollJS(`document.querySelector('.global-routine-card')?.textContent.includes('验收提醒')`),
		setDeviceMetrics(390, 844, true),
		pollJS(`document.querySelector('.toast')?.textContent.includes('定时提醒：任务完毕')`),
		pollJS(`document.querySelector('.global-routine-card .badge')?.textContent.includes('已触发') && `+viewFits))
	capture("routine-reminder-delivered")
	run(chromedp.Click(`.global-routine-card .global-bot-chip`),
		pollJS(`Array.from(document.querySelectorAll('.chat-bubble.reply')).some(e => e.textContent.trim() === '任务完毕')`))
	thread, err := db.Conversation("b1", 0)
	if err != nil || len(thread.Turns) != 2 || thread.Turns[0].Prompt != request ||
		!thread.Turns[1].PromptDeleted || thread.Turns[1].Reply != "任务完毕" {
		t.Fatalf("unexpected reminder delivery: %+v (%v)", thread, err)
	}
}
