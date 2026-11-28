package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/fixture"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func TestChatOpensZhihuWithoutModel(t *testing.T) {
	testChatOnLiveZhihu(t, false)
}

func TestChatAgentScrollsLiveZhihu(t *testing.T) {
	testChatOnLiveZhihu(t, true)
}

func testChatOnLiveZhihu(t *testing.T, automate bool) {
	t.Helper()
	if os.Getenv("BOTORA_ZHIHU_OPEN_E2E") != "1" {
		t.Skip("set BOTORA_ZHIHU_OPEN_E2E=1 to open the actual public page in Chromium")
	}
	ctx, stop := context.WithTimeout(t.Context(), 48*time.Second)
	defer stop()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	proxy, closeProxy, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer closeProxy()
	br := browser.New(ctx, exe, proxy, time.Second)
	defer br.Close()
	var upstreamCalls atomic.Int32
	var opt tasks.Options
	if automate {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Input []json.RawMessage
				Tools []struct{ Name string }
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error("decode model request", err)
				w.WriteHeader(400)
				return
			}
			if !hasNamedTools(in.Tools, "open_public_page", "scroll_public_page", "deliver_public_result", "report_blocked") {
				t.Error("expected named browsing tools")
				w.WriteHeader(400)
				return
			}
			var last struct {
				Type, Output string
				Call         string `json:"call_id"`
			}
			if len(in.Input) > 0 && json.Unmarshal(in.Input[len(in.Input)-1], &last) == nil && last.Type == "function_call_output" {
				var observation struct{ Error string }
				if last.Call != "blocked" && json.Unmarshal([]byte(last.Output), &observation) == nil && observation.Error != "" {
					upstreamCalls.Add(1)
					args, _ := json.Marshal(map[string]string{"reason": "access", "message": "未核对到滚动后的公开内容：" + observation.Error})
					writeAssistantOutput(w, map[string]any{"type": "function_call", "call_id": "blocked", "name": "report_blocked", "arguments": string(args)})
					return
				}
				if last.Call == "blocked" {
					fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"未能核对滚动后的公开页面。"}]}]}`)
					return
				}
			}
			switch step := upstreamCalls.Add(1); step {
			case 1:
				fmt.Fprint(w, `{"status":"completed","output":[{"type":"function_call","call_id":"opened","name":"open_public_page","arguments":"{\"target\":\"https://www.zhihu.com/explore\"}"}]}`)
			case 2:
				fmt.Fprint(w, `{"status":"completed","output":[{"type":"function_call","call_id":"scrolled","name":"scroll_public_page","arguments":"{\"direction\":\"down\"}"}]}`)
			case 3:
				fmt.Fprint(w, `{"status":"completed","output":[{"type":"function_call","call_id":"delivered","name":"deliver_public_result","arguments":"{\"kind\":\"page\",\"evidence\":\"\"}"}]}`)
			case 4:
				fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已核对滚动后的公开页面。"}]}]}`)
			default:
				t.Error("unexpected model round", step)
				w.WriteHeader(400)
			}
		}))
		defer upstream.Close()
		opt.ProductionModel, err = provider.NewResponses(provider.Config{Protocol: "responses", Endpoint: upstream.URL + "/responses", Model: "local-test", APIKey: "synthetic"})
		if err != nil {
			t.Fatal(err)
		}
	}
	svc := tasks.New(ctx, db, br, opt)
	defer svc.Close()
	const origin = "http://127.0.0.1:8792"
	api := httpapi.NewApplication(db, svc, origin, "", nil)
	call := func(method, path, body string, cookie *http.Cookie, csrf string, want int, out any) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, method, origin+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: HTTP %d: %s", method, path, w.Code, w.Body)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return w
	}
	var session struct {
		CSRF     string
		ChatOpen bool `json:"chat_open"`
		Chat     bool
	}
	w := call("POST", "/api/setup", `{"password":"Synthetic-Test1!","confirm_password":"Synthetic-Test1!"}`, nil, "", 201, &session)
	cookie := w.Result().Cookies()[0]
	if !session.ChatOpen || session.Chat != automate {
		t.Fatal("unexpected chat or browser capability")
	}
	const route = "/api/bots/b1/messages"
	const target = "https://www.zhihu.com/explore"
	message := `{"text":"` + target + `","client_request_id":"open-zhihu"}`
	if automate {
		message = `{"text":"打开 ` + target + `，向下滚动并总结","client_request_id":"scroll-zhihu"}`
	}
	var task, retry store.Task
	call("POST", route, message, cookie, session.CSRF, 202, &task)
	call("POST", route, message, cookie, session.CSRF, 202, &retry)
	if !automate {
		call("POST", route, `{"text":"hi","client_request_id":"text"}`, cookie, session.CSRF, 409, nil)
		call("POST", route, `{"text":"打开知乎","client_request_id":"offline-search"}`, cookie, session.CSRF, 409, nil)
		call("POST", route, `{"text":"https://127.0.0.1/","client_request_id":"offline-unsafe"}`, cookie, session.CSRF, 409, nil)
	}
	if task.ID != retry.ID || (!automate && (task.Kind != store.KindChatBrowse || task.Site != target)) || (automate && (task.Kind != store.KindChat || task.Site != "")) {
		t.Fatal(task, retry)
	}
	for ctx.Err() == nil {
		var c store.Conversation
		call("GET", "/api/bots/b1/conversation", "", cookie, session.CSRF, 200, &c)
		if len(c.Turns) != 1 {
			t.Fatal("expected one idempotent chat turn")
		}
		turn := c.Turns[0]
		switch turn.State {
		case "succeeded":
			if turn.Browse != target || turn.Reply == "" {
				t.Fatal(turn)
			}
			var saved tasks.Workspace
			call("GET", "/api/bots/b1/workspace", "", cookie, session.CSRF, 200, &saved)
			if saved.Task != nil || len(saved.Pages) != 1 || saved.Pages[0].URL != target || saved.Selected != saved.Pages[0].ID || !saved.Takeover {
				t.Fatal("expected a saved, Bot-scoped page after completion", saved)
			}
			if automate {
				events, err := db.Events(task.ID, 0)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range events {
					if e.Type == "browse_progress" && upstreamCalls.Load() == 4 {
						t.Log(e.Message, "(scripted Responses model)")
						return
					}
				}
				t.Fatal("no verified page change or unexpected model count", upstreamCalls.Load())
			}
			t.Logf("Chromium verified the public page; saved receipt: %s (no model configured)", turn.Browse)
			return
		case "failed", "interrupted", "cancelled":
			events, err := db.Events(task.ID, 0)
			if err != nil {
				t.Fatal(turn.Message, err)
			}
			for _, event := range events {
				if strings.HasPrefix(event.Type, "browse_") {
					t.Log(event.Type, event.Message)
				}
			}
			t.Fatal(turn.Message, "model requests:", upstreamCalls.Load())
		}
		time.Sleep(125 * time.Millisecond)
	}
	t.Fatal(ctx.Err())
}

func hasNamedTools(tools []struct{ Name string }, names ...string) bool {
	for _, name := range names {
		if !slices.ContainsFunc(tools, func(tool struct{ Name string }) bool { return tool.Name == name }) {
			return false
		}
	}
	return true
}
