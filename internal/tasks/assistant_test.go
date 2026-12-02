package tasks

import (
	"context"
	"strings"
	"testing"

	"botora/internal/agent"
	"botora/internal/browser"
	"botora/internal/sites"
	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/tool"
)

func newTestAssistant(t *testing.T) *assistantRun {
	t.Helper()
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.SubmitChat("b1", "source", "原始目标", ""); err != nil {
		t.Fatal(err)
	}
	task, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	return &assistantRun{s: &Service{db: db}, r: &run{t: task, ctx: t.Context(), gen: 1, opt: &Options{}}, goal: task.Goal, allowed: make(map[string]sites.Site)}
}

func TestExplicitVisitRetryScope(t *testing.T) {
	for _, tc := range []struct {
		goal string
		want bool
	}{
		{"请打开 https://example.org/ 并读取标题", true},
		{"Visit https://example.org/ and read its title", true},
		{"解释 https://example.org/ 是什么意思", false},
		{"创建一个定时任务，每天打开 https://example.org/ 并整理更新", false},
		{"不要打开 https://example.org/，只解释网址", false},
		{"请打开 https://example.org/ 和 https://example.com/", false},
		{"打开 https://127.0.0.1/", false},
	} {
		if got := explicitVisit(tc.goal); got != tc.want {
			t.Errorf("explicitVisit(%q) = %v, want %v", tc.goal, got, tc.want)
		}
	}
}

func TestAssistantToolsRejectUnobservedTargetAndLateGeneration(t *testing.T) {
	a := newTestAssistant(t)
	a.s.browser = new(browser.Manager) // No Chromium backend should ever be reached here.
	tools := make(map[string]tool.InvokableTool)
	for _, base := range a.tools(1) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		tools[info.Name] = base.(tool.InvokableTool)
	}
	for _, args := range []string{`{"target":"https://127.0.0.1/"}`, `{"target":"https://example.org/model-guessed"}`, `{"target":"s1-1"}`} {
		if got, err := tools["open_public_page"].InvokableRun(t.Context(), args); err != nil || !strings.Contains(got, "只可打开") || a.group != nil {
			t.Fatal(got, err)
		}
	}
	if got, err := tools["search_public_web"].InvokableRun(t.Context(), `{"query":"原始目标","index":"bing"}`); err != nil || !strings.Contains(got, "整条用户消息") || a.searches != 0 {
		t.Fatal(got, err)
	}
	a.r.gen++
	if _, err := tools["report_blocked"].InvokableRun(t.Context(), `{"reason":"unsupported","message":"过期工具调用"}`); err != errFenced || a.blocked != "" {
		t.Fatal(err)
	}
	if a.s.finishAssistantGeneration(a, 1, "过期回复", nil) || a.r.t.State != "running" {
		t.Fatal("late generation changed the task", a.r.t)
	}
}

func TestInteractiveAssistantUsesOneBrowserToolFamily(t *testing.T) {
	a := newTestAssistant(t)
	a.s.browser = new(browser.Manager)
	a.r.opt.WorkspaceProfiles = new(browser.Profiles)
	names := map[string]bool{}
	for _, base := range a.tools(1) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		names[info.Name] = true
	}
	for _, name := range []string{"open_browser_workspace", "inspect_browser_workspace", "capture_browser_workspace", "request_browser_takeover", "request_browser_login"} {
		if !names[name] {
			t.Errorf("missing unified tool %s", name)
		}
	}
	for _, name := range []string{"open_public_page", "inspect_public_page", "capture_public_screenshot", "reopen_saved_public_page", "request_human_login", "upload_browser_workspace"} {
		if names[name] {
			t.Errorf("unexpected browser tool exposed: %s", name)
		}
	}
}

func TestWorkspaceResumeRequiresFreshObservation(t *testing.T) {
	a := newTestAssistant(t)
	a.s.browser = new(browser.Manager)
	a.r.opt.WorkspaceProfiles = new(browser.Profiles)
	a.workspaceNeedsInspection = true
	tools := map[string]tool.InvokableTool{}
	for _, base := range a.tools(1) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		tools[info.Name] = base.(tool.InvokableTool)
	}
	for _, name := range []string{"open_browser_workspace", "click_browser_workspace", "evaluate_browser_workspace", "close_browser_tab", "capture_browser_workspace", "request_browser_takeover", "request_browser_login", "try_browser_verification"} {
		out, err := tools[name].InvokableRun(t.Context(), `{}`)
		if err != nil || !strings.Contains(out, "先调用 inspect_browser_workspace") {
			t.Fatalf("%s not fenced: %s %v", name, out, err)
		}
	}
	out, err := tools["inspect_browser_workspace"].InvokableRun(t.Context(), `{}`)
	if err != nil || !strings.Contains(out, "请先打开") {
		t.Fatal("inspect should not be fenced", out, err)
	}
	// Once a fresh inspection has succeeded, another human request is allowed;
	// without a session here it reaches the ordinary missing-browser check.
	a.workspaceNeedsInspection = false
	for _, name := range []string{"request_browser_takeover", "request_browser_login"} {
		out, err = tools[name].InvokableRun(t.Context(), `{"reason":"credentials","message":"我需要你协助登录这一步。"}`)
		if err != nil || !strings.Contains(out, "请先打开 Bot 浏览器") {
			t.Fatalf("%s remained fenced after inspection: %s %v", name, out, err)
		}
	}
	out, err = tools["report_blocked"].InvokableRun(t.Context(), `{"reason":"access","message":"需要用户处理"}`)
	if err != nil || !strings.Contains(out, "blocked") {
		t.Fatal("report should remain available", out, err)
	}
}

