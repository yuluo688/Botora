package e2e_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestCustomBotAndGroupAvatarUI(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test custom avatars in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("e2e-avatar-b2", "视觉顾问", "设计审查", store.BotAppearance{Color: "teal", Shape: "round", Style: "volume", Eyes: "curious"}); err != nil {
		t.Fatal(err)
	}

	// Create two distinct PNG fixtures for bot and group avatars.
	makePNG := func(c color.RGBA) string {
		img := image.NewRGBA(image.Rect(0, 0, 96, 96))
		for y := 0; y < 96; y++ {
			for x := 0; x < 96; x++ {
				img.Set(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "avatar.png")
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	botPNG := makePNG(color.RGBA{R: 56, G: 148, B: 236, A: 255})
	groupPNG := makePNG(color.RGBA{R: 92, G: 196, B: 138, A: 255})

	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	server.Config.Handler = httpapi.NewApplication(db, nil, origin, "", nil)
	server.Start()
	defer server.Close()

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
			if err := os.MkdirAll(outDir, 0755); err != nil {
				t.Fatal(err)
			}
			pngBytes, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(outDir, name), pngBytes, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}

	const password = "Synthetic-Test1!"
	run(
		setDeviceMetrics(1280, 800, false),
		chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`),
		chromedp.SendKeys(`#setup-password`, password),
		chromedp.SendKeys(`#confirm-password`, password),
		chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`.bot-sidebar .bot-row`),
	)

	// 1. Open Inspector -> Manage -> Appearance Settings -> Custom Image tab -> upload botPNG
	run(
		chromedp.Click(`.header-inspector`),
		chromedp.WaitVisible(`.inspector-tabs button[data-tab="manage"]`),
		chromedp.Click(`.inspector-tabs button[data-tab="manage"]`),
		chromedp.WaitVisible(`.profile-heading button`),
		chromedp.Click(`.profile-heading button`),
		chromedp.WaitVisible(`.bot-form-dialog[open] .appearance-source-bar`),
		chromedp.Click(`.bot-form-dialog .appearance-source-bar button:nth-child(2)`),
		chromedp.WaitVisible(`.custom-avatar-panel`),
		chromedp.SetUploadFiles(`.custom-avatar-panel input[type="file"]`, []string{botPNG}),
		pollJS(`(() => { const img = document.querySelector('.appearance-stage .bot-avatar-custom img'); return Boolean(img && img.src.includes('/api/avatars/') && img.complete && img.naturalWidth > 0); })()`),
		pollJS(`document.documentElement.scrollWidth <= document.documentElement.clientWidth`),
	)
	capture("desktop-bot-custom-avatar-dialog.png")

	run(
		chromedp.Click(`.bot-form-dialog .create-actions .accent`),
		pollJS(`!document.querySelector('.bot-form-dialog[open]')`),
		pollJS(`(() => {
			const rowImg = document.querySelector('.bot-row[aria-current="true"] .bot-avatar-custom img');
			const headImg = document.querySelector('.chat-head .bot-avatar-custom img');
			return Boolean(rowImg && rowImg.complete && rowImg.naturalWidth > 0 && headImg && headImg.complete && headImg.naturalWidth > 0);
		})()`),
	)

	// Reload and confirm custom bot avatar persists across reload
	run(
		chromedp.Reload(),
		pollJS(`(() => {
			const rowImg = document.querySelector('.bot-row[aria-current="true"] .bot-avatar-custom img');
			const headImg = document.querySelector('.chat-head .bot-avatar-custom img');
			return Boolean(rowImg && rowImg.complete && rowImg.naturalWidth > 0 && headImg && headImg.complete && headImg.naturalWidth > 0);
		})()`),
	)

	// 2. Create Group with custom avatar
	run(
		chromedp.Click(`button[aria-label="新建群聊"]`),
		chromedp.WaitVisible(`.group-dialog[open]`),
		chromedp.SetUploadFiles(`.group-avatar-field input[type="file"]`, []string{groupPNG}),
		pollJS(`(() => { const img = document.querySelector('.group-avatar-preview-box .group-avatar-custom img'); return Boolean(img && img.src.includes('/api/avatars/') && img.complete && img.naturalWidth > 0); })()`),
		chromedp.SendKeys(`#group-name`, "视觉头像测试群"),
		chromedp.Click(`.group-dialog .create-actions .accent`),
		pollJS(`!document.querySelector('.group-dialog[open]')`),
		pollJS(`(() => {
			const rowImg = document.querySelector('.group-row[aria-current="true"] .group-avatar-custom img');
			const headImg = document.querySelector('.chat-head .head-group-custom-avatar img');
			const emptyImg = document.querySelector('.chat-empty .group-empty-custom-avatar img');
			return Boolean(rowImg && rowImg.complete && rowImg.naturalWidth > 0 && headImg && headImg.complete && headImg.naturalWidth > 0 && emptyImg && emptyImg.complete && emptyImg.naturalWidth > 0);
		})()`),
		pollJS(`document.documentElement.scrollWidth <= document.documentElement.clientWidth`),
	)
	capture("desktop-group-custom-avatar.png")

	// 3. Switch to mobile viewport (390x844) and check group chat, sidebar, group dialog, and bot appearance dialog
	run(
		setDeviceMetrics(390, 844, true),
		pollJS(`document.documentElement.scrollWidth <= 390 && document.querySelector('.chat-head .head-group-custom-avatar img')?.complete`),
		chromedp.Click(`.chat-head button[aria-label="群协作与工作区"]`),
		chromedp.WaitVisible(`.group-inspector`),
		pollJS(`document.documentElement.scrollWidth <= 390 && document.querySelector('.group-inspector-avatar img')?.naturalWidth > 0`),
		chromedp.Click(`.group-summary-card button`),
		chromedp.WaitVisible(`.group-dialog[open]`),
		pollJS(`(() => {
			const box = document.querySelector('.group-avatar-field')?.getBoundingClientRect();
			const preview = document.querySelector('.group-avatar-preview-box')?.getBoundingClientRect();
			return Boolean(box && preview && box.right <= 390 && preview.width === 60 && document.documentElement.scrollWidth <= 390);
		})()`),
	)
	capture("mobile-group-custom-avatar-dialog.png")

	run(
		chromedp.Click(`.group-dialog .modal-header .icon-button`),
		pollJS(`!document.querySelector('.group-dialog[open]')`),
		chromedp.Click(`.inspector-head button.mobile-only`),
		chromedp.WaitVisible(`.chat-head .head-group-custom-avatar img`),
		chromedp.Click(`.chat-head button[aria-label="返回 Bot 列表"]`),
		chromedp.WaitVisible(`.bot-sidebar .bot-row`),
		chromedp.Click(`.bot-sidebar .bot-row`),
		chromedp.WaitVisible(`.chat-head .bot-avatar-custom img`),
		chromedp.Click(`.chat-head .header-inspector`),
		chromedp.WaitVisible(`.inspector-tabs button[data-tab="manage"]`),
		chromedp.Click(`.inspector-tabs button[data-tab="manage"]`),
		chromedp.WaitVisible(`.profile-heading button`),
		chromedp.Click(`.profile-heading button`),
		chromedp.WaitVisible(`.bot-form-dialog[open] .custom-avatar-panel`),
		pollJS(`(() => {
			const stage = document.querySelector('.appearance-stage img')?.getBoundingClientRect();
			const drop = document.querySelector('.custom-avatar-dropzone')?.getBoundingClientRect();
			return Boolean(stage && drop && stage.width > 0 && drop.right <= 390 && document.documentElement.scrollWidth <= 390);
		})()`),
	)
	capture("mobile-bot-custom-avatar-dialog.png")
}
