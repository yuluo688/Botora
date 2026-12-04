package e2e_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/tasks"
	"github.com/chromedp/chromedp"
)

func TestFirstRunConfiguresModelBeforeCreatingBot(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test first-run setup in Chromium")
	}
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	const apiKey = "synthetic-onboarding-key"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+apiKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"id":"onboarding-model"}]}`)
	}))
	defer upstream.Close()

	for _, viewport := range []struct {
		name          string
		width, height int64
		mobile        bool
		remote        bool
	}{
		{name: "desktop", width: 1440, height: 900},
		{name: "mobile", width: 390, height: 844, mobile: true},
		{name: "remote-desktop", width: 1440, height: 900, remote: true},
		{name: "remote-mobile", width: 390, height: 844, mobile: true, remote: true},
	} {
		t.Run(viewport.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			dir := t.TempDir()
			db, err := store.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			server := httptest.NewUnstartedServer(nil)
			origin := "http://" + server.Listener.Addr().String()
			settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
			if err != nil {
				_ = server.Listener.Close()
				t.Fatal(err)
			}
			svc := tasks.New(ctx, db, nil, opt)
			defer svc.Close()
			const remoteName = "botora-first-run.test"
			setupCode, panelOrigin := "", origin
			if viewport.remote {
				_, port, err := net.SplitHostPort(server.Listener.Addr().String())
				if err != nil {
					t.Fatal(err)
				}
				setupCode = "synthetic-remote-onboarding-code"
				panelOrigin = "http://" + net.JoinHostPort(remoteName, port)
				server.Config.Addr = ":" + port
				server.Config.Handler = httpapi.NewApplication(db, svc, origin, setupCode, settings, httpapi.ApplicationOptions{Server: server.Config})
			} else {
				server.Config.Handler = httpapi.NewApplication(db, svc, origin, "", settings)
			}
			server.Start()
			defer server.Close()

			opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
				chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
			if viewport.remote {
				opts = append(opts, chromedp.Flag("host-resolver-rules", "MAP "+remoteName+" 127.0.0.1"))
			}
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
			capture := func(stage string) {
				t.Helper()
				if outDir := os.Getenv("BOTORA_UI_SCREENSHOT_DIR"); outDir != "" {
					png, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(outDir, "onboarding-"+viewport.name+"-"+stage+".png"), png, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			checkLayout := func(selector string) chromedp.Action[chromedp.Void] {
				return pollJS(fmt.Sprintf(`(() => {
					const element = document.querySelector(%q)
					if (!element) return false
					const box = element.getBoundingClientRect()
					return box.width > 0 && box.height > 0 && box.left >= 0 &&
						box.right <= innerWidth && box.top >= 0 && box.bottom <= innerHeight &&
						document.documentElement.scrollWidth <= innerWidth &&
						element.scrollWidth <= element.clientWidth
				})()`, selector))
			}
			expectEmpty := func() {
				t.Helper()
				if bots, err := db.Bots(); err != nil || len(bots) != 0 {
					t.Fatalf("expected an empty Bot list before creation: %v, %v", bots, err)
				}
			}
			const password = "Setup1!X"
			run(setDeviceMetrics(viewport.width, viewport.height, viewport.mobile), chromedp.Navigate(panelOrigin),
				chromedp.WaitVisible(`#setup-password`),
				pollJS(`document.querySelector('#setup-password-requirements')?.textContent.includes('至少 8 位')`),
				checkLayout(".signin .login"))
			if viewport.remote {
				run(chromedp.WaitVisible(`#setup-code`), pollJS(`window.isSecureContext === false`), checkLayout("#setup-code"))
			}
			capture("password")
			if viewport.remote {
				run(chromedp.SendKeys(`#setup-code`, setupCode))
			}

			run(chromedp.SendKeys(`#setup-password`, "Setup12X"),
				chromedp.SendKeys(`#confirm-password`, "Setup12X"),
				pollJS(`document.querySelector('#setup-password-requirements')?.textContent.includes('符号') &&
					document.querySelector('.login form button[type="submit"]')?.disabled`),
				chromedp.Clear(`#setup-password`), chromedp.Clear(`#confirm-password`),
				chromedp.SendKeys(`#setup-password`, password), chromedp.SendKeys(`#confirm-password`, password),
				chromedp.Click(`.login form button[type="submit"]`),
				pollJS(`document.querySelector('#first-bot-title')?.textContent === '配置模型 API'`),
				checkLayout(".no-bots"))
			expectEmpty()
			capture("start")

			configure := chromedp.Click(`.no-bots button`)
			settingsSelector := `.app-settings[open]`
			closeSelector := `[aria-label="关闭应用设置"]`
			if viewport.mobile {
				settingsSelector = `.app-settings-page`
				closeSelector = `.app-settings-page-head [aria-label="返回列表"]`
			}
			run(configure, chromedp.WaitVisible(settingsSelector+` #model-endpoint`),
				checkLayout(settingsSelector), checkLayout(".app-settings-main"),
				pollJS(`!document.querySelector('.bot-form-dialog[open]')`),
				chromedp.Click(closeSelector),
				pollJS(`!document.querySelector('.app-settings')`),
				chromedp.Reload(), chromedp.WaitVisible(`.no-bots button`),
				chromedp.Click(`.no-bots button`), chromedp.WaitVisible(`#model-endpoint`))
			capture("provider")

			run(chromedp.SendKeys(`#model-endpoint`, upstream.URL+"/v1"), chromedp.SendKeys(`#model-key`, apiKey),
				chromedp.Click(`#save-provider-btn`),
				pollJS(`document.querySelector('.settings-model [role=alert]')?.textContent.includes('模型 ID')`))
			expectEmpty()
			run(chromedp.Click(chromedp.Search(`//button[contains(@class,'preset-chip') and normalize-space(.)='128K']`)),
				pollJS(`!document.querySelector('#model-effort') &&
					document.querySelector('#model-window')?.value === '131072'`))

			run(chromedp.Click(`.provider-probe-btn`),
				pollJS(`document.querySelector('.settings-model')?.textContent.includes('onboarding-model')`),
				evalVoid(`document.querySelector('.settings-model-advanced').scrollIntoView({block: 'center'})`),
				checkLayout(".settings-model-advanced"))
			capture("model-options")

			wantContext := 131072
			if viewport.mobile {
				run(chromedp.Click(`.context-presets .preset-chip.quiet`),
					pollJS(`document.querySelector('#model-window')?.value === ''`))
				wantContext = 0
			}
			run(chromedp.Click(`#save-provider-btn`),
				pollJS(`!document.querySelector('.app-settings') &&
					document.querySelector('#first-bot-title')?.textContent === '创建第一个 Bot' &&
					document.activeElement?.matches('.no-bots button')`),
				checkLayout(".no-bots"))
			saved, _, err := appsettings.NewVault(db, dir).Load()
			if err != nil {
				t.Fatal(err)
			}
			model := saved.FindModel(saved.DefaultProvider, saved.DefaultModel)
			if model == nil || model.Name != "onboarding-model" {
				t.Fatalf("expected onboarding-model as default, got %q", saved.DefaultModel)
			}
			if model.Effort != "" || model.ContextTokens != wantContext {
				t.Fatalf("saved effort = %q, context = %d; want empty, %d", model.Effort, model.ContextTokens, wantContext)
			}
			expectEmpty()
			capture("next")

			run(chromedp.Reload(), pollJS(`document.querySelector('#first-bot-title')?.textContent === '创建第一个 Bot'`),
				chromedp.Click(`.no-bots button`), chromedp.WaitVisible(`.bot-form-dialog[open] #bot-name`),
				pollJS(`document.activeElement?.id === 'bot-name'`), checkLayout(".bot-form-dialog[open]"))
			capture("bot")
			const name = "我的第一个 Bot"
			run(chromedp.SendKeys(`#bot-name`, name), chromedp.SendKeys(`#bot-role`, "首次设置验收"),
				chromedp.Click(`.bot-form-dialog[open] .create-actions .accent`),
				pollJS(`document.querySelector('#chat-title')?.textContent.trim() === '我的第一个 Bot' &&
					document.querySelector('#chat-message')?.disabled === false && !document.querySelector('.no-bots')`))
			if viewport.mobile {
				run(chromedp.Click(`.chat-head [aria-label="Bot 更多操作"]`),
					chromedp.Click(chromedp.Search(`//button[@role='menuitem' and contains(., '切换对话模型')]`)),
					chromedp.Click(chromedp.Search(`//dialog[contains(@class,'chat-model-picker')]//button[contains(@class,'chat-effort-chip') and normalize-space(.)='高 (high)']`)),
					pollJS(`document.querySelector('.chat-model-picker button.chat-effort-chip[aria-pressed="true"]')?.textContent?.includes('高 (high)')`),
					chromedp.Click(`.chat-model-picker-close`),
					pollJS(`!document.querySelector('.chat-model-picker[open]')`))
			} else {
				run(chromedp.Click(`#header-model-control`),
					chromedp.Click(chromedp.Search(`//div[contains(@class,'bot-model-menu')]//button[contains(@class,'bot-effort-chip') and normalize-space(.)='高 (high)']`)),
					pollJS(`document.querySelector('#header-model-control')?.dataset.effort === 'high' &&
						document.querySelector('.bot-model-menu .bot-effort-chip[aria-pressed="true"]')?.textContent?.includes('高 (high)')`),
					checkLayout(".bot-model-menu"),
					chromedp.Click(`#header-model-control`),
					pollJS(`!document.querySelector('.bot-model-menu')`),
					checkLayout(".chat-head"))
			}
			bots, err := db.Bots()
			if err != nil || len(bots) != 1 || bots[0].ID != "b1" || bots[0].Name != name || bots[0].ReasoningEffort != "high" || !svc.ChatEnabledForBot(bots[0].ID) {
				t.Fatalf("expected the first Bot to use the configured model and page reasoning effort: %v, %v", bots, err)
			}
		})
	}
}
