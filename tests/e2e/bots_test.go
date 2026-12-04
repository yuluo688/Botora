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
	"github.com/chromedp/chromedp"
)

func addTestBots(t *testing.T, db *store.Store) {
	t.Helper()
	for _, name := range []string{"通用助手", "Second", "Third"} {
		if _, err := db.CreateBot(name, name, ""); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBotSelectionSurvivesPageReload(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test Bot selection in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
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
	addTestBots(t, db)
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
	chatIsSelected := func(name string) chromedp.Action[chromedp.Void] {
		return pollJS(fmt.Sprintf(`document.querySelector('#chat-title')?.textContent.trim() === %[1]q &&
			document.querySelector('.bot-row[aria-current="true"] strong')?.textContent.trim() === %[1]q &&
			document.querySelector('.header-inspector')?.getAttribute('aria-expanded') === 'false' &&
			document.documentElement.scrollWidth <= document.documentElement.clientWidth`, name))
	}
	const password = "Synthetic-Test1!"
	run(setDeviceMetrics(1280, 800, false), chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`), chromedp.SendKeys(`#setup-password`, password),
		chromedp.SendKeys(`#confirm-password`, password), chromedp.Click(`.login form button[type="submit"]`),
		chatIsSelected("通用助手"), chromedp.WaitNotVisible(`#bot-inspector`))

	run(chromedp.Click(chromedp.Search(`//button[contains(@class,'bot-row')][.//strong[text()='Second']]`)),
		chatIsSelected("Second"), chromedp.Click(`.header-inspector`), chromedp.WaitVisible(`#bot-inspector`),
		chromedp.Reload(), chatIsSelected("Second"), chromedp.WaitNotVisible(`#bot-inspector`))
	run(setDeviceMetrics(390, 844, true), chromedp.Click(`.header-inspector`), chromedp.WaitVisible(`#bot-inspector`),
		chromedp.Reload(), chromedp.WaitVisible(`.bot-sidebar .bot-row`),
		pollJS(`document.querySelector('.bot-row[aria-current="true"] strong')?.textContent.trim() === 'Second'`),
		chromedp.Click(`.bot-row[aria-current="true"]`),
		chatIsSelected("Second"), chromedp.WaitVisible(`#chat-message`), chromedp.WaitNotVisible(`#bot-inspector`))

	if _, err := db.ArchiveBot("b2", true); err != nil {
		t.Fatal(err)
	}
	run(chromedp.Reload(), chatIsSelected("通用助手"), chromedp.WaitNotVisible(`#bot-inspector`))
}
