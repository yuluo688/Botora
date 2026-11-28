// Local, isolated UI acceptance fixture. It never uses the user's model or data.
package main

import (
	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/platform"

	"botora/internal/store"
	"botora/internal/tasks"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func main() {
	const origin = "http://127.0.0.1:8798"
	dir, err := filepath.Abs(filepath.Join("bin", "ui-redesign", "qa-data-20261122"))
	must(err)
	db, err := store.Open(dir)
	must(err)
	defer db.Close()
	hash, err := httpapi.HashPassword("Ui-Acceptance1!")
	must(err)
	must(db.SetPassword(hash))
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>Botora 本地验收</title><style>body{margin:0;background:#eef0e7;color:#283323;font:18px/1.7 system-ui}main{padding:54px;max-width:960px;margin:auto}header{border-bottom:1px solid #526047;padding-bottom:22px;letter-spacing:3px;font-size:14px}h1{font-size:42px}button{padding:12px 24px;background:#bbd994;border:0;border-radius:6px;font:inherit;cursor:pointer}.row{display:flex;gap:18px;margin-top:40px}.row div{padding:22px;background:#dce3d0;flex:1;border-radius:8px}</style><main><header>LOCAL WORKSPACE</header><h1>Botora 浏览器验收</h1><p>这是本地测试页面，用于验证全窗口接管与交还流程。</p><button onclick="document.querySelector('#result').textContent='已确认人工操作'">确认操作</button><p id="result">等待人工确认</p><div class="row"><div>同一页面</div><div>人工接管</div><div>交还 Bot</div></div></main>`)
	}))
	defer site.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		text := string(raw)
		w.Header().Set("Content-Type", "application/json")
		tool := func(id, name, args string) {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": args}}})
		}
		if strings.Contains(text, "验证接管") {
			switch {
			case !strings.Contains(text, `"call_id":"qa-open"`):
				args, _ := json.Marshal(map[string]string{"target": site.URL})
				tool("qa-open", "open_browser_workspace", string(args))
				return
			case !strings.Contains(text, `"call_id":"qa-takeover"`):
				tool("qa-takeover", "request_browser_takeover", `{"reason":"confirmation","message":"我已打开本地验收页，请你确认页面内容后交还。"}`)
				return
			case !strings.Contains(text, `"call_id":"qa-inspect"`):
				tool("qa-inspect", "inspect_browser_workspace", "{}")
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "已完成本地界面验收请求。此回复来自本机合成模型，用于检查消息、表情和布局。"}}}}})
	}))
	defer upstream.Close()
	initial := appsettings.Settings{
		Providers: []appsettings.ModelProvider{{
			ID: "local", Name: "本机验收提供商", Protocol: "responses", Endpoint: upstream.URL + "/responses", Key: "synthetic",
			Models: []appsettings.ProviderModel{{ID: "local-ui-fixture"}},
		}},
		DefaultProvider: "local", DefaultModel: "local-ui-fixture",
	}
	settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin, initial, nil)
	must(err)
	ctx := context.Background()
	exe, err := platform.BrowserPath("")
	must(err)
	manager := browser.New(ctx, exe, "unused", time.Minute)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, exe, "unused", manager)
	must(err)
	defer profiles.Close()
	settings.EnableWorkspaceProfiles(profiles, &opt)
	opt.Grace = time.Minute
	names := []string{"研究助手", "写作搭档", "代码助手", "通用助手"}
	colors := []string{"blue", "red", "mint", "purple"}
	shapes := []string{"square", "capsule", "hexagon", "round"}
	eyes := []string{"natural", "curious", "focused", "round"}
	for i, name := range names {
		id := fmt.Sprintf("b%d", i+1)
		a := store.BotAppearance{Color: colors[i], Shape: shapes[i], Eyes: eyes[i], Style: "volume"}
		if i == 0 {
			const role = "核对公开资料，并附来源链接。"
			_, err = db.UpdateBot(id, name, role, a)
			if errors.Is(err, sql.ErrNoRows) {
				_, err = db.CreateBot("ui-fixture-"+id, name, role, a)
			}
		} else {
			_, err = db.CreateBot("ui-fixture-"+id, name, "", a)
		}
		must(err)
	}
	c, err := db.Conversation("b1", 0)
	must(err)
	if len(c.Turns) == 0 {
		t, err := db.SubmitChat("b1", "ui-seed", "对比主流 AI 工作区的对话、文件管理和浏览器接管。\n用中文整理，附来源链接。", "")
		must(err)
		t, err = db.Claim(ctx, "b1")
		must(err)
		_, err = db.CompleteChat(t.ID, t.Version, "对话记录与文件按 Bot 保存。浏览器接管期间，Bot 暂停操作；交还后重新观察并继续。\n\n文件工作区支持上传、下载和新建目录，编辑内容另存为副本。")
		must(err)
	}
	work := filepath.Join(dir, "bots", "b1", "workspace")
	must(os.WriteFile(filepath.Join(work, "workspace-comparison.md"), []byte("AI 工作区对比\n\n对比结果\n\n对话记录与文件按 Bot 保存。\n接管浏览器后，Bot 暂停操作。\n\n01 文件管理\n支持上传、下载和新建目录；编辑后另存副本。"), 0600))
	must(os.WriteFile(filepath.Join(work, "sources.txt"), []byte("本地合成验收数据，不包含用户资料。"), 0600))
	svc := tasks.New(ctx, db, manager, opt)
	defer svc.Close()
	log.Println("Isolated UI fixture ready at", origin)
	api := httpapi.NewApplication(db, svc, origin, "", settings)
	files := http.FileServer(http.Dir("internal/httpapi/ui/dist"))
	must(http.ListenAndServe("127.0.0.1:8798", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			api.ServeHTTP(w, r)
		} else {
			files.ServeHTTP(w, r)
		}
	})))
}
