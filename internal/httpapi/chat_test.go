package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func TestExplicitVisitDoesNotSucceedOnRepeatedUnverifiedAnswer(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已打开网站"}]}]}`)
	}))
	defer upstream.Close()
	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Model: "test", Protocol: "responses", APIKey: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const session = "012345678901234567890123456789012345678901234567"
	if err := db.AddSession(digest(session), "csrf", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, new(browser.Manager), tasks.Options{ProductionModel: m, WorkspaceProfiles: new(browser.Profiles)})
	defer svc.Close()
	h := NewApplication(db, svc, "http://127.0.0.1:8787", "", nil)
	r := httptest.NewRequest("POST", "http://127.0.0.1:8787/api/bots/b1/messages", strings.NewReader(`{"text":"请打开 https://example.org/ 读取标题","client_request_id":"retry-visit"}`))
	r.AddCookie(&http.Cookie{Name: cookie, Value: session})
	r.Header.Set("Origin", "http://127.0.0.1:8787")
	r.Header.Set("X-CSRF-Token", "csrf")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted {
		t.Fatal(w.Code, w.Body.String())
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		conversation, err := db.Conversation("b1", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(conversation.Turns) == 1 && conversation.Turns[0].State == "failed" {
			turn := conversation.Turns[0]
			if calls.Load() != 2 || turn.Browse != "" || strings.Contains(turn.Reply, "已打开") || !strings.Contains(turn.Message, "未执行网页访问") {
				t.Fatalf("unverified answer was accepted: calls=%d turn=%+v", calls.Load(), turn)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("task did not fail after the bounded retry")
}

func TestChatThroughHTTPQueueAndResponses(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const key, session = "synthetic-provider-key", "012345678901234567890123456789012345678901234567"
	arrivals := make(chan string, 8)
	batch := make(chan struct{})
	cancelArrived, cancelDone := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model string
			Store bool
			Tools []struct{ Name string }
			Input []struct{ Role, Content string }
		}
		decodeErr := json.NewDecoder(r.Body).Decode(&in)
		expectedTools := map[string]bool{
			"report_task_progress":   true,
			"request_user_input":     true,
			"create_botora_schedule": true,
			"list_botora_schedules":  true,
			"get_host_status":        true,
			"host_list":              true,
			"host_glob":              true,
			"host_grep":              true,
			"host_read":              true,
			"host_write":             true,
			"host_edit":              true,
			"host_exec":              true,
			"host_screen":            true,
			"host_mouse":             true,
			"host_keyboard":          true,
			"host_windows":           true,
			"host_launch":            true,
			"host_clipboard":         true,
			"host_file_manage":       true,
			"host_attach_file":       true,
			"host_process":           true,
			"host_background":        true,
			"request_host_takeover":  true,
			"attach_text_file":       true,
			"list_workspace_files":   true,
			"read_workspace_text":    true,
			"attach_workspace_file":  true,
			"list_collaborator_bots": true,
			"ask_other_bot":          true,
			"delegate_to_bot":        true,
			"create_bot":             true,
			"update_bot":             true,
			"delete_bot":             true,
			"create_group":           true,
			"delete_group":           true,
			"get_delegated_task":     true,
			"report_blocked":         true,
			"memory_search":          true,
			"memory_save":            true,
			"memory_manage":          true,
		}
		validTools := len(in.Tools) == len(expectedTools)
		for _, tool := range in.Tools {
			if !expectedTools[tool.Name] {
				validTools = false
			}
			delete(expectedTools, tool.Name)
		}
		validTools = validTools && len(expectedTools) == 0
		if r.Header.Get("Authorization") != "Bearer "+key || decodeErr != nil || in.Model != "prod-test" || in.Store || !validTools || len(in.Input) == 0 {
			t.Error("text chat did not use the expected provider, model or tool scope")
			w.WriteHeader(400)
			return
		}
		last := in.Input[len(in.Input)-1]
		if last.Role != "user" {
			t.Error("provider input must end with the submitted user turn")
		}
		switch last.Content {
		case "第一路", "第二路", "第三路", "第四路":
			arrivals <- last.Content
			select {
			case <-batch:
			case <-r.Context().Done():
				return
			}
		case "续问":
			var previousPrompt, previousAnswer, role bool
			for _, item := range in.Input {
				if strings.Contains(item.Content, "第二路") || strings.Contains(item.Content, "第三路") || strings.Contains(item.Content, "稍后排队") {
					t.Error("another Bot or future turn leaked into chat context")
				}
				previousPrompt = previousPrompt || (item.Role == "user" && item.Content == "第一路")
				previousAnswer = previousAnswer || (item.Role == "assistant" && item.Content == "回执：第一路")
				role = role || (item.Role == "system" && strings.Contains(item.Content, "整理中文摘要"))
			}
			if !previousPrompt || !previousAnswer || !role {
				t.Errorf("follow-up did not contain recent turns and role: %+v", in.Input)
			}
		case "取消这条":
			close(cancelArrived)
			select {
			case <-r.Context().Done():
				close(cancelDone)
			case <-time.After(5 * time.Second):
				t.Error("running model request was not cancelled")
			}
			return
		case "接口限流":
			http.Error(w, "upstream secret body", 429)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{
			map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "回执：" + last.Content}}},
		}})
	}))
	defer upstream.Close()
	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Model: "prod-test", Protocol: "responses", APIKey: key, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"Second", "Third"} {
		if _, err = db.CreateBot(name, name, ""); err != nil {
			t.Fatal(err)
		}
	}
	const csrf = "synthetic-csrf"
	if err = db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	// Nil browser makes accidental Chromium startup in text mode fail the test.
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	defer svc.Close()
	handler := NewApplication(db, svc, origin, "", nil)
	call := func(h http.Handler, method, path, body string, authed bool, antiForgery string, status int, out any) string {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		if authed {
			r.AddCookie(&http.Cookie{Name: cookie, Value: session})
			r.Header.Set("Origin", origin)
			r.Header.Set("X-CSRF-Token", antiForgery)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got HTTP %d, expected %d (%s)", method, path, w.Code, status, w.Body)
		}
		if out != nil && json.NewDecoder(bytes.NewReader(w.Body.Bytes())).Decode(out) != nil {
			t.Fatal("invalid JSON from " + path)
		}
		return w.Body.String()
	}
	const route = "/api/bots/b1/messages"
	const first = `{"text":"第一路","client_request_id":"first"}`
	call(handler, "GET", "/api/bots/b1/conversation", "", false, "", 401, nil)
	call(handler, "GET", "/api/sites", "", true, csrf, 404, nil)
	call(handler, "POST", route, first, true, "wrong", 403, nil)
	call(NewApplication(db, nil, origin, "", nil), "POST", route, first, true, csrf, 409, nil)
	call(handler, "POST", route, `{"text":"浏览","client_request_id":"unused","site":"zhihu"}`, true, csrf, 400, nil)
	call(handler, "POST", route, `{"text":"浏览","client_request_id":"unused","site":"http://127.0.0.1"}`, true, csrf, 400, nil)
	call(handler, "PATCH", "/api/bots/b1", `{"name":"研究 Bot","role":"整理中文摘要"}`, true, csrf, 200, nil)
	var firstTask, retry store.Task
	call(handler, "POST", route, first, true, csrf, 202, &firstTask)
	call(handler, "POST", route, first, true, csrf, 202, &retry)
	if firstTask.ID != retry.ID || firstTask.Kind != store.KindChat {
		t.Fatalf("task was not idempotent: %+v / %+v", firstTask, retry)
	}
	call(handler, "POST", "/api/bots/b2/messages", first, true, csrf, 409, nil)
	call(handler, "POST", "/api/bots/b2/messages", `{"text":"第二路","client_request_id":"second"}`, true, csrf, 202, nil)
	call(handler, "POST", "/api/bots/b3/messages", `{"text":"第三路","client_request_id":"third"}`, true, csrf, 202, nil)
	seen := map[string]bool{}
	for range 3 {
		select {
		case msg := <-arrivals:
			seen[msg] = true
		case <-time.After(4 * time.Second):
			t.Fatal("three Bots did not concurrently reach the model", seen)
		}
	}
	if len(seen) != 3 {
		t.Fatal("not all three independent Bots reached the model", seen)
	}
	// Independent messages use the normal worker queue even while b1 is active.
	call(handler, "POST", route, `{"text":"续问","client_request_id":"next","new_task":true}`, true, csrf, 202, nil)
	call(handler, "POST", route, `{"text":"稍后排队","client_request_id":"later","new_task":true}`, true, csrf, 202, nil)
	const create = `{"name":"第四个 Bot","role":"独立工作","client_request_id":"fourth-bot"}`
	var fourth, same store.Bot
	call(handler, "POST", "/api/bots", create, false, "", 401, nil)
	call(handler, "POST", "/api/bots", create, true, "wrong", 403, nil)
	call(handler, "POST", "/api/bots", create, true, csrf, 201, &fourth)
	call(handler, "POST", "/api/bots", create, true, csrf, 201, &same)
	call(handler, "POST", "/api/bots", strings.Replace(create, "独立工作", "新分工", 1), true, csrf, 409, nil)
	if fourth.ID != "b4" || same.ID != fourth.ID || same.Role != "独立工作" {
		t.Fatalf("Bot creation is not persistent and idempotent: %+v / %+v", fourth, same)
	}
	var fourthTask store.Task
	call(handler, "POST", "/api/bots/b4/messages", `{"text":"第四路","client_request_id":"fourth-task"}`, true, csrf, 202, &fourthTask)
	select {
	case msg := <-arrivals:
		if msg != "第四路" {
			t.Fatalf("unexpected fourth arrival %q", msg)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("fourth Bot did not run concurrently without a worker cap")
	}
	var nextQueued store.Task
	for _, item := range func() []store.Task {
		var p store.TaskPage
		call(handler, "GET", "/api/bots/b1/tasks", "", true, csrf, 200, &p)
		return p.Tasks
	}() {
		if item.Goal == "续问" {
			nextQueued = item
		}
	}
	if nextQueued.State != "queued" {
		t.Fatalf("same-Bot follow-up did not stay queued while b1 ran: %+v", nextQueued)
	}
	var usage struct {
		Usage tasks.Usage `json:"limits_and_usage"`
	}
	call(handler, "GET", "/api/runtime", "", false, "", 401, nil)
	call(handler, "GET", "/api/runtime", "", true, csrf, 200, &usage)
	if usage.Usage.WorkerLimit != 0 || usage.Usage.BrowserLimit != 0 || usage.Usage.ModelLimit != 0 || usage.Usage.ActiveTasks != 4 || usage.Usage.ModelRequests != 4 || usage.Usage.BrowserSessions != 0 {
		t.Fatalf("unexpected runtime counters: %+v", usage.Usage)
	}
	var detail struct {
		Actions []string `json:"allowed_actions"`
	}
	call(handler, "GET", "/api/tasks/"+firstTask.ID, "", true, csrf, 200, &detail)
	call(handler, "GET", "/api/tasks/"+firstTask.ID+"/screen", "", false, "", 401, nil)
	call(handler, "GET", "/api/tasks/"+firstTask.ID+"/screen", "", true, csrf, 204, nil)
	if strings.Join(detail.Actions, ",") != "cancel" {
		t.Fatal("text task should not offer browser takeover", detail.Actions)
	}
	close(batch) // No client connection or polling is needed for tasks to run.
	await := func(bot string, replies int) store.Conversation {
		t.Helper()
		for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
			var c store.Conversation
			call(handler, "GET", "/api/bots/"+bot+"/conversation", "", true, csrf, 200, &c)
			if len(c.Turns) == replies && c.Turns[replies-1].Reply != "" {
				return c
			}
		}
		t.Fatal("did not receive saved replies for " + bot)
		return store.Conversation{}
	}
	thread := await("b1", 3)
	if thread.Turns[0].Reply != "回执：第一路" || thread.Turns[1].Reply != "回执：续问" || await("b2", 1).Turns[0].Reply != "回执：第二路" || await("b3", 1).Turns[0].Reply != "回执：第三路" {
		t.Fatal("replies did not match their tasks")
	}
	if c := await("b4", 2); c.Turns[0].Prompt != "" || !strings.Contains(c.Turns[0].Reply, "独立工作") || c.Turns[1].Reply != "回执：第四路" {
		t.Fatal("the next available worker did not run the new Bot", c)
	}
	es, _ := db.Events(firstTask.ID, 0)
	for _, e := range es {
		if strings.Contains(e.Message, "第一路") {
			t.Fatal("conversation content leaked into general events")
		}
	}
	var toCancel, failed store.Task
	call(handler, "POST", route, `{"text":"取消这条","client_request_id":"cancel"}`, true, csrf, 202, &toCancel)
	select {
	case <-cancelArrived:
	case <-time.After(4 * time.Second):
		t.Fatal("cancellable model request not started")
	}
	call(handler, "GET", "/api/tasks/"+toCancel.ID, "", true, csrf, 200, &toCancel)
	b, _ := json.Marshal(map[string]int{"version": toCancel.Version})
	call(handler, "POST", "/api/tasks/"+toCancel.ID+"/cancel", string(b), true, csrf, 200, &toCancel)
	select {
	case <-cancelDone:
	case <-time.After(4 * time.Second):
		t.Fatal("cancel was not propagated to the provider")
	}
	call(handler, "POST", route, `{"text":"接口限流","client_request_id":"error"}`, true, csrf, 202, &failed)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && failed.State != "failed"; time.Sleep(25 * time.Millisecond) {
		call(handler, "GET", "/api/tasks/"+failed.ID, "", true, csrf, 200, &failed)
	}
	if failed.State != "failed" || !strings.Contains(failed.Message, "429") || strings.Contains(failed.Message, "secret") {
		t.Fatalf("failed to report sanitized upstream status: %+v", failed)
	}
	// Read from a separate DB connection as a new control plane would on restart.
	reopened, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var after store.Conversation
	call(NewApplication(reopened, nil, origin, "", nil), "GET", "/api/bots/b1/conversation", "", true, "", 200, &after)
	if after.ID != thread.ID || len(after.Turns) != 5 || after.Turns[3].State != "cancelled" || after.Turns[3].Reply != "" || after.Turns[4].Reply != "" {
		t.Fatalf("persisted conversation, cancellation or failure incorrect: %+v", after)
	}
}

