package e2e_test

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"botora/internal/httpapi"
	"botora/internal/memory"
	"botora/internal/platform"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestMemoryInspectorDesktopAndMobileLayout(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test memory inspector layout in Chromium")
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

	for _, item := range []memory.Memory{
		{
			BotID:      "b1",
			Scope:      memory.ScopeBot,
			Kind:       memory.KindPreference,
			Content:    "用户要求代码改动后统一运行完整单测与静态检查，再汇报结果。",
			Importance: 0.9,
			Pinned:     true,
		},
		{
			BotID:      "b1",
			Scope:      memory.ScopeBot,
			Kind:       memory.KindFact,
			Content:    "团队服务端运行环境统一使用 SQLite WAL 模式，禁止绕过迁移基线。",
			Importance: 0.8,
		},
		{
			BotID:      "b1",
			Scope:      memory.ScopeBot,
			Kind:       memory.KindLesson,
			Content:    "在容器内存受限环境下运行并发测试时，应控制浏览器实例数避免 OOM。",
			Importance: 0.75,
		},
	} {
		if _, err := svc.Memory().Save(ctx, item); err != nil {
			t.Fatal(err)
		}
	}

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
	const layoutFits = `(() => {
		const root = document.querySelector('.memory-inspector');
		if (!root) return false;
		const pills = [...root.querySelectorAll('.memory-check-pill')];
		const selects = [...root.querySelectorAll('.dark-select-trigger')];
		const list = root.querySelector('.memory-card-list');
		const cards = [...root.querySelectorAll('.memory-card')];
		if (pills.length !== 2 || selects.length !== 2 || !list || cards.length < 3) return false;
		const rootRect = root.getBoundingClientRect();
		const pillsFit = pills.every((pill) => {
			const pr = pill.getBoundingClientRect();
			const cb = pill.querySelector('input[type="checkbox"]');
			const cbr = cb?.getBoundingClientRect();
			return cbr && cbr.width <= 18 && cbr.height <= 18 && pr.height <= 34 && pr.right <= rootRect.right + 1;
		});
		const selectsFit = selects.every((sel) => {
			const sr = sel.getBoundingClientRect();
			return sr.width >= 72 && sr.height <= 34 && sr.right <= rootRect.right + 1;
		});
		const listStyle = getComputedStyle(list);
		return pillsFit && selectsFit &&
			listStyle.overflowY !== 'auto' &&
			root.scrollWidth <= root.clientWidth + 1 &&
			document.documentElement.scrollWidth <= innerWidth;
	})()`

	run(
		setDeviceMetrics(1280, 800, false),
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
		chromedp.Click(chromedp.Search(`//nav[contains(@class,'manage-nav')]//button[contains(.,'长期偏好')]`)),
		chromedp.WaitVisible(`.memory-inspector`),
		pollJS(layoutFits),
	)
	capture("memory-inspector-desktop-narrow.png")

	run(
		chromedp.Click(`[aria-label="展开工作区"]`),
		pollJS(`document.querySelector('.expanded-workspace') !== null`),
		pollJS(layoutFits),
	)
	capture("memory-inspector-desktop-expanded.png")

	run(
		chromedp.Click(`[aria-label="缩小工作区"]`),
		setDeviceMetrics(390, 844, true),
		pollJS(`innerWidth === 390`),
		pollJS(layoutFits),
	)
	capture("memory-inspector-mobile.png")
}
