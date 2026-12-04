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
	"botora/internal/skill"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func TestSkillDraftReviewPublishAndRollback(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	bot, err := db.CreateBot("skill-review", "复核 Bot", "仅检查样例")
	if err != nil {
		t.Fatal(err)
	}
	finish := func(key, goal, result string) store.Task {
		t.Helper()
		if _, err := db.SubmitChat("b1", key, goal, ""); err != nil {
			t.Fatal(err)
		}
		running, err := db.Claim(ctx, "b1")
		if err != nil {
			t.Fatal(err)
		}
		done, err := db.CompleteChat(running.ID, running.Version, result)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	source := finish("skill-source", "按条目整理周报，密码是 synthetic-pw", "按状态分组，复述 synthetic-pw")
	removed := finish("skill-removed", "删除后的消息", "归纳不可用")
	if err := db.DeleteChatMessage("b1", removed.ID, "assistant"); err != nil {
		t.Fatal(err)
	}

	var drafted, trialed atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		var request struct {
			Tools []json.RawMessage `json:"tools"`
			Input []struct {
				Type   string `json:"type"`
				Output string `json:"output"`
			} `json:"input"`
		}
		if err := json.Unmarshal(raw, &request); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		body := string(raw)
		text := ""
		switch {
		case strings.Contains(body, "提炼可复用的 Skill"):
			drafted.Add(1)
			if len(request.Tools) != 0 || !strings.Contains(body, "按状态分组") || strings.Contains(body, "synthetic-pw") {
				t.Error("draft must use redacted task text without tools")
			}
			text = `{"name":"周报整理","description":"按状态整理工作周报","content":"# 输出\n第一版规则"}`
		case strings.Contains(body, "独立的文本试跑"):
			trialed.Add(1)
			if len(request.Tools) != 0 || !strings.Contains(body, "检查样例") ||
				!strings.Contains(body, "三个条目") || !strings.Contains(body, "第一版规则") ||
				strings.Contains(body, "参考答案") {
				t.Error("trial must use the selected Bot and saved sample without tools or expected output")
			}
			text = "试跑输出"
		default:
			for _, input := range request.Input {
				if input.Type != "function_call_output" {
					continue
				}
				switch {
				case strings.Contains(input.Output, "第一版规则"):
					text = "执行第一版"
				case strings.Contains(input.Output, "第二版规则"):
					text = "执行第二版"
				}
			}
			if text == "" {
				if !strings.Contains(body, skill.DraftID(source.ID)) {
					t.Error("published Skill missing from the live Bot")
					w.WriteHeader(400)
					return
				}
				args, _ := json.Marshal(map[string]string{"skill": skill.DraftID(source.ID)})
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "completed", "output": []any{map[string]string{
						"type": "function_call", "call_id": "load_skill", "name": "skill", "arguments": string(args),
					}},
				})
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed", "output": []any{map[string]any{
				"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}},
			}},
		})
	}))
	defer upstream.Close()

	const origin = "http://127.0.0.1:8787"
	initial := appsettings.Settings{
		Providers: []appsettings.ModelProvider{{ID: "test", Name: "合成模型", Protocol: "responses",
			Endpoint: upstream.URL + "/v1/responses", Key: "synthetic-key", Models: []appsettings.ProviderModel{{ID: "draft"}}}},
		DefaultProvider: "test", DefaultModel: "draft",
	}
	settings, opts, err := NewApplicationSettings(db, dir, origin, initial, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(ctx, db, nil, opts)
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", settings)
	boot := webCall(h, "POST", origin, "/api/setup", `{"password":"Synthetic-Test1!","confirm_password":"Synthetic-Test1!"}`, nil, "")
	if boot.Code != 201 {
		t.Fatalf("setup: %d %s", boot.Code, boot.Body)
	}
	cookie := boot.Result().Cookies()[0]
	var auth struct{ CSRF string }
	if err := json.Unmarshal(boot.Body.Bytes(), &auth); err != nil {
		t.Fatal(err)
	}
	call := func(method, path, payload string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := webCall(h, method, origin, path, payload, cookie, auth.CSRF)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body)
		}
		return w
	}
	read := func(w *httptest.ResponseRecorder) skillDraftView {
		t.Helper()
		var v skillDraftView
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	payload := func(value any) string {
		data, _ := json.Marshal(value)
		return string(data)
	}
	create := "/api/tasks/" + source.ID + "/skill-draft"
	base := "/api/skill-drafts/" + source.ID
	if got := webCall(h, "POST", origin, create, "", cookie, ""); got.Code != 403 {
		t.Fatalf("mutation without CSRF got %d", got.Code)
	}
	call("POST", "/api/tasks/"+removed.ID+"/skill-draft", "", 409)
	task := call("GET", "/api/tasks/"+source.ID, "", 200)
	if !strings.Contains(task.Body.String(), `"can_draft_skill":true`) {
		t.Fatal("completed task did not expose the draft entry")
	}
	v := read(call("POST", create, "", 200))
	call("POST", create, "", 200)
	if drafted.Load() != 1 || v.Draft.Revision != 1 || !strings.Contains(v.Diff, "+第一版规则") {
		t.Fatalf("draft must persist idempotently and include a diff: %+v", v)
	}
	samples := []store.SkillExample{{Name: "小样例", Input: "三个条目", Expected: "参考答案"}}
	edit := func(revision int, markdown string) string {
		return payload(map[string]any{"revision": revision, "markdown": markdown, "examples": samples})
	}
	v = read(call("PUT", base, edit(1, v.Draft.Markdown), 200))
	call("PUT", base, edit(1, v.Draft.Markdown), 409)
	saved := read(call("GET", base, "", 200))
	if len(saved.Draft.Examples) != 1 || saved.Draft.Examples[0] != samples[0] {
		t.Fatalf("saved examples missing: %+v", saved.Draft.Examples)
	}
	trial := call("POST", base+"/trial", `{"revision":2,"bot_id":"`+bot.ID+`","example":0}`, 200)
	if trialed.Load() != 1 || !strings.Contains(trial.Body.String(), "试跑输出") ||
		!strings.Contains(trial.Body.String(), samples[0].Expected) {
		t.Fatalf("unexpected trial result: %s", trial.Body)
	}
	publish := func(revision int, targets ...store.SkillBinding) string {
		return payload(map[string]any{"revision": revision, "targets": targets})
	}
	v = read(call("POST", base+"/publish", publish(2, store.SkillBinding{BotID: "b1"}, store.SkillBinding{BotID: bot.ID}), 200))
	if len(v.Versions) != 1 || v.Draft.Bindings["b1"] != 1 || v.Draft.Bindings[bot.ID] != 1 {
		t.Fatalf("v1 binding incorrect: %+v", v)
	}
	v = read(call("PUT", base, edit(2, strings.ReplaceAll(v.Draft.Markdown, "第一版", "第二版")), 200))
	if !strings.Contains(v.Diff, "-第一版规则") || !strings.Contains(v.Diff, "+第二版规则") {
		t.Fatalf("v2 diff incorrect: %s", v.Diff)
	}
	call("POST", base+"/publish", publish(3, store.SkillBinding{BotID: "b1", Version: 1}, store.SkillBinding{BotID: "missing"}), 409)
	v = read(call("GET", base, "", 200))
	if v.Draft.LatestVersion != 1 || v.Draft.Bindings["b1"] != 1 {
		t.Fatal("publish partially applied despite the invalid target")
	}
	v = read(call("POST", base+"/publish", publish(3, store.SkillBinding{BotID: "b1", Version: 1}), 200))
	call("POST", base+"/publish", publish(3, store.SkillBinding{BotID: "b1", Version: 1}), 200)
	if len(v.Versions) != 2 || v.Draft.Bindings["b1"] != 2 || v.Draft.Bindings[bot.ID] != 1 {
		t.Fatalf("v2 updated the wrong Bot: %+v", v)
	}
	oldVersion := call("GET", base+"/versions/1", "", 200)
	if !strings.Contains(oldVersion.Body.String(), "第一版规则") {
		t.Fatal("v1 content changed")
	}

	execute := func(botID, key, want string) {
		t.Helper()
		job, err := svc.SubmitMessage(botID, "", key, "用发布的 Skill 完成任务", nil, nil, true, "")
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			current, err := db.Task(job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if current.State == "succeeded" {
				reply, err := db.ChatReply(job.ID)
				if err != nil || reply != want {
					t.Fatalf("Bot %s used the wrong Skill: %q (%v)", botID, reply, err)
				}
				return
			}
			if current.State == "failed" {
				t.Fatalf("Bot %s failed: %s", botID, current.Message)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("Bot %s did not finish", botID)
	}
	execute("b1", "skill-live-v2", "执行第二版")
	execute(bot.ID, "skill-live-v1", "执行第一版")
	call("PUT", base+"/bindings/b1", `{"current":2,"version":1}`, 200)
	execute("b1", "skill-rollback", "执行第一版")
}
