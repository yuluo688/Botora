package e2e_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

// The upstream is scripted: real HTTP product queue, Eino, searches and
// Chromium, but not evidence of a production model's language understanding.
func TestGeneralPublicWebThroughChat(t *testing.T) {
	if os.Getenv("BOTORA_GENERAL_WEB_E2E") != "1" {
		t.Skip("set BOTORA_GENERAL_WEB_E2E=1 for live web navigation with a scripted model")
	}
	for _, tc := range []struct {
		name, prompt, query, index, host, pathPrefix string
		blocked                                      bool
	}{
		{"named-site", "我想看看 Bilibili 官网长什么样", "Bilibili", "bing", "www.bilibili.com", "/", false},
		{"real-post", "去微博找一条帖子", "微博", "bing", "www.weibo.com", "/", true},
		{"follow", "打开抖音关注曲奇菌", "抖音 曲奇菌", "360", "www.douyin.com", "/user/", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
			defer cancel()
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Keep tool output and the raw prompt visible to the test model.
				var payload struct {
					Input []map[string]any
					Tools []struct{ Name string }
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !hasNamedTools(payload.Tools, "search_public_web", "open_public_page", "deliver_public_result", "report_blocked") {
					t.Error("expected the generic assistant tools", err)
					w.WriteHeader(400)
					return
				}
				var prompt, step, output string
				for _, item := range payload.Input {
					if item["role"] == "user" {
						prompt, _ = item["content"].(string)
					}
					if item["type"] == "function_call_output" {
						step, _ = item["call_id"].(string)
						output, _ = item["output"].(string)
					}
				}
				if prompt != tc.prompt {
					t.Error("model did not receive the original prompt", prompt)
					w.WriteHeader(400)
					return
				}
				toolCall := func(id, name string, args map[string]string) {
					b, _ := json.Marshal(args)
					writeAssistantOutput(w, map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": string(b)})
				}
				switch step {
				case "":
					toolCall("search", "search_public_web", map[string]string{"query": tc.query, "index": tc.index})
				case "search":
					var results struct {
						Candidates []struct {
							ID    string
							URL   string `json:"candidate_url"`
							Title string `json:"untrusted_title"`
						} `json:"untrusted_candidates"`
					}
					_ = json.Unmarshal([]byte(output), &results)
					for _, c := range results.Candidates {
						u, err := url.Parse(c.URL)
						if err == nil && u.Hostname() == tc.host && strings.HasPrefix(u.Path, tc.pathPrefix) && (tc.name != "follow" || strings.Contains(c.Title, "曲奇菌")) {
							toolCall("open", "open_public_page", map[string]string{"target": c.ID})
							return
						}
					}
					t.Error("no usable live search candidate", output)
					w.WriteHeader(400)
				case "open":
					if tc.blocked {
						var observation map[string]string
						_ = json.Unmarshal([]byte(output), &observation)
						if tc.name == "real-post" && !strings.Contains(observation["error"], "访客验证") {
							t.Error("expected Weibo public-access gate", output)
						}
						if tc.name == "follow" {
							toolCall("blocked", "report_blocked", map[string]string{"reason": "unsupported", "message": "抖音账号主页尚未核对，当前没有关注工具，未执行关注。"})
						} else {
							toolCall("blocked", "report_blocked", map[string]string{"reason": "access", "message": "未核对到原帖及正文。"})
						}
						return
					}
					if !strings.Contains(output, "observed_url") {
						t.Error("expected a Chromium observation", output)
					}
					toolCall("deliver", "deliver_public_result", map[string]string{"kind": "page", "evidence": ""})
				case "deliver", "blocked":
					writeAssistantOutput(w, map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "处理结束"}}})
				default:
					t.Error("unexpected model round", step)
					w.WriteHeader(400)
				}
			}))
			defer upstream.Close()
			m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Protocol: "responses", Model: "scripted", APIKey: "synthetic"})
			if err != nil {
				t.Fatal(err)
			}
			db, err := teststore.OpenWithBot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
			if err != nil {
				t.Fatal(err)
			}
			br := browser.New(ctx, exe, "", time.Second)
			defer br.Close()
			svc := tasks.New(ctx, db, br, tasks.Options{ProductionModel: m})
			defer svc.Close()
			const origin = "http://127.0.0.1:8792"
			h := httpapi.NewApplication(db, svc, origin, "", nil)
			var auth struct{ CSRF string }
			var session *http.Cookie
			call := func(method, route, body string, want int, out any) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequestWithContext(ctx, method, origin+route, strings.NewReader(body))
				r.RemoteAddr = "127.0.0.1:1234"
				r.Header.Set("Origin", origin)
				r.Header.Set("X-CSRF-Token", auth.CSRF)
				if session != nil {
					r.AddCookie(session)
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != want || json.Unmarshal(w.Body.Bytes(), out) != nil {
					t.Fatalf("%s: HTTP %d: %s", route, w.Code, w.Body)
				}
				return w
			}
			w := call("POST", "/api/setup", `{"password":"Synthetic-Test1!","confirm_password":"Synthetic-Test1!"}`, 201, &auth)
			session = w.Result().Cookies()[0]
			body, _ := json.Marshal(map[string]string{"text": tc.prompt, "client_request_id": tc.name})
			var task store.Task
			call("POST", "/api/bots/b1/messages", string(body), 202, &task)
			if task.Kind != store.KindChat || task.Site != "" || task.Goal != tc.prompt {
				t.Fatal("request was routed before model selection", task)
			}
			for ctx.Err() == nil {
				var detail struct {
					store.Task
					Reply  string
					URL    string        `json:"browse_artifact_url"`
					Events []store.Event `json:"recent_events"`
				}
				call("GET", "/api/tasks/"+task.ID, "", 200, &detail)
				if detail.State == "running" || detail.State == "queued" {
					time.Sleep(100 * time.Millisecond)
					continue
				}
				var searched, opened bool
				for _, e := range detail.Events {
					searched = searched || e.Type == "web_search"
					opened = opened || e.Type == "public_ready" || e.Type == "browse_error"
					if e.Type == "web_result" || e.Type == "browse_error" {
						t.Log(e.Message)
					}
				}
				if !searched || !opened {
					t.Fatal("missing real search or navigation", detail)
				}
				if tc.blocked {
					if detail.State != "failed" || detail.URL != "" || detail.Reply != "处理结束" || (tc.name == "follow" && !strings.Contains(detail.Message, "未执行关注")) {
						t.Fatal(detail)
					}
				} else if detail.State != "succeeded" || !strings.HasPrefix(detail.URL, "https://"+tc.host+"/") || detail.Reply == "" {
					t.Fatal(detail)
				}
				var same store.Task
				call("POST", "/api/bots/b1/messages", string(body), 202, &same)
				if same.ID != task.ID || same.Site != "" || same.State != detail.State {
					t.Fatal("evidence should not mutate queued input", same)
				}
				t.Log(detail.State, detail.Message, detail.URL)
				return
			}
			t.Fatal(ctx.Err())
		})
	}
}

func writeAssistantOutput(w http.ResponseWriter, item map[string]any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{item}})
}
