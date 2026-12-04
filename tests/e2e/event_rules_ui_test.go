package e2e_test

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestInspectorEventRulesAlignmentDesktopAndMobile(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test inspector alignment in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := tasks.New(ctx, db, nil, tasks.Options{})
	defer svc.Close()

	srv := httptest.NewUnstartedServer(nil)
	origin := "http://" + srv.Listener.Addr().String()
	srv.Config.Handler = httpapi.NewApplication(db, svc, origin, "", nil)
	srv.Start()
	defer srv.Close()

	options := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	allocator, stop := chromedp.NewExecAllocator(ctx, options...)
	defer stop()
	panel, closePanel := chromedp.NewContext(allocator)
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

	const password = "Synthetic-Test1!"
	const narrowAligned = `(() => {
		const tabs = document.querySelector('.inspector-tabs');
		const content = document.querySelector('.inspector-content');
		const nav = document.querySelector('.manage-nav');
		const form = document.querySelector('.event-rule-form');
		const goal = document.querySelector('.event-rule-submit-row input[type="text"]');
		const submit = document.querySelector('.event-rule-submit');
		if (!tabs || !content || !nav || !form || !goal || !submit) return false;
		const tRect = tabs.getBoundingClientRect();
		const nRect = nav.getBoundingClientRect();
		const fRect = form.getBoundingClientRect();
		const gRect = goal.getBoundingClientRect();
		const sRect = submit.getBoundingClientRect();
		const controls = [...form.querySelectorAll(':scope > input[type="text"], :scope > .dark-select .dark-select-trigger, :scope > .event-rule-submit-row')];
		if (controls.length !== 6) return false;
		const rowsAligned = controls.every((el) => {
			const r = el.getBoundingClientRect();
			return Math.abs(r.left - tRect.left) <= 1.5 && Math.abs(r.right - tRect.right) <= 1.5;
		});
		return Math.abs(nRect.left - tRect.left) <= 1.5 &&
			Math.abs(nRect.right - tRect.right) <= 1.5 &&
			Math.abs(fRect.left - tRect.left) <= 1.5 &&
			Math.abs(fRect.right - tRect.right) <= 1.5 &&
			Math.abs(gRect.top - sRect.top) <= 1.5 &&
			Math.abs(gRect.bottom - sRect.bottom) <= 1.5 &&
			rowsAligned &&
			content.scrollWidth <= content.clientWidth + 1 &&
			document.documentElement.scrollWidth <= innerWidth;
	})()`

	const expandedAligned = `(() => {
		const sidebar = document.querySelector('.bot-sidebar');
		const content = document.querySelector('.inspector-content');
		const form = document.querySelector('.event-rule-form');
		const goal = document.querySelector('.event-rule-submit-row input[type="text"]');
		const submit = document.querySelector('.event-rule-submit');
		if (!sidebar || !content || !form || !goal || !submit) return false;
		const sbRect = sidebar.getBoundingClientRect();
		const fRect = form.getBoundingClientRect();
		const gRect = goal.getBoundingClientRect();
		const sRect = submit.getBoundingClientRect();
		const triggers = [...form.querySelectorAll('.dark-select-trigger')];
		return sbRect.width <= 260 &&
			triggers.length === 3 &&
			triggers[0].getBoundingClientRect().left < triggers[1].getBoundingClientRect().left &&
			triggers.every((el) => {
				const r = el.getBoundingClientRect();
				return r.left >= fRect.left - 1 && r.right <= fRect.right + 1 && Math.abs(r.height - 40) <= 1.5;
			}) &&
			Math.abs(gRect.top - sRect.top) <= 1.5 &&
			Math.abs(gRect.bottom - sRect.bottom) <= 1.5 &&
			content.scrollWidth <= content.clientWidth + 1 &&
			document.documentElement.scrollWidth <= innerWidth;
	})()`

	run(
		// Use a 660px desktop height so .inspector-content scrolls vertically while keeping the submit row visible.
		setDeviceMetrics(1280, 660, false),
		chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`),
		chromedp.SendKeys(`#setup-password`, password),
		chromedp.SendKeys(`#confirm-password`, password),
		chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`.header-inspector`),
		chromedp.Click(`.header-inspector`),
		chromedp.WaitVisible(`[data-tab="manage"]`),
		chromedp.Click(`[data-tab="manage"]`),
		chromedp.WaitVisible(`.manage-nav`),
		chromedp.Click(chromedp.Search(`//nav[contains(@class,'manage-nav')]//button[contains(.,'定时例程')]`)),
		chromedp.WaitVisible(`.event-rule-form .dark-select-trigger`),
		pollJS(narrowAligned),
	)
	capture("inspector-event-rules-desktop-narrow.png")

	run(
		chromedp.Click(`[aria-label="展开工作区"]`),
		pollJS(`document.querySelector('.expanded-workspace') !== null`),
		pollJS(expandedAligned),
	)
	capture("inspector-event-rules-desktop-expanded.png")

	run(
		chromedp.Click(`[aria-label="缩小工作区"]`),
		setDeviceMetrics(390, 844, true),
		pollJS(`innerWidth === 390`),
		pollJS(narrowAligned),
	)
	capture("inspector-event-rules-mobile.png")
}
