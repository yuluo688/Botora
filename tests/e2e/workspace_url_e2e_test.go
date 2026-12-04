package e2e_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestStandaloneURLUsesBotWorkspaceWithoutModel(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue for the Bot workspace URL test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 4)
	website := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/workspace-url" {
			http.NotFound(w, r)
			return
		}
		select {
		case requests <- r.URL.Query().Get("sample"):
		default:
		}
		fmt.Fprintln(w, `<!doctype html><title>独立工作区验收</title><main>此页面由 Bot 工作区浏览器打开。</main>`)
	}))
	defer website.Close()
	url := website.URL + "/workspace-url?sample=route-check"
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	manager := browser.New(ctx, exe, "unused", time.Second)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, exe, "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	svc := tasks.New(ctx, db, manager, tasks.Options{WorkspaceProfiles: profiles})
	defer svc.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + listener.Addr().String()
	server := &http.Server{Handler: httpapi.NewApplication(db, svc, origin, "", nil)}
	defer server.Close()
	go server.Serve(listener)
	options := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	allocator, finish := chromedp.NewExecAllocator(ctx, options...)
	defer finish()
	panel, closePanel := chromedp.NewContext(allocator)
	defer closePanel()
	const password = "Synthetic-Test1!"
	if err := chromedp.Do(panel, setDeviceMetrics(390, 844, true), chromedp.Navigate(origin),
		chromedp.WaitVisible("#setup-password"), chromedp.SendKeys("#setup-password", password),
		chromedp.SendKeys("#confirm-password", password), chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(".bot-sidebar .bot-row"), chromedp.Click(".bot-sidebar .bot-row"),
		chromedp.WaitVisible("#chat-message"), chromedp.SendKeys("#chat-message", url),
		chromedp.WaitEnabled("form.chat-compose .send-button"), chromedp.Click("form.chat-compose .send-button"),
		pollJS(`document.querySelector('.chat-bubble.reply')?.textContent.includes('独立工作区验收')`)); err != nil {
		t.Fatal(err)
	}
	select {
	case sample := <-requests:
		if sample != "route-check" {
			t.Fatalf("the Bot browser did not navigate to the exact submitted URL: query value %q", sample)
		}
	default:
		t.Fatal("the Bot browser did not reach the test page")
	}
	thread, err := db.Conversation("b1", 0)
	if err != nil || len(thread.Turns) != 1 || thread.Turns[0].State != "succeeded" ||
		!strings.HasPrefix(thread.Turns[0].Browse, website.URL) || strings.Contains(thread.Turns[0].Browse, "sample=") {
		t.Fatalf("unexpected standalone URL receipt: %+v (%v)", thread, err)
	}
	for {
		view, err := svc.Workspace("b1", "")
		if err != nil {
			t.Fatal(err)
		}
		if view.Takeover && view.Task == nil && len(view.Pages) > 0 && view.Pages[0].SharedBrowser {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("the opened page was not retained in the Bot workspace: %+v", view)
		case <-time.After(50 * time.Millisecond):
		}
	}
}