func TestAssistantVerifiesItemAndInvalidatesStaleEvidence(t *testing.T) {
	a := newTestAssistant(t)
	const address = "https://example.org/post/42"
	const excerpt = "正文中的一条完整可核对摘录"
	view := browser.PublicView{URL: address, Title: "一篇公开文章", Text: excerpt, BodyLines: []string{excerpt}}
	args := map[string]string{"kind": "item", "evidence": excerpt}
	_, _ = a.observe(view, nil)
	if _, err := a.deliver(t.Context(), args); err == nil || a.receipt.URL != "" {
		t.Fatal("non-article observation accepted as original body")
	}
	view.ItemPage = true
	_, _ = a.observe(view, nil)
	args["evidence"] = "完全不存在的另外一段文字"
	if _, err := a.deliver(t.Context(), args); err == nil || a.receipt.URL != "" {
		t.Fatal("fabricated quote accepted")
	}
	args["evidence"] = excerpt
	if _, err := a.deliver(t.Context(), args); err != nil || a.receipt != (store.BrowseReceipt{URL: address, Evidence: excerpt}) {
		t.Fatal(a.receipt, err)
	}
	_, _ = a.observe(browser.PublicView{}, browser.ErrPublicAccessGate)
	if a.receipt != (store.BrowseReceipt{}) || len(a.body) != 0 {
		t.Fatal("gate left previous receipt active")
	}
	if _, err := a.search(t.Context(), map[string]string{"query": "示例", "index": "bing"}); err == nil || err.Error() != browser.ErrPublicAccessGate.Error() {
		t.Fatal("search continued after the site gate", err)
	}
}

func TestScopedLoginTargetRequiresApprovedDirectory(t *testing.T) {
	a := newTestAssistant(t)
	a.r.opt.LoginURL = "https://example.org/account-access"
	a.r.opt.LoginProfiles = new(browser.Profiles)
	a.r.opt.LoginReadPath = "/reports/"
	a.r.opt.LoginReadSelector = "#report"
	for _, tc := range []struct {
		address string
		want    bool
	}{
		{"https://example.org/reports/article", true},
		{"https://example.org/other/article", false},
		{"https://other.org/reports/article", false},
		{"https://example.org/reports/verify", false},
	} {
		site, ok := sites.PublicWeb(tc.address)
		if !ok || a.scopedLoginTarget(site) != tc.want {
			t.Errorf("unexpected scope for %s", tc.address)
		}
	}
	a.isGroup = true
	site, _ := sites.PublicWeb("https://example.org/reports/article")
	if a.scopedLoginTarget(site) {
		t.Fatal("private read consent must not put its result in group history")
	}
}

func TestAssistantAmbiguityDoesNotPublishAProfile(t *testing.T) {
	a := newTestAssistant(t)
	a.source, _ = sites.PublicWeb("https://example.org/account/first")
	first := browser.PublicView{URL: a.source.URL, Title: "曲奇菌 - 个人资料", Headings: []string{"不是曲奇菌"}}
	_, _ = a.observe(first, nil)
	args := map[string]string{"kind": "profile", "evidence": "曲奇菌"}
	if _, err := a.deliver(t.Context(), args); err == nil {
		t.Fatal("title alone was accepted as account evidence")
	}
	first.Headings[0] = "曲奇菌"
	_, _ = a.observe(first, nil)
	if _, err := a.deliver(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	second := first
	second.URL = "https://example.org/account/second"
	_, _ = a.observe(second, nil)
	if _, err := a.deliver(t.Context(), args); err == nil || a.receipt.URL != "" {
		t.Fatal("two observed pages with the same display name were treated as one confirmed user")
	}
	var blocked tool.InvokableTool
	for _, base := range a.tools(1) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if info.Name == "report_blocked" {
			blocked = base.(tool.InvokableTool)
		}
	}
	result, err := blocked.InvokableRun(t.Context(), `{"reason":"ambiguous","message":"有两个同名账号。请提供账号 ID 或头像特征，未执行关注。"}`)
	if err != nil || result != `{"blocked":true}` {
		t.Fatal(result, err)
	}
	const clarification = "你有这个账号的抖音号吗？同名账号无法区分，我没有关注任何一个。"
	if !a.s.finishAssistantGeneration(a, 1, clarification, nil) || a.r.t.State != "failed" || !strings.Contains(a.r.t.Message, "未执行关注") || a.receipt.URL != "" {
		t.Fatal(a.r.t, a.receipt)
	}
	if reply, err := a.s.db.ChatReply(a.r.t.ID); err != nil || reply != clarification {
		t.Fatal(reply, err)
	}
}

