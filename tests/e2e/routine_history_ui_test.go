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
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestRoutineHistoryAndFailureNoticeDesktopAndMobile(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test routine history in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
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
	at := time.Now().Truncate(time.Second).Add(time.Hour)
	if _, err := db.AddRoutine(store.Routine{
		BotID: "b1", Name: "工作区巡检", Goal: "检查进度并汇报结果", Schedule: store.ScheduleInterval, IntervalSeconds: 60,
	}, at); err != nil {
		t.Fatal(err)
	}
	claim := func(at time.Time) store.Task {
		t.Helper()
		if err := db.FireAvailableRoutines(at, true); err != nil {
			t.Fatal(err)
		}
		job, err := db.Claim(t.Context(), "b1")
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	first := claim(at.Add(time.Minute))
	if _, err := db.CompleteChat(first.ID, first.Version, "巡检已完成"); err != nil {
		t.Fatal(err)
	}
	second := claim(at.Add(2 * time.Minute))
	if _, queued, err := db.RetryRoutineTask(second.ID, second.Version, "暂时无法连接模型", at.Add(2*time.Minute)); err != nil || !queued {
		t.Fatalf("failed to prepare a retry: %v", err)
	}
	second = claim(at.Add(2*time.Minute + 10*time.Second))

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
	const historyButton = `.global-routine-card button[aria-label="执行历史"]`
	const historyFits = `(() => {
		const dialog = document.querySelector('.routine-history[open]');
		const content = dialog?.querySelector('.routine-history-body');
		const action = dialog?.querySelector('.action-dialog-actions .accent');
		if (!content || !action) return false;
		const dialogRect = dialog.getBoundingClientRect(), button = action.getBoundingClientRect();
		const hit = document.elementFromPoint(button.left + button.width / 2, button.top + button.height / 2);
		return dialog.matches(':modal') && dialogRect.width > 0 && dialogRect.left >= 0 && dialogRect.right <= innerWidth &&
			dialogRect.top >= 0 && dialogRect.bottom <= innerHeight && content.scrollWidth <= content.clientWidth &&
			document.documentElement.scrollWidth <= innerWidth && (hit === action || action.contains(hit));
	})()`
	const historyShowsFailure = `(() => {
		const statuses = [...document.querySelectorAll('.routine-history li .badge')].map(el => el.dataset.state);
		return statuses.join(',') === 'failed,succeeded' && document.querySelector('.routine-history li').textContent.includes('第 2 次尝试');
	})()`
	run(setDeviceMetrics(1440, 900, false), chromedp.Navigate(origin), chromedp.WaitVisible(`#setup-password`),
		chromedp.SendKeys(`#setup-password`, password), chromedp.SendKeys(`#confirm-password`, password),
		chromedp.Click(`.login form button[type="submit"]`), chromedp.WaitVisible(`.global-rail [aria-label="全部定时任务"]`),
		chromedp.Click(`.global-rail [aria-label="全部定时任务"]`), chromedp.WaitVisible(historyButton), chromedp.Click(historyButton),
		pollJS(`document.querySelector('.routine-history li .badge')?.dataset.state === 'running'`), pollJS(historyFits))
	if _, err := db.Transition(second.ID, second.Version, "failed", "模型服务暂时不可用，巡检未完成。"); err != nil {
		t.Fatal(err)
	}
	run(pollJS(`document.querySelector('.toast')?.textContent.includes('定时任务「工作区巡检」未完成')`), pollJS(historyShowsFailure))
	capture("routine-history-desktop.png")
	run(setDeviceMetrics(390, 844, true), pollJS(`innerWidth === 390`), pollJS(historyFits), pollJS(historyShowsFailure))
	capture("routine-history-mobile.png")
	run(chromedp.Click(`.routine-history .action-dialog-actions .accent`), chromedp.WaitNotPresent(`.routine-history`),
		pollJS(`document.activeElement?.getAttribute('aria-label') === '执行历史'`))
}