func TestAssistantClarificationSurvivesUncompletedAction(t *testing.T) {
	const origin, session, csrf = "http://127.0.0.1:8792", "012345678901234567890123456789012345678901234567", "test-csrf"
	const first, next = "帮我做这件事", "不用执行了，帮我起草一段说明"
	const legacyPrompt, legacyStatus = "打开微博找一个你喜欢的帖子描述给我", "微博页面触发登录或访客验证，未能读取帖子正文。"
	const why, explanation = "为啥会失败", "微博要求登录或验证访客，所以我没读到帖子正文。"
	const recall, oldFact = "老规矩叫什么？", "约定代号：纸鹤"
	const restartQuestion = "把之前定好的名字告诉我，不用再翻。"
	const reply = "我还没执行。你想让我先起草说明吗？"
	const draft = "## 说明\n\n- 这件事尚未执行。"
	longReply := strings.Repeat("长答复。", 500) + "答复末尾不能截掉"
	var summaryCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		output := func(item map[string]any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{item}})
		}
		var in struct {
			Model string
			Tools []json.RawMessage
			Input []struct {
				Role, Content, Type, Output string
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Input) == 0 {
			t.Error("missing model input", err)
			w.WriteHeader(400)
			return
		}
		last := in.Input[len(in.Input)-1]
		text := reply
		switch {
		case len(in.Input) == 2 && strings.Contains(in.Input[0].Content, "维护同一对话的简短历史整理"):
			var batch struct {
				Previous string
				Turns    []store.ChatTurn
			}
			if len(in.Tools) != 0 || json.Unmarshal([]byte(last.Content), &batch) != nil || len(batch.Turns) == 0 ||
				!strings.Contains(last.Content, oldFact) || strings.Contains(last.Content, "私有结果") || strings.Contains(last.Content, "别的 Bot") ||
				strings.Contains(last.Content, recall) || strings.Contains(last.Content, restartQuestion) {
				t.Error("invalid summary scope")
				w.WriteHeader(400)
				return
			}
			if summaryCalls.Add(1) > 1 {
				if batch.Previous != oldFact {
					t.Error("a later compaction lost the committed summary")
				}
				http.Error(w, "synthetic compaction outage", 503)
				return
			}
			text = oldFact
		case last.Role == "user" && last.Content == why:
			var oldReply, lastRequest, recordedFailure bool
			for i, item := range in.Input {
				oldReply = oldReply || (item.Role == "assistant" && item.Content == longReply)
				lastRequest = lastRequest || (item.Role == "user" && item.Content == legacyPrompt)
				recordedFailure = recordedFailure || (i > 0 && in.Input[i-1].Content == legacyPrompt && item.Role == "assistant" && strings.Contains(item.Content, legacyStatus))
			}
			if !oldReply || !lastRequest || !recordedFailure {
				t.Error("lost legacy failure or complete reply from more than four turns ago")
				w.WriteHeader(400)
				return
			}
			text = explanation
		case last.Role == "user" && (last.Content == recall || last.Content == restartQuestion):
			if last.Content == restartQuestion && in.Model != "replacement" {
				t.Error("long conversation did not continue on the replacement model")
			}
			var summarized, recent bool
			for _, item := range in.Input {
				if strings.HasPrefix(item.Content, "[较早对话的整理") && strings.Contains(item.Content, oldFact) {
					summarized = true
				} else if (strings.Contains(item.Content, oldFact) && last.Content == recall) || strings.Contains(item.Content, "私有结果") || strings.Contains(item.Content, "别的 Bot") {
					t.Error("initial long context contained uncompacted or private history")
				}
				recent = recent || item.Role == "assistant" && item.Content == longReply
			}
			if !summarized || !recent {
				t.Error("long context omitted the summary or recent intact turns")
			}
			if last.Content == restartQuestion {
				text = oldFact
				break
			}
			output(map[string]any{"type": "function_call", "call_id": "recall", "name": "search_conversation", "arguments": `{"query":"约定代号"}`})
			return
		case last.Type == "function_call_output" && strings.Contains(last.Output, "conversation_matches"):
			if !strings.Contains(last.Output, oldFact) || strings.Contains(last.Output, "别的 Bot") {
				t.Error("history lookup missed the fact or crossed its conversation boundary")
				w.WriteHeader(400)
				return
			}
			text = oldFact
		case last.Role == "user" && last.Content == first:
			output(map[string]any{"type": "function_call", "call_id": "blocked", "name": "report_blocked", "arguments": `{"reason":"unsupported","message":"没有执行工具。"}`})
			return
		case last.Type == "function_call_output" && last.Output == `{"blocked":true}`:
		case last.Role == "user" && last.Content == next:
			var sawQuestion, sawReply bool
			for _, item := range in.Input {
				sawQuestion = sawQuestion || (item.Role == "user" && item.Content == first)
				sawReply = sawReply || (item.Role == "assistant" && item.Content == reply)
			}
			if !sawQuestion || !sawReply {
				t.Error("the model lost the clarification after a blocked action")
			}
			text = draft
		default:
			t.Error("unexpected model input role/type", last.Role, last.Type)
			w.WriteHeader(400)
			return
		}
		output(map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": text}}})
	}))
	defer upstream.Close()
	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Protocol: "responses", Model: "synthetic", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	seed := func(bot, key, prompt, answer, status string) {
		t.Helper()
		job, err := db.SubmitChat(bot, key, prompt, "")
		if err != nil {
			t.Fatal(err)
		}
		job, err = db.Claim(t.Context(), job.BotID)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case status != "":
			_, err = db.Transition(job.ID, job.Version, "failed", status)
		default:
			_, err = db.CompleteChat(job.ID, job.Version, answer)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	seed("b1", "old-fact", "记住我们的约定", oldFact+"；"+longReply, "")
	for i := 0; i < 6; i++ {
		seed("b1", "legacy-"+string(rune('a'+i)), "随便聊一句", longReply, "")
	}
	seed("b1", "legacy-failure", legacyPrompt, "", legacyStatus)
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	defer func() { svc.Close() }()
	h := NewApplication(db, svc, origin, "", nil)
	call := func(method, path, body string, code int, out any) {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: cookie, Value: session})
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code || json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatalf("%s: %d: %s", path, w.Code, w.Body)
		}
	}
	check := func(key, prompt, wantReply, state string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"client_request_id": key, "text": prompt})
		var submitted store.Task
		call("POST", "/api/bots/b1/messages", string(body), 202, &submitted)
		var detail struct {
			store.Task
			Reply  string
			Browse string `json:"browse_artifact_url"`
		}
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			call("GET", "/api/tasks/"+submitted.ID, "", 200, &detail)
			if detail.State == "failed" || detail.State == "succeeded" {
				break
			}
		}
		if detail.State != state || detail.Reply != wantReply || detail.Browse != "" {
			t.Fatal("reply or task status was replaced", detail)
		}
	}
	check("why", why, explanation, "succeeded")
	check("action", first, reply, "failed")
	check("follow-up", next, draft, "succeeded")
	var c store.Conversation
	call("GET", "/api/bots/b1/conversation", "", 200, &c)
	if len(c.Turns) != 11 || c.Turns[8].Reply != explanation || c.Turns[9].Reply != reply || c.Turns[10].Reply != draft {
		t.Fatal("the chat did not preserve both model replies", c)
	}
	if _, err := db.CreateBot("second-bot", "Second", ""); err != nil {
		t.Fatal(err)
	}
	// Seed directly only with the queue stopped so a worker cannot claim the
	// synthetic history between SubmitChat and the test's own Claim.
	svc.Close()
	seed("b2", "foreign", "约定代号", "别的 Bot", "")
	for i := 0; i < 15; i++ {
		seed("b1", "filler-"+string(rune('a'+i)), "继续聊天", longReply, "")
	}
	svc = tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	h = NewApplication(db, svc, origin, "", nil)
	check("recall", recall, oldFact, "succeeded")
	if summaryCalls.Load() < 1 {
		t.Fatal("long history was not summarized automatically")
	}
	svc.Close()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Add one complete recent turn so that the retained window shifts forward.
	// The next compaction fails; the previously committed summary is still used.
	seed("b1", "extra-filler", "继续聊天", longReply, "")
	replacement, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Protocol: "responses", Model: "replacement", APIKey: "test", ContextTokens: 65536})
	if err != nil {
		t.Fatal(err)
	}
	svc = tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: replacement})
	h = NewApplication(db, svc, origin, "", nil)
	check("recall-after-restart", restartQuestion, oldFact, "succeeded")
	if summaryCalls.Load() < 2 {
		t.Fatal("failed incremental compaction was not exercised")
	}
}

