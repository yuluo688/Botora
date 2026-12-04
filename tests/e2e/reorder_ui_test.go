package e2e_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/store"
	"github.com/chromedp/cdproto/cdp"
	cdpinput "github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

func TestBotAndGroupDragReorderPersistence(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test drag reorder in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	b1, err := db.CreateBot("e2e-r-1", "甲助手", "")
	if err != nil {
		t.Fatal(err)
	}
	b2, err := db.CreateBot("e2e-r-2", "乙助手", "")
	if err != nil {
		t.Fatal(err)
	}
	b3, err := db.CreateBot("e2e-r-3", "丙助手", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateGroup("e2e-rg-1", "群组甲", "", "discuss", 0, []string{b1.ID, b2.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateGroup("e2e-rg-2", "群组乙", "", "discuss", 0, []string{b2.ID, b3.ID}); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	server.Config.Handler = httpapi.NewApplication(db, nil, origin, "", nil)
	server.Start()
	defer server.Close()

	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()

	run := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(panel, actions...); err != nil {
			t.Fatal(err)
		}
	}

	mouseDrag := func(fromSel, toSel string) chromedp.Action[chromedp.Void] {
		return chromedp.Func(func(c context.Context, tgt *chromedp.Target) error {
			script := fmt.Sprintf(`(() => {
				const a = document.querySelector(%q).getBoundingClientRect();
				const b = document.querySelector(%q).getBoundingClientRect();
				return [a.left + a.width / 2, a.top + a.height / 2, b.left + b.width / 2, b.top + b.height / 2];
			})()`, fromSel, toSel)
			pts, err := chromedp.Evaluate[[4]float64](script)(c, tgt)
			if err != nil {
				return err
			}
			sx, sy, ex, ey := pts[0], pts[1], pts[2], pts[3]
			if _, err := cdp.Call(c, tgt, cdpinput.DispatchMouseEvent, cdpinput.DispatchMouseEventParams{
				Type:       cdpinput.DispatchMouseEventTypeMousePressed,
				X:          sx,
				Y:          sy,
				Button:     cdpinput.MouseButtonLeft,
				ClickCount: 1,
			}); err != nil {
				return err
			}
			for step := 1; step <= 8; step++ {
				tFrac := float64(step) / 8.0
				nx := sx + (ex-sx)*tFrac
				ny := sy + (ey-sy)*tFrac
				if _, err := cdp.Call(c, tgt, cdpinput.DispatchMouseEvent, cdpinput.DispatchMouseEventParams{
					Type:    cdpinput.DispatchMouseEventTypeMouseMoved,
					X:       nx,
					Y:       ny,
					Button:  cdpinput.MouseButtonLeft,
					Buttons: 1,
				}); err != nil {
					return err
				}
				time.Sleep(15 * time.Millisecond)
			}
			_, err = cdp.Call(c, tgt, cdpinput.DispatchMouseEvent, cdpinput.DispatchMouseEventParams{
				Type:       cdpinput.DispatchMouseEventTypeMouseReleased,
				X:          ex,
				Y:          ey,
				Button:     cdpinput.MouseButtonLeft,
				ClickCount: 1,
			})
			return err
		})
	}

	touchHandleDrag := func(fromHandleSel, toRowSel string) chromedp.Action[chromedp.Void] {
		return chromedp.Func(func(c context.Context, tgt *chromedp.Target) error {
			script := fmt.Sprintf(`(() => {
				const a = document.querySelector(%q).getBoundingClientRect();
				const b = document.querySelector(%q).getBoundingClientRect();
				return [a.left + a.width / 2, a.top + a.height / 2, a.left + a.width / 2, b.top + b.height / 2];
			})()`, fromHandleSel, toRowSel)
			pts, err := chromedp.Evaluate[[4]float64](script)(c, tgt)
			if err != nil {
				return err
			}
			sx, sy, ex, ey := pts[0], pts[1], pts[2], pts[3]
			if _, err := cdp.Call(c, tgt, cdpinput.DispatchTouchEvent, cdpinput.DispatchTouchEventParams{
				Type:        cdpinput.DispatchTouchEventTypeTouchStart,
				TouchPoints: []*cdpinput.TouchPoint{{X: sx, Y: sy}},
			}); err != nil {
				return err
			}
			for step := 1; step <= 8; step++ {
				tFrac := float64(step) / 8.0
				nx := sx + (ex-sx)*tFrac
				ny := sy + (ey-sy)*tFrac
				if _, err := cdp.Call(c, tgt, cdpinput.DispatchTouchEvent, cdpinput.DispatchTouchEventParams{
					Type:        cdpinput.DispatchTouchEventTypeTouchMove,
					TouchPoints: []*cdpinput.TouchPoint{{X: nx, Y: ny}},
				}); err != nil {
					return err
				}
				time.Sleep(15 * time.Millisecond)
			}
			_, err = cdp.Call(c, tgt, cdpinput.DispatchTouchEvent, cdpinput.DispatchTouchEventParams{
				Type:        cdpinput.DispatchTouchEventTypeTouchEnd,
				TouchPoints: []*cdpinput.TouchPoint{},
			})
			return err
		})
	}

	const password = "Synthetic-Test1!"
	run(setDeviceMetrics(1280, 800, false), chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`), chromedp.SendKeys(`#setup-password`, password),
		chromedp.SendKeys(`#confirm-password`, password), chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`section[aria-label="Bot"] .bot-row`),
		chromedp.WaitVisible(`section[aria-label="群聊"] .group-row`))

	// Verify desktop layout: no horizontal overflow and initial order.
	run(pollJS(`(() => {
		const bots = [...document.querySelectorAll('section[aria-label="Bot"] .bot-row strong')].map(el => el.textContent.trim());
		const groups = [...document.querySelectorAll('section[aria-label="群聊"] .group-row strong')].map(el => el.textContent.trim());
		return document.documentElement.scrollWidth <= document.documentElement.clientWidth &&
			bots.join(',') === '甲助手,乙助手,丙助手' &&
			groups.join(',') === '群组甲,群组乙';
	})()`))

	// Drag 3rd Bot (丙助手) above 1st Bot (甲助手) on desktop, verify active selection stays 甲助手 and order persists across reload.
	run(mouseDrag(`section[aria-label="Bot"] .bot-row:nth-of-type(3)`, `section[aria-label="Bot"] .bot-row:nth-of-type(1)`),
		pollJS(`(() => {
			const bots = [...document.querySelectorAll('section[aria-label="Bot"] .bot-row strong')].map(el => el.textContent.trim());
			const active = document.querySelector('.bot-row[aria-current="true"] strong')?.textContent.trim();
			return bots.join(',') === '丙助手,甲助手,乙助手' && active === '甲助手';
		})()`),
		chromedp.Reload(),
		chromedp.WaitVisible(`section[aria-label="Bot"] .bot-row`),
		pollJS(`[...document.querySelectorAll('section[aria-label="Bot"] .bot-row strong')].map(el => el.textContent.trim()).join(',') === '丙助手,甲助手,乙助手'`))

	// Drag 2nd Group (群组乙) above 1st Group (群组甲) on desktop and verify persistence across reload.
	run(mouseDrag(`section[aria-label="群聊"] .group-row:nth-of-type(2)`, `section[aria-label="群聊"] .group-row:nth-of-type(1)`),
		pollJS(`[...document.querySelectorAll('section[aria-label="群聊"] .group-row strong')].map(el => el.textContent.trim()).join(',') === '群组乙,群组甲'`),
		chromedp.Reload(),
		chromedp.WaitVisible(`section[aria-label="群聊"] .group-row`),
		pollJS(`[...document.querySelectorAll('section[aria-label="群聊"] .group-row strong')].map(el => el.textContent.trim()).join(',') === '群组乙,群组甲'`))

	// Switch to mobile viewport, verify handle bounds & no horizontal overflow, and drag via touch handle.
	run(setDeviceMetrics(390, 844, true), chromedp.Reload(),
		chromedp.WaitVisible(`section[aria-label="Bot"] .bot-row .drag-handle`),
		pollJS(`(() => {
			const row = document.querySelector('section[aria-label="Bot"] .bot-row').getBoundingClientRect();
			const handle = document.querySelector('section[aria-label="Bot"] .bot-row .drag-handle').getBoundingClientRect();
			return document.documentElement.scrollWidth <= document.documentElement.clientWidth &&
				handle.width >= 20 && handle.height >= 20 &&
				handle.left >= row.left && handle.right <= row.right;
		})()`),
		touchHandleDrag(`section[aria-label="Bot"] .bot-row:nth-of-type(1) .drag-handle`, `section[aria-label="Bot"] .bot-row:nth-of-type(2)`),
		pollJS(`[...document.querySelectorAll('section[aria-label="Bot"] .bot-row strong')].map(el => el.textContent.trim()).join(',') === '甲助手,丙助手,乙助手'`),
		chromedp.Reload(),
		chromedp.WaitVisible(`section[aria-label="Bot"] .bot-row`),
		pollJS(`[...document.querySelectorAll('section[aria-label="Bot"] .bot-row strong')].map(el => el.textContent.trim()).join(',') === '甲助手,丙助手,乙助手'`))
}
