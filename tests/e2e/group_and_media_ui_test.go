package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/fixture"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/tasks"
	"github.com/chromedp/chromedp"
)

func TestGroupChatAndImageUploadUI(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test group chat and image upload UI in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		text := string(body)
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		reply := fmt.Sprintf("第 %d 条确认回复。\n\n```ts\nexport const ok = true\n```", n)
		if strings.Contains(text, "长文本溢出校验") {
			reply = "这是一段用于校验气泡左边缘与右边缘是否完全对齐输入框的回复。\n\n" +
				strings.Repeat("alignment-check-word ", 24) +
				"\n\n```text\n" + strings.Repeat(strings.Repeat("x", 90)+"\n", 20) + "```"
		} else if strings.Contains(text, "群体") || strings.Contains(text, "群聊") {
			time.Sleep(100 * time.Millisecond)
			reply = fmt.Sprintf("群聊成员第 %d 轮观点：已完成交叉验证。", n)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{
				map[string]any{
					"type": "message",
					"role": "assistant",
					"content": []any{
						map[string]string{
							"type": "output_text",
							"text": reply,
						},
					},
				},
			},
		})
	}))
	defer upstream.Close()

	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("e2e-collab-b2", "架构师", "方案评审", store.BotAppearance{Color: "blue", Shape: "hexagon", Style: "volume", Eyes: "focused"}); err != nil {
		t.Fatal(err)
	}

	// Create a valid sample PNG file for <input type="file"> upload verification.
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{R: 72, G: 148, B: 224, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	samplePNG := filepath.Join(t.TempDir(), "ui-sample.png")
	if err := os.WriteFile(samplePNG, pngBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	sampleMD := filepath.Join(t.TempDir(), "spec.md")
	if err := os.WriteFile(sampleMD, []byte("# Design Spec\nBotora attachment test"), 0600); err != nil {
		t.Fatal(err)
	}

	proxy, stopProxy, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer stopProxy()
	backend := browser.New(ctx, exe, proxy, time.Second)
	defer backend.Close()

	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + l.Addr().String()
	initial := appsettings.Settings{
		Model: &appsettings.Model{
			Endpoint: upstream.URL + "/v1/responses",
			Protocol: "responses",
			Name:     "ui-e2e-model",
			Key:      "synthetic-key",
		},
	}
	settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin, initial, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(ctx, db, backend, opt)
	defer svc.Close()
	srv := &http.Server{Handler: httpapi.NewApplication(db, svc, origin, "", settings)}
	defer srv.Close()
	go srv.Serve(l)

	opts := append(
		chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe),
		chromedp.Flag("no-sandbox", false),
		chromedp.Flag("no-proxy-server", true),
	)
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closePanel()

	run := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(panel, actions...); err != nil {
			t.Fatal(err)
		}
	}
	capture := func(name string) {
		t.Helper()
		if outDir := os.Getenv("BOTORA_UI_SCREENSHOT_DIR"); outDir != "" {
			pngBytes, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(outDir, name), pngBytes, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}

	const password = "synthetic test password"
	run(
		setDeviceMetrics(1440, 900, false),
		chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`),
		chromedp.SendKeys(`#setup-password`, password),
		chromedp.SendKeys(`#confirm-password`, password),
		chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`#chat-message`),
	)
	run(chromedp.Click(`.header-inspector[aria-expanded="false"]`), chromedp.WaitVisible(`#bot-inspector`))
	// Upload an image and send image+prompt in single chat
	run(
		chromedp.SetUploadFiles(`form.chat-compose input[type="file"]`, []string{samplePNG}),
		pollJS(`document.querySelector('.composer-image-chip') !== null && !document.querySelector('.composer-image-status')`),
		chromedp.SendKeys(`#chat-message`, "请查看这张示意图并输出代码示例"),
		chromedp.Click(`form.chat-compose .send-button`),
		chromedp.WaitVisible(`.user-image-tile img`),
		chromedp.WaitVisible(`.code-copy-btn`),
		pollJS(`document.documentElement.scrollWidth <= 1440 && document.querySelector('.chat-pane').scrollWidth <= document.querySelector('.chat-pane').clientWidth`),
		pollJS(`(() => { const flow = document.querySelector('.thread-flow.single-chat'); const compose = document.querySelector('.chat-compose'); const reply = document.querySelector('.chat-bubble.reply'); const prompt = document.querySelector('.chat-bubble.prompt'); if (!flow || !compose || !reply || !prompt) return false; const fr = flow.getBoundingClientRect(); const cr = compose.getBoundingClientRect(); const rr = reply.getBoundingClientRect(); const pr = prompt.getBoundingClientRect(); return Math.abs(fr.left - cr.left) <= 1 && Math.abs(fr.right - cr.right) <= 1 && Math.abs(rr.left - cr.left) <= 1 && Math.abs(pr.right - cr.right) <= 1; })()`),
	)
	// Verify sidebar list avatar tracks pointer with perceptible SVG gaze displacement
	run(
		pollJS(`(() => { const el = document.querySelector('.bot-sidebar .bot-row .bot-avatar'); const g = el?.querySelector('[data-part="gaze"]'); if (!el || !g) return false; const r = el.getBoundingClientRect(); if (!window.__gazePhase) { window.__gazePhase = 1; window.__gazeBaseX = g.getBoundingClientRect().left; window.dispatchEvent(new PointerEvent('pointermove', { clientX: r.left + 120, clientY: r.top + 16 })); window.__gazeT = performance.now(); return false; } if (performance.now() - window.__gazeT < 180) return false; const lookX = parseFloat(el.style.getPropertyValue('--look-x') || '0'); const gx = g.getBoundingClientRect().left; return el.getAttribute('data-gaze-active') === 'true' && lookX > 5 && gx - window.__gazeBaseX > 1.5; })()`),
	)
	capture("desktop-single-image-code.png")

	// Open image lightbox and close it cleanly
	run(
		chromedp.Click(`.user-image-tile`),
		chromedp.WaitVisible(`.lightbox-backdrop`),
	)
	capture("desktop-lightbox.png")
	run(
		chromedp.Click(`button[aria-label="关闭预览"]`),
		pollJS(`!document.querySelector('.lightbox-backdrop')`),
	)

	// Upload a non-image Markdown attachment via the unified "附件" button and send attachment-only message
	run(
		pollJS(`document.querySelector('form.chat-compose .composer-tool-btn')?.getAttribute('aria-label') === '上传附件' && !document.querySelector('form.chat-compose input[type="file"]')?.hasAttribute('accept')`),
		chromedp.SetUploadFiles(`form.chat-compose input[type="file"]`, []string{sampleMD}),
		pollJS(`document.querySelector('.composer-file-chip .composer-file-name')?.textContent === 'spec.md' && document.querySelector('.composer-file-chip .composer-file-state')?.textContent !== '上传中…'`),
		chromedp.Click(`form.chat-compose .send-button`),
		chromedp.WaitVisible(`.user-message-stack .user-file-chip`),
		pollJS(`document.querySelector('.user-file-chip .user-file-name')?.textContent === 'spec.md'`),
	)

	// Collapse inspector and verify full-width multi-line reply + overflowing scrollable log stay aligned with composer
	run(
		chromedp.Click(`.header-inspector`),
		pollJS(`document.querySelector('.workspace.inspector-closed') !== null`),
		chromedp.SendKeys(`#chat-message`, "长文本溢出校验"),
		chromedp.Click(`form.chat-compose .send-button`),
		pollJS(`(() => { const log = document.querySelector('.chat-log'); const flow = document.querySelector('.thread-flow.single-chat'); const compose = document.querySelector('.chat-compose'); const replies = document.querySelectorAll('.chat-bubble.reply'); const prompts = document.querySelectorAll('.chat-bubble.prompt'); const reply = replies[replies.length - 1]; const prompt = prompts[prompts.length - 1]; if (!log || !flow || !compose || !reply || !prompt) return false; if (log.scrollHeight <= log.clientHeight) return false; const fr = flow.getBoundingClientRect(); const cr = compose.getBoundingClientRect(); const rr = reply.getBoundingClientRect(); const pr = prompt.getBoundingClientRect(); return reply.textContent.includes('alignment-check-word') && Math.abs(fr.left - cr.left) <= 1 && Math.abs(fr.right - cr.right) <= 1 && Math.abs(rr.left - cr.left) <= 1 && Math.abs(rr.right - cr.right) <= 1 && Math.abs(pr.right - cr.right) <= 1; })()`),
	)
	capture("desktop-single-long-scroll.png")
	run(
		chromedp.Click(`.header-inspector`),
		pollJS(`document.querySelector('.workspace.inspector-closed') === null`),
	)

	// Create group chat and send message triggering multi-bot discussion
	run(chromedp.Click(`button[aria-label="新建群聊"]`))
	run(chromedp.WaitVisible(`#group-name`))
	run(chromedp.SendKeys(`#group-name`, "产品架构群"))
	run(chromedp.SendKeys(`#group-topic`, "联合审查技术与体验方案"))
	run(chromedp.Click(`.group-dialog .create-actions .accent`))
	run(pollJS(`!document.querySelector('.group-dialog[open]')`))
	run(chromedp.WaitVisible(`#group-chat-message`))
	run(chromedp.SendKeys(`#group-chat-message`, "请大家同步各自建议"))
	run(pollJS(`!document.querySelector('form.chat-compose .send-button')?.disabled`))
	run(chromedp.Click(`form.chat-compose .send-button`))
	run(pollJS(`document.querySelectorAll('.assistant-message').length >= 2`))
	run(chromedp.WaitVisible(`.group-inspector`))
	run(pollJS(`document.documentElement.scrollWidth <= 1440 && document.querySelector('.chat-pane').scrollWidth <= document.querySelector('.chat-pane').clientWidth && !document.querySelector('.group-quick-wrap') && !document.querySelector('button[title="提及成员"]')`))
	capture("desktop-group-chat.png")
	run(
		chromedp.Click(`form.chat-compose .send-button.is-stop`),
		pollJS(`!document.querySelector('.working-banner') && !document.querySelector('.group-quick-wrap') && !document.querySelector('.group-run-summary') && !document.querySelector('.group-quick-bar') && !document.querySelector('button[title="提及成员"]')`),
		pollJS(`(() => { const msgs = Array.from(document.querySelectorAll('.group-chat .assistant-message')); const turns = Array.from(document.querySelectorAll('.group-chat .chat-turn')); if (msgs.length < 2 || turns.length < 3) return false; const headersOk = msgs.every((m) => { const h = m.querySelector('header'); const a = h?.querySelector('.bot-avatar'); const s = h?.querySelector('strong'); const b = m.querySelector('.assistant-turn-body'); if (!h || !a || !s || !b) return false; const hr = h.getBoundingClientRect(); const ar = a.getBoundingClientRect(); const sr = s.getBoundingClientRect(); const br = b.getBoundingClientRect(); return hr.height <= 27 && Math.abs((ar.top + ar.height / 2) - (sr.top + sr.height / 2)) <= 2 && br.top - hr.bottom >= 4 && br.top - hr.bottom <= 7; }); const gap = turns[2].getBoundingClientRect().top - turns[1].getBoundingClientRect().bottom; return headersOk && gap >= 12 && gap <= 18; })()`),
	)
	capture("desktop-group-chat-idle.png")
	run(
		chromedp.SendKeys(`#group-chat-message`, "@"),
		chromedp.WaitVisible(`.mention-popover`),
		chromedp.SendKeys(`#group-chat-message`, "\b"),
		pollJS(`!document.querySelector('.mention-popover')`),
	)

	// Verify sidebar navigation to cross-Bot routines and files cleanly replace main area without overflow
	run(
		chromedp.Click(`.global-rail button[aria-label="全部定时任务"]`),
		chromedp.WaitVisible(`#global-routines-title`),
		pollJS(`document.documentElement.scrollWidth <= 1440 && document.querySelectorAll('.global-filter-pill').length >= 3`),
	)
	capture("global-routines-desktop.png")
	run(
		chromedp.Click(`.global-rail button[aria-label="全部文件"]`),
		chromedp.WaitVisible(`#global-files-title`),
		pollJS(`document.documentElement.scrollWidth <= 1440 && document.querySelectorAll('.global-masonry-item, .global-file-row').length >= 1`),
	)
	capture("global-files-desktop.png")
	run(
		chromedp.Click(`.global-rail button[aria-label="对话"]`),
		chromedp.WaitVisible(`.group-inspector`),
	)

	// Switch to mobile viewport 390x844 and check chat, sidebar, and inspector fit without overflow
	run(
		setDeviceMetrics(390, 844, true),
		pollJS(`document.documentElement.scrollWidth <= 390 && document.querySelector('.chat-pane').scrollWidth <= 390`),
		pollJS(`(() => { const flow = document.querySelector('.thread-flow'); const compose = document.querySelector('.chat-compose'); const prompt = document.querySelector('.chat-bubble.prompt'); if (!flow || !compose || !prompt) return false; const fr = flow.getBoundingClientRect(); const cr = compose.getBoundingClientRect(); const pr = prompt.getBoundingClientRect(); return Math.abs(fr.left - cr.left) <= 1 && Math.abs(fr.right - cr.right) <= 1 && Math.abs(pr.right - cr.right) <= 1; })()`),
		pollJS(`(() => { const msgs = Array.from(document.querySelectorAll('.group-chat .assistant-message')); const turns = Array.from(document.querySelectorAll('.group-chat .chat-turn')); if (msgs.length < 2 || turns.length < 3) return false; const headersOk = msgs.every((m) => { const h = m.querySelector('header'); const a = h?.querySelector('.bot-avatar'); const s = h?.querySelector('strong'); const b = m.querySelector('.assistant-turn-body'); if (!h || !a || !s || !b) return false; const hr = h.getBoundingClientRect(); const ar = a.getBoundingClientRect(); const sr = s.getBoundingClientRect(); const br = b.getBoundingClientRect(); return hr.height === 28 && Math.abs((ar.top + ar.height / 2) - (sr.top + sr.height / 2)) <= 2 && br.top - hr.bottom === 9 && getComputedStyle(m).borderRadius === '12px'; }); const gap = turns[2].getBoundingClientRect().top - turns[1].getBoundingClientRect().bottom; return headersOk && gap >= 10 && gap <= 16; })()`),
	)
	capture("mobile-group-chat.png")

	run(
		chromedp.Click(`.chat-head button[aria-label="返回 Bot 列表"]`),
		chromedp.WaitVisible(`.bot-sidebar .group-row`),
		pollJS(`document.documentElement.scrollWidth <= 390`),
	)
	capture("mobile-sidebar-groups.png")

	run(chromedp.Click(`.bot-sidebar .group-row`))
	run(chromedp.WaitVisible(`.chat-head button[aria-label="群协作与工作区"]`))
	run(chromedp.Click(`.chat-head button[aria-label="群协作与工作区"]`))
	run(
		chromedp.WaitVisible(`.group-inspector`),
		pollJS(`document.documentElement.scrollWidth <= 390 && document.querySelector('#bot-inspector').scrollWidth <= 390`),
	)
	capture("mobile-group-inspector.png")
}