func TestChatRejectsMalformedAndUnknownBot(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin = "http://127.0.0.1:8787"
	const session, csrf = "012345678901234567890123456789012345678901234567", "csrf"
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	h := NewApplication(db, nil, origin, "", nil)
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "b1/conversation?before=-1", "", 400},
		{"GET", "unknown/conversation", "", 404},
		{"PATCH", "unknown", `{"name":"新名字"}`, 404},
		{"POST", "b1/messages", `{"text":"hello","client_request_id":"a","capabilities":["host"]}`, 400},
		{"POST", "b1/messages", `{"text":"bad\u0000msg","client_request_id":"a"}`, 400},
	} {
		r := httptest.NewRequest(tc.method, origin+"/api/bots/"+tc.path, strings.NewReader(tc.body))
		r.AddCookie(&http.Cookie{Name: cookie, Value: session})
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		b, _ := io.ReadAll(w.Result().Body)
		if w.Code != tc.status {
			t.Errorf("%s %s: got %d want %d (%s)", tc.method, tc.path, w.Code, tc.status, b)
		}
	}

	// Verify long messages (>1000 chars) pass input validation instead of failing 400
	longMsg := `{"text":"` + strings.Repeat("你", 5000) + `","client_request_id":"long-chat-1"}`
	reqLong := httptest.NewRequest("POST", origin+"/api/bots/b1/messages", strings.NewReader(longMsg))
	reqLong.AddCookie(&http.Cookie{Name: cookie, Value: session})
	reqLong.Header.Set("Origin", origin)
	reqLong.Header.Set("X-CSRF-Token", csrf)
	recLong := httptest.NewRecorder()
	h.ServeHTTP(recLong, reqLong)
	if recLong.Code == 400 {
		t.Fatalf("long 1-on-1 message unexpectedly rejected with 400: %s", recLong.Body.String())
	}
}

