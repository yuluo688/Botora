package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func samplePNGBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 190, G: 223, B: 156, A: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestImageUploadMultimodalChatAndBotCollaboration(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const session = "012345678901234567890123456789012345678901234567"
	const csrf = "csrf-token"

	var sawMultimodal atomic.Bool
	var consultCalled atomic.Bool

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		var in struct {
			Input []struct {
				Role    string          `json:"role"`
				Type    string          `json:"type"`
				Output  string          `json:"output"`
				Content json.RawMessage `json:"content"`
			} `json:"input"`
		}
		if err := json.Unmarshal(rawBody, &in); err != nil || len(in.Input) == 0 {
			w.WriteHeader(400)
			return
		}
		last := in.Input[len(in.Input)-1]
		// Sub-call from ask_other_bot to b2 (系统提示含“同事 Bot”)
		if len(in.Input) >= 2 && strings.Contains(string(rawBody), "内部协作提问") {
			consultCalled.Store(true)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "来自技术 Bot 的核对建议：可用 SQLite WAL。"}}}},
			})
			return
		}
		if last.Type == "function_call_output" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "已向 b2 咨询并整合：推荐 SQLite WAL。"}}}},
			})
			return
		}
		// Check if multimodal array content was sent
		if len(last.Content) > 0 && last.Content[0] == '[' {
			if strings.Contains(string(last.Content), "data:image/png;base64,") {
				sawMultimodal.Store(true)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "已识别上传的 PNG 图片。"}}}},
			})
			return
		}
		var text string
		_ = json.Unmarshal(last.Content, &text)
		if strings.Contains(text, "问问技术 Bot") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{map[string]any{
					"type":      "function_call",
					"call_id":   "ask-b2",
					"name":      "ask_other_bot",
					"arguments": `{"bot_id":"b2","message":"群组并发怎么存？"}`,
				}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "ok"}}}},
		})
	}))
	defer upstream.Close()

	// Intentionally set a small ContextTokens (16384) to verify image base64 doesn't trip text budget!
	m, err := provider.NewResponses(provider.Config{
		Endpoint:      upstream.URL + "/responses",
		Model:         "vision-test",
		Protocol:      "responses",
		APIKey:        "key",
		ContextTokens: 16384,
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("b2-init", "技术专家", "负责架构与数据库"); err != nil {
		t.Fatal(err)
	}
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", nil)

	// 1. Upload PNG image
	req := httptest.NewRequest("POST", origin+"/api/chat-images?name=preview.png", bytes.NewReader(samplePNGBytes(24, 24)))
	req.AddCookie(&http.Cookie{Name: cookie, Value: session})
	req.Header.Set("Origin", origin)
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Content-Type", "image/png")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 201 {
		t.Fatalf("upload failed: %d %s", rec.Code, rec.Body.String())
	}
	var uploaded store.ChatImageInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &uploaded); err != nil || uploaded.ID == "" {
		t.Fatalf("bad upload response: %s", rec.Body.String())
	}

	// 2. Send image-only message to b1
	sendBody, _ := json.Marshal(map[string]any{"text": "", "client_request_id": "img-only-1", "image_ids": []string{uploaded.ID}})
	req2 := httptest.NewRequest("POST", origin+"/api/bots/b1/messages", bytes.NewReader(sendBody))
	req2.AddCookie(&http.Cookie{Name: cookie, Value: session})
	req2.Header.Set("Origin", origin)
	req2.Header.Set("X-CSRF-Token", csrf)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != 202 {
		t.Fatalf("send image message failed: %d %s", rec2.Code, rec2.Body.String())
	}

	waitForTurn := func(count int) store.ChatTurn {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			c, err := db.Conversation("b1", 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.Turns) == count {
				turn := c.Turns[count-1]
				switch turn.State {
				case "succeeded":
					return turn
				case "failed", "cancelled", "interrupted":
					t.Fatalf("turn %d ended as %s: %s", count, turn.State, turn.Message)
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("turn %d did not reach a final state", count)
		return store.ChatTurn{}
	}
	first := waitForTurn(1)
	if !sawMultimodal.Load() || len(first.InputImages) != 1 {
		t.Fatalf("multimodal image missing: saw=%v turn=%+v", sawMultimodal.Load(), first)
	}

	// 3. Test ask_other_bot consultation from b1 to b2
	consultBody := `{"text":"帮我问问技术 Bot 数据库方案","client_request_id":"consult-1"}`
	req3 := httptest.NewRequest("POST", origin+"/api/bots/b1/messages", strings.NewReader(consultBody))
	req3.AddCookie(&http.Cookie{Name: cookie, Value: session})
	req3.Header.Set("Origin", origin)
	req3.Header.Set("X-CSRF-Token", csrf)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != 202 {
		t.Fatalf("consult message failed: %d %s", rec3.Code, rec3.Body.String())
	}

	second := waitForTurn(2)
	if !consultCalled.Load() || len(second.Exchanges) != 1 || second.Exchanges[0].ToBotID != "b2" {
		t.Fatalf("expected bot exchange record, got %+v", second)
	}
}

func TestGroupChatEndToEndHTTPAndMultiBotDiscussion(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const session = "012345678901234567890123456789012345678901234567"
	const csrf = "csrf-token"

	var turnCount atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		n := turnCount.Add(1)
		reply := "研究助手观点"
		if strings.Contains(string(raw), "你的身份：写作搭档") {
			reply = "写作搭档补充"
			if !strings.Contains(string(raw), "[研究助手]：研究助手观点") {
				t.Errorf("second bot did not receive first bot's group turn: %s", raw)
			}
		}
		if n >= 3 {
			reply = "最终定稿总结"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": reply}}}},
		})
	}))
	defer upstream.Close()

	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Model: "group-test", Protocol: "responses", APIKey: "key"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.UpdateBot("b1", "研究助手", "调研分析"); err != nil {
		t.Fatal(err)
	}
	b2, err := db.CreateBot("b2-writer", "写作搭档", "撰写总结")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", nil)

	call := func(method, path, body string, code int, out any) {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: cookie, Value: session})
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: got %d want %d (%s)", method, path, w.Code, code, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}

	var grp store.ChatGroup
	call("POST", "/api/groups", `{"name":"产品文案组","topic":"协作写稿","mode":"discuss","max_rounds":2,"member_ids":["b1","`+b2.ID+`"],"client_request_id":"grp-create-1"}`, 201, &grp)
	call("POST", "/api/groups/"+grp.ID+"/messages", `{"text":"请围绕 AI 工作区写一段亮点","client_request_id":"grp-msg-1"}`, 202, nil)

	deadline := time.Now().Add(8 * time.Second)
	var conv store.GroupConversation
	for time.Now().Before(deadline) {
		var nextConv store.GroupConversation
		call("GET", "/api/groups/"+grp.ID+"/conversation", "", 200, &nextConv)
		conv = nextConv
		if conv.Group.ActiveRun == nil && len(conv.Messages) == 5 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	// 1 user + 2 rounds * 2 bots = 5 messages!
	if len(conv.Messages) != 5 || conv.Group.ActiveRun != nil {
		t.Fatalf("expected 5 messages (1 user + 4 bot turns) and completed run, got len=%d active=%+v", len(conv.Messages), conv.Group.ActiveRun)
	}
	// Verify 1-on-1 private chats were untouched
	priv1, _ := db.Conversation("b1", 0)
	priv2, _ := db.Conversation(b2.ID, 0)
	if len(priv1.Turns) != 0 || len(priv2.Turns) != 0 {
		t.Fatalf("private conversations were polluted by group chat: %d / %d", len(priv1.Turns), len(priv2.Turns))
	}
}

