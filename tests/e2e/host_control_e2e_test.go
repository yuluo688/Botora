package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/fixture"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

var desktopBrowserFeedbackProbe func(*testing.T, context.Context)

func TestHostControlWaitHeartbeatAndImageResizeE2E(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test host control wait heartbeat and image resize in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	stagedRe := regexp.MustCompile(`[^\s"']+ui-input\.png`)

	var upstreamURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed struct {
			Input []json.RawMessage `json:"input"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Errorf("decode request body failed: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		results := map[string]string{}
		var fullText strings.Builder
		for _, itemRaw := range parsed.Input {
			var item struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				CallID  string `json:"call_id"`
				Output  string `json:"output"`
				Content any    `json:"content"`
			}
			_ = json.Unmarshal(itemRaw, &item)
			if item.Type == "function_call_output" {
				results[strings.TrimSuffix(item.CallID, "-approved")] = item.Output
			}
			fullText.WriteString(string(itemRaw))
			fullText.WriteByte('\n')
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(fullText.String(), "根据提供的 Bot 名称和分工草拟个人资料") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{map[string]any{
					"type": "message", "role": "assistant",
					"content": []map[string]string{{
						"type": "output_text", "text": `{"role":"电脑与文件处理","greeting":"你好，我可以帮助处理电脑上的文件。"}`,
					}},
				}},
			})
			return
		}
		sendCall := func(id, name, args string) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{
					map[string]any{
						"type":      "function_call",
						"call_id":   id,
						"name":      name,
						"arguments": args,
					},
				},
			})
		}

		if _, ok := results["resize"]; !ok {
			if !strings.Contains(string(raw), "data:image/png;base64,") {
				t.Errorf("upstream missing base64 PNG image: %s", string(raw))
			}
			// Extract unescaped text content from raw JSON by unmarshaling all strings recursively.
			var stagedPath string
			var findPath func(any)
			findPath = func(v any) {
				if stagedPath != "" {
					return
				}
				switch x := v.(type) {
				case string:
					if m := stagedRe.FindString(x); m != "" {
						stagedPath = m
					}
				case []any:
					for _, e := range x {
						findPath(e)
					}
				case map[string]any:
					for _, e := range x {
						findPath(e)
					}
				}
			}
			var anyBody any
			_ = json.Unmarshal(raw, &anyBody)
			findPath(anyBody)
			if stagedPath == "" {
				t.Fatalf("staged ui-input.png path not delivered in prompt runtime")
			}

			// Simulate slow model processing (>15s) to trigger live heartbeat event without hitting any timeout.
			select {
			case <-ctx.Done():
				return
			case <-time.After(16200 * time.Millisecond):
			}

			var cmd string
			if runtime.GOOS == "windows" {
				cmd = fmt.Sprintf(
					`Start-Sleep -Seconds 17; Add-Type -AssemblyName System.Drawing; $src=[System.Drawing.Image]::FromFile('%s'); $dst=New-Object System.Drawing.Bitmap(1920,1080); $g=[System.Drawing.Graphics]::FromImage($dst); $g.DrawImage($src,0,0,1920,1080); $g.Dispose(); $src.Dispose(); $dst.Save((Join-Path $PWD 'out-1080p.png'),[System.Drawing.Imaging.ImageFormat]::Png); $dst.Dispose()`,
					strings.ReplaceAll(stagedPath, `'`, `''`),
				)
			} else {
				cmd = fmt.Sprintf(`sleep 17 && python3 -c 'from PIL import Image; import sys; Image.open(sys.argv[1]).resize((1920,1080)).save("out-1080p.png")' '%s'`, strings.ReplaceAll(stagedPath, "'", "'\"'\"'"))
			}
			argsJSON, _ := json.Marshal(map[string]any{"command": cmd, "timeout_seconds": 60})
			sendCall("resize", "host_exec", string(argsJSON))
			return
		}

		if !strings.Contains(results["resize"], `"exit_code":0`) {
			t.Fatalf("host_exec resize failed: %s", results["resize"])
		}

		if _, ok := results["attach"]; !ok {
			argsJSON, _ := json.Marshal(map[string]any{"path": "out-1080p.png"})
			sendCall("attach", "host_attach_file", string(argsJSON))
			return
		}

		var attachOut struct {
			Prepared bool   `json:"prepared_for_reply"`
			Path     string `json:"path"`
		}
		if err := json.Unmarshal([]byte(results["attach"]), &attachOut); err != nil || !attachOut.Prepared || attachOut.Path == "" {
			t.Fatalf("host_attach_file failed: %s", results["attach"])
		}
		sandboxHref := "sandbox:/" + strings.TrimPrefix(filepath.ToSlash(attachOut.Path), "/")

		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{
				map[string]any{
					"type": "message",
					"role": "assistant",
					"content": []any{
						map[string]string{
							"type": "output_text",
							"text": fmt.Sprintf("已将你上传的图片转换为 1920×1080 并作为附件返回。\n\n[下载 1080p 图片](%s)", sandboxHref),
						},
					},
				},
			},
		})
	}))
	defer upstream.Close()
	upstreamURL = upstream.URL

	// Encode a real 64x48 PNG file to upload via the browser composer.
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{R: 32, G: 168, B: 120, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	samplePNG := filepath.Join(t.TempDir(), "ui-input.png")
	if err := os.WriteFile(samplePNG, pngBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	proxy, stopProxy, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer stopProxy()
	backend := browser.New(ctx, exe, proxy, time.Second)
	defer backend.Close()

	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + l.Addr().String()
	initial := responseProviderSettings(upstreamURL+"/v1/responses", "slow-vision-e2e", "synthetic-key")
	settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin, initial, nil)
	if err != nil {
		t.Fatal(err)
	}
	if opt.ProductionModel == nil {
		t.Fatal("expected ProductionModel configured without timeout error")
	}
	svc := tasks.New(ctx, db, backend, opt)
	defer svc.Close()
	srv := &http.Server{Handler: httpapi.NewApplication(db, svc, origin, "", settings)}
	defer srv.Close()
	go srv.Serve(l)

	opts := append(
		chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe),
		chromedp.Flag("no-sandbox", false),
		chromedp.Flag("no-proxy-server", true),
	)
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closePanel()

	downloads := t.TempDir()
	const password = "Synthetic-Test1!"
	step := func(label string, actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		t.Logf("E2E step start: %s", label)
		if err := chromedp.Do(panel, actions...); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		t.Logf("E2E step done: %s", label)
	}

	// 1. Setup login + create new Bot with host_control="full" via BotFormDialog UI.
	step("setup login",
		allowDownloads(downloads),
		setDeviceMetrics(1440, 900, false),
		chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`),
		chromedp.SendKeys(`#setup-password`, password),
		chromedp.SendKeys(`#confirm-password`, password),
		chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`#chat-message`),
	)
	step("open new bot dialog",
		chromedp.WaitVisible(`button[aria-label="新建 Bot"]`),
		chromedp.Click(`button[aria-label="新建 Bot"]`),
		chromedp.WaitVisible(`#bot-name`),
	)
	step("type bot name",
		chromedp.SendKeys(`#bot-name`, "电脑控制专员"),
	)
	step("open host_control select",
		chromedp.Click(chromedp.Search(`//dialog[@open]//nav[@aria-label='Bot 设置分类']/button[normalize-space(.)='权限']`)),
		chromedp.WaitVisible(`dialog.bot-dialog button.dark-select-trigger[aria-label="电脑控制权限"]`),
		chromedp.Click(`dialog.bot-dialog button.dark-select-trigger[aria-label="电脑控制权限"]`),
	)
	step("pick full option",
		chromedp.WaitVisible(`dialog.bot-dialog .dark-select-menu`),
		evalVoid(`Array.from(document.querySelectorAll('dialog.bot-dialog .dark-select-option')).find(el => el.textContent.includes('完整自由控制')).click()`),
	)
	step("submit create bot",
		evalVoid(`document.querySelector('dialog.bot-dialog[open] .create-actions button.accent')?.scrollIntoView({block:'center'})`),
		chromedp.WaitVisible(`dialog.bot-dialog[open] .create-actions button.accent`),
		chromedp.Click(`dialog.bot-dialog[open] .create-actions button.accent`),
		pollJS(`!document.querySelector('dialog.bot-dialog[open]') && document.body.textContent.includes('电脑控制专员')`, chromedp.WithPollingTimeout(10*time.Second)),
	)

	// Verify host_control="full" persisted in SQLite.
	bots, err := db.Bots()
	if err != nil {
		t.Fatal(err)
	}
	foundFull := false
	for _, b := range bots {
		if b.Name == "电脑控制专员" && b.HostControl == store.HostControlFull {
			foundFull = true
		}
	}
	if !foundFull {
		t.Fatalf("expected created bot with host_control=full in store, got %#v", bots)
	}

	// 2. Upload PNG, send prompt, verify live 15s wait heartbeat, tool execution, reply & 1080p download.
	step("wait chat-message visible", chromedp.WaitVisible(`#chat-message`))
	step("set upload file", chromedp.SetUploadFiles(`form.chat-compose input[type="file"]`, []string{samplePNG}))
	step("wait composer chip", pollJS(`document.querySelector('.composer-image-chip') !== null && !document.querySelector('.composer-image-status')`, chromedp.WithPollingTimeout(10*time.Second)))
	step("type prompt", chromedp.SendKeys(`#chat-message`, "将这个图片转为1080p"))
	step("wait send enabled", pollJS(`document.querySelector('form.chat-compose .send-button')?.disabled === false`, chromedp.WithPollingTimeout(10*time.Second)))
	step("click send", chromedp.Click(`form.chat-compose .send-button`))
	step("wait user image tile", chromedp.WaitVisible(`.user-image-tile img`))
	step("wait for the model-specific wait notice",
		pollJS(`document.querySelector('.bot-live-text')?.textContent?.includes('正在等待模型接口返回（本步骤已耗时') && !document.querySelector('.working-banner') && document.querySelector('form.chat-compose .send-button.is-stop') !== null`, chromedp.WithPollingTimeout(28*time.Second)),
	)
	step("wait for the command-specific wait notice",
		pollJS(`document.querySelector('.bot-live-text')?.textContent?.includes('正在执行宿主机命令（本步骤已耗时')`, chromedp.WithPollingTimeout(28*time.Second)),
	)
	step("wait 1080p result and adapted markdown link",
		pollJS(`document.body.textContent.includes('已将你上传的图片转换为 1920×1080 并作为附件返回') && document.querySelector('.chat-bubble.reply a.markdown-download-link')?.textContent === '下载 1080p 图片' && document.querySelectorAll('.chat-artifact a[download]').length === 1`, chromedp.WithPollingTimeout(35*time.Second)),
	)
	type messageLayout struct {
		ImageGap, ReplyGap, ProcessGap, ArtifactGap, ExpectedReplyGap, Overflow int
		HasProcess, Ready                                                       bool
	}
	layout, err := chromedp.Run(panel, chromedp.Evaluate[messageLayout](`(() => {
		const turn = document.querySelector('.chat-bubble.reply a.markdown-download-link')?.closest('.chat-turn');
		const box = selector => turn?.querySelector(selector)?.getBoundingClientRect();
		const image = box('.user-image-grid');
		const prompt = box('.chat-bubble.prompt');
		const botNode = turn?.querySelector('.assistant-message');
		const bot = botNode?.getBoundingClientRect();
		const reply = box('.chat-bubble.reply');
		const process = box('.chat-process');
		const artifact = box('.chat-artifact:has(a[download])');
		if (!image || !prompt || !bot || !reply || !artifact) return {Ready: false};
		return {
			Ready: true,
			HasProcess: Boolean(process),
			ImageGap: Math.round(prompt.top - image.bottom),
			ReplyGap: Math.round(bot.top - prompt.bottom),
			ExpectedReplyGap: 10 + Math.round(parseFloat(getComputedStyle(botNode).marginTop)),
			ProcessGap: process ? Math.round(process.top - reply.bottom) : 0,
			ArtifactGap: Math.round(artifact.top - (process || reply).bottom),
			Overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
		};
	})()`))
	if err != nil {
		t.Fatalf("measure message and artifact spacing: %v", err)
	}
	near := func(actual, expected int) bool {
		return actual >= expected-1 && actual <= expected+1
	}
	if !layout.Ready || !near(layout.ImageGap, 10) || !near(layout.ReplyGap, layout.ExpectedReplyGap) ||
		layout.HasProcess && !near(layout.ProcessGap, 10) || !near(layout.ArtifactGap, 10) || layout.Overflow > 0 {
		t.Fatalf("unexpected message and artifact layout: %+v", layout)
	}
	step("download via adapted markdown link",
		chromedp.Click(`.chat-bubble.reply a.markdown-download-link`),
	)

	downloadedPath := filepath.Join(downloads, "out-1080p.png")
	var rawOut []byte
	for {
		data, readErr := os.ReadFile(downloadedPath)
		if readErr == nil && len(data) > 0 {
			rawOut = data
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("downloaded 1080p PNG missing at %s: %v", downloadedPath, readErr)
		case <-time.After(50 * time.Millisecond):
		}
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(rawOut))
	if err != nil {
		t.Fatalf("decode downloaded PNG failed: %v", err)
	}
	if cfg.Width != 1920 || cfg.Height != 1080 {
		t.Fatalf("expected resized 1920x1080 PNG, got %dx%d", cfg.Width, cfg.Height)
	}
	t.Logf("E2E passed: separate model and command wait notices rendered, staged PNG resized via host_exec, and downloaded %dx%d PNG (%d bytes)", cfg.Width, cfg.Height, len(rawOut))
}