func TestAssistantCanAnswerWithoutBrowseReceipt(t *testing.T) {
	a := newTestAssistant(t)
	if _, err := a.open(t.Context(), map[string]string{"target": "https://example.org/unavailable"}); err == nil {
		t.Fatal("unexpected navigation")
	}
	const reply = "没能打开网页。不过你也问了这个词的意思，我可以先解释。"
	if !a.s.finishAssistantGeneration(a, 1, reply, nil) || a.r.t.State != "succeeded" || a.receipt.URL != "" {
		t.Fatal(a.r.t, a.receipt)
	}
	if got, err := a.s.db.ChatReply(a.r.t.ID); err != nil || got != reply {
		t.Fatal(got, err)
	}
}

func TestAssistantDoesNotMarkUnverifiedWebOperationComplete(t *testing.T) {
	a := newTestAssistant(t)
	a.publicOpenAttempted = true
	const reply = "已核对网页。"
	if !a.s.finishAssistantGeneration(a, 1, reply, nil) || a.r.t.State != "failed" || !strings.Contains(a.r.t.Message, "未生成浏览回执") {
		t.Fatal(a.r.t)
	}
	if got, err := a.s.db.ChatReply(a.r.t.ID); err != nil || got != reply {
		t.Fatal(got, err)
	}
}

type testAssistantNote struct {
	text        string
	ignoreWrite bool
}

func (n *testAssistantNote) Read(context.Context) (string, error) { return n.text, nil }
func (n *testAssistantNote) Close()                               {}
func (n *testAssistantNote) Replace(_ context.Context, text string) error {
	if !n.ignoreWrite {
		n.text = text
	}
	return nil
}

func TestAssistantEditorRequiresReadAndMatchingReadback(t *testing.T) {
	a := newTestAssistant(t)
	n := &testAssistantNote{ignoreWrite: true}
	a.note = n
	const text = "第一行\n第二行"
	args := map[string]string{"text": text}
	if _, err := a.replaceNote(t.Context(), args); err == nil {
		t.Fatal("write without observation was accepted")
	}
	if _, err := a.readNote(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.replaceNote(t.Context(), args); err == nil || a.noteText != "" {
		t.Fatal("no-op write was accepted as verified")
	}
	n.ignoreWrite = false
	if _, err := a.replaceNote(t.Context(), args); err != nil || a.noteText != text {
		t.Fatal(err, a.noteText)
	}
	const reply = "我保留了你要求的两行格式。"
	if !a.s.finishAssistantGeneration(a, 1, reply, nil) {
		t.Fatal("verified note did not finish")
	}
	if got, err := a.s.db.DesktopNote(a.r.t.ID); err != nil || got.Text != text || len(got.SHA256) != 64 {
		t.Fatal(got, err)
	}
	if c, err := a.s.db.Conversation("b1", 0); err != nil || len(c.Turns) != 1 || c.Turns[0].Kind != store.KindDesktop || c.Turns[0].Reply != reply {
		t.Fatal(c, err)
	}
}

func TestAssistantClearsLiveAtomicallyWithCompletionAndTransition(t *testing.T) {
	a := newTestAssistant(t)
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.publishLive(t.Context(), 1, agent.LiveOutput{Reset: true, Text: "流式输出文本"})
	turns, rev := a.s.LiveChatFeed(0)
	if len(turns) != 1 || turns[0].TaskID != a.r.t.ID || turns[0].Text != "流式输出文本" || rev == 0 {
		t.Fatalf("unexpected live feed while running: turns=%+v rev=%d", turns, rev)
	}

	const reply = "流式输出文本"
	if !a.s.finishAssistantGeneration(a, 1, reply, nil) || a.r.t.State != "succeeded" {
		t.Fatalf("finishAssistantGeneration did not succeed: %+v", a.r.t)
	}
	if a.r.live != nil {
		t.Fatalf("expected live output cleared after completion: %+v", a.r.live)
	}
	turns, nextRev := a.s.LiveChatFeed(rev)
	if len(turns) != 0 || nextRev == rev {
		t.Fatalf("expected empty live feed after completion: turns=%+v rev=%d->%d", turns, rev, nextRev)
	}

	a2 := newTestAssistant(t)
	a2.s.active = map[string]*run{a2.r.t.ID: a2.r}
	a2.publishLive(t.Context(), 1, agent.LiveOutput{Reset: true, Text: "暂停前的文本"})
	a2.s.mu.Lock()
	err := a2.s.change(a2.r, "pausing", "正在暂停")
	a2.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if a2.r.live != nil {
		t.Fatalf("expected live output cleared when leaving running state: %+v", a2.r.live)
	}
}
