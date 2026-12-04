package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestSkillDraftDesktopAndMobile(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test Skill drafts in Chromium")
	}
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		var text string
		switch raw := string(request); {
		case strings.Contains(raw, "提炼可复用的 Skill"):
			text = `{"name":"整理周报","description":"将已完成的工作归纳为可查阅的周报","content":"# 周报格式\n按已完成、进行中、待跟进分类。\n每项保留一句可事实核对的说明。"}`
		case strings.Contains(raw, "客户访谈与文档整理"):
			text = "已完成：客户访谈。\n进行中：文档整理。"
		default:
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed", "output": []any{map[string]any{
				"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}},
			}},
		})
	}))
	defer upstream.Close()

	for _, viewport := range []struct {
		name          string
		width, height int64
		mobile        bool
	}{{"desktop", 1440, 900, false}, {"mobile", 390, 844, true}} {
		t.Run(viewport.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 44*time.Second)
			defer cancel()
			dir := t.TempDir()
			db, err := teststore.OpenWithBot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			bot, err := db.CreateBot("review-bot", "周报 Bot", "复核周报格式")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.SubmitChat("b1", "skill-seed", "根据本周工作整理周报", ""); err != nil {
				t.Fatal(err)
			}
			running, err := db.Claim(ctx, "b1")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.CompleteChat(running.ID, running.Version, "已按完成状态整理周报。"); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewUnstartedServer(nil)
			origin := "http://" + server.Listener.Addr().String()
			settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin,
				responseProviderSettings(upstream.URL+"/v1/responses", "draft", "synthetic-key"), nil)
			if err != nil {
				_ = server.Listener.Close()
				t.Fatal(err)
			}
			svc := tasks.New(ctx, db, nil, opt)
			defer svc.Close()
			server.Config.Handler = httpapi.NewApplication(db, svc, origin, "", settings)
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
			capture := func(stage string) {
				t.Helper()
				if dest := os.Getenv("BOTORA_UI_SCREENSHOT_DIR"); dest != "" {
					png, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dest, "skill-draft-"+viewport.name+"-"+stage+".png"), png, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			button := func(text string) chromedp.Action[chromedp.Void] {
				return chromedp.Click(chromedp.Search(fmt.Sprintf(
					`//dialog[contains(@class,'skill-draft-dialog') and @open]//button[normalize-space(.)=%q]`, text)))
			}
			const noOverflow = `(() => {
				const modal = document.querySelector('.skill-draft-dialog[open]');
				const body = modal?.querySelector('.skill-draft-body');
				if (!body) return false;
				const box = modal.getBoundingClientRect();
				return box.left >= 0 && box.top >= 0 && box.right <= innerWidth && box.bottom <= innerHeight &&
					body.scrollWidth <= body.clientWidth && document.documentElement.scrollWidth <= innerWidth;
			})()`
			const password = "Synthetic-Test1!"
			run(setDeviceMetrics(viewport.width, viewport.height, viewport.mobile), chromedp.Navigate(origin),
				chromedp.WaitVisible(`#setup-password`), chromedp.SendKeys(`#setup-password`, password),
				chromedp.SendKeys(`#confirm-password`, password), chromedp.Click(`.login form button[type="submit"]`))
			if viewport.mobile {
				run(chromedp.WaitVisible(`.bot-sidebar .bot-row`), chromedp.Click(`.bot-sidebar .bot-row`))
			}
			run(chromedp.WaitVisible(`.chat-bubble.reply`),
				evalVoid(`document.querySelector('.assistant-message').dispatchEvent(new KeyboardEvent('keydown', { key: 'ContextMenu', bubbles: true, cancelable: true }))`),
				chromedp.Click(chromedp.Search(`//button[@role='menuitem' and contains(.,'保存为 Skill')]`)),
				chromedp.WaitVisible(`#skill-draft-markdown`),
				pollJS(`document.querySelector('#skill-draft-markdown').value.includes('周报格式') && document.querySelector('.skill-draft-preview [data-change="+"]')`),
				pollJS(noOverflow))
			capture("editor")
			run(button("样例试跑"), button("添加样例"), chromedp.SendKeys(`#skill-example-name`, "团队周报"),
				chromedp.SendKeys(chromedp.Search(`//label[span[normalize-space(.)='样例输入']]/textarea`), "客户访谈与文档整理"),
				chromedp.SendKeys(chromedp.Search(`//label[span[contains(.,'预期结果')]]/textarea`), "按状态分类"),
				button("保存草稿"), pollJS(`document.querySelector('.skill-draft-footer').textContent.includes('草稿已保存')`))
			run(button("试跑所选样例"), chromedp.WaitVisible(`[aria-label="样例输出"]`),
				pollJS(`document.querySelector('[aria-label="样例输出"]').textContent.includes('客户访谈')`), pollJS(noOverflow))
			if viewport.mobile {
				run(evalVoid(`document.querySelector('[aria-label="样例输出"]').scrollIntoView({block:'center'})`))
			}
			capture("example")
			run(button("发布与版本"), chromedp.Click(fmt.Sprintf(`.skill-draft-targets input[value="%s"]`, bot.ID)),
				button("发布 v1"), pollJS(`document.querySelector('.skill-draft-footer').textContent.includes('已将 v1')`), pollJS(noOverflow))
			capture("publish")
			run(button("草稿与差异"),
				evalVoid(`const md = document.querySelector('#skill-draft-markdown'); md.value += "\n核对姓名拼写。\n"; md.dispatchEvent(new Event('input', {bubbles: true}));`),
				button("保存草稿"), pollJS(`document.querySelector('.skill-draft-preview')?.textContent.includes('+核对姓名拼写')`),
				button("发布与版本"), chromedp.Click(fmt.Sprintf(`.skill-draft-targets input[value="%s"]`, bot.ID)),
				button("发布 v2"), pollJS(`document.querySelector('.skill-draft-footer').textContent.includes('已将 v2')`))
			run(chromedp.Click(`[role="combobox"][aria-label="固定版本"]`),
				chromedp.Click(chromedp.Search(`//button[@role='option' and starts-with(normalize-space(.),'v1')]`)),
				button("回退所选 Bot"), pollJS(`document.querySelector('.skill-draft-footer').textContent.includes('已固定到 v1')`),
				chromedp.Click(`[aria-label="关闭 Skill 草稿"]`))
			draft, err := db.SkillDraft(ctx, running.ID)
			if err != nil || draft.Bindings[bot.ID] != 1 || draft.LatestVersion != 2 || draft.Bindings["b1"] != 0 {
				t.Fatalf("unexpected published versions: %+v (%v)", draft, err)
			}
			settingsButton := `.sidebar-head button[aria-label="应用设置"]`
			if viewport.mobile {
				run(chromedp.Click(`[aria-label="返回 Bot 列表"]`), chromedp.WaitVisible(`.mobile-nav button[aria-label="应用设置"]`))
				settingsButton = `.mobile-nav button[aria-label="应用设置"]`
			}
			run(chromedp.Click(settingsButton), chromedp.Click(chromedp.Search(`//nav[contains(@class,'app-settings-nav')]//button[contains(.,'Skill')]`)),
				chromedp.WaitVisible(`.skill-draft-library li button`), chromedp.Click(`.skill-draft-library li button`),
				chromedp.WaitVisible(`#skill-draft-markdown`), pollJS(`document.querySelector('#skill-draft-markdown').value.includes('核对姓名拼写')`))
		})
	}
}
