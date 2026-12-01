package e2e_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestPasswordVaultUIAndBotSignIn(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium and the built Vue frontend")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	const account, sitePassword = "vault-fixture-account", "vault-fixture-secret!"
	const alternatePassword = "vault-fixture-alternate!"
	const personalName, personalNumber, editedName = "测试资料姓名", "000000200001010001", "更新后的测试资料姓名"
	var crossPosts, loginPosts atomic.Int32
	cross := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			crossPosts.Add(1)
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer cross.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/home":
			cookie, err := r.Cookie("fixture_session")
			if err != nil || cookie.Value != "signed-in" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			fmt.Fprint(w, "<h1>测试网站已登录</h1>")
		case r.Method == "POST" && r.URL.Path == "/login":
			loginPosts.Add(1)
			if r.ParseForm() != nil || r.Form.Get("account") != account || r.Form.Get("password") != sitePassword ||
				r.Form.Get("csrf") != "fixture-nonce" || r.Form.Get("clicked") != "yes" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "fixture_session", Value: "signed-in", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/home", http.StatusSeeOther)
		default:
			action := ""
			if r.URL.Path == "/blocked" {
				action = ` formaction="` + cross.URL + `/other"`
			}
			fmt.Fprintf(w, `<!doctype html><h1>测试站点登录</h1><form method="post" action="/login">
				<label>账号 <input name="account" autocomplete="username" required></label>
				<label>密码 <input name="password" type="password" autocomplete="current-password" required></label>
				<input type="hidden" name="csrf" value="fixture-nonce"><input type="hidden" name="clicked">
				<button type="submit"%s onclick="this.form.clicked.value='yes'">登录</button></form>`, action)
		}
	}))
	defer site.Close()

	var rounds atomic.Int32
	var primaryLoginID atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		input := string(raw)
		if strings.Contains(input, account) || strings.Contains(input, sitePassword) || strings.Contains(input, alternatePassword) {
			t.Error("a credential reached the model")
		}
		if strings.Contains(input, editedName) || strings.Contains(input, personalNumber) {
			t.Error("personal vault data reached the model")
		}
		tool := func(id, name, arguments string) {
			fmt.Fprintf(w, `{"status":"completed","output":[{"type":"function_call","call_id":%q,"name":%q,"arguments":%q}]}`, id, name, arguments)
		}
		switch step := rounds.Add(1); step {
		case 1:
			if !strings.Contains(input, `"name":"use_saved_login"`) {
				t.Error("the new Bot was not given the shared password vault tool")
			}
			tool("blocked-page", "open_browser_workspace", `{"target":"`+site.URL+`/blocked"}`)
		case 2:
			tool("blocked-login", "use_saved_login", "{}")
		case 3:
			if !strings.Contains(input, "未找到唯一可用的同源登录表单") {
				t.Error("cross-origin form action was not refused")
			}
			tool("login-page", "open_browser_workspace", `{"target":"`+site.URL+`/login"}`)
		case 4:
			tool("raw-script", "evaluate_browser_workspace", `{"expression":"2+2"}`)
		case 5:
			if !strings.Contains(input, "密码库授权的网站仅允许正常网页操作") {
				t.Error("arbitrary script tool was not blocked on the credential origin")
			}
			tool("list-choices", "use_saved_login", "{}")
		case 6:
			id, _ := primaryLoginID.Load().(string)
			if id == "" || !strings.Contains(input, id) || !strings.Contains(input, "备用账号") {
				t.Error("the Bot did not receive the matching shared credential choices")
			}
			tool("allowed-login", "use_saved_login", fmt.Sprintf(`{"credential_id":%q}`, id))
		case 7, 8, 9, 10:
			if strings.Contains(input, "测试网站已登录") {
				fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"已核对登录成功"}]}]}`)
			} else {
				if step == 7 && !strings.Contains(input, "已触发登录表单提交") {
					t.Error("matching authorized login form was not submitted")
				}
				tool(fmt.Sprintf("inspect-%d", step), "inspect_browser_workspace", "{}")
			}
		default:
			t.Error("fixture never reached a verified signed-in page")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer upstream.Close()

	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	manager := browser.New(ctx, exe, "unused", time.Second)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, exe, "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	initial := responseProviderSettings(upstream.URL+"/responses", "vault-ui", "synthetic")
	settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin, initial, nil)
	if err != nil {
		t.Fatal(err)
	}
	settings.EnableWorkspaceProfiles(profiles, &opt)
	if _, err := opt.WebsiteVault.Save(ctx, store.WebsiteLogin{Name: "跨站表单测试", LoginURL: site.URL + "/blocked"},
		new(account), sitePassword); err != nil {
		t.Fatal(err)
	}
	if _, err := opt.WebsiteVault.Save(ctx, store.WebsiteLogin{Name: "备用账号", LoginURL: site.URL + "/login"},
		new(account), alternatePassword); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(ctx, db, manager, opt)
	defer svc.Close()
	server.Config.Handler = httpapi.NewApplication(db, svc, origin, "", settings)
	server.Start()
	defer server.Close()

	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false), chromedp.Flag("no-proxy-server", true))
	alloc, stopAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer stopAlloc()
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
		if dest := os.Getenv("BOTORA_UI_SCREENSHOT_DIR"); dest != "" {
			png, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dest, name), png, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	const viewportFits = `document.querySelector('.app-settings-main').scrollWidth <= document.querySelector('.app-settings-main').clientWidth &&
		document.querySelector('.app-settings').getBoundingClientRect().right <= innerWidth`
	run(setDeviceMetrics(1280, 800, false), chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`), chromedp.SendKeys(`#setup-password`, "Fixture-Panel1!"),
		chromedp.SendKeys(`#confirm-password`, "Fixture-Panel1!"), chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`.sidebar-head button[aria-label="应用设置"]`), chromedp.Click(`.sidebar-head button[aria-label="应用设置"]`),
		chromedp.Click(chromedp.Search(`//nav[@aria-label='设置分类']/button[contains(.,'密码库')]`)),
		chromedp.WaitVisible(`section[aria-label="密码库"] .settings-panel-head`),
		chromedp.Click(chromedp.Search(`//section[@aria-label='密码库']//button[contains(.,'新增凭据')]`)),
		pollJS(`!document.querySelector('#vault-bot') && document.querySelector('.website-login-form .settings-hint')?.textContent.includes('所有 Bot')`),
		chromedp.SendKeys(`#vault-name`, "站点登录"),
		chromedp.SendKeys(`#vault-login-url`, site.URL+"/login"),
		chromedp.SendKeys(`#vault-username`, account),
		chromedp.SendKeys(`#vault-password`, sitePassword),
		chromedp.Click(`.website-login-form button[type="submit"]`),
		pollJS(`document.querySelector('table[aria-label="登录凭据"]')?.textContent.includes('站点登录') && !document.querySelector('#vault-password')`),
		pollJS(viewportFits))
	capture("botora-password-vault-desktop.png")
	logins, err := db.WebsiteLogins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, login := range logins {
		if login.Name == "站点登录" {
			primaryLoginID.Store(login.ID)
		}
	}
	if primaryLoginID.Load() == nil {
		t.Fatal("the shared credential was not saved through the UI")
	}
	if _, err := db.CreateBot("shared-vault-new-bot", "后来创建的 Bot", ""); err != nil {
		t.Fatal(err)
	}

	run(setDeviceMetrics(390, 844, true),
		pollJS(viewportFits),
		chromedp.Click(`table[aria-label="登录凭据"] tbody tr:first-child .settings-table-controls button:last-child`),
		pollJS(`document.querySelector('#vault-password')?.type === 'password' && document.querySelector('#vault-password').value === '' &&
			!document.querySelector('.app-settings-nav') && document.querySelector('#app-settings-title')?.textContent === '编辑凭据' &&
			document.querySelector('.app-settings-main').scrollWidth <= document.querySelector('.app-settings-main').clientWidth &&
			document.querySelector('.app-settings').getBoundingClientRect().right <= innerWidth`))
	capture("botora-password-vault-mobile.png")
	const vaultSelector = `section[aria-label="密码库"]`
	const personalList = `table[aria-label="个人资料"]`
	const firstField = `.personal-vault-form .vault-personal-field:nth-of-type(1)`
	run(chromedp.Click(`.website-login-form .settings-footer-actions button[type="button"]`),
		setDeviceMetrics(1280, 800, false),
		chromedp.Click(vaultSelector+` .vault-categories button:last-child`),
		chromedp.Click(chromedp.Search(`//section[@aria-label='密码库']//button[contains(.,'新增资料')]`)),
		chromedp.SendKeys(`#vault-personal-name`, "我的资料"),
		chromedp.SendKeys(firstField+` input`, "姓名"),
		chromedp.SendKeys(firstField+` textarea`, personalName),
		chromedp.Click(`.vault-add-field`),
		chromedp.SendKeys(`.vault-personal-field:nth-of-type(2) input`, "证件号码"),
		chromedp.SendKeys(`.vault-personal-field:nth-of-type(2) textarea`, personalNumber),
		pollJS(viewportFits))
	capture("botora-personal-vault-desktop.png")
	run(chromedp.Click(`.personal-vault-form button[type="submit"]`),
		pollJS(fmt.Sprintf(`(() => {
			const list = document.querySelector(%q);
			return list?.textContent.includes('我的资料') && !list.textContent.includes(%q) && !list.textContent.includes(%q) && !document.querySelector('.personal-vault-form');
		})()`, personalList, personalName, personalNumber)),
		setDeviceMetrics(390, 844, true),
		chromedp.Click(personalList+` .settings-table-controls button:last-child`),
		pollJS(fmt.Sprintf(`document.querySelector(%q)?.value === %q && document.querySelector('.vault-personal-field:nth-of-type(2) textarea')?.value === %q &&
			!document.querySelector('.app-settings-nav') && document.querySelector('#app-settings-title')?.textContent === '编辑个人资料' && %s`,
			firstField+` textarea`, personalName, personalNumber, viewportFits)))
	capture("botora-personal-vault-mobile.png")
	run(chromedp.SetValue(firstField+` textarea`, editedName),
		chromedp.Click(`[aria-label="移除第 2 个字段"]`),
		chromedp.Click(`.personal-vault-form button[type="submit"]`),
		pollJS(`document.querySelector('section[aria-label="密码库"] [role="status"]')?.textContent === '个人资料已保存'`),
		chromedp.Click(personalList+` .settings-table-controls button:last-child`),
		pollJS(fmt.Sprintf(`document.querySelector(%q)?.value === %q && document.querySelectorAll('.vault-personal-field').length === 1`, firstField+` textarea`, editedName)),
		chromedp.Click(`.personal-vault-form .settings-footer-actions button[type="button"]`),
		setDeviceMetrics(1280, 800, false), chromedp.Click(`[aria-label="关闭应用设置"]`),
		chromedp.Navigate(origin),
		chromedp.Click(chromedp.Search(`//button[contains(@class,'bot-row') and contains(.,'后来创建的 Bot')]`)),
		pollJS(`document.querySelector('#chat-title')?.textContent.includes('后来创建的 Bot')`),
		chromedp.WaitVisible(`#chat-message`), chromedp.SendKeys(`#chat-message`, "请使用密码库登录本地测试站点"),
		chromedp.WaitEnabled(`form.chat-compose .send-button`),
		chromedp.Click(`.send-button`),
		pollJS(`Array.from(document.querySelectorAll('.chat-bubble.reply')).some(b => b.textContent.includes('已核对登录成功'))`))
	if loginPosts.Load() != 1 || crossPosts.Load() != 0 {
		t.Fatalf("unexpected login posts: allowed=%d cross-origin=%d", loginPosts.Load(), crossPosts.Load())
	}
	run(chromedp.Click(`.sidebar-head button[aria-label="应用设置"]`),
		chromedp.Click(chromedp.Search(`//nav[@aria-label='设置分类']/button[contains(.,'密码库')]`)),
		chromedp.Click(vaultSelector+` .vault-categories button:last-child`),
		chromedp.Click(personalList+` .settings-table-controls button:first-child`),
		chromedp.Click(`dialog.confirm-dialog .danger-button`),
		pollJS(`document.querySelector('section[aria-label="密码库"] [role="status"]')?.textContent === '个人资料已删除' && !document.querySelector('table[aria-label="个人资料"]')`))
}