func TestGroupChatBotMentionRepliesInGroupAndHidesPrivateConsultTools(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const session = "012345678901234567890123456789012345678901234567"
	const csrf = "csrf-token"

	var sawForbiddenTool atomic.Bool
	var sawEndTool atomic.Bool
	var turnIdx atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
			Input []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"input"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &req)
		for _, tl := range req.Tools {
			switch tl.Name {
			case "ask_other_bot", "delegate_to_bot", "get_delegated_task":
				sawForbiddenTool.Store(true)
			case "end_group_discussion":
				sawEndTool.Store(true)
			}
		}

		var hasToolOutput bool
		for _, item := range req.Input {
			if item.Role == "function_call_output" || strings.Contains(string(raw), `"type":"function_call_output"`) {
				hasToolOutput = true
				break
			}
		}
		if hasToolOutput {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "已完成调研并汇总候选目的地：河源万绿湖、汕尾红海湾。"}}}},
			})
			return
		}

		n := turnIdx.Add(1)
		if n == 1 {
			if !strings.Contains(string(raw), "你的身份：文案助手") {
				t.Errorf("expected first speaker 文案助手, got %s", raw)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "我先梳理文案方向，具体目的地交通请@调研助手帮忙筛选一下。"}}}},
			})
			return
		}
		if !strings.Contains(string(raw), "你的身份：调研助手") {
			t.Errorf("expected @调研助手 to trigger 调研助手 immediately ahead of 项目执行助手, got %s", raw)
		}
		if !strings.Contains(string(raw), "[文案助手]：我先梳理文案方向，具体目的地交通请@调研助手帮忙筛选一下。") {
			t.Errorf("expected 调研助手 to see 文案助手's @mention in group history, got %s", raw)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{map[string]any{
				"type":      "function_call",
				"call_id":   "call-end-group",
				"name":      "end_group_discussion",
				"arguments": `{"reason":"调研结果已发布到群聊"}`,
			}},
		})
	}))
	defer upstream.Close()

	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Model: "group-mention-test", Protocol: "responses", APIKey: "key"})
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.UpdateBot("b1", "文案助手", "梳理框架与文案"); err != nil {
		t.Fatal(err)
	}
	b2, err := db.CreateBot("b2-exec", "项目执行助手", "推进项目")
	if err != nil {
		t.Fatal(err)
	}
	b3, err := db.CreateBot("b3-research", "调研助手", "交通与目的地调研")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", nil)

	call := func(method, path, body string, code int, out any) {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: cookie, Value: session})
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: got %d want %d (%s)", method, path, w.Code, code, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}

	var grp store.ChatGroup
	call("POST", "/api/groups", `{"name":"协作工作群","topic":"旅行方案","mode":"discuss","max_rounds":0,"member_ids":["b1","`+b2.ID+`","`+b3.ID+`"],"client_request_id":"grp-mention-create"}`, 201, &grp)
	call("POST", "/api/groups/"+grp.ID+"/messages", `{"text":"帮我做深圳出发周末两天旅行方案","client_request_id":"grp-mention-msg"}`, 202, nil)

	deadline := time.Now().Add(8 * time.Second)
	var conv store.GroupConversation
	for time.Now().Before(deadline) {
		var nextConv store.GroupConversation
		call("GET", "/api/groups/"+grp.ID+"/conversation", "", 200, &nextConv)
		conv = nextConv
		if conv.Group.ActiveRun == nil && len(conv.Messages) == 3 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if sawForbiddenTool.Load() {
		t.Fatal("group chat unexpectedly exposed ask_other_bot/delegate_to_bot/get_delegated_task")
	}
	if !sawEndTool.Load() {
		t.Fatal("group chat did not expose end_group_discussion")
	}
	if conv.Group.ActiveRun != nil || len(conv.Messages) != 3 {
		t.Fatalf("expected 3 messages (1 user + 文案助手 + 调研助手) and completed run, got len=%d active=%+v", len(conv.Messages), conv.Group.ActiveRun)
	}
	if conv.Messages[1].SenderBotID != "b1" || conv.Messages[2].SenderBotID != b3.ID {
		t.Fatalf("unexpected speaker order: msg1=%s msg2=%s", conv.Messages[1].SenderBotID, conv.Messages[2].SenderBotID)
	}
	if len(conv.Messages[1].Exchanges) != 0 || len(conv.Messages[2].Exchanges) != 0 {
		t.Fatalf("expected direct group replies without BotExchange cards, got %+v / %+v", conv.Messages[1].Exchanges, conv.Messages[2].Exchanges)
	}
}

