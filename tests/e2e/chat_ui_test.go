package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bothub/internal/appsettings"
	"bothub/internal/browser"
	"bothub/internal/fixture"
	"bothub/internal/httpapi"
	"bothub/internal/platform"
	"bothub/internal/store"
	"bothub/internal/tasks"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

func TestChatPanelOnMobileViewport(t *testing.T) {
	if os.Getenv("BOTHUB_E2E") != "1" {
		t.Skip("set BOTHUB_E2E=1 and build Vue to test the actual chat panel in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTHUB_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer synthetic" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "ui-test" {
			t.Error("worker did not use the model settings entered in the browser")
			w.WriteHeader(400)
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
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	proxy, stopProxy, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer stopProxy()
	backend := browser.New(ctx, exe, proxy, time.Second)
	defer backend.Close()
	const password = "synthetic test password"
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + l.Addr().String()
	// An older configuration must not bring the removed controls back or lose
	// its settings when the administrator saves the model from the new page.
	legacy := appsettings.Settings{Browse: true, XAccount: "1234", XToken: "synthetic-x-token", Patches: true, DesktopImage: "unavailable-legacy-image"}
	settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin, legacy, nil)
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
	panel, closePanel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closePanel()
	var acceptDialog atomic.Bool
	dialogs := make(chan *page.EventJavascriptDialogOpening, 4)
	dialogErrors := make(chan error, 4)
	_ = chromedp.Listen(panel, func(event any) {
		if dialog, ok := event.(*page.EventJavascriptDialogOpening); ok {
			dialogs <- dialog
			go func() { dialogErrors <- chromedp.Do(panel, handleJSDialog(acceptDialog.Load())) }()
		}
	})
	run := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(panel, actions...); err != nil {
			t.Fatal(err)
		}
	}
	capture := func(name string) {
		t.Helper()
		if dir := os.Getenv("BOTHUB_UI_SCREENSHOT_DIR"); dir != "" {
			png, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), png, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	run(setDeviceMetrics(390, 844, true), chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`), chromedp.SendKeys(`#setup-password`, password), chromedp.SendKeys(`#confirm-password`, password), chromedp.Click(`.login form button`))
	run(
		chromedp.WaitVisible(`#add-provider-btn`),
		pollJS(`document.title === 'BotHub' && !/诊断|预设公开网站|X 发布|GitHub|工作区工具|隔离编辑器/.test(document.querySelector('.app-settings').textContent)`))
	run(chromedp.Click(`[aria-label="关闭应用设置"]`), chromedp.WaitVisible(`#chat-message`),
		pollJS(`!document.querySelector('#chat-message').disabled && document.querySelector('.model-offline').textContent.includes('公开网址')`))
	run(pollJS(`!document.querySelector('.app-settings')`), chromedp.Click(`.mobile-nav button[aria-label="应用设置"]`), chromedp.WaitVisible(`#add-provider-btn`))
	run(
		chromedp.Click(`#add-provider-btn`),
		chromedp.WaitVisible(`#provider-name`),
		chromedp.SendKeys(`#provider-name`, "合成测试站"),
		chromedp.SendKeys(`#model-endpoint`, upstream.URL+"/v1"),
		chromedp.SendKeys(`#model-name`, "ui-test"),
		chromedp.SendKeys(`#model-key`, "synthetic"),
		chromedp.Click(`#save-provider-btn`),
		chromedp.WaitVisible(`.settings-notice`),
		chromedp.Click(`.provider-card-actions .text-button`),
		chromedp.WaitVisible(`#model-endpoint`),
		pollJS(`document.querySelector('#model-key').value === '' && document.querySelector('#model-endpoint').value.endsWith('/v1/responses')`),
		chromedp.Click(`.settings-back-btn`),
		chromedp.WaitVisible(`#add-provider-btn`),
	)
	run(chromedp.Click(`[aria-label="关闭应用设置"]`),
		chromedp.WaitVisible(`#chat-message`), pollJS(`document.querySelectorAll('.bot-row').length === 1`),
		pollJS(`!document.querySelector('#chat-site') && !document.querySelector('button[aria-label="选择公开浏览站点"]')`),
		chromedp.SendKeys(`#chat-message`, "通用助手未发送的草稿"),
		chromedp.Click(`.suggestions button:first-child`), pollJS(`document.querySelector('#chat-message').value === '通用助手未发送的草稿'`),
		chromedp.Click(`[aria-label="返回 Bot 列表"]`), chromedp.Click(`button[aria-label="新建 Bot"]`),
		chromedp.WaitVisible(`#bot-name`), chromedp.SendKeys(`#bot-name`, "写作 Bot"), chromedp.SendKeys(`#bot-role`, "起草中文说明"),
		chromedp.Click(`.bot-settings .create-actions .accent`), pollJS(`document.querySelector('#chat-title')?.textContent.includes('写作 Bot') && document.querySelector('.chat-empty')?.textContent.includes('起草中文说明') && document.querySelector('#chat-message').value === ''`),
		chromedp.Click(`[aria-label="返回 Bot 列表"]`), chromedp.Click(chromedp.Search(`//button[contains(@class,'bot-row') and contains(.,'通用助手')]`)),
		pollJS(`document.querySelector('#chat-title')?.textContent.includes('通用助手') && document.querySelector('#chat-message').value === '通用助手未发送的草稿'`),
		chromedp.Click(`[aria-label="返回 Bot 列表"]`), chromedp.Click(chromedp.Search(`//button[contains(@class,'bot-row') and contains(.,'写作 Bot')]`)),
		pollJS(`document.querySelector('#chat-title')?.textContent.includes('写作 Bot') && document.querySelector('#chat-message').value === ''`),
		chromedp.SendKeys(`#chat-message`, "手机窄屏的合成任务 https://example.org/"),
		evalVoid(`window.realFetch = window.fetch; window.sentRequests = []; window.fetch = async (...args) => { if (String(args[0]).endsWith('/bots/b2/messages') && args[1]?.method === 'POST') { window.sentRequests.push(JSON.parse(args[1].body)); const response = await window.realFetch(...args); if (window.sentRequests.length === 1) throw new Error('模拟响应丢失'); return response } return window.realFetch(...args) }`),
		chromedp.Click(`.send-button`), pollJS(`document.querySelector('.send-error')?.textContent.includes('消息可能已经提交')`),
		chromedp.SetValue(`#chat-message`, "随后写下的新草稿"), pollJS(`document.querySelector('.send-button').disabled && document.querySelector('.send-error').textContent.includes('手机窄屏的合成任务')`),
		chromedp.Click(chromedp.Search(`//button[contains(.,'放弃确认')]`)))
	select {
	case dialog := <-dialogs:
		if dialog.Type != page.DialogTypeConfirm || !strings.Contains(dialog.Message, "重复执行") {
			t.Fatalf("missing duplicate warning: %+v", dialog)
		}
	case <-ctx.Done():
		t.Fatal("missing abandon confirmation")
	}
	if err := <-dialogErrors; err != nil {
		t.Fatal(err)
	}
	run(pollJS(`document.querySelector('.send-error') && document.querySelector('.send-button').disabled`),
		chromedp.Click(chromedp.Search(`//button[contains(.,'重试确认原消息')]`)),
		pollJS(`window.sentRequests.length === 2 && !document.querySelector('.send-error') && document.querySelector('#chat-message').value === '随后写下的新草稿'`),
		evalVoid(`if (window.sentRequests[0].client_request_id !== window.sentRequests[1].client_request_id || window.sentRequests[0].text !== window.sentRequests[1].text) throw Error('retry did not reuse original request'); window.fetch = window.realFetch`))
	if !svc.ChatOpenEnabled() || !svc.WorkspaceEnabled() || svc.XAccount() != legacy.XAccount {
		t.Fatal("saving the dialogue model changed existing settings")
	}
	select {
	case <-arrived:
	case <-time.After(6 * time.Second):
		t.Fatal("message submitted in the panel did not reach the worker")
	}
	if u := svc.Usage(); u.BrowserSessions != 0 || u.ActiveTasks != 1 {
		t.Fatal("ordinary model reply should not allocate a browser", u)
	}
	if thread, err := db.Conversation("b2", 0); err != nil || len(thread.Turns) != 1 {
		t.Fatalf("ambiguous response retry must create exactly one turn: %+v %v", thread, err)
	}
	t.Log("real mobile UI retried the original request after a lost response; one task, newer draft retained")
	run(chromedp.Navigate("about:blank"))
	close(release)
	for {
		c, err := db.Conversation("b2", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Turns) == 1 && c.Turns[0].Reply == "手机面板测试回复" && c.Turns[0].Site == "" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("task did not finish without the panel")
		case <-time.After(25 * time.Millisecond):
		}
	}
	run(chromedp.Navigate(origin), chromedp.WaitVisible(`[aria-label="返回 Bot 列表"]`),
		chromedp.Click(`[aria-label="返回 Bot 列表"]`), chromedp.SendKeys(`[aria-label="搜索 Bot"]`, "写作"),
		pollJS(`document.querySelectorAll('.bot-row').length === 1 && document.querySelector('.bot-row').textContent.includes('写作 Bot')`),
		chromedp.Click(`.bot-row`), chromedp.WaitVisible(`.chat-bubble.reply p`),
		pollJS(`!document.querySelector('.chat-turn .browse-evidence')`))
	reply, err := chromedp.Run(panel, chromedp.Text(`.chat-bubble.reply p`))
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
	capture("bothub-chat-mobile.png")
	run(chromedp.Click(`.mobile-nav [aria-label="Token 用量"]`), chromedp.WaitVisible(`.token-usage-totals`),
		pollJS(`document.querySelector('.token-usage-totals').textContent.includes('12,666') && document.querySelector('.token-usage-name')?.textContent.includes('写作 Bot')`),
		chromedp.Click(chromedp.Search(`//section[contains(@class,'token-usage-breakdown')]//button[contains(.,'按模型')]`)),
		pollJS(`document.querySelector('.token-usage-name')?.textContent.includes('ui-test') &&
			document.querySelector('.mobile-nav [aria-label="Token 用量"]').getAttribute('aria-current') === 'page' &&
			document.querySelector('.token-usage-body').scrollWidth <= document.querySelector('.token-usage-body').clientWidth &&
			document.querySelector('.mobile-nav').scrollWidth <= document.querySelector('.mobile-nav').clientWidth`))
	run(chromedp.Click(chromedp.Search(`//div[@aria-label='统计时间']/button[normalize-space(.)='今日']`)),
		pollJS(`document.querySelector('[aria-label="统计时间"] button[aria-pressed="true"]').textContent.trim() === '今日' &&
			document.querySelector('.token-usage-totals')?.textContent.includes('12,666') &&
			!document.querySelector('.token-usage').getAnimations({subtree:true}).some(a => a.playState === 'running')`))
	capture("bothub-token-usage-mobile.png")
	run(chromedp.Click(`.token-usage [aria-label="返回对话"]`), chromedp.WaitVisible(`.chat-bubble.reply p`),
		setDeviceMetrics(1280, 800, false), chromedp.Click(`.global-rail [aria-label="Token 用量"]`),
		pollJS(`document.querySelector('.token-usage-totals')?.textContent.includes('12,666') &&
			document.querySelector('.global-rail [aria-current="page"]')?.getAttribute('aria-label') === 'Token 用量' &&
			!document.querySelector('.global-rail').getAnimations({subtree:true}).some(a => a.playState === 'running') &&
			document.querySelector('.token-usage-body').scrollWidth <= document.querySelector('.token-usage-body').clientWidth`))
	capture("bothub-token-usage-desktop.png")
	run(chromedp.Click(`.global-rail [aria-label="对话"]`), setDeviceMetrics(390, 844, true),
		chromedp.WaitVisible(`.chat-bubble.reply p`))
	run(chromedp.Click(`.header-inspector`), chromedp.WaitVisible(`.bot-screen`),
		chromedp.Click(`[data-tab="files"]`), chromedp.WaitVisible(`.workspace-files`),
		pollJS(`document.querySelector('[data-tab="files"]').getAttribute('aria-pressed') === 'true' && document.querySelector('.bot-screen').getClientRects().length === 0`),
		chromedp.Click(`[aria-label="返回对话"]`), chromedp.WaitVisible(`.chat-bubble.reply p`))
	// Desktop keeps the conversation visible without mixing screen, files and management.
	run(setDeviceMetrics(1280, 800, false),
		chromedp.WaitVisible(`.bot-list`), chromedp.WaitVisible(`.chat-compose`), chromedp.WaitVisible(`.workspace-files`),
		chromedp.Click(`[data-tab="manage"]`), chromedp.WaitVisible(`.bot-profile`),
		chromedp.Click(chromedp.Search(`//nav[contains(@class,'manage-nav')]//button[contains(.,'定时例程')]`)),
		chromedp.WaitVisible(`.routine-panel .section-header button:not([disabled])`),
		chromedp.Click(`.routine-panel .section-header button:not([disabled])`), chromedp.SendKeys(`#routine-name`, "联测例程"), chromedp.SendKeys(`#routine-goal`, "整理联测结果"),
		pollJS(`!document.querySelector('.routine-form select')`),
		chromedp.Click(`.routine-form button`), chromedp.WaitVisible(`.routine-item summary`),
		chromedp.Click(chromedp.Search(`//nav[contains(@class,'manage-nav')]//button[contains(.,'长期偏好')]`)),
		chromedp.WaitVisible(`#bot-memory`),
		pollJS(`!/诊断工具|GitHub 人工登录|生成工作区补丁|隔离编辑器/.test(document.querySelector('.inspector-content').textContent) && !document.querySelector('#lesson-site, #diagnostic-site')`))
	job, err := db.Submit("b2", "screen-ui-test", "验证右栏接管")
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
	capture("bothub-chat-desktop.png")
	run(pollJS(`document.querySelector('.bot-screen .workspace-actions .accent')?.textContent.includes('接管 Bot')`),
		chromedp.Click(`.bot-screen .workspace-actions .accent`),
		chromedp.WaitVisible(`canvas`), chromedp.WaitVisible(`.chat-bubble.reply p`),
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
		chromedp.Click(chromedp.Search(`//button[contains(.,'重试确认原消息')]`)),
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
	run(chromedp.Click(`.chat-head-actions .text-button`), chromedp.WaitVisible(`canvas`), chromedp.Click(`.handback .accent`), chromedp.WaitVisible(`.bot-screen h2`))
	if task, err := db.Task(job.ID); err != nil || task.State == "manual" {
		t.Fatal("control was not released", task, err)
	}
	run(chromedp.Click(chromedp.Search(`//section[contains(@class,'bot-screen')]//button[contains(.,'当前任务')]`)),
		pollJS(`document.querySelector('.detail h1')?.textContent.includes('验证右栏接管') && !document.querySelector('.detail .badge')?.textContent.includes('人工控制')`),
		chromedp.Click(`.task-inspector .back`), chromedp.Click(`[aria-label="返回对话"]`), chromedp.WaitVisible(`.chat-turn`),
		pollJS(`Array.from(document.querySelectorAll('.chat-turn .chat-bubble.prompt p')).some(p => p.textContent.includes('接管中的补充消息'))`))
}
