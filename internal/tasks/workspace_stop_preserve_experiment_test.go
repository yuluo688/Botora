package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bothub/internal/agent"
	"bothub/internal/browser"
	"bothub/internal/store"
	"github.com/cloudwego/eino/components/tool"
)

// Test-only, deny-by-default model tool allowlist for an explicitly selected
// observe/ask-human mode. Screenshot delivery and artifact actions are not yet
// included: permission to observe is not permission to export sensitive data.
func experimentObservationTools(ctx context.Context, all []tool.BaseTool) (map[string]tool.InvokableTool, error) {
	allowed := map[string]bool{"inspect_browser_workspace": true, "request_browser_takeover": true, "request_browser_login": true, "report_blocked": true}
	out := map[string]tool.InvokableTool{}
	for _, base := range all {
		info, err := base.Info(ctx)
		if err != nil {
			return nil, err
		}
		if allowed[info.Name] {
			out[info.Name] = base.(tool.InvokableTool)
		}
	}
	return out, nil
}

func TestExperimentalObservationOnlyToolsPreserveHumanTakeover(t *testing.T) {
	if os.Getenv("BOTHUB_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var hits, clicks atomic.Int32
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/click" {
			clicks.Add(1)
			fmt.Fprint(w, "clicked")
			return
		}
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		fmt.Fprint(w, `<title>fixture</title><button onclick="fetch('/click')">Confirm</button><p id="state">manual-only-result</p>`)
	}))
	defer fixture.Close()
	a := newTestAssistant(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	manager := browser.New(ctx, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", time.Minute)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	a.s.ctx, a.s.browser = ctx, manager
	a.s.browserSlots = make(chan struct{}, 3)
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.ctx, a.r.cancel = context.WithCancel(ctx)
	a.r.wake = make(chan struct{}, 1)
	a.r.opt = &Options{WorkspaceProfiles: profiles, Grace: time.Minute}
	a.interactive = true
	defer a.close()
	if _, err := a.openWorkspace(ctx, map[string]string{"target": fixture.URL}); err != nil {
		t.Fatal(err)
	}
	all := append(a.tools(a.r.gen), agent.Tool{Name: "future_unknown_action", Run: func(context.Context, string) (string, error) { t.Error("unknown action invoked"); return "", nil }})
	tools, err := experimentObservationTools(ctx, all)
	if err != nil {
		t.Fatal(err)
	}
	if tools["future_unknown_action"] != nil {
		t.Fatal("unknown future tool was allowed")
	}
	for _, name := range []string{"click_browser_workspace", "pointer_browser_workspace", "evaluate_browser_workspace", "open_browser_workspace", "navigate_browser_history", "type_browser_workspace", "key_browser_workspace", "handle_browser_dialog", "close_browser_tab", "capture_browser_workspace", "capture_full_browser_workspace"} {
		if tools[name] != nil {
			t.Fatalf("unsafe tool exposed: %s", name)
		}
	}
	for _, name := range []string{"inspect_browser_workspace", "request_browser_takeover", "request_browser_login", "report_blocked"} {
		if tools[name] == nil {
			t.Fatalf("missing allowed tool: %s", name)
		}
	}
	out, err := tools["inspect_browser_workspace"].InvokableRun(ctx, `{}`)
	if err != nil || !strings.Contains(out, "manual-only-result") {
		t.Fatalf("observation failed: %s %v", out, err)
	}
	if hits.Load() != 1 || clicks.Load() != 0 {
		t.Fatalf("observation caused network action: hits=%d clicks=%d", hits.Load(), clicks.Load())
	}
	out, err = tools["request_browser_login"].InvokableRun(ctx, `{"reason":"credentials","message":"我需要你协助登录这一步。"}`)
	if err != nil || !strings.Contains(out, "waiting_for_human") || a.r.t.State != "waiting_user" {
		t.Fatalf("login takeover unavailable: %s %+v %v", out, a.r.t, err)
	}
	if _, err := tools["inspect_browser_workspace"].InvokableRun(ctx, `{}`); !errors.Is(err, errFenced) {
		t.Fatalf("model could inspect after human request: %v", err)
	}
	if hits.Load() != 1 || clicks.Load() != 0 {
		t.Fatalf("login request acted on page: hits=%d clicks=%d", hits.Load(), clicks.Load())
	}
	t.Log("test-only allowlist: observed same synthetic page; click, script, navigation, typing and export tools absent; login takeover remains available and fences further model tools")
}

// This deliberately test-only prototype demonstrates a possible cleanup
// ordering. It is not an API, a user action, or production cancellation logic.
func experimentRetainAfterStop(a *assistantRun) error {
	a.r.gate.Lock()
	defer a.r.gate.Unlock()
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.r.t.State != "cancelled" || a.r.ctx.Err() == nil || a.s.ctx == nil || a.s.ctx.Err() != nil || a.s.closing || a.s.lease != nil || a.s.active[a.r.t.ID] != a.r || a.workspaceSession == nil || a.workspaceSession.Page == nil || a.s.idleBrowsers[a.r.t.BotID] != nil {
		return errors.New("experimental transfer preconditions not met")
	}
	select {
	case <-a.workspaceSession.Done():
		return errors.New("experimental page already closed")
	default:
	}
	a.s.idleBrowsers[a.r.t.BotID] = a.workspaceSession
	a.workspaceSession = nil
	return nil
}

func TestExperimentalStopRetainsFencedWorkspace(t *testing.T) {
	if os.Getenv("BOTHUB_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<title>fixture</title><p id="state">initial</p>`)
	}))
	defer fixture.Close()
	a := newTestAssistant(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	manager := browser.New(ctx, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", time.Minute)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	a.s.ctx = ctx
	a.s.browser = manager
	a.s.browserSlots = make(chan struct{}, 3)
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.s.idleBrowsers = make(map[string]*browser.ProfileSession)
	a.r.ctx, a.r.cancel = context.WithCancel(ctx)
	a.r.wake = make(chan struct{}, 1)
	a.r.opt = &Options{WorkspaceProfiles: profiles, Grace: time.Minute}
	a.interactive = true
	if _, err := a.openWorkspace(ctx, map[string]string{"target": fixture.URL}); err != nil {
		t.Fatal(err)
	}
	page := a.workspaceSession.Page
	var old tool.InvokableTool
	for _, base := range a.tools(a.r.gen) {
		info, e := base.Info(ctx)
		if e != nil {
			t.Fatal(e)
		}
		if info.Name == "inspect_browser_workspace" {
			old = base.(tool.InvokableTool)
		}
	}
	if old == nil {
		t.Fatal("missing original tool")
	}
	if _, err := a.requestWorkspaceTakeover(ctx, map[string]string{"reason": "confirmation", "message": "我需要你确认当前页面的这一步。"}); err != nil {
		t.Fatal(err)
	}
	task, token, err := a.s.TakeoverBot("b1", a.r.t.ID, a.r.t.Version, "owner")
	if err != nil {
		t.Fatal(err)
	}
	control, err := a.s.ConnectBot(ctx, "b1", task.ID, "owner", token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.page.EvaluateWorkspace(ctx, `document.querySelector('#state').textContent='manual-only-result'`); err != nil {
		t.Fatal(err)
	}
	queued, err := a.s.db.SubmitChat("b1", "next-task", "继续核对页面，不要点击", "")
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := a.s.Cancel(task.ID, task.Version)
	if err != nil || stopped.State != "cancelled" {
		t.Fatal(stopped, err)
	}
	select {
	case <-control.Done():
	case <-ctx.Done():
		t.Fatal("old control not revoked")
	}
	if _, err := a.s.ConnectBot(ctx, "b1", task.ID, "owner", token); !errors.Is(err, ErrControl) {
		t.Fatalf("old token usable: %v", err)
	}
	if _, err := old.InvokableRun(ctx, `{}`); !errors.Is(err, errFenced) {
		t.Fatalf("old model tool usable: %v", err)
	}
	if _, err := a.s.db.ClaimNext(ctx, []string{"b1"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("queued task claimed before cleanup: %v", err)
	}
	// Refusals must not transfer or overwrite sessions, even during shutdown.
	checkRefusal := func(reason string) {
		t.Helper()
		before := a.workspaceSession
		existing := a.s.idleBrowsers["b1"]
		if err := experimentRetainAfterStop(a); err == nil || a.workspaceSession != before || a.s.idleBrowsers["b1"] != existing {
			t.Fatalf("%s: transfer did not fail closed: %v", reason, err)
		}
	}
	a.s.closing = true
	checkRefusal("service closing")
	a.s.closing = false
	deadContext, stopService := context.WithCancel(ctx)
	stopService()
	a.s.ctx = deadContext
	checkRefusal("service context cancelled")
	a.s.ctx = ctx
	occupied := &browser.ProfileSession{}
	a.s.idleBrowsers["b1"] = occupied
	checkRefusal("existing idle browser")
	delete(a.s.idleBrowsers, "b1")
	a.s.lease = &lease{}
	checkRefusal("existing control lease")
	a.s.lease = nil
	delete(a.s.active, task.ID)
	checkRefusal("old run is not active owner")
	a.s.active[task.ID] = a.r
	a.r.t.State = "running"
	checkRefusal("old task not cancelled")
	a.r.t.State = "cancelled"

	// An already-running tool holds the same gate; the transfer must wait for
	// it rather than exposing its page to a successor while it is in flight.
	a.r.gate.Lock()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() { close(started); done <- experimentRetainAfterStop(a) }()
	<-started
	select {
	case err := <-done:
		a.r.gate.Unlock()
		t.Fatalf("transferred while action gate held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if a.s.idleBrowsers["b1"] != nil {
		a.r.gate.Unlock()
		t.Fatal("page published while action gate held")
	}
	a.r.gate.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("transfer did not finish after gate release")
	}
	if err := experimentRetainAfterStop(a); err == nil || a.s.idleBrowsers["b1"].Page != page {
		t.Fatal("duplicate transfer overwrote retained page")
	}
	a.close()
	delete(a.s.active, task.ID) // mirrors worker's post-cleanup release
	other, err := a.s.Workspace("b2", "owner")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range other.Pages {
		if p.SharedBrowser {
			t.Fatal("other Bot sees shared page")
		}
	}
	claimed, err := a.s.db.ClaimNext(ctx, nil)
	if err != nil || claimed.ID != queued.ID {
		t.Fatalf("queued task not available after cleanup: %+v %v", claimed, err)
	}
	retained := a.s.idleBrowsers["b1"]
	if retained == nil || retained.Page != page {
		t.Fatal("same page not retained")
	}
	view, err := retained.ObserveWorkspace(ctx)
	if err != nil || !strings.Contains(view.Text, "manual-only-result") {
		t.Fatalf("page state lost: %+v %v", view, err)
	}
	if err := retained.Finish(); err != nil {
		t.Fatal(err)
	}
	// The same session must not be resurrected after its browser has closed.
	delete(a.s.idleBrowsers, "b1")
	a.s.active[task.ID] = a.r
	a.workspaceSession = retained
	if err := experimentRetainAfterStop(a); err == nil || a.s.idleBrowsers["b1"] != nil {
		t.Fatal("closed browser was retained")
	}
	a.workspaceSession = nil
	<-a.s.browserSlots
	t.Log("test-only transfer: old control and model tool fenced; action gate blocks transfer; shutdown, occupied session, active lease, wrong owner, wrong state, duplicate and closed page rejected; same DOM retained and other Bot isolated")
}

// A follow-up's ordinary bounded history is not a durable safety-constraint
// channel: sufficiently long intervening turns can move the original out of
// the model input. The proposed recovery must not rely on this replay alone.
func TestExperimentalFollowupHistoryCannotGuaranteeOriginalConstraints(t *testing.T) {
	a := newTestAssistant(t)
	const constraint = "不得自行点击确认按钮"
	// Use a fresh thread so the original constrained task is the first turn.
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old, err := db.SubmitChat("b1", "constraint-source", "打开页面；"+constraint, "")
	if err != nil {
		t.Fatal(err)
	}
	old, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Transition(old.ID, old.Version, "cancelled", "未完成"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		item, e := db.SubmitChat("b1", fmt.Sprintf("filler-%d", i), strings.Repeat("x", 1500), "")
		if e != nil {
			t.Fatal(e)
		}
		item, e = db.Claim(t.Context(), "b1")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.CompleteChat(item.ID, item.Version, "已收到"); e != nil {
			t.Fatal(e)
		}
	}
	next, err := db.SubmitChat("b1", "continuation", "继续当前页面", "")
	if err != nil {
		t.Fatal(err)
	}
	next, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	a.s.db = db
	conversation, older, err := a.s.chatContext(next, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range conversation.Turns {
		if strings.Contains(turn.Prompt, constraint) {
			t.Fatal("fixture did not evict old constraint")
		}
	}
	if older <= 0 {
		t.Fatal("older history not available")
	}
	if strings.Contains(conversation.Handoff, constraint) || strings.Contains(conversation.Memory, constraint) {
		t.Fatal("unexpected explicit constraint channel")
	}
	t.Log("bounded follow-up history omitted original no-click constraint; older history remains available but is not automatically enforced")
}

// Test-only proposal. Parent and child IDs here are explicitly selected by the
// test; production would require an atomic, authenticated, immutable linkage.
type experimentalContinuationInput struct {
	Original      string   `json:"original_request"`
	Interjections []string `json:"user_interjections"`
	Followup      string   `json:"followup_request"`
}

func experimentContinuationInput(db *store.Store, bot, parentID, childID string, budget int) ([]byte, error) {
	parent, err := db.Task(parentID)
	if err != nil {
		return nil, err
	}
	child, err := db.Task(childID)
	if err != nil {
		return nil, err
	}
	if parent.ID == child.ID || parent.BotID != bot || child.BotID != bot || parent.Kind != store.KindChat || child.Kind != store.KindChat || parent.State != "cancelled" || child.State != "running" {
		return nil, store.ErrConflict
	}
	notes, err := db.InterjectionPrompts(parent.ID)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(experimentalContinuationInput{Original: parent.Goal, Interjections: notes, Followup: child.Goal})
	if err != nil {
		return nil, err
	}
	if budget <= 0 || len(encoded) > budget {
		return nil, errors.New("complete continuation input exceeds budget")
	}
	return encoded, nil
}

func TestExperimentalContinuationIncludesWholeOriginalAndNotes(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const original = "打开页面；不得自行点击确认按钮。\n内容含 \"引号\" 和换行"
	const note1 = "登录、验证码均由我处理，不要绕过。"
	const note2 = "继续时保留先前限制，不要提交表单。"
	const followup = "继续当前页面，先观察。"
	parent, err := db.SubmitChat("b1", "parent", original, "")
	if err != nil {
		t.Fatal(err)
	}
	parent, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	for i, note := range []string{note1, note2} {
		interjection, _, err := db.SubmitInterjection("b1", fmt.Sprintf("note-%d", i), note, parent.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.CompleteChat(interjection.ID, interjection.Version, "收到"); err != nil {
			t.Fatal(err)
		}
	}
	parent, err = db.Transition(parent.ID, parent.Version, "cancelled", "未完成")
	if err != nil {
		t.Fatal(err)
	}
	child, err := db.SubmitChat("b1", "child", followup, "")
	if err != nil {
		t.Fatal(err)
	}
	child, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	input, err := experimentContinuationInput(db, "b1", parent.ID, child.ID, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	var decoded experimentalContinuationInput
	if err := json.Unmarshal(input, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Original != original || decoded.Followup != followup || len(decoded.Interjections) != 2 || decoded.Interjections[0] != note1 || decoded.Interjections[1] != note2 {
		t.Fatalf("input changed: %+v", decoded)
	}
	if result, err := experimentContinuationInput(db, "b1", parent.ID, child.ID, len(input)-1); err == nil || result != nil {
		t.Fatal("oversize input was truncated or accepted")
	}
	if _, err := experimentContinuationInput(db, "b2", parent.ID, child.ID, 1<<16); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("cross-Bot parent accepted: %v", err)
	}
	if _, err := experimentContinuationInput(db, "b1", child.ID, child.ID, 1<<16); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("same task accepted: %v", err)
	}
	if _, err := experimentContinuationInput(db, "b1", "missing", child.ID, 1<<16); err == nil {
		t.Fatal("missing parent accepted")
	}
	// Verify exact untruncated bytes reach the actual agent message construction;
	// this is not evidence that a real model will obey the natural-language text.
	m := &interjectionModel{seen: make(chan string, 1)}
	if _, err := agent.RunChat(t.Context(), m, agent.Conversation{Runtime: string(input)}, "继续"); err != nil {
		t.Fatal(err)
	}
	select {
	case seen := <-m.seen:
		if !strings.Contains(seen, string(input)) {
			t.Fatal("agent input lost the complete payload")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no model input")
	}
	t.Logf("test-only input: complete original, two ordered user notes and followup (%d bytes) reached scripted model; oversize, cross-Bot and invalid source rejected", len(input))
}
