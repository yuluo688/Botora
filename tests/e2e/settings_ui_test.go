package e2e_test

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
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

func responseProviderSettings(endpoint, modelID, key string) appsettings.Settings {
	return appsettings.Settings{
		Providers: []appsettings.ModelProvider{{
			ID: "test-provider", Name: "测试提供商", Protocol: "responses", Endpoint: endpoint, Key: key,
			Models: []appsettings.ProviderModel{{ID: modelID}},
		}},
		DefaultProvider: "test-provider", DefaultModel: modelID,
	}
}

func TestAppSettingsDialogDesktopAndMobile(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test the application settings dialog in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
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

	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + l.Addr().String()
	initial := responseProviderSettings("http://127.0.0.1:54233/v1/responses", "ui-acceptance-model", "synthetic-key")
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
			png, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(outDir, name), png, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}

	const password = "Synthetic-Test1!"
	backupModelFits := pollJS(`(() => {
		const label = document.querySelector('label[for="backup-model"]');
		if (!label) return false;
		const text = new Range();
		text.selectNodeContents(label);
		const selector = document.querySelector('.settings-backup-model [role="combobox"]');
		return text.getClientRects().length === 1 && selector &&
			text.getBoundingClientRect().right < selector.getBoundingClientRect().left;
	})()`)
	run(
		setDeviceMetrics(1440, 900, false),
		chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`),
		chromedp.SendKeys(`#setup-password`, password),
		chromedp.SendKeys(`#confirm-password`, password),
		chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`.sidebar-head button[aria-label="应用设置"]`),
		chromedp.Click(`.sidebar-head button[aria-label="应用设置"]`),
		chromedp.WaitVisible(`.app-settings #add-provider-btn`),
		pollJS(`document.activeElement?.classList.contains('app-settings')`),
		pollJS(`(() => { const d = document.querySelector('.app-settings'); const m = document.querySelector('.app-settings-main'); return d.scrollWidth <= d.clientWidth && m.scrollWidth <= m.clientWidth; })()`),
		backupModelFits,
	)
	capture("settings-desktop-model.png")

	systemTab := chromedp.Search(`//nav[contains(@class,'app-settings-nav')]//button[contains(.,'系统管理')]`)
	systemSwitchesSettled := pollJS(`Array.from(document.querySelectorAll('[aria-label="系统管理"] .settings-switch'))
		.every(el => !el.getAnimations({subtree:true}).some(animation => animation.playState === 'running'))`)
	run(
		chromedp.Click(systemTab),
		chromedp.WaitVisible(`#system-token_usage_enabled`),
		pollJS(`document.querySelector('#system-auto_start').checked &&
			document.querySelector('#system-token_usage_enabled').checked &&
			!document.querySelector('#system-system_log_enabled').checked`),
		chromedp.Click(`#system-token_usage_enabled`),
		pollJS(`!document.querySelector('.global-rail [aria-label="Token 用量"]')`),
		chromedp.Click(`#system-system_log_enabled`),
		chromedp.WaitVisible(`[download="botora.log"]`),
		pollJS(`(() => { const d = document.querySelector('.app-settings'); const m = document.querySelector('.app-settings-main'); return d.scrollWidth <= d.clientWidth && m.scrollWidth <= m.clientWidth; })()`),
		systemSwitchesSettled,
	)
	capture("settings-desktop-system.png")
	run(chromedp.Click(chromedp.Search(`//nav[contains(@class,'app-settings-nav')]//button[contains(.,'模型配置')]`)), chromedp.WaitVisible(`#add-provider-btn`))

	// Open provider editor, pick 128K preset, switch protocol to inspect mismatch + quick fix
	run(
		chromedp.Click(`.provider-card-actions .text-button`),
		chromedp.WaitVisible(`[aria-label="协议类型"][role="combobox"]`),
		chromedp.Click(chromedp.Search(`//button[contains(@class,'preset-chip') and normalize-space()='128K']`)),
		pollJS(`document.querySelector('#model-window').value === '131072'`),
		chromedp.SetValue(`#model-protocol`, "chat_completions"),
		evalVoid(`document.querySelector('#model-protocol').dispatchEvent(new Event('change', { bubbles: true }))`),
		chromedp.WaitVisible(`.settings-field-help .warn`),
		pollJS(`document.querySelector('.settings-dirty-badge')?.textContent.includes('未保存更改')`),
	)
	capture("settings-desktop-advanced-dirty.png")

	// Switch to password tab, verify draft persists & check layout
	run(
		chromedp.Click(chromedp.Search(`//nav[contains(@class,'app-settings-nav')]//button[contains(.,'管理员密码')]`)),
		chromedp.WaitVisible(`#current-password`),
	)
	capture("settings-desktop-password.png")

	// Attempt closing with unsaved changes -> opens the discard confirmation
	run(
		chromedp.Click(`[aria-label="关闭应用设置"]`),
		chromedp.WaitVisible(`.confirm-dialog[open]`),
	)
	capture("settings-desktop-discard.png")

	// Discard changes cleanly and reopen in mobile 390x844 viewport as a page
	run(
		chromedp.Click(`.confirm-dialog[open] .danger-button`),
		pollJS(`!document.querySelector('.app-settings')`),
		setDeviceMetrics(390, 844, true),
		chromedp.WaitVisible(`.mobile-nav button[aria-label="应用设置"]`),
		chromedp.Click(`.mobile-nav button[aria-label="应用设置"]`),
		chromedp.WaitVisible(`.app-settings-page #add-provider-btn`),
		backupModelFits,
		pollJS(`(() => {
			const p = document.querySelector('.app-settings-page');
			const m = document.querySelector('.app-settings-main');
			const nav = document.querySelector('.mobile-nav');
			const tab = nav?.querySelector('[aria-label="应用设置"]');
			return p?.tagName === 'SECTION' && !document.querySelector('dialog.app-settings') &&
				tab?.getAttribute('aria-current') === 'page' &&
				!nav.getAnimations({subtree:true}).some(a => a.playState === 'running') &&
				document.documentElement.scrollWidth <= 390 &&
				p.scrollWidth <= p.clientWidth && m.scrollWidth <= m.clientWidth &&
				nav.scrollWidth <= nav.clientWidth;
		})()`),
	)
	capture("settings-mobile-model.png")

	run(
		chromedp.Click(systemTab),
		chromedp.WaitVisible(`[download="botora.log"]`),
		pollJS(`!document.querySelector('#system-token_usage_enabled').checked &&
			!document.querySelector('.mobile-nav [aria-label="Token 用量"]')`),
		chromedp.Click(`#system-token_usage_enabled`),
		pollJS(`document.querySelector('.mobile-nav [aria-label="Token 用量"]') &&
			document.querySelector('#system-token_usage_enabled').checked &&
			document.documentElement.scrollWidth <= 390 &&
			document.querySelector('.app-settings-nav').scrollWidth <= document.querySelector('.app-settings-nav').clientWidth &&
			Array.from(document.querySelectorAll('[aria-label="系统管理"] .settings-toggle-card')).every(el => el.scrollWidth <= el.clientWidth)`),
		systemSwitchesSettled,
	)
	capture("settings-mobile-system.png")

	run(
		chromedp.Click(chromedp.Search(`//nav[contains(@class,'app-settings-nav')]//button[contains(.,'管理员密码')]`)),
		chromedp.WaitVisible(`#current-password`),
		pollJS(`document.querySelector('#next-password-requirements')?.textContent.includes('至少 8 位')`),
		pollJS(`(() => { const d = document.querySelector('.app-settings'); const m = document.querySelector('.app-settings-main'); return d.scrollWidth <= d.clientWidth && m.scrollWidth <= m.clientWidth; })()`),
	)
	capture("settings-mobile-password.png")

	run(
		chromedp.SendKeys(`#current-password`, password),
		chromedp.SendKeys(`#next-password`, "Abcdef12"),
		chromedp.SendKeys(`#confirm-next-password`, "Abcdef12"),
		pollJS(`document.querySelector('#next-password-requirements')?.textContent.includes('还需包含符号') &&
			document.querySelector('.password-settings button[type="submit"]')?.disabled`),
		chromedp.Clear(`#next-password`), chromedp.Clear(`#confirm-next-password`),
		chromedp.SendKeys(`#next-password`, "Update1!"), chromedp.SendKeys(`#confirm-next-password`, "Update1!"),
		chromedp.Click(`.password-settings button[type="submit"]`),
		pollJS(`document.querySelector('.password-settings [role="status"]')?.textContent.includes('密码已更新')`),
	)
}