func TestRegenerateChatMessageInPlaceThroughHTTP(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const key, session, csrf = "synthetic-key", "012345678901234567890123456789012345678901234567", "csrf"
	var callNum atomic.Int32
	var sawFutureInFirstTurnRegen atomic.Bool
	var sawTwoSamePrompts atomic.Bool

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Input []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(400)
			return
		}
		n := callNum.Add(1)
		last := in.Input[len(in.Input)-1]
		user111Count := 0
		for _, item := range in.Input {
			if item.Role == "user" && item.Content == "111" {
				user111Count++
			}
		}
		if user111Count > 1 {
			sawTwoSamePrompts.Store(true)
		}
		if last.Content == "111" {
			for _, item := range in.Input {
				if strings.Contains(item.Content, "222") {
					sawFutureInFirstTurnRegen.Store(true)
				}
			}
		}
		reply := fmt.Sprintf("第%d次回复：%s", n, last.Content)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{
				map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": []any{map[string]string{"type": "output_text", "text": reply}},
				},
			},
		})
	}))
	defer upstream.Close()

	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Model: "prod-test", Protocol: "responses", APIKey: key, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", nil)

	send := func(reqID, text string) store.Task {
		r := httptest.NewRequest("POST", origin+"/api/bots/b1/messages", strings.NewReader(fmt.Sprintf(`{"text":%q,"client_request_id":%q}`, text, reqID)))
		r.AddCookie(&http.Cookie{Name: cookie, Value: session})
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusAccepted {
			t.Fatalf("submit %s: got %d (%s)", text, w.Code, w.Body.String())
		}
		var task store.Task
		_ = json.Unmarshal(w.Body.Bytes(), &task)
		return task
	}
	waitTurn := func(turnCount, index int, prefix string) store.ChatTurn {
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			conv, err := db.Conversation("b1", 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(conv.Turns) == turnCount && conv.Turns[index].State == "succeeded" && strings.HasPrefix(conv.Turns[index].Reply, prefix) {
				return conv.Turns[index]
			}
			time.Sleep(15 * time.Millisecond)
		}
		conv, _ := db.Conversation("b1", 0)
		t.Fatalf("timed out waiting for turn %d prefix %q; conv=%+v", index, prefix, conv)
		return store.ChatTurn{}
	}

	t1 := send("regen-http-1", "111")
	first := waitTurn(1, 0, "第1次回复：111")

	t2 := send("regen-http-2", "222")
	second := waitTurn(2, 1, "第2次回复：222")

	// Regenerate turn 1 in place; turn count must stay 2 (no duplicate user message) and turn 1 must update in place.
	req := httptest.NewRequest("POST", origin+"/api/bots/b1/messages/"+t1.ID+"/regenerate", nil)
	req.AddCookie(&http.Cookie{Name: cookie, Value: session})
	req.Header.Set("Origin", origin)
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("regenerate t1: got %d (%s)", rec.Code, rec.Body.String())
	}

	regenTurn1 := waitTurn(2, 0, "第3次回复：111")
	conv, err := db.Conversation("b1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(conv.Turns) != 2 {
		t.Fatalf("expected exactly 2 turns after regenerate, got %d: %+v", len(conv.Turns), conv.Turns)
	}
	if regenTurn1.ID != first.ID || regenTurn1.TaskID != t1.ID || regenTurn1.Prompt != "111" {
		t.Fatalf("regenerated turn identity changed: first=%+v regen=%+v", first, regenTurn1)
	}
	if conv.Turns[1].TaskID != t2.ID || conv.Turns[1].Reply != second.Reply {
		t.Fatalf("second turn changed unexpectedly: %+v", conv.Turns[1])
	}
	if sawTwoSamePrompts.Load() {
		t.Fatal("upstream saw duplicate user '111' prompt on regenerate")
	}
	if sawFutureInFirstTurnRegen.Load() {
		t.Fatal("upstream saw future turn '222' when regenerating turn 1")
	}
}