func TestAllRoutinesAndAllWorkspaceFilesEndpoints(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const session = "012345678901234567890123456789012345678901234567"
	const csrf = "csrf-token"

	m, err := provider.NewResponses(provider.Config{
		Endpoint: "https://models.example/v1/responses",
		Model:    "global-hub-test",
		Protocol: "responses",
		APIKey:   "key",
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b2, err := db.CreateBot("hub-b2", "归档助手", "文件汇总", store.BotAppearance{Color: "mint", Shape: "round", Style: "volume", Eyes: "round"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddRoutine(store.Routine{BotID: "b1", Name: "早报", Goal: "整理早报", At: "09:00", Zone: "Asia/Shanghai"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddRoutine(store.Routine{BotID: b2.ID, Name: "晚报", Goal: "整理晚报", At: "21:00", Zone: "Asia/Shanghai"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateWorkspaceDirectory("b1", "", "docs"); err != nil {
		t.Fatal(err)
	}
	if err := db.UploadWorkspaceFile("b1", "docs/readme.md", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := db.UploadWorkspaceFile(b2.ID, "summary.txt", []byte("world")); err != nil {
		t.Fatal(err)
	}

	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", nil)

	getJSON := func(path string, out any) {
		t.Helper()
		r := httptest.NewRequest("GET", origin+path, nil)
		r.AddCookie(&http.Cookie{Name: cookie, Value: session})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("GET %s: got %d (%s)", path, w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}

	for _, path := range []string{"/api/routines", "/api/bots/b1/routines"} {
		request := httptest.NewRequest(http.MethodPost, origin+path,
			strings.NewReader(`{"name":"测试提醒","goal":"复查","kind":"reminder","schedule":"once","delay_seconds":30}`))
		request.AddCookie(&http.Cookie{Name: cookie, Value: session})
		request.Header.Set("Origin", origin)
		request.Header.Set("X-CSRF-Token", csrf)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if response.Code != http.StatusNotFound {
			t.Fatalf("POST %s: direct routine creation is exposed: %d (%s)", path, response.Code, response.Body.String())
		}
	}

	var routines []store.Routine
	getJSON("/api/routines", &routines)
	if len(routines) != 2 || routines[0].BotID == routines[1].BotID {
		t.Fatalf("expected routines from both active bots, got %+v", routines)
	}
	at := time.Now().Add(-time.Minute)
	reminder, err := db.AddRoutine(store.Routine{
		BotID: "b1", Name: "执行历史", Goal: "按时提醒", Kind: store.RoutineReminder,
		Schedule: store.ScheduleOnce, RunAt: at.Add(time.Second).Unix(),
	}, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FireAvailableRoutines(time.Now(), false); err != nil {
		t.Fatal(err)
	}
	var runs []store.RoutineRun
	path := "/api/bots/b1/routines/" + reminder.ID + "/runs"
	getJSON(path, &runs)
	if len(runs) != 1 || runs[0].ScheduledAt != reminder.Next || runs[0].State != "succeeded" {
		t.Fatalf("expected delivered reminder in execution history, got %+v", runs)
	}
	for _, test := range []struct {
		path string
		code int
	}{
		{path + "?before=bad", http.StatusBadRequest},
		{"/api/bots/" + b2.ID + "/routines/" + reminder.ID + "/runs", http.StatusNotFound},
	} {
		request := httptest.NewRequest(http.MethodGet, origin+test.path, nil)
		request.AddCookie(&http.Cookie{Name: cookie, Value: session})
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if response.Code != test.code {
			t.Errorf("GET %s: got %d (%s), want %d", test.path, response.Code, response.Body.String(), test.code)
		}
	}
}

func TestAllUnifiedFilesEndpoint(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const session = "012345678901234567890123456789012345678901234567"
	const csrf = "csrf-token"

	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b2, err := db.CreateBot("hub-u2", "归档助手", "文件汇总", store.BotAppearance{Color: "mint", Shape: "round", Style: "volume", Eyes: "round"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateWorkspaceDirectory("b1", "", "assets"); err != nil {
		t.Fatal(err)
	}
	if err := db.UploadWorkspaceFile("b1", "assets/mock.png", samplePNGBytes(12, 12)); err != nil {
		t.Fatal(err)
	}
	sampleMP4 := []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2av01mp41")
	if err := db.CreateWorkspaceDirectory("b1", "", "recordings"); err != nil {
		t.Fatal(err)
	}
	if err := db.UploadWorkspaceFile("b1", "recordings/demo-rec.mp4", sampleMP4); err != nil {
		t.Fatal(err)
	}
	if err := db.UploadWorkspaceFile(b2.ID, "summary.txt", []byte("world")); err != nil {
		t.Fatal(err)
	}

	chatImg, err := db.SaveUploadedImage("owner-1", "user-chat.png", "image/png", samplePNGBytes(16, 16))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SubmitMessage("b1", "owner-1", "unified-chat-1", "请看图", []string{chatImg.ID}, nil, true, ""); err != nil {
		t.Fatal(err)
	}
	claimed, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.FinishAssistant(claimed.ID, claimed.Version, "收到，附件在此", "", nil, &store.ChatAttachment{Name: "report.pdf", Data: []byte("%PDF-1.4")}, &store.ChatAttachment{Name: "reply-clip.mp4", Data: sampleMP4}); err != nil {
		t.Fatal(err)
	}

	grp, err := db.CreateGroup("grp-files", "综合群", "文件汇总", "discuss", 1, []string{"b1", b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	grpImg, err := db.SaveUploadedImage("owner-1", "group-photo.png", "image/png", samplePNGBytes(16, 16))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := db.SubmitGroupMessage(grp.ID, "owner-1", "grp-msg-1", "群图片", nil, []string{grpImg.ID}, true); err != nil {
		t.Fatal(err)
	}

	h := NewApplication(db, nil, origin, "", nil)

	reqAll := httptest.NewRequest("GET", origin+"/api/all-files", nil)
	reqAll.AddCookie(&http.Cookie{Name: cookie, Value: session})
	recAll := httptest.NewRecorder()
	h.ServeHTTP(recAll, reqAll)
	if recAll.Code != 200 {
		t.Fatalf("GET /api/all-files: %d %s", recAll.Code, recAll.Body.String())
	}
	rawJSON := recAll.Body.String()
	for _, forbiddenKey := range []string{`"bot_id"`, `"bot_name"`, `"owner"`, `"sender"`} {
		if strings.Contains(rawJSON, forbiddenKey) {
			t.Fatalf("unexpected attribution key %s in /api/all-files response: %s", forbiddenKey, rawJSON)
		}
	}
	var unified []store.UnifiedFileItem
	if err := json.Unmarshal(recAll.Body.Bytes(), &unified); err != nil {
		t.Fatal(err)
	}
	byName := map[string]store.UnifiedFileItem{}
	byID := map[string]store.UnifiedFileItem{}
	for _, it := range unified {
		byName[it.Name] = it
		byID[it.ID] = it
	}
	for _, expected := range []string{"summary.txt", "mock.png", "demo-rec.mp4", "user-chat.png", "group-photo.png", "report.pdf", "reply-clip.mp4"} {
		if _, ok := byName[expected]; !ok {
			t.Fatalf("expected %s in unified files, got %+v", expected, unified)
		}
	}
	if byName["mock.png"].Kind != "image" || !strings.Contains(byName["mock.png"].PreviewURL, "inline=1") {
		t.Fatalf("expected workspace image inline preview URL, got %+v", byName["mock.png"])
	}
	for _, videoName := range []string{"demo-rec.mp4", "reply-clip.mp4"} {
		if byName[videoName].Kind != "video" || !strings.Contains(byName[videoName].PreviewURL, "inline=1") {
			t.Fatalf("expected video kind and inline preview URL for %s, got %+v", videoName, byName[videoName])
		}
	}
	if byName["report.pdf"].Kind != "file" {
		t.Fatalf("expected pdf kind=file, got %+v", byName["report.pdf"])
	}

	for _, tc := range []struct {
		botID string
		names []string
	}{
		{"b1", []string{"demo-rec.mp4", "mock.png", "user-chat.png", "report.pdf", "reply-clip.mp4"}},
		{b2.ID, []string{"summary.txt"}},
		{"missing-bot", nil},
	} {
		filteredReq := httptest.NewRequest("GET", origin+"/api/all-files?source_bot="+url.QueryEscape(tc.botID), nil)
		filteredReq.AddCookie(&http.Cookie{Name: cookie, Value: session})
		filteredRec := httptest.NewRecorder()
		h.ServeHTTP(filteredRec, filteredReq)
		var filtered []store.UnifiedFileItem
		if err := json.Unmarshal(filteredRec.Body.Bytes(), &filtered); err != nil || filteredRec.Code != 200 {
			t.Fatalf("filter %q: %d %s (%v)", tc.botID, filteredRec.Code, filteredRec.Body.String(), err)
		}
		expected := make(map[string]bool, len(tc.names))
		for _, name := range tc.names {
			expected[name] = true
		}
		if len(filtered) != len(expected) {
			t.Fatalf("filter %q: got %+v, want %v", tc.botID, filtered, tc.names)
		}
		for _, item := range filtered {
			if !expected[item.Name] || item != byID[item.ID] {
				t.Fatalf("filter %q changed or included an unrelated file: %+v", tc.botID, item)
			}
			delete(expected, item.Name)
		}
	}

	reqInline := httptest.NewRequest("GET", origin+byName["mock.png"].PreviewURL, nil)
	reqInline.AddCookie(&http.Cookie{Name: cookie, Value: session})
	recInline := httptest.NewRecorder()
	h.ServeHTTP(recInline, reqInline)
	if recInline.Code != 200 || recInline.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("inline workspace image failed: code=%d ct=%q", recInline.Code, recInline.Header().Get("Content-Type"))
	}

	for _, videoName := range []string{"demo-rec.mp4", "reply-clip.mp4"} {
		item := byName[videoName]
		reqVideo := httptest.NewRequest("GET", origin+item.PreviewURL, nil)
		reqVideo.AddCookie(&http.Cookie{Name: cookie, Value: session})
		recVideo := httptest.NewRecorder()
		h.ServeHTTP(recVideo, reqVideo)
		if recVideo.Code != 200 || recVideo.Header().Get("Content-Type") != "video/mp4" || recVideo.Header().Get("Accept-Ranges") != "bytes" {
			t.Fatalf("inline video %s failed: code=%d ct=%q accept-ranges=%q", videoName, recVideo.Code, recVideo.Header().Get("Content-Type"), recVideo.Header().Get("Accept-Ranges"))
		}
		if csp := recVideo.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "media-src 'self' blob:") {
			t.Fatalf("missing media-src in CSP: %q", csp)
		}

		reqRange := httptest.NewRequest("GET", origin+item.PreviewURL, nil)
		reqRange.AddCookie(&http.Cookie{Name: cookie, Value: session})
		reqRange.Header.Set("Range", "bytes=0-7")
		recRange := httptest.NewRecorder()
		h.ServeHTTP(recRange, reqRange)
		if recRange.Code != http.StatusPartialContent || !strings.HasPrefix(recRange.Header().Get("Content-Range"), "bytes 0-7/") || recRange.Body.Len() != 8 || !strings.HasSuffix(recRange.Body.String(), "ftyp") {
			t.Fatalf("range video %s failed: code=%d range=%q body=%q", videoName, recRange.Code, recRange.Header().Get("Content-Range"), recRange.Body.String())
		}

		reqDownload := httptest.NewRequest("GET", origin+item.DownloadURL, nil)
		reqDownload.AddCookie(&http.Cookie{Name: cookie, Value: session})
		recDownload := httptest.NewRecorder()
		h.ServeHTTP(recDownload, reqDownload)
		if recDownload.Code != 200 || !strings.Contains(recDownload.Header().Get("Content-Disposition"), "attachment;") {
			t.Fatalf("download video %s failed: code=%d disp=%q", videoName, recDownload.Code, recDownload.Header().Get("Content-Disposition"))
		}
	}
}

func TestChatFileUploadSingleAndGroupChats(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const session = "012345678901234567890123456789012345678901234567"
	const csrf = "csrf-token"

	var sawFileText atomic.Bool
	var sawHistoryFileText atomic.Bool
	var sawGroupFileText atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		bodyText := string(rawBody)
		if strings.Contains(bodyText, "Alpha-Plan-2026") && strings.Contains(bodyText, "spec.pdf") {
			if strings.Contains(bodyText, "继续分析上一轮附件") {
				sawHistoryFileText.Store(true)
			} else if strings.Contains(bodyText, "讨论组") {
				sawGroupFileText.Store(true)
			} else {
				sawFileText.Store(true)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "已读取用户上传的附件摘要。"}}}},
		})
	}))
	defer upstream.Close()

	m, err := provider.NewResponses(provider.Config{
		Endpoint: upstream.URL + "/responses",
		Model:    "chat-files-test",
		Protocol: "responses",
		APIKey:   "key",
	})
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

	uploadFile := func(name, ct string, data []byte) store.ChatInputFileInfo {
		t.Helper()
		req := httptest.NewRequest("POST", origin+"/api/chat-files?name="+name, bytes.NewReader(data))
		req.AddCookie(&http.Cookie{Name: cookie, Value: session})
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", csrf)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 201 {
			t.Fatalf("upload %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		var out store.ChatInputFileInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.ID == "" {
			t.Fatalf("bad upload response for %s: %s", name, rec.Body.String())
		}
		return out
	}

	mdInfo := uploadFile("notes.md", "text/markdown", []byte("# Plan\nAlpha-Plan-2026"))
	pdfInfo := uploadFile("spec.pdf", "application/pdf", []byte("%PDF-1.4\x00binary"))
	htmlInfo := uploadFile("page.html", "text/html", []byte("<script>alert(1)</script>"))

	// Security: HTML must never be served inline even with ?inline=1
	reqHTML := httptest.NewRequest("GET", origin+"/api/chat-files/"+htmlInfo.ID+"?inline=1", nil)
	reqHTML.AddCookie(&http.Cookie{Name: cookie, Value: session})
	recHTML := httptest.NewRecorder()
	h.ServeHTTP(recHTML, reqHTML)
	if recHTML.Code != 200 || recHTML.Header().Get("Content-Type") != "application/octet-stream" || !strings.Contains(recHTML.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected attachment download for HTML chat file, got code=%d ct=%q cd=%q", recHTML.Code, recHTML.Header().Get("Content-Type"), recHTML.Header().Get("Content-Disposition"))
	}

	// Send files-only message in 1-on-1 chat
	body1, _ := json.Marshal(map[string]any{"text": "", "client_request_id": "files-only-1", "file_ids": []string{mdInfo.ID, pdfInfo.ID}})
	reqSend := httptest.NewRequest("POST", origin+"/api/bots/b1/messages", bytes.NewReader(body1))
	reqSend.AddCookie(&http.Cookie{Name: cookie, Value: session})
	reqSend.Header.Set("Origin", origin)
	reqSend.Header.Set("X-CSRF-Token", csrf)
	recSend := httptest.NewRecorder()
	h.ServeHTTP(recSend, reqSend)
	if recSend.Code != 202 {
		t.Fatalf("send chat files failed: %d %s", recSend.Code, recSend.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c, err := db.Conversation("b1", 0)
		if err == nil && len(c.Turns) == 1 && c.Turns[0].State == "succeeded" {
			if len(c.Turns[0].InputFiles) != 2 || c.Turns[0].InputFiles[0].Name != "notes.md" || c.Turns[0].InputFiles[1].Name != "spec.pdf" {
				t.Fatalf("expected 2 input files in turn, got %+v", c.Turns[0].InputFiles)
			}
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !sawFileText.Load() {
		t.Fatal("model did not receive readable text attachment preview and binary attachment metadata")
	}
	followup := webCall(h, "POST", origin, "/api/bots/b1/messages",
		`{"text":"继续分析上一轮附件","client_request_id":"files-followup","new_task":true}`,
		&http.Cookie{Name: cookie, Value: session}, csrf)
	if followup.Code != 202 {
		t.Fatalf("submit follow-up failed: %d %s", followup.Code, followup.Body)
	}
	fd := time.Now().Add(5 * time.Second)
	for !sawHistoryFileText.Load() && time.Now().Before(fd) {
		time.Sleep(20 * time.Millisecond)
	}
	if !sawHistoryFileText.Load() {
		t.Fatal("model did not receive previous turn's attachment")
	}

	// Upload another attachment pair and send in group chat
	b2, err := db.CreateBot("grp-files-b2", "整理助手", "整理群聊附件", store.BotAppearance{Color: "mint", Shape: "round", Style: "volume", Eyes: "round"})
	if err != nil {
		t.Fatal(err)
	}
	grpMD := uploadFile("group-notes.md", "text/markdown", []byte("Alpha-Plan-2026 group"))
	grpPDF := uploadFile("spec.pdf", "application/pdf", []byte("%PDF-1.7\x00grp"))
	grp, err := db.CreateGroup("grp-files-2", "附件讨论组", "测试群附件", "discuss", 1, []string{"b1", b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	bodyGrp, _ := json.Marshal(map[string]any{"text": "", "client_request_id": "grp-files-1", "file_ids": []string{grpMD.ID, grpPDF.ID}})
	reqGrp := httptest.NewRequest("POST", origin+"/api/groups/"+grp.ID+"/messages", bytes.NewReader(bodyGrp))
	reqGrp.AddCookie(&http.Cookie{Name: cookie, Value: session})
	reqGrp.Header.Set("Origin", origin)
	reqGrp.Header.Set("X-CSRF-Token", csrf)
	recGrp := httptest.NewRecorder()
	h.ServeHTTP(recGrp, reqGrp)
	if recGrp.Code != 202 {
		t.Fatalf("send group files failed: %d %s", recGrp.Code, recGrp.Body.String())
	}
	deadline = time.Now().Add(5 * time.Second)
	var groupDone bool
	for time.Now().Before(deadline) {
		conv, err := db.GroupConversation(grp.ID, 0)
		if err == nil && len(conv.Messages) >= 2 && conv.Messages[1].State == "succeeded" {
			if len(conv.Messages[0].InputFiles) != 2 {
				t.Fatalf("expected 2 input files on user group message, got %+v", conv.Messages[0].InputFiles)
			}
			groupDone = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !groupDone || !sawGroupFileText.Load() {
		t.Fatalf("group model did not receive readable attachment context: done=%v saw=%v", groupDone, sawGroupFileText.Load())
	}

	// Verify GET /api/all-files includes chat_input_files and group_message_files
	reqAll := httptest.NewRequest("GET", origin+"/api/all-files", nil)
	reqAll.AddCookie(&http.Cookie{Name: cookie, Value: session})
	recAll := httptest.NewRecorder()
	h.ServeHTTP(recAll, reqAll)
	if recAll.Code != 200 {
		t.Fatalf("GET /api/all-files failed: %d %s", recAll.Code, recAll.Body.String())
	}
	var all []store.UnifiedFileItem
	if err := json.Unmarshal(recAll.Body.Bytes(), &all); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, it := range all {
		names[it.Name] = true
	}
	for _, want := range []string{"notes.md", "spec.pdf", "group-notes.md"} {
		if !names[want] {
			t.Fatalf("expected %s in GET /api/all-files, got %+v", want, all)
		}
	}

	// Verify long messages (>2000 runes) succeed in both 1-on-1 and group chats without artificial char cap
	longBody, _ := json.Marshal(map[string]any{"text": strings.Repeat("长", 5000), "client_request_id": "long-direct-5k"})
	reqLongDirect := httptest.NewRequest("POST", origin+"/api/bots/b1/messages", bytes.NewReader(longBody))
	reqLongDirect.AddCookie(&http.Cookie{Name: cookie, Value: session})
	reqLongDirect.Header.Set("Origin", origin)
	reqLongDirect.Header.Set("X-CSRF-Token", csrf)
	recLongDirect := httptest.NewRecorder()
	h.ServeHTTP(recLongDirect, reqLongDirect)
	if recLongDirect.Code != 202 {
		t.Fatalf("expected 5000-rune direct message to return 202, got %d %s", recLongDirect.Code, recLongDirect.Body.String())
	}

	longGrpBody, _ := json.Marshal(map[string]any{"text": strings.Repeat("群", 5000), "client_request_id": "long-group-5k"})
	reqLongGrp := httptest.NewRequest("POST", origin+"/api/groups/"+grp.ID+"/messages", bytes.NewReader(longGrpBody))
	reqLongGrp.AddCookie(&http.Cookie{Name: cookie, Value: session})
	reqLongGrp.Header.Set("Origin", origin)
	reqLongGrp.Header.Set("X-CSRF-Token", csrf)
	recLongGrp := httptest.NewRecorder()
	h.ServeHTTP(recLongGrp, reqLongGrp)
	if recLongGrp.Code != 202 {
		t.Fatalf("expected 5000-rune group message to return 202, got %d %s", recLongGrp.Code, recLongGrp.Body.String())
	}
}

func TestGroupQueuedMessagesLifecycleAndDirectSend(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const session = "012345678901234567890123456789012345678901234567"
	const csrf = "csrf-group-queue"

	blockStarted := make(chan string, 8)
	gateCh := make(chan struct{})
	var blockMode atomic.Int32 // 0=pass, 1=blockCtx, 2=waitGate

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
		switch blockMode.Load() {
		case 1:
			select {
			case blockStarted <- string(raw):
			default:
			}
			<-r.Context().Done()
			return
		case 2:
			select {
			case blockStarted <- string(raw):
			default:
			}
			select {
			case <-gateCh:
			case <-r.Context().Done():
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{
				map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": []any{map[string]string{"type": "output_text", "text": "群聊响应完成。"}},
				},
			},
		})
	}))
	defer upstream.Close()

	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Model: "group-queue-test", Protocol: "responses", APIKey: "synthetic", Timeout: 5 * time.Second})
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
	b2, err := db.CreateBot("grp-q-b2", "架构顾问", "群聊评审", store.BotAppearance{Color: "blue", Shape: "round", Style: "volume", Eyes: "round"})
	if err != nil {
		t.Fatal(err)
	}
	grp, err := db.CreateGroup("grp-q-1", "排队测试群", "群排队与直接打断", "discuss", 1, []string{"b1", b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m})
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", nil)

	callJSON := func(method, path string, payload any) *httptest.ResponseRecorder {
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
	waitBodySucceeded := func(body string) {
		t.Helper()
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			conv, err := db.GroupConversation(grp.ID, 0)
			if err == nil {
				for _, msg := range conv.Messages {
					if msg.SenderType == "user" && msg.Body == body && msg.State == "succeeded" {
						for _, m2 := range conv.Messages {
							if m2.GroupRunID != "" && m2.SenderType == "bot" && m2.ID > msg.ID && m2.State == "succeeded" {
								return
							}
						}
					}
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		conv, _ := db.GroupConversation(grp.ID, 0)
		t.Fatalf("timed out waiting for group msg %q completion; conv=%+v", body, conv.Messages)
	}
	waitGroupIdle := func() {
		t.Helper()
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			g, err := db.Group(grp.ID)
			if err == nil && g.ActiveRun == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		g, _ := db.Group(grp.ID)
		t.Fatalf("timed out waiting for group run idle: %+v", g.ActiveRun)
	}

	// Upload image + file for queued group message
	reqImg := httptest.NewRequest("POST", origin+"/api/chat-images?name=grp-q.png", bytes.NewReader(samplePNGBytes(12, 12)))
	reqImg.AddCookie(&http.Cookie{Name: cookie, Value: session})
	reqImg.Header.Set("Origin", origin)
	reqImg.Header.Set("X-CSRF-Token", csrf)
	reqImg.Header.Set("Content-Type", "image/png")
	recImg := httptest.NewRecorder()
	h.ServeHTTP(recImg, reqImg)
	if recImg.Code != 201 {
		t.Fatalf("upload image failed: %d", recImg.Code)
	}
	var imgInfo store.ChatImageInfo
	_ = json.Unmarshal(recImg.Body.Bytes(), &imgInfo)

	reqFile := httptest.NewRequest("POST", origin+"/api/chat-files?name=grp-q.txt", strings.NewReader("GroupQueuedFile"))
	reqFile.AddCookie(&http.Cookie{Name: cookie, Value: session})
	reqFile.Header.Set("Origin", origin)
	reqFile.Header.Set("X-CSRF-Token", csrf)
	reqFile.Header.Set("Content-Type", "text/plain")
	recFile := httptest.NewRecorder()
	h.ServeHTTP(recFile, reqFile)
	if recFile.Code != 201 {
		t.Fatalf("upload file failed: %d", recFile.Code)
	}
	var fileInfo store.ChatInputFileInfo
	_ = json.Unmarshal(recFile.Body.Bytes(), &fileInfo)

	// Reject mutually exclusive flags
	if bad := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text": "x", "client_request_id": "grp-bad", "new_task": true, "direct": true,
	}); bad.Code != 400 {
		t.Fatalf("expected 400 on new_task+direct, got %d", bad.Code)
	}

	// 1. Start blocking discussion #1
	blockMode.Store(1)
	rBlock1 := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text": "阻塞讨论1", "client_request_id": "grp-block-1",
	})
	if rBlock1.Code != 202 {
		t.Fatalf("start block-1 failed: %d %s", rBlock1.Code, rBlock1.Body.String())
	}
	var resBlock1 struct {
		Run     store.GroupRun     `json:"run"`
		Message store.GroupMessage `json:"message"`
	}
	_ = json.Unmarshal(rBlock1.Body.Bytes(), &resBlock1)
	select {
	case <-blockStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("block-1 never started")
	}
	blockMode.Store(0)

	// Queue gq1 (plain) and gq2 (mentions + quote + image + file)
	rGQ1 := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text":              "第一条群排队",
		"client_request_id": "grp-q-1",
		"new_task":          true,
	})
	rGQ2 := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text":              "第二条编辑群排队",
		"client_request_id": "grp-q-2",
		"mentions":          []string{b2.ID},
		"image_ids":         []string{imgInfo.ID},
		"file_ids":          []string{fileInfo.ID},
		"quote": map[string]any{
			"text":        "阻塞讨论1",
			"role":        "user",
			"sender_name": "我",
			"message_id":  resBlock1.Message.ID,
		},
		"new_task": true,
	})
	if rGQ1.Code != 202 || rGQ2.Code != 202 {
		t.Fatalf("queue group messages failed: %d %d", rGQ1.Code, rGQ2.Code)
	}
	var resGQ1, resGQ2 struct {
		Message store.GroupMessage `json:"message"`
	}
	_ = json.Unmarshal(rGQ1.Body.Bytes(), &resGQ1)
	_ = json.Unmarshal(rGQ2.Body.Bytes(), &resGQ2)
	if resGQ1.Message.State != "queued" || resGQ2.Message.State != "queued" {
		t.Fatalf("expected queued states: %s %s", resGQ1.Message.State, resGQ2.Message.State)
	}

	// Sidebar Preview must NOT be overwritten by queued user messages
	gLatest, err := db.Group(grp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(gLatest.Preview, "第二条编辑群排队") || strings.Contains(gLatest.Preview, "第一条群排队") {
		t.Fatalf("queued group messages leaked into sidebar preview: %q", gLatest.Preview)
	}

	// Dequeue gq2 restores text, mentions, quote, images, files and removes message
	dqRec := callJSON("POST", fmt.Sprintf("/api/groups/%s/messages/%d/dequeue", grp.ID, resGQ2.Message.ID), nil)
	if dqRec.Code != 200 {
		t.Fatalf("dequeue group message failed: %d %s", dqRec.Code, dqRec.Body.String())
	}
	var dq store.DequeuedGroupMessage
	if err := json.Unmarshal(dqRec.Body.Bytes(), &dq); err != nil {
		t.Fatal(err)
	}
	if dq.Text != "第二条编辑群排队" || len(dq.Mentions) != 1 || dq.Mentions[0] != b2.ID || dq.Quote == nil || dq.Quote.MessageID != resBlock1.Message.ID || len(dq.Images) != 1 || len(dq.Files) != 1 {
		t.Fatalf("unexpected group dequeued payload: %+v", dq)
	}

	// Queue gq3 and delete it with DELETE .../queued (204)
	rGQ3 := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text":              "第三条删除群排队",
		"client_request_id": "grp-q-3",
		"new_task":          true,
	})
	var resGQ3 struct {
		Message store.GroupMessage `json:"message"`
	}
	_ = json.Unmarshal(rGQ3.Body.Bytes(), &resGQ3)
	if delRec := callJSON("DELETE", fmt.Sprintf("/api/groups/%s/messages/%d/queued", grp.ID, resGQ3.Message.ID), nil); delRec.Code != 204 {
		t.Fatalf("expected 204 deleting queued group msg, got %d %s", delRec.Code, delRec.Body.String())
	}

	// Promote gq1 immediately via send-now while block-1 is running
	nowRec := callJSON("POST", fmt.Sprintf("/api/groups/%s/messages/%d/send-now", grp.ID, resGQ1.Message.ID), nil)
	if nowRec.Code != 202 {
		t.Fatalf("send-now group msg failed: %d %s", nowRec.Code, nowRec.Body.String())
	}
	var resNow struct {
		Run     store.GroupRun     `json:"run"`
		Message store.GroupMessage `json:"message"`
	}
	if err := json.Unmarshal(nowRec.Body.Bytes(), &resNow); err != nil || resNow.Message.ID == 0 || resNow.Run.ID == "" {
		t.Fatalf("invalid send-now response: %s %v", nowRec.Body.String(), err)
	}
	waitBodySucceeded("第一条群排队")
	waitGroupIdle()

	// 2. Natural completion auto-promotes queued group message
	blockMode.Store(2)
	rBlock2 := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text": "阻塞讨论2", "client_request_id": "grp-block-2",
	})
	if rBlock2.Code != 202 {
		t.Fatal(rBlock2.Code, rBlock2.Body.String())
	}
	select {
	case <-blockStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("block-2 never started")
	}
	rAutoQ := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text": "结束后自动推进的消息", "client_request_id": "grp-auto-q", "new_task": true,
	})
	var resAutoQ struct {
		Message store.GroupMessage `json:"message"`
	}
	_ = json.Unmarshal(rAutoQ.Body.Bytes(), &resAutoQ)
	if resAutoQ.Message.State != "queued" {
		t.Fatalf("expected queued before release, got %s", resAutoQ.Message.State)
	}
	blockMode.Store(0)
	close(gateCh)
	waitBodySucceeded("结束后自动推进的消息")
	waitGroupIdle()

	// 3. Stop run keeps queued message queued (no auto-start), then direct send interrupts running discussion immediately
	blockMode.Store(1)
	rBlock3 := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text": "阻塞讨论3", "client_request_id": "grp-block-3",
	})
	if rBlock3.Code != 202 {
		t.Fatal(rBlock3.Code, rBlock3.Body.String())
	}
	select {
	case <-blockStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("block-3 never started")
	}
	blockMode.Store(0)
	rStayQ := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text": "停止后保留队列", "client_request_id": "grp-stay-q", "new_task": true,
	})
	var resStayQ struct {
		Message store.GroupMessage `json:"message"`
	}
	_ = json.Unmarshal(rStayQ.Body.Bytes(), &resStayQ)
	if stopRec := callJSON("POST", "/api/groups/"+grp.ID+"/stop", nil); stopRec.Code != 200 {
		t.Fatalf("stop group run failed: %d %s", stopRec.Code, stopRec.Body.String())
	}
	waitGroupIdle()
	convAfterStop, err := db.GroupConversation(grp.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var stayFound bool
	for _, msg := range convAfterStop.Messages {
		if msg.ID == resStayQ.Message.ID {
			stayFound = true
			if msg.State != "queued" {
				t.Fatalf("expected queued message to stay queued after manual stop, got %s", msg.State)
			}
		}
	}
	if !stayFound {
		t.Fatal("missing queued message after manual stop")
	}
	if delStay := callJSON("DELETE", fmt.Sprintf("/api/groups/%s/messages/%d/queued", grp.ID, resStayQ.Message.ID), nil); delStay.Code != 204 {
		t.Fatalf("cleanup queued msg failed: %d", delStay.Code)
	}

	// Direct send interrupts blocking discussion immediately
	blockMode.Store(1)
	rBlock4 := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text": "阻塞讨论4", "client_request_id": "grp-block-4",
	})
	if rBlock4.Code != 202 {
		t.Fatal(rBlock4.Code, rBlock4.Body.String())
	}
	select {
	case <-blockStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("block-4 never started")
	}
	blockMode.Store(0)
	rDirect := callJSON("POST", "/api/groups/"+grp.ID+"/messages", map[string]any{
		"text": "直接打断群聊执行", "client_request_id": "grp-direct-1", "direct": true,
	})
	if rDirect.Code != 202 {
		t.Fatalf("direct group send failed: %d %s", rDirect.Code, rDirect.Body.String())
	}
	var resDirect struct {
		Message store.GroupMessage `json:"message"`
	}
	_ = json.Unmarshal(rDirect.Body.Bytes(), &resDirect)
	waitBodySucceeded("直接打断群聊执行")
	waitGroupIdle()
}