func TestHostControlFullCapabilitiesE2E(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test full host control capabilities in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	outsideDir := t.TempDir()
	outsideDel1 := filepath.Join(outsideDir, "confirm-one.txt")
	outsideDel2 := filepath.Join(outsideDir, "confirm-two.txt")
	outsideDelFull := filepath.Join(outsideDir, "full-auto.txt")
	for _, p := range []string{outsideDel1, outsideDel2, outsideDelFull} {
		if err := os.WriteFile(p, []byte("temp"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var bgJobID atomic.Value
	bgJobID.Store("")
	var phase atomic.Int32
	phase.Store(1) // 1=standard tools + category confirm, 2=off (no host tools), 3=full + takeover

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed struct {
			Input []json.RawMessage `json:"input"`
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Errorf("decode request failed: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		toolSet := map[string]bool{}
		for _, tl := range parsed.Tools {
			toolSet[tl.Name] = true
		}
		results := map[string]string{}
		for _, itemRaw := range parsed.Input {
			var item struct {
				Type   string `json:"type"`
				CallID string `json:"call_id"`
				Output string `json:"output"`
			}
			_ = json.Unmarshal(itemRaw, &item)
			if item.Type == "function_call_output" {
				results[strings.TrimSuffix(item.CallID, "-approved")] = item.Output
			}
		}

		w.Header().Set("Content-Type", "application/json")
		sendCall := func(id, name string, argsObj any) {
			b, _ := json.Marshal(argsObj)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{
					map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": string(b)},
				},
			})
		}
		sendText := func(txt string) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{
					map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": txt}}},
				},
			})
		}

		switch phase.Load() {
		case 1:
			// Verify all 19 host tools are exposed in standard mode.
			for _, name := range []string{
				"get_host_status", "host_screen", "host_mouse", "host_keyboard",
				"host_windows", "host_launch", "host_clipboard", "host_file_manage",
				"host_attach_file", "host_process", "host_background", "request_host_takeover",
			} {
				if !toolSet[name] {
					t.Fatalf("missing host tool %q in standard mode", name)
				}
			}
			// Generation 2 after user clicked "本任务内同类放行" on confirmation card.
			if strings.Contains(string(raw), "用户已批准本任务内放行此类操作") {
				if _, ok := results["del1_done"]; !ok {
					sendCall("del1_done", "host_file_manage", map[string]any{"action": "delete", "path": outsideDel1})
					return
				}
				if !strings.Contains(results["del1_done"], `"action":"delete"`) {
					t.Fatalf("del1 after approval failed: %s", results["del1_done"])
				}
				if _, ok := results["del2_auto"]; !ok {
					sendCall("del2_auto", "host_file_manage", map[string]any{"action": "delete", "path": outsideDel2})
					return
				}
				if !strings.Contains(results["del2_auto"], `"action":"delete"`) {
					t.Fatalf("del2 with category approval should pass directly, got: %s", results["del2_auto"])
				}
				sendText("标准权限巡检与同类放行删除已完成。")
				return
			}
			if _, ok := results["st"]; !ok {
				sendCall("st", "get_host_status", map[string]any{})
				return
			}
			if _, ok := results["scr"]; !ok {
				sendCall("scr", "host_screen", map[string]any{"action": "info"})
				return
			}
			if !strings.Contains(results["scr"], "displays") {
				t.Fatalf("host_screen info unexpected: %s", results["scr"])
			}
			if _, ok := results["win"]; !ok {
				sendCall("win", "host_windows", map[string]any{"action": "list", "include_minimized": true})
				return
			}
			if _, ok := results["proc"]; !ok {
				sendCall("proc", "host_process", map[string]any{"action": "list", "limit": 10})
				return
			}
			if !strings.Contains(results["proc"], `"processes"`) {
				t.Fatalf("host_process list unexpected: %s", results["proc"])
			}
			if _, ok := results["fm_mk"]; !ok {
				sendCall("fm_mk", "host_file_manage", map[string]any{"action": "mkdir", "path": "e2e_dir"})
				return
			}
			waiting := func(id string) bool {
				return strings.Contains(results[id], `"waiting_for_user_confirmation":true`) ||
					strings.Contains(results[id], "任务正在等待用户")
			}
			if _, ok := results["bg_start"]; !ok || waiting("bg_start") {
				bgCmd := `sh -c "echo BG_HELLO && sleep 5"`
				if runtime.GOOS == "windows" {
					bgCmd = "echo BG_HELLO && ping -n 6 127.0.0.1 >nul"
				}
				callID := "bg_start"
				if waiting("bg_start") {
					if !strings.Contains(string(raw), "用户已批准执行这一次高危宿主机操作（后台运行宿主机命令") {
						sendText("等待用户确认后台命令。")
						return
					}
					callID = "bg_start-approved"
				}
				sendCall(callID, "host_background", map[string]any{"action": "start", "command": bgCmd})
				return
			}
			if _, ok := results["bg_out"]; !ok {
				var startOut struct {
					JobID string `json:"job_id"`
				}
				if err := json.Unmarshal([]byte(results["bg_start"]), &startOut); err != nil || startOut.JobID == "" {
					t.Fatalf("host_background start unexpected: %s", results["bg_start"])
				}
				bgJobID.Store(startOut.JobID)
				sendCall("bg_out", "host_background", map[string]any{"action": "output", "job_id": startOut.JobID, "wait_seconds": 3})
				return
			}
			if !strings.Contains(results["bg_out"], "BG_HELLO") {
				t.Fatalf("host_background output missing BG_HELLO: %s", results["bg_out"])
			}
			if _, ok := results["bg_stop"]; !ok {
				sendCall("bg_stop", "host_background", map[string]any{"action": "stop", "job_id": bgJobID.Load().(string)})
				return
			}
			// Trigger confirmation on first outside-workspace delete; RunAssistant step will pause waiting for user input.
			if _, ok := results["del1_wait"]; !ok {
				sendCall("del1_wait", "host_file_manage", map[string]any{"action": "delete", "path": outsideDel1})
				return
			}
			sendText("等待用户确认高危删除。")
			return

		case 2:
			for name := range toolSet {
				if strings.HasPrefix(name, "host_") || name == "get_host_status" || name == "request_host_takeover" {
					t.Fatalf("host_control=off leaked host tool %q", name)
				}
			}
			sendText("宿主机控制已关闭。")
			return

		case 3:
			if !toolSet["request_host_takeover"] || !toolSet["host_file_manage"] {
				t.Fatalf("host_control=full missing expected host tools")
			}
			if _, ok := results["del_full"]; !ok {
				sendCall("del_full", "host_file_manage", map[string]any{"action": "delete", "path": outsideDelFull})
				return
			}
			if strings.Contains(results["del_full"], `"waiting_for_user_confirmation":true`) {
				t.Fatalf("host_control=full should not prompt for regular outside file: %s", results["del_full"])
			}
			if strings.Contains(string(raw), "人工已交还电脑桌面") {
				if strings.Contains(string(raw), "请先调用 host_screen(action=") {
					t.Error("desktop handback mandated a visual model request")
				}
				sendText("已接管并交还桌面，任务收尾完成。")
				return
			}
			if _, ok := results["takeover"]; !ok {
				sendCall("takeover", "request_host_takeover", map[string]any{"message": "请检查当前桌面后点击交还 Bot。"})
				return
			}
			sendText("请通过桌面接管卡片接管桌面。")
			return
		}
	}))
	defer upstream.Close()

	proxy, stopProxy, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer stopProxy()
	backend := browser.New(ctx, exe, proxy, time.Second)
	defer backend.Close()

	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + l.Addr().String()
	initial := responseProviderSettings(upstream.URL+"/v1/responses", "host-cap-e2e", "synthetic-key")
	settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin, initial, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(ctx, db, backend, opt)
	defer svc.Close()
	srv := &http.Server{Handler: httpapi.NewApplication(db, svc, origin, "", settings)}
	defer srv.Close()
	go srv.Serve(l)

	opts := append(
		chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)],
		chromedp.ExecPath(exe),
		chromedp.Flag("no-sandbox", false),
		chromedp.Flag("no-proxy-server", true),
	)
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
	defer closePanel()

	step := func(label string, actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		t.Logf("E2E step start: %s", label)
		if err := chromedp.Do(panel, actions...); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		t.Logf("E2E step done: %s", label)
	}

	const password = "Synthetic-Test1!"
	step("setup login",
		setDeviceMetrics(1440, 900, false),
		chromedp.Navigate(origin),
		chromedp.WaitVisible(`#setup-password`),
		chromedp.SendKeys(`#setup-password`, password),
		chromedp.SendKeys(`#confirm-password`, password),
		chromedp.Click(`.login form button[type="submit"]`),
		chromedp.WaitVisible(`#chat-message`),
	)

	// Phase 1: Standard mode tool calls + bg_exec confirmation + category confirmation ("本任务内同类放行") + real OS deletion.
	step("phase 1 send prompt",
		pollJS(`document.querySelector('form.chat-compose .send-button') !== null && document.querySelector('#chat-message') !== null`),
		chromedp.SendKeys(`#chat-message`, "检查电脑状态、窗口、进程、后台任务并删除临时文件"),
		pollJS(`document.querySelector('form.chat-compose .send-button')?.disabled === false`),
		chromedp.Click(`form.chat-compose .send-button`),
		pollJS(`document.querySelector('.user-input-card') !== null && document.querySelector('.user-input-card').textContent.includes('允许这一次')`, chromedp.WithPollingTimeout(20*time.Second)),
	)
	step("phase 1 approve bg_exec on confirmation card",
		evalVoid(`Array.from(document.querySelectorAll('.user-input-options button')).find(el => el.textContent.includes('允许这一次')).click()`),
		pollJS(`document.querySelector('.user-input-actions button.accent')?.disabled === false`),
		chromedp.Click(`.user-input-actions button.accent`),
		pollJS(`document.querySelector('.user-input-card') !== null && document.querySelector('.user-input-card').textContent.includes('本任务内同类放行')`, chromedp.WithPollingTimeout(20*time.Second)),
	)
	step("phase 1 approve category on confirmation card",
		evalVoid(`Array.from(document.querySelectorAll('.user-input-options button')).find(el => el.textContent.includes('本任务内同类放行')).click()`),
		pollJS(`document.querySelector('.user-input-actions button.accent')?.disabled === false`),
		chromedp.Click(`.user-input-actions button.accent`),
		pollJS(`document.body.textContent.includes('标准权限巡检与同类放行删除已完成')`, chromedp.WithPollingTimeout(20*time.Second)),
	)
	if _, err := os.Stat(outsideDel1); !os.IsNotExist(err) {
		t.Fatalf("expected outsideDel1 deleted, err=%v", err)
	}
	if _, err := os.Stat(outsideDel2); !os.IsNotExist(err) {
		t.Fatalf("expected outsideDel2 deleted via category approval, err=%v", err)
	}

	// Phase 2: Switch host_control -> off via BotManagePanel & verify zero host tools exposed.
	phase.Store(2)
	step("phase 2 switch host_control=off in BotManagePanel",
		chromedp.Click(`.header-inspector[aria-expanded="false"]`),
		chromedp.Click(`.inspector-tabs button[data-tab="manage"]`),
		chromedp.WaitVisible(`.bot-profile button.dark-select-trigger[aria-label="电脑控制权限"]`),
		chromedp.Click(`.bot-profile button.dark-select-trigger[aria-label="电脑控制权限"]`),
		chromedp.WaitVisible(`.bot-profile .dark-select-menu`),
		evalVoid(`Array.from(document.querySelectorAll('.bot-profile .dark-select-option')).find(el => el.textContent.includes('关闭')).click()`),
		chromedp.Click(`.bot-profile footer button.accent`),
		pollJS(`document.querySelector('.bot-profile footer [role="status"]')?.textContent?.includes('已保存')`),
	)
	step("phase 2 verify off hides host tools",
		chromedp.Click(`.inspector-tabs button[data-tab="screen"]`),
		chromedp.SendKeys(`#chat-message`, "关闭后测试权限"),
		pollJS(`document.querySelector('form.chat-compose .send-button')?.disabled === false`),
		chromedp.Click(`form.chat-compose .send-button`),
		pollJS(`document.body.textContent.includes('宿主机控制已关闭')`, chromedp.WithPollingTimeout(15*time.Second)),
	)

	// Phase 3: Switch host_control -> full via BotManagePanel, delete outsideDelFull without confirm, then takeover & release desktop!
	phase.Store(3)
	step("phase 3 switch host_control=full in BotManagePanel",
		chromedp.Click(`.inspector-tabs button[data-tab="manage"]`),
		chromedp.WaitVisible(`.bot-profile button.dark-select-trigger[aria-label="电脑控制权限"]`),
		chromedp.Click(`.bot-profile button.dark-select-trigger[aria-label="电脑控制权限"]`),
		chromedp.WaitVisible(`.bot-profile .dark-select-menu`),
		evalVoid(`Array.from(document.querySelectorAll('.bot-profile .dark-select-option')).find(el => el.textContent.includes('完整自由控制')).click()`),
		chromedp.Click(`.bot-profile footer button.accent`),
		pollJS(`document.querySelector('.bot-profile footer [role="status"]')?.textContent?.includes('已保存')`),
	)
	step("phase 3 send prompt for full-mode delete and host takeover",
		chromedp.Click(`.inspector-tabs button[data-tab="screen"]`),
		chromedp.SendKeys(`#chat-message`, "自由模式清理文件并请我接管桌面"),
		pollJS(`document.querySelector('form.chat-compose .send-button')?.disabled === false`),
		chromedp.Click(`form.chat-compose .send-button`),
		pollJS(`document.querySelector('.takeover-card button')?.textContent?.includes('接管桌面')`, chromedp.WithPollingTimeout(20*time.Second)),
		pollJS(`document.querySelector('.bot-screen h2')?.textContent?.includes('电脑桌面')`),
	)
	if _, err := os.Stat(outsideDelFull); !os.IsNotExist(err) {
		t.Fatalf("expected outsideDelFull deleted without confirmation in full mode, err=%v", err)
	}
	if os.Getenv("BOTORA_DESKTOP_VIDEO_E2E") == "1" {
		step("observe the desktop control socket and peer",
			chromedp.Evaluate[chromedp.Void](`(() => {
				const NativeSocket = window.WebSocket;
				window.WebSocket = class extends NativeSocket {
					constructor(...args) {
						super(...args);
						if (new URL(this.url).pathname.endsWith('/workspace/control')) window.desktopTestSocket = this;
					}
				};
				const NativePeer = window.RTCPeerConnection;
				window.RTCPeerConnection = class extends NativePeer {
					constructor(...args) {
						super(...args);
						window.desktopTestPeer = this;
					}
				};
			})()`),
		)
	}
	step("phase 3 open remote host desktop viewer",
		chromedp.Click(`.takeover-card button`),
		pollJS(`document.querySelector('.view-head')?.textContent?.includes('宿主机桌面')`, chromedp.WithPollingTimeout(10*time.Second)),
	)
	if os.Getenv("BOTORA_DESKTOP_VIDEO_E2E") == "1" {
		const desktopVideo = ".screen video"
		stable60 := os.Getenv("BOTORA_DESKTOP_EXPECT_60") == "1"
		windows := 3
		if stable60 {
			windows = 15
		}
		type desktopPlaybackStats struct {
			Width   int     `json:"width"`
			Height  int     `json:"height"`
			FPS     float64 `json:"fps"`
			MinFPS  float64 `json:"minFPS"`
			Drops   int     `json:"drops"`
			Decoded int     `json:"decoded"`
			GapP95  float64 `json:"gapP95"`
			Kbps    float64 `json:"kbps"`
		}
		verifyViewport := func() chromedp.Action[chromedp.Void] {
			return pollJS(`(() => {
				const v = document.querySelector('.screen video');
				const r = v?.getBoundingClientRect();
				return v?.readyState >= 2 && r.width > 0 && r.height > 0 && r.left >= -1 &&
					r.right <= innerWidth + 1 && document.documentElement.scrollWidth <= innerWidth + 1;
			})()`, chromedp.WithPollingTimeout(12*time.Second))
		}
		snapshot := func(name string) {
			t.Helper()
			dir := os.Getenv("BOTORA_DESKTOP_E2E_ARTIFACT_DIR")
			if dir == "" {
				return
			}
			screen, err := chromedp.Run(panel, chromedp.CaptureScreenshot())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name+".png"), screen, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		step("decode H.264 desktop video", chromedp.WaitVisible(desktopVideo), verifyViewport())
		observed, err := chromedp.Run(panel, chromedp.Evaluate[desktopPlaybackStats](fmt.Sprintf(`(async () => {
				const v = document.querySelector('.screen video');
				const inbound = async () => {
					let bytes = 0, decoded = 0;
					for (const stat of (await window.desktopTestPeer.getStats()).values()) {
						if (stat.type === 'inbound-rtp' && stat.kind === 'video') {
							bytes += stat.bytesReceived ?? 0;
							decoded += stat.framesDecoded ?? 0;
						}
					}
					return {bytes, decoded};
				};
				const count = q => q.totalVideoFrames - q.droppedVideoFrames;
				const firstInbound = await inbound(), first = v.getVideoPlaybackQuality(), start = performance.now();
				let stamp, frameCallback, previous = first, last = first, end = start, minFPS = Infinity;
				const gaps = [];
				function frame(now, meta) {
					if (stamp !== undefined) gaps.push(meta.presentationTime - stamp);
					stamp = meta.presentationTime;
					frameCallback = v.requestVideoFrameCallback(frame);
				}
				frameCallback = v.requestVideoFrameCallback(frame);
				for (let i = 0; i < %d; i++) {
					await new Promise(resolve => setTimeout(resolve, 1000));
					last = v.getVideoPlaybackQuality();
					const now = performance.now();
					minFPS = Math.min(minFPS, 1000 * (count(last) - count(previous)) / (now - end));
					previous = last;
					end = now;
				}
				v.cancelVideoFrameCallback(frameCallback);
				gaps.sort((a,b) => a-b);
				const lastInbound = await inbound(), elapsed = end - start;
				return {width: v.videoWidth, height: v.videoHeight,
					fps: 1000 * (count(last) - count(first)) / elapsed, minFPS,
					drops: last.droppedVideoFrames - first.droppedVideoFrames,
					decoded: lastInbound.decoded - firstInbound.decoded,
					gapP95: gaps[Math.ceil(gaps.length * 0.95) - 1] ?? 0,
					kbps: 8 * (lastInbound.bytes - firstInbound.bytes) / elapsed};
			})()`, windows), chromedp.EvalAwaitPromise))
		if err != nil {
			t.Fatal(err)
		}
		snapshot("desktop-video")
		if observed.FPS < 10 {
			t.Fatalf("desktop video playback stalled: %+v", observed)
		}
		if stable60 && (observed.Width != 1920 || observed.Height != 1080 || observed.FPS < 58.5 ||
			observed.MinFPS < 54 || observed.GapP95 <= 0 || observed.GapP95 > 30) {
			t.Fatalf("desktop video failed sustained 1080p60 playback: %+v", observed)
		}
		t.Logf("desktop video Chromium playback: %+v", observed)
		if desktopBrowserFeedbackProbe != nil && os.Getenv("BOTORA_DESKTOP_LATENCY_E2E") == "1" {
			desktopBrowserFeedbackProbe(t, panel)
		}
		step("reconnect WebRTC while the task remains paused",
			chromedp.Evaluate[chromedp.Void](`(() => {
				window.previousDesktopTestSocket = window.desktopTestSocket;
				window.previousDesktopTestStream = document.querySelector('.screen video').srcObject;
				window.desktopTestSocket.close(4000, 'test reconnect');
			})()`),
			pollJS(`(() => {
				const video = document.querySelector('.screen video');
				return window.desktopTestSocket !== window.previousDesktopTestSocket &&
					video?.readyState >= 2 && video.srcObject !== window.previousDesktopTestStream;
			})()`, chromedp.WithPollingTimeout(12*time.Second)),
			verifyViewport(),
		)
		step("verify the same takeover on a mobile viewport",
			chromedp.EmulateViewport(390, 844, chromedp.EmulateMobile, chromedp.EmulateTouch),
			verifyViewport(),
		)
		snapshot("mobile-video")
	} else if os.Getenv("BOTORA_DESKTOP_JPEG_E2E") == "1" {
		step("show the JPEG compatibility view",
			chromedp.WaitVisible(`.screen canvas`),
			pollJS(`document.querySelector('.host-security-badge')?.textContent.includes('兼容画面')`,
				chromedp.WithPollingTimeout(12*time.Second)),
		)
	}
	step("phase 3 release desktop back to bot",
		chromedp.WaitVisible(`.handback .accent`),
		chromedp.Click(`.handback .accent`),
		pollJS(`document.body.textContent.includes('已接管并交还桌面，任务收尾完成')`, chromedp.WithPollingTimeout(20*time.Second)),
	)
	t.Log("E2E passed: standard/off/full permission toggles, confirmation category approval, host_status/screen info/windows/process/background/file_manage, and host-desktop takeover/release verified in Chromium")
}
