package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestChatPanelOnMobileViewport(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test the actual chat panel in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>UI 验收</title><main>右栏接管测试页面</main>`)
	}))
	defer site.Close()
	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		var req struct{ Model string }
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer synthetic" || json.NewDecoder(bytes.NewReader(raw)).Decode(&req) != nil || req.Model != "ui-test" {
			t.Error("worker did not use the model settings entered in the browser")
			w.WriteHeader(400)
			return
		}
		if strings.Contains(body, "验证右栏接管") {
			w.Header().Set("Content-Type", "application/json")
			tool := func(id, name, args string) {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": args}}})
			}
			if !strings.Contains(body, `"call_id":"ui-open"`) {
				args, _ := json.Marshal(map[string]string{"target": site.URL})
				tool("ui-open", "open_browser_workspace", string(args))
				return
			}
			if !strings.Contains(body, `"call_id":"ui-takeover"`) {
				tool("ui-takeover", "request_browser_takeover", `{"reason":"confirmation","message":"请接管确认页面。"}`)
				return
			}
			fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已完成接管验证"}]}]}`)
			return
		}
		select {
		case arrived <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"手机面板测试回复"}]}],"usage":{"input_tokens":12345,"output_tokens":321,"total_tokens":12666}}`)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	proxy, stopProxy, err := browser.StartEgressProxy()
	if err != nil {
		t.Fatal(err)
	}
	defer stopProxy()
	backend := browser.New(ctx, exe, proxy, time.Second)
	defer backend.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, exe, "unused", backend)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	const password = "Synthetic-Test1!"
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + l.Addr().String()
	settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin, appsettings.Settings{}, profiles)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(ctx, db, backend, opt)
	defer svc.Close()
	srv := &http.Server{Handler: httpapi.NewApplication(db, svc, origin, "", settings)}
	defer srv.Close()
	go srv.Serve(l)
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := newZhCNPanel(t, alloc, chromedp.WithErrorf(func(string, ...any) {}))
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
			if err := os.WriteFile(filepath.Join(dir, name), png, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	const bubblesAlignWithComposer = `(() => {
		const bubble = document.querySelector('.single-chat .chat-bubble.prompt');
		const composer = document.querySelector('.chat-compose');
		return bubble?.getClientRects().length > 0 && composer?.getClientRects().length > 0 &&
			Math.abs(bubble.getBoundingClientRect().right - composer.getBoundingClientRect().right) <= 1;
	})()`
	run(setDeviceMetrics(390, 844, true), chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`), chromedp.SendKeys(`#setup-password`, password), chromedp.SendKeys(`#confirm-password`, password), chromedp.Click(`.login form button[type="submit"]`))
	run(chromedp.WaitVisible(`.bot-sidebar .bot-row`),
		pollJS(`Array.from(document.querySelectorAll('.mobile-nav button')).map(b => b.textContent.trim()).join(',') === '列表,用量,设置'`),
		chromedp.Click(`.bot-sidebar .bot-row`),
		chromedp.WaitVisible(`#chat-message`),
		pollJS(`!document.querySelector('.mobile-nav') && !document.querySelector('#chat-message').disabled && document.querySelector('.model-offline').textContent.includes('在 Bot 浏览器中打开')`),
		chromedp.Click(`[aria-label="返回 Bot 列表"]`),
		chromedp.WaitVisible(`.mobile-nav button[aria-label="应用设置"]`))
	run(chromedp.Click(`.mobile-nav button[aria-label="应用设置"]`),
		chromedp.WaitVisible(`.app-settings-page #add-provider-btn`),
		pollJS(`document.title === 'Botora' && !document.querySelector('.app-settings-page-head [aria-label="返回对话"]') && !/诊断|预设公开网站|X 发布|GitHub|工作区工具|隔离编辑器/.test(document.querySelector('.app-settings-nav').textContent)`))
	run(
		chromedp.Click(`#add-provider-btn`),
		chromedp.WaitVisible(`#provider-name`),
		pollJS(`!document.querySelector('.mobile-nav')`),
		chromedp.SendKeys(`#provider-name`, "合成测试站"),
		chromedp.SendKeys(`#model-endpoint`, upstream.URL+"/v1"),
		chromedp.SendKeys(`#model-name`, "ui-test"),
		chromedp.SendKeys(`#model-key`, "synthetic"),
		chromedp.Click(`#save-provider-btn`),
		chromedp.WaitVisible(`.settings-notice`),
		chromedp.Click(`.provider-card-actions .text-button`),
		chromedp.WaitVisible(`#model-endpoint`),
		pollJS(`document.querySelector('#model-key').value === '' && document.querySelector('#model-endpoint').value.endsWith('/v1/responses')`),
		chromedp.Click(chromedp.Search(`//form[contains(@class,'settings-model')]//button[@type='button' and normalize-space(.)='取消']`)),
		chromedp.WaitVisible(`#add-provider-btn`),
		chromedp.WaitVisible(`.mobile-nav`),
	)
	run(chromedp.Click(`.mobile-nav button:first-child`),
		chromedp.WaitVisible(`.bot-sidebar .bot-row`),
		chromedp.Click(`.bot-sidebar .bot-row`),
		chromedp.WaitVisible(`#chat-message`), pollJS(`document.querySelectorAll('.bot-row').length === 1`),
		pollJS(`!document.querySelector('#chat-site') && !document.querySelector('button[aria-label="选择公开浏览站点"]')`),
		chromedp.SendKeys(`#chat-message`, "通用助手未发送的草稿"),
		pollJS(`document.querySelector('#chat-message').value === '通用助手未发送的草稿'`))
	run(chromedp.Click(`[aria-label="返回 Bot 列表"]`), chromedp.Click(`button[aria-label="新建 Bot"]`),
		chromedp.WaitVisible(`#bot-name`), chromedp.SendKeys(`#bot-name`, "写作 Bot"), chromedp.SendKeys(`#bot-role`, "起草中文说明"),
		chromedp.Click(`.bot-settings .create-actions .accent`),
		pollJS(`document.querySelector('#chat-title')?.textContent.includes('写作 Bot') && document.querySelector('.chat-bubble.reply')?.textContent.includes('写作 Bot') && document.querySelector('#chat-message').value === ''`))
	run(chromedp.Click(`[aria-label="返回 Bot 列表"]`), chromedp.Click(chromedp.Search(`//button[contains(@class,'bot-row') and contains(.,'通用助手')]`)),
		pollJS(`document.querySelector('#chat-title')?.textContent.includes('通用助手') && document.querySelector('#chat-message').value === '通用助手未发送的草稿'`),
		chromedp.Click(`[aria-label="返回 Bot 列表"]`), chromedp.Click(chromedp.Search(`//button[contains(@class,'bot-row') and contains(.,'写作 Bot')]`)),
		pollJS(`document.querySelector('#chat-title')?.textContent.includes('写作 Bot') && document.querySelector('#chat-message').value === ''`))
	const prompt = "手机窄屏的合成任务 https://example.org/"
	run(chromedp.SendKeys(`#chat-message`, prompt),
		pollJS(`document.querySelector('#chat-message').value.startsWith('手机窄屏的合成任务') && document.querySelector('.send-button').type === 'submit' && !document.querySelector('.send-button').disabled`),
		evalVoid(`window.realFetch = window.fetch; window.sentRequests = []; window.fetch = async (...args) => { if (String(args[0]).endsWith('/bots/b2/messages') && args[1]?.method === 'POST') { window.sentRequests.push(JSON.parse(args[1].body)); const response = await window.realFetch(...args); if (window.sentRequests.length === 1) throw new Error('模拟响应丢失'); return response } return window.realFetch(...args) }`),
		chromedp.Click(`.send-button`))
	run(pollJS(`document.querySelector('.send-error')?.textContent.includes('消息可能已经提交')`))
	run(evalVoid(`const composer = document.querySelector('#chat-message'); composer.value = '随后写下的新草稿'; composer.dispatchEvent(new Event('input', { bubbles: true }));`),
		pollJS(`document.querySelector('.send-button').disabled && document.querySelector('.send-error').textContent.includes('手机窄屏的合成任务')`))
	run(
		chromedp.Click(`.send-error button[aria-label="放弃确认"]`),
		chromedp.WaitVisible(`dialog.confirm-dialog[open]`),
		pollJS(`document.querySelector('dialog.confirm-dialog').textContent.includes('重复执行')`),
		chromedp.Click(`dialog.confirm-dialog footer button:first-child`))
	run(pollJS(`document.querySelector('.send-error') && document.querySelector('.send-button').disabled`),
		chromedp.Click(`.send-error button[aria-label="重试确认原消息"]`),
		pollJS(`window.sentRequests.length === 2 && !document.querySelector('.send-error') && document.querySelector('#chat-message').value === '随后写下的新草稿'`),
		evalVoid(`if (window.sentRequests[0].client_request_id !== window.sentRequests[1].client_request_id || window.sentRequests[0].text !== window.sentRequests[1].text) throw Error('retry did not reuse original request'); window.fetch = window.realFetch`))
	if !svc.ChatOpenEnabled() {
		t.Fatal("saving the dialogue model did not enable chat")
	}
	select {
	case <-arrived:
	case <-time.After(6 * time.Second):
		t.Fatal("message submitted in the panel did not reach the worker")
	}
	if u := svc.Usage(); u.BrowserSessions != 0 || u.ActiveTasks != 1 {
		t.Fatal("ordinary model reply should not allocate a browser", u)
	}
	if thread, err := db.Conversation("b2", 0); err != nil || len(thread.Turns) != 2 || thread.Turns[1].Prompt != prompt {
		t.Fatalf("ambiguous response retry must add exactly one turn after the welcome message: %+v %v", thread, err)
	}
	t.Log("real mobile UI retried the original request after a lost response; one task, newer draft retained")
	const noToolbarPlusBtn = `!document.querySelector('.composer-toolbar [aria-label="发送为独立任务"]') && document.querySelectorAll('.composer-toolbar .composer-tool-btn').length === 1`
	const triggerLongPressDirect = `(() => {
		const send = document.querySelector('.composer-toolbar .send-button');
		if (!send || send.disabled || send.getAttribute('aria-label') !== '排队发送') return false;
		const r = send.getBoundingClientRect();
		send.dispatchEvent(new PointerEvent('pointerdown', {
			bubbles: true, cancelable: true, pointerType: 'touch', isPrimary: true, clientX: r.left + r.width / 2, clientY: r.top + r.height / 2,
		}));
		return true;
	})()`
	const directControlFits = `(() => {
		const shell = document.querySelector('.composer-compose-shell');
		const compose = shell?.querySelector('.chat-compose');
		const direct = shell?.querySelector('.send-queue-popover[aria-label="直接发送"]');
		const send = shell?.querySelector('.send-button');
		if (!compose || !direct?.getClientRects().length || direct.disabled || !send?.getClientRects().length) return false;
		const q = direct.getBoundingClientRect(), c = compose.getBoundingClientRect(), s = send.getBoundingClientRect();
		return q.width >= 60 && q.bottom <= c.top && q.bottom < s.top && q.right <= c.right + 1 &&
			document.documentElement.scrollWidth <= document.documentElement.clientWidth;
	})()`
	run(pollJS(noToolbarPlusBtn), pollJS(triggerLongPressDirect), pollJS(directControlFits))
	capture("botora-independent-task-mobile.png")
	run(setDeviceMetrics(1280, 800, false), pollJS(directControlFits))
	capture("botora-independent-task-desktop.png")
	run(setDeviceMetrics(390, 844, true), pollJS(directControlFits),
		evalVoid(`document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))`),
		pollJS(`!document.querySelector('.send-queue-popover')`))
	openEditMessage := func() {
		t.Helper()
		run(
			chromedp.WaitVisible(`.user-message-stack`),
			evalVoid(`document.querySelector('.user-message-stack').dispatchEvent(new KeyboardEvent('keydown', { key: 'ContextMenu', bubbles: true, cancelable: true }))`),
			chromedp.Click(chromedp.Search(`//button[@role="menuitem" and contains(.,'编辑并重发')]`)),
			chromedp.WaitVisible(`.edit-message-dialog[open] textarea`),
			pollJS(`document.querySelector('.edit-message-dialog textarea').value.startsWith('手机窄屏的合成任务')`))
	}
	openEditMessage()
	run(
		chromedp.Click(`.edit-message-dialog footer button[type="button"]`),
		pollJS(`!document.querySelector('.edit-message-dialog') && document.querySelector('#chat-message').value === '随后写下的新草稿'`))
	openEditMessage()
	run(
		evalVoid(`window.fetch = async (...args) => { if (String(args[0]).endsWith('/bots/b2/messages') && args[1]?.method === 'POST') { window.editedRequest = JSON.parse(args[1].body); throw new Error('模拟离线') } return window.realFetch(...args) }`),
		chromedp.SetValue(`.edit-message-dialog textarea`, "修改后的原消息"),
		evalVoid(`document.querySelector('.edit-message-dialog textarea').dispatchEvent(new Event('input', { bubbles: true }))`),
		chromedp.Click(`.edit-message-dialog footer button[type="submit"]`),
		chromedp.WaitVisible(`.send-error`),
		pollJS(`window.editedRequest?.text === '修改后的原消息' && document.querySelector('#chat-message').value === '随后写下的新草稿'`),
		chromedp.Click(`.send-error button[aria-label="放弃确认"]`),
		chromedp.WaitVisible(`dialog.confirm-dialog[open]`),
		chromedp.Click(`dialog.confirm-dialog footer button:last-child`),
		pollJS(`!document.querySelector('.send-error') && document.querySelector('#chat-message').value === '随后写下的新草稿'`),
		evalVoid(`window.fetch = window.realFetch`))
	run(chromedp.Navigate("about:blank"))
	close(release)
	for {
		c, err := db.Conversation("b2", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Turns) == 2 && c.Turns[1].Reply == "手机面板测试回复" && c.Turns[1].Site == "" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("task did not finish without the panel")
		case <-time.After(25 * time.Millisecond):
		}
	}
	const modelReply = `.chat-turn:has(.user-message-stack) .chat-bubble.reply p`
	run(chromedp.Navigate(origin), chromedp.WaitVisible(`[aria-label="搜索 Bot 或群聊"]`),
		chromedp.SendKeys(`[aria-label="搜索 Bot 或群聊"]`, "写作"),
		pollJS(`document.querySelectorAll('.bot-row').length === 1 && document.querySelector('.bot-row').textContent.includes('写作 Bot')`),
		chromedp.Click(`.bot-row`), chromedp.WaitVisible(modelReply),
		pollJS(`!document.querySelector('.chat-turn .browse-evidence') && !document.querySelector('.mobile-nav')`))
	reply, err := chromedp.Run(panel, chromedp.Text(modelReply))
	if err != nil {
		t.Fatal(err)
	}
	noOverflow, err := chromedp.Run(panel, chromedp.Evaluate[bool](`document.documentElement.clientWidth === 390 && document.documentElement.scrollWidth <= 390`))
	if err != nil {
		t.Fatal(err)
	}
	if !noOverflow || !strings.Contains(reply, "手机面板测试回复") {
		t.Fatalf("mobile layout or persisted reply incorrect (fit=%v, reply=%q)", noOverflow, reply)
	}
	run(pollJS(bubblesAlignWithComposer))
	capture("botora-chat-mobile.png")
	run(chromedp.Click(`[aria-label="返回 Bot 列表"]`),
		chromedp.WaitVisible(`.mobile-nav [aria-label="Token 用量"]`),
		chromedp.Click(`.mobile-nav [aria-label="Token 用量"]`), chromedp.WaitVisible(`.token-usage-totals`),
		pollJS(`document.querySelector('.token-usage-totals').textContent.includes('12,666') && document.querySelector('.token-usage-name')?.textContent.includes('写作 Bot')`),
		chromedp.Click(chromedp.Search(`//section[contains(@class,'token-usage-breakdown')]//button[contains(.,'按模型')]`)),
		pollJS(`document.querySelector('.token-usage-name')?.textContent.includes('ui-test') &&
			!document.querySelector('.token-usage [aria-label="返回对话"]') &&
			document.querySelector('.mobile-nav [aria-label="Token 用量"]').getAttribute('aria-current') === 'page' &&
			document.querySelector('.token-usage-body').scrollWidth <= document.querySelector('.token-usage-body').clientWidth &&
			document.querySelector('.mobile-nav').scrollWidth <= document.querySelector('.mobile-nav').clientWidth`))
	run(chromedp.Click(chromedp.Search(`//div[@aria-label='统计时间']/button[normalize-space(.)='今日']`)),
		pollJS(`document.querySelector('[aria-label="统计时间"] button[aria-pressed="true"]').textContent.trim() === '今日' &&
			document.querySelector('.token-usage-totals')?.textContent.includes('12,666') &&
			!document.querySelector('.token-usage').getAnimations({subtree:true}).some(a => a.playState === 'running')`))
	capture("botora-token-usage-mobile.png")
	run(chromedp.Click(`.mobile-nav button:first-child`), chromedp.WaitVisible(`.bot-sidebar .bot-row`),
		setDeviceMetrics(1280, 800, false), chromedp.Click(`.global-rail [aria-label="Token 用量"]`),
		pollJS(`document.querySelector('.token-usage-totals')?.textContent.includes('12,666') &&
			document.querySelector('.global-rail [aria-current="page"]')?.getAttribute('aria-label') === 'Token 用量' &&
			!document.querySelector('.global-rail').getAnimations({subtree:true}).some(a => a.playState === 'running') &&
			document.querySelector('.token-usage-body').scrollWidth <= document.querySelector('.token-usage-body').clientWidth`))
	capture("botora-token-usage-desktop.png")
	run(chromedp.Click(`.global-rail [aria-label="对话"]`), pollJS(bubblesAlignWithComposer))
	run(setDeviceMetrics(390, 844, true),
		chromedp.WaitVisible(`.chat-bubble.reply p`))
	run(chromedp.Click(`.header-inspector`), chromedp.WaitVisible(`.bot-screen`),
		pollJS(`!document.querySelector('.mobile-nav')`),
		chromedp.Click(`[data-tab="files"]`), chromedp.WaitVisible(`.workspace-files`),
		pollJS(`document.querySelector('[data-tab="files"]').getAttribute('aria-pressed') === 'true' && document.querySelector('.bot-screen').getClientRects().length === 0`),
		chromedp.Click(`[aria-label="返回对话"]`), chromedp.WaitVisible(`.chat-bubble.reply p`))
	now := time.Now()
	storedRoutine, err := db.AddRoutine(store.Routine{
		BotID: "b2", Name: "联测例程", Goal: "整理本周计划", Schedule: store.ScheduleOnce, RunAt: now.Add(24 * time.Hour).Unix(),
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	// Desktop keeps the conversation visible without mixing screen, files and management.
	run(setDeviceMetrics(1280, 800, false),
		chromedp.WaitVisible(`.bot-list`), chromedp.WaitVisible(`.chat-compose`), chromedp.WaitVisible(`.workspace-files`),
		chromedp.Click(`[data-tab="manage"]`), chromedp.WaitVisible(`.bot-profile`),
		chromedp.Click(chromedp.Search(`//nav[contains(@class,'manage-nav')]//button[contains(.,'定时例程')]`)),
		chromedp.WaitVisible(`.routine-item summary`),
		pollJS(`document.querySelector('.routine-item summary')?.textContent.includes('联测例程') &&
			!document.querySelector('.routine-panel form, .routine-panel .section-header button')`),
		chromedp.Click(`.routine-item summary`), chromedp.Click(`.routine-item footer button:first-child`),
		pollJS(`document.querySelector('.routine-item summary')?.textContent.includes('已暂停')`))
	capture("botora-routine-management-desktop.png")
	run(
		chromedp.Click(chromedp.Search(`//nav[contains(@class,'manage-nav')]//button[contains(.,'长期偏好')]`)),
		chromedp.WaitVisible(`.memory-inspector`),
		pollJS(`!/诊断工具|GitHub 人工登录|生成工作区补丁|隔离编辑器/.test(document.querySelector('.inspector-content').textContent) && !document.querySelector('#lesson-site, #diagnostic-site')`))
	routines, err := db.Routines("b2")
	if err != nil || len(routines) != 1 || routines[0].ID != storedRoutine.ID || routines[0].Enabled {
		t.Fatalf("existing routine was not paused: %+v (%v)", routines, err)
	}
	job, err := svc.SubmitMessage("b2", "chat-ui", "screen-ui-test", "验证右栏接管", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	run(chromedp.Click(`[aria-label="收起工作区"]`),
		pollJS(`document.querySelector('.header-inspector').getAttribute('aria-expanded') === 'false'`),
		pollJS(`document.querySelector('.bot-row[aria-current]')?.textContent.includes('等待人工')`),
		chromedp.Click(`.header-inspector`), chromedp.Click(`[data-tab="screen"]`),
		pollJS(`document.querySelector('.bot-screen img')?.naturalWidth > 0`))
	run(chromedp.Click(chromedp.Search(`//section[contains(@class,'bot-screen')]//button[contains(.,'当前任务')]`)),
		chromedp.WaitVisible(`.detail h1`),
		pollJS(`!document.querySelector('.task-inspector').textContent.includes('X 草稿与发布') && !document.querySelector('#x-draft')`),
		chromedp.Click(`.task-inspector .back`), chromedp.WaitVisible(`.bot-screen .workspace-actions .accent`))
	capture("botora-chat-desktop.png")
	run(pollJS(`document.querySelector('.bot-screen .workspace-actions .accent')?.textContent.includes('接管')`),
		chromedp.Click(`.bot-screen .workspace-actions .accent`),
		chromedp.WaitVisible(`canvas`), chromedp.WaitVisible(`.browser-layout-toggle[aria-pressed="true"]`),
		setDeviceMetrics(390, 844, true), chromedp.Click(`[aria-label="返回对话"]`),
		chromedp.WaitVisible(`.chat-bubble.reply p`), chromedp.WaitVisible(`.chat-head-actions .text-button`))
	if task, err := db.Task(job.ID); err != nil || task.State != "manual" {
		t.Fatal("returning to chat should keep control paused", task, err)
	}
	run(chromedp.Click(`.chat-head-actions .text-button`), chromedp.WaitVisible(`canvas`),
		pollJS(`document.querySelector('.handback').getBoundingClientRect().bottom <= innerHeight`),
		chromedp.Click(`[aria-label="返回对话"]`), chromedp.WaitVisible(`#chat-message`),
		evalVoid(`window.realFetch = window.fetch; window.controlRequests=[]; window.fetch=async (...args)=>{if(String(args[0]).endsWith('/bots/b2/messages') && args[1]?.method==='POST'){window.controlRequests.push(JSON.parse(args[1].body));const response=await window.realFetch(...args);if(window.controlRequests.length===1)throw Error('模拟接管时响应丢失');return response}return window.realFetch(...args)}`),
		chromedp.SetValue(`#chat-message`, "接管中的补充消息"), chromedp.Click(`.send-button`),
		pollJS(`document.querySelector('.send-error') && !Array.from(document.querySelectorAll('.send-error button')).find(b=>b.textContent.includes('重试确认')).disabled`),
		chromedp.SetValue(`#chat-message`, "接管期间的新草稿"),
		chromedp.Click(`.send-error button[aria-label="重试确认原消息"]`),
		pollJS(`window.controlRequests.length === 2 && !document.querySelector('.send-error') && document.querySelector('#chat-message').value === '接管期间的新草稿'`),
		evalVoid(`if(window.controlRequests[0].client_request_id!==window.controlRequests[1].client_request_id || window.controlRequests[0].text!==window.controlRequests[1].text)throw Error('control retry changed request');window.fetch=window.realFetch`))
	if current, err := db.Task(job.ID); err != nil || current.State != "manual" {
		t.Fatal("chat retry released control", current, err)
	}
	if thread, err := db.Conversation("b2", 0); err != nil {
		t.Fatal(err)
	} else {
		count := 0
		for _, turn := range thread.Turns {
			if turn.Prompt == "接管中的补充消息" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("control retry created %d turns", count)
		}
	}
	t.Log("mobile control chat retried same unconfirmed request without releasing control; one turn, newer draft retained")
	run(chromedp.Click(`.chat-head-actions .text-button`), chromedp.WaitVisible(`canvas`), chromedp.Click(`.handback .accent`), chromedp.WaitVisible(`.bot-screen .screen-layout`))
	if task, err := db.Task(job.ID); err != nil || task.State == "manual" {
		t.Fatal("control was not released", task, err)
	}
	// The current workspace task can be the follow-up once the original task finishes.
	originalProcess := chromedp.Search(`//article[contains(@class,'chat-turn')][.//*[@data-message-key='user:` + job.ID + `']]//button[contains(@class,'chat-process')]`)
	run(chromedp.Click(`.inspector-head [aria-label="返回对话"]`),
		chromedp.WaitVisible(originalProcess), chromedp.Click(originalProcess),
		pollJS(`document.querySelector('.detail h1')?.textContent.includes('验证右栏接管') && document.querySelector('.detail .badge')?.dataset.state === 'succeeded'`),
		chromedp.Click(`.inspector-head [aria-label="返回对话"]`), chromedp.WaitVisible(`.chat-turn`),
		pollJS(`Array.from(document.querySelectorAll('.chat-turn .chat-bubble.prompt p')).some(p => p.textContent.includes('接管中的补充消息'))`))
}