func TestDirectSendAndQueuedMessageEndpoints(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const session = "012345678901234567890123456789012345678901234567"
	const csrf = "csrf-direct-queue"
	const key = "synthetic"

	slowStarted := make(chan string, 8)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var in struct {
			Input []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"input"`
		}
		if err := json.Unmarshal(raw, &in); err != nil || len(in.Input) == 0 {
			w.WriteHeader(400)
			return
		}
		lastText := string(in.Input[len(in.Input)-1].Content)
		if strings.Contains(lastText, "阻塞慢任务") {
			select {
			case slowStarted <- lastText:
			default:
			}
			<-r.Context().Done()
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{
				map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": []any{map[string]string{"type": "output_text", "text": "已完成：" + strings.Trim(lastText, `"`)}}},
			},
		})
	}))
	defer upstream.Close()

	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Model: "prod-test", Protocol: "responses", APIKey: key, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", nil)

	postJSON := func(method, path string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			body = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, origin+path, body)
		req.AddCookie(&http.Cookie{Name: cookie, Value: session})
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", csrf)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Upload image and file
	reqImg := httptest.NewRequest("POST", origin+"/api/chat-images?name=q.png", bytes.NewReader(samplePNGBytes(16, 16)))
	reqImg.AddCookie(&http.Cookie{Name: cookie, Value: session})
	reqImg.Header.Set("Origin", origin)
	reqImg.Header.Set("X-CSRF-Token", csrf)
	reqImg.Header.Set("Content-Type", "image/png")
	recImg := httptest.NewRecorder()
	h.ServeHTTP(recImg, reqImg)
	if recImg.Code != 201 {
		t.Fatalf("upload image failed: %d %s", recImg.Code, recImg.Body.String())
	}
	var imgInfo store.ChatImageInfo
	_ = json.Unmarshal(recImg.Body.Bytes(), &imgInfo)

	reqFile := httptest.NewRequest("POST", origin+"/api/chat-files?name=note.txt", strings.NewReader("HTTPQueuedAttachment"))
	reqFile.AddCookie(&http.Cookie{Name: cookie, Value: session})
	reqFile.Header.Set("Origin", origin)
	reqFile.Header.Set("X-CSRF-Token", csrf)
	reqFile.Header.Set("Content-Type", "text/plain")
	recFile := httptest.NewRecorder()
	h.ServeHTTP(recFile, reqFile)
	if recFile.Code != 201 {
		t.Fatalf("upload file failed: %d %s", recFile.Code, recFile.Body.String())
	}
	var fileInfo store.ChatInputFileInfo
	_ = json.Unmarshal(recFile.Body.Bytes(), &fileInfo)

	// Reject mutually exclusive new_task + direct flags
	badRec := postJSON("POST", "/api/bots/b1/messages", map[string]any{
		"text":              "conflict flags",
		"client_request_id": "bad-flags",
		"new_task":          true,
		"direct":            true,
	})
	if badRec.Code != 400 {
		t.Fatalf("expected 400 when new_task & direct both set, got %d %s", badRec.Code, badRec.Body.String())
	}

	// Start blocking task #1
	rSlow1 := postJSON("POST", "/api/bots/b1/messages", map[string]any{
		"text":              "阻塞慢任务1",
		"client_request_id": "slow-http-1",
	})
	if rSlow1.Code != 202 {
		t.Fatalf("submit slow-1 failed: %d %s", rSlow1.Code, rSlow1.Body.String())
	}
	var slow1 store.Task
	_ = json.Unmarshal(rSlow1.Body.Bytes(), &slow1)
	select {
	case <-slowStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("slow-1 never reached upstream")
	}

	// Queue q1 (simple), q2 (with media + quote), and q3 (to delete)
	rQ1 := postJSON("POST", "/api/bots/b1/messages", map[string]any{
		"text":              "第一条排队消息",
		"client_request_id": "q-http-1",
		"new_task":          true,
	})
	rQ2 := postJSON("POST", "/api/bots/b1/messages", map[string]any{
		"text":              "第二条编辑排队消息",
		"client_request_id": "q-http-2",
		"image_ids":         []string{imgInfo.ID},
		"file_ids":          []string{fileInfo.ID},
		"quote": map[string]any{
			"text":        "阻塞慢任务1",
			"role":        "user",
			"sender_name": "我",
			"task_id":     slow1.ID,
		},
		"new_task": true,
	})
	rQ3 := postJSON("POST", "/api/bots/b1/messages", map[string]any{
		"text":              "第三条删除排队消息",
		"client_request_id": "q-http-3",
		"new_task":          true,
	})
	if rQ1.Code != 202 || rQ2.Code != 202 || rQ3.Code != 202 {
		t.Fatalf("queued submits failed: %d %d %d", rQ1.Code, rQ2.Code, rQ3.Code)
	}
	var q1, q2, q3 store.Task
	_ = json.Unmarshal(rQ1.Body.Bytes(), &q1)
	_ = json.Unmarshal(rQ2.Body.Bytes(), &q2)
	_ = json.Unmarshal(rQ3.Body.Bytes(), &q3)
	if q1.State != "queued" || q2.State != "queued" || q3.State != "queued" {
		t.Fatalf("expected all 3 queued: %s %s %s", q1.State, q2.State, q3.State)
	}

	// Running task cannot be dequeued or deleted
	if rec := postJSON("POST", "/api/bots/b1/messages/"+slow1.ID+"/dequeue", nil); rec.Code != 409 {
		t.Fatalf("expected 409 dequeue on running task, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := postJSON("DELETE", "/api/bots/b1/messages/"+slow1.ID+"/queued", nil); rec.Code != 409 {
		t.Fatalf("expected 409 delete on running task, got %d %s", rec.Code, rec.Body.String())
	}

	// Dequeue q2 returns draft, quote, images, files and deletes from conversation; reclaimed media stays reusable
	dqRec := postJSON("POST", "/api/bots/b1/messages/"+q2.ID+"/dequeue", nil)
	if dqRec.Code != 200 {
		t.Fatalf("dequeue q2 failed: %d %s", dqRec.Code, dqRec.Body.String())
	}
	var dq store.DequeuedChatMessage
	if err := json.Unmarshal(dqRec.Body.Bytes(), &dq); err != nil {
		t.Fatal(err)
	}
	if dq.Text != "第二条编辑排队消息" || dq.Quote == nil || dq.Quote.TaskID != slow1.ID || len(dq.Images) != 1 || dq.Images[0].ID != imgInfo.ID || len(dq.Files) != 1 || dq.Files[0].ID != fileInfo.ID {
		t.Fatalf("unexpected dequeued payload: %+v", dq)
	}
	if tk, err := db.Task(q2.ID); err != nil || tk.State != "cancelled" {
		t.Fatalf("expected q2 cancelled after dequeue, got %+v %v", tk, err)
	}

	// Delete q3 succeeds with 204
	delRec := postJSON("DELETE", "/api/bots/b1/messages/"+q3.ID+"/queued", nil)
	if delRec.Code != 204 {
		t.Fatalf("delete queued q3 expected 204, got %d %s", delRec.Code, delRec.Body.String())
	}
	if rec := postJSON("DELETE", "/api/bots/b1/messages/"+q3.ID+"/queued", nil); rec.Code != 409 {
		t.Fatalf("expected 409 deleting already removed queued task, got %d", rec.Code)
	}

	// Queue q4 using reclaimed image/file IDs, then promote q1 via /send-now ahead of q4
	rQ4 := postJSON("POST", "/api/bots/b1/messages", map[string]any{
		"text":              "重用的附件排队消息",
		"client_request_id": "q-http-4-reused",
		"image_ids":         []string{imgInfo.ID},
		"file_ids":          []string{fileInfo.ID},
		"new_task":          true,
	})
	if rQ4.Code != 202 {
		t.Fatalf("submit q4 with reclaimed media failed: %d %s", rQ4.Code, rQ4.Body.String())
	}
	var q4 store.Task
	_ = json.Unmarshal(rQ4.Body.Bytes(), &q4)

	nowRec := postJSON("POST", "/api/bots/b1/messages/"+q1.ID+"/send-now", nil)
	if nowRec.Code != 202 {
		t.Fatalf("send-now q1 failed: %d %s", nowRec.Code, nowRec.Body.String())
	}

	waitSucceeded := func(taskID string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			tk, err := db.Task(taskID)
			if err == nil && tk.State == "succeeded" {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		tk, _ := db.Task(taskID)
		t.Fatalf("timed out waiting for %s succeeded: %+v", taskID, tk)
	}
	waitSucceeded(q1.ID)
	waitSucceeded(q4.ID)

	// Start blocking task #2, queue q5, then submit direct message with direct=true ahead of q5
	rSlow2 := postJSON("POST", "/api/bots/b1/messages", map[string]any{
		"text":              "阻塞慢任务2",
		"client_request_id": "slow-http-2",
	})
	if rSlow2.Code != 202 {
		t.Fatalf("submit slow-2 failed: %d %s", rSlow2.Code, rSlow2.Body.String())
	}
	select {
	case <-slowStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("slow-2 never reached upstream")
	}

	rQ5 := postJSON("POST", "/api/bots/b1/messages", map[string]any{
		"text":              "排队5",
		"client_request_id": "q-http-5",
		"new_task":          true,
	})
	if rQ5.Code != 202 {
		t.Fatalf("submit q5 failed: %d %s", rQ5.Code, rQ5.Body.String())
	}
	var q5 store.Task
	_ = json.Unmarshal(rQ5.Body.Bytes(), &q5)

	rDirect := postJSON("POST", "/api/bots/b1/messages", map[string]any{
		"text":              "直接插队消息",
		"client_request_id": "direct-http-1",
		"direct":            true,
	})
	if rDirect.Code != 202 {
		t.Fatalf("direct submit failed: %d %s", rDirect.Code, rDirect.Body.String())
	}
	var directTask store.Task
	_ = json.Unmarshal(rDirect.Body.Bytes(), &directTask)

	waitSucceeded(directTask.ID)
	waitSucceeded(q5.ID)
	conv, err := db.Conversation("b1", 0)
	if err != nil {
		t.Fatal(err)
	}
	pos := map[string]int{}
	for idx, turn := range conv.Turns {
		pos[turn.TaskID] = idx
	}
	if pos[q1.ID] >= pos[q4.ID] || pos[directTask.ID] >= pos[q5.ID] {
		t.Fatalf("expected promoted/direct turns ordered before queued turns: turns=%+v", conv.Turns)
	}
}
