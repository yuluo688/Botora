package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func TestTokenUsageThroughTaskAndAPI(t *testing.T) {
	var responseCalls atomic.Int64
	var chatCalls atomic.Int64
	inFlight, finishResponse := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/responses":
			if responseCalls.Add(1) == 1 {
				_, _ = io.WriteString(w, `{"status":"completed","output":[{"type":"function_call","call_id":"progress","name":"report_task_progress","arguments":"{\"message\":\"正在整理\"}"}],"usage":{"input_tokens":100,"output_tokens":7}}`)
			} else {
				_, _ = io.WriteString(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"整理完成"}]}],"usage":{"input_tokens":"unavailable"}}`)
			}
		case "/v1/chat/completions":
			if chatCalls.Add(1) == 2 {
				close(inFlight)
				select {
				case <-finishResponse:
				case <-r.Context().Done():
					return
				}
			}
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"role":"assistant","content":"未完成"}}],"usage":{"prompt_tokens":35,"completion_tokens":12,"total_tokens":47}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	const origin = "http://127.0.0.1:8787"
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	bot, err := db.CreateBot("b2-usage", "第二个 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpdateBotModel(bot.ID, "chat", "alt-model"); err != nil {
		t.Fatal(err)
	}
	settings, opt, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{
		DefaultProvider: "resp", DefaultModel: "main-model",
		Providers: []appsettings.ModelProvider{
			{ID: "resp", Name: "默认服务", Protocol: "responses", Endpoint: upstream.URL + "/v1/responses",
				Key: "synthetic", Models: []appsettings.ProviderModel{{ID: "main-model"}}},
			{ID: "chat", Name: "另一个服务", Protocol: "chat_completions", Endpoint: upstream.URL + "/v1/chat/completions",
				Key: "synthetic", Models: []appsettings.ProviderModel{{ID: "alt-model"}}},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, opt)
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", settings)
	session := store.ID()
	if err := db.AddSession(digest(session), "csrf", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}

	call := func(method, path, body string, status int, out any) {
		t.Helper()
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cookie, Value: session})
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", "csrf")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: status %d, body %s", method, path, w.Code, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	unauthenticated := httptest.NewRecorder()
	h.ServeHTTP(unauthenticated, httptest.NewRequest("GET", origin+"/api/token-usage", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("usage available without authentication: %d", unauthenticated.Code)
	}
	call("GET", "/api/token-usage?since=-1", "", http.StatusBadRequest, nil)

	submit := func(botID, key string) store.Task {
		t.Helper()
		var task store.Task
		call("POST", "/api/bots/"+botID+"/messages", `{"text":"请整理","client_request_id":"`+key+`"}`, http.StatusAccepted, &task)
		return task
	}
	wait := func(task store.Task, state string) *store.TokenUsageTotals {
		t.Helper()
		var detail struct {
			store.Task
			Usage *store.TokenUsageTotals `json:"token_usage"`
		}
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			call("GET", "/api/tasks/"+task.ID, "", http.StatusOK, &detail)
			switch detail.State {
			case "succeeded", "failed":
				if detail.State != state {
					t.Fatalf("unexpected finished task: %+v", detail)
				}
				return detail.Usage
			}
		}
		t.Fatalf("task did not finish: %+v", detail)
		return nil
	}
	first := wait(submit("b1", "count-tool-loop"), "succeeded")
	if first == nil || first.TotalTokens != 107 || first.InputTokens != 100 || first.OutputTokens != 7 || first.Responses != 2 || first.ReportedResponses != 1 {
		t.Fatalf("tool loop usage: %+v", first)
	}
	second := wait(submit(bot.ID, "count-incomplete"), "failed")
	if second == nil || second.TotalTokens != 47 || second.Responses != 1 || second.ReportedResponses != 1 {
		t.Fatalf("usage of incomplete response: %+v", second)
	}
	var report store.TokenUsageReport
	call("GET", "/api/token-usage", "", http.StatusOK, &report)
	if report.Total.TotalTokens != 154 || report.Total.Responses != 3 || report.Total.ReportedResponses != 2 ||
		len(report.ByBot) != 2 || len(report.ByModel) != 2 ||
		report.ByModel[0].ProviderName != "默认服务" || report.ByModel[1].ModelID != "alt-model" {
		t.Fatalf("unexpected usage report: %+v", report)
	}

	active := submit(bot.ID, "disable-in-flight")
	select {
	case <-inFlight:
	case <-time.After(5 * time.Second):
		t.Fatal("model request did not start")
	}
	setUsage := func(enabled bool) {
		t.Helper()
		var current struct{ Settings appsettings.Settings }
		call("GET", "/api/settings", "", http.StatusOK, &current)
		current.Settings.TokenUsage = &enabled
		payload, err := json.Marshal(current.Settings)
		if err != nil {
			t.Fatal(err)
		}
		var saved struct {
			Session struct {
				TokenUsage *bool `json:"token_usage_enabled"`
			}
		}
		call("PUT", "/api/settings", string(payload), http.StatusOK, &saved)
		if saved.Session.TokenUsage == nil || *saved.Session.TokenUsage != enabled {
			t.Fatalf("session did not reflect usage preference: %+v", saved.Session)
		}
	}
	setUsage(false)
	close(finishResponse)
	if usage := wait(active, "failed"); usage != nil {
		t.Fatalf("disabled task returned token usage: %+v", usage)
	}
	if usage, err := db.TaskTokenUsage(t.Context(), active.ID); err != nil || usage.Responses != 0 {
		t.Fatalf("in-flight response was counted while disabled: %+v, %v", usage, err)
	}
	call("GET", "/api/token-usage", "", http.StatusForbidden, nil)

	setUsage(true)
	call("GET", "/api/token-usage", "", http.StatusOK, &report)
	if report.Total.TotalTokens != 154 || report.Total.Responses != 3 {
		t.Fatalf("toggling changed past usage: %+v", report.Total)
	}
	if usage := wait(submit(bot.ID, "usage-reenabled"), "failed"); usage == nil || usage.TotalTokens != 47 {
		t.Fatalf("re-enabled task usage: %+v", usage)
	}
}
