package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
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
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestHostControlCodingWorkflowE2E(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 and build Vue to test coding workflow in Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}

	projDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(projDir, "mathutil"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(projDir, "cmd", "server"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeProj := func(rel, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(projDir, rel), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeProj("go.mod", "module example.com/miniapi\n\ngo 1.21\n")
	if err := os.MkdirAll(filepath.Join(projDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeProj(".git/config", "[core]\n\trepositoryformatversion = 0\n")
	writeProj("mathutil/calc.go", "package mathutil\n\nfunc Add(a, b int) int {\n\treturn a - b\n}\n")
	writeProj("mathutil/calc_test.go", "package mathutil\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif got := Add(2, 3); got != 5 {\n\t\tt.Fatalf(\"Add(2,3) = %d, want 5\", got)\n\t}\n\tif got := Add(-1, 4); got != 3 {\n\t\tt.Fatalf(\"Add(-1,4) = %d, want 3\", got)\n\t}\n}\n")
	writeProj("cmd/server/main.go", `package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"

	"example.com/miniapi/mathutil"
)

func main() {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/sum", func(w http.ResponseWriter, r *http.Request) {
		a, _ := strconv.Atoi(r.URL.Query().Get("a"))
		b, _ := strconv.Atoi(r.URL.Query().Get("b"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, "{\"sum\":%d}\n", mathutil.Add(a, b))
	})
	fmt.Printf("LISTENING=http://%s\n", ln.Addr().String())
	_ = os.Stdout.Sync()
	_ = http.Serve(ln, mux)
}
`)

	calcPath := filepath.Join(projDir, "mathutil", "calc.go")
	gitConfigPath := filepath.Join(projDir, ".git", "config")
	listenRe := regexp.MustCompile(`LISTENING=(http://127\.0\.0\.1:\d+)`)
	var bgJobID atomic.Value
	bgJobID.Store("")
	var listenURL atomic.Value
	listenURL.Store("")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed struct {
			Input []json.RawMessage `json:"input"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Errorf("decode request failed: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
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

		waiting := func(id string) bool {
			return strings.Contains(results[id], `"waiting_for_user_confirmation":true`) ||
				strings.Contains(results[id], "任务正在等待用户")
		}
		sendCommand := func(id, name string, args map[string]any) {
			if waiting(id) {
				preview := []rune(args["command"].(string))
				if len(preview) > 80 {
					preview = append(preview[:79], '…')
				}
				command, _ := json.Marshal(string(preview))
				if !strings.Contains(string(raw), "宿主机命令 "+string(command[1:len(command)-1])+"）") {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"status": "completed",
						"output": []any{map[string]any{"type": "message", "role": "assistant",
							"content": []any{map[string]string{"type": "output_text", "text": "等待确认这条命令。"}}}},
					})
					return
				}
				id += "-approved"
			}
			sendCall(id, name, args)
		}

		if strings.Contains(string(raw), "用户已批准执行这一次高危宿主机操作（修改文件") {
			if _, ok := results["git_edit_apply"]; !ok {
				sendCall("git_edit_apply", "host_edit", map[string]any{
					"path":     gitConfigPath,
					"old_text": "repositoryformatversion = 0",
					"new_text": "repositoryformatversion = 0\n\tfilemode = false",
				})
				return
			}
			if !strings.Contains(results["git_edit_apply"], `"replacements":1`) {
				t.Fatalf("git config host_edit failed after approval: %s", results["git_edit_apply"])
			}
			if _, ok := results["write_rpt"]; !ok {
				sendCall("write_rpt", "host_write", map[string]any{
					"path":    "coding-report.md",
					"content": "# 修复验证报告\n\n- 已修改 `mathutil/calc.go`：`return a - b` -> `return a + b`\n- `go test -v ./...`：`--- PASS: TestAdd`\n- 后台服务实测 `GET /sum?a=7&b=8` 返回：`{\"sum\":15}`\n- `.git/config` 已在确认授权后安全更新\n",
				})
				return
			}
			if _, ok := results["attach_rpt"]; !ok {
				sendCall("attach_rpt", "host_attach_file", map[string]any{"path": "coding-report.md"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{
					map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "已排查并修复 Add bug，单元测试通过且已启动服务实测 /sum?a=7&b=8 返回 15，修复报告已附上。"}}},
				},
			})
			return
		}

		// Explore, test and start the fixture server, then request the protected file edit.
		if _, ok := results["ls"]; !ok {
			sendCall("ls", "host_list", map[string]any{"path": projDir})
			return
		}
		if !strings.Contains(results["ls"], "mathutil") {
			t.Fatalf("host_list missing mathutil: %s", results["ls"])
		}
		if _, ok := results["glob"]; !ok {
			sendCall("glob", "host_glob", map[string]any{"path": projDir, "pattern": "**/*.go"})
			return
		}
		if !strings.Contains(results["glob"], "calc.go") {
			t.Fatalf("host_glob missing calc.go: %s", results["glob"])
		}
		if _, ok := results["grep"]; !ok {
			sendCall("grep", "host_grep", map[string]any{"path": projDir, "query": "func Add"})
			return
		}
		if !strings.Contains(results["grep"], "calc.go") {
			t.Fatalf("host_grep did not find func Add: %s", results["grep"])
		}
		if _, ok := results["read"]; !ok {
			sendCall("read", "host_read", map[string]any{"path": calcPath, "offset": 1, "limit": 20})
			return
		}
		if !strings.Contains(results["read"], "return a - b") {
			t.Fatalf("host_read missing buggy line: %s", results["read"])
		}
		if _, ok := results["test_fail"]; !ok || waiting("test_fail") {
			sendCommand("test_fail", "host_exec", map[string]any{"command": "go test ./...", "cwd": projDir, "timeout_seconds": 60})
			return
		}
		if !strings.Contains(results["test_fail"], `"exit_code":1`) {
			t.Fatalf("expected initial go test failure, got: %s", results["test_fail"])
		}
		if _, ok := results["edit_calc"]; !ok {
			sendCall("edit_calc", "host_edit", map[string]any{
				"path":     calcPath,
				"old_text": "return a - b",
				"new_text": "return a + b",
			})
			return
		}
		if !strings.Contains(results["edit_calc"], `"replacements":1`) {
			t.Fatalf("expected direct host_edit on normal .go file, got: %s", results["edit_calc"])
		}
		if _, ok := results["test_pass"]; !ok || waiting("test_pass") {
			sendCommand("test_pass", "host_exec", map[string]any{
				"command":         "go test -v ./...",
				"cwd":             projDir,
				"timeout_seconds": 60,
			})
			return
		}
		if !strings.Contains(results["test_pass"], `"exit_code":0`) || !strings.Contains(results["test_pass"], "PASS: TestAdd") {
			t.Fatalf("expected passing go test after fix, got: %s", results["test_pass"])
		}
		binName := "miniapi.exe"
		if runtime.GOOS != "windows" {
			binName = "./miniapi"
		}
		if _, ok := results["build_srv"]; !ok || waiting("build_srv") {
			sendCommand("build_srv", "host_exec", map[string]any{
				"command":         "go build -buildvcs=false -o " + binName + " ./cmd/server",
				"cwd":             projDir,
				"timeout_seconds": 60,
			})
			return
		}
		if !strings.Contains(results["build_srv"], `"exit_code":0`) {
			t.Fatalf("go build failed: %s", results["build_srv"])
		}
		if _, ok := results["bg_srv_start"]; !ok || waiting("bg_srv_start") {
			startCmd := binName
			if runtime.GOOS == "windows" {
				startCmd = ".\\miniapi.exe"
			}
			sendCommand("bg_srv_start", "host_background", map[string]any{
				"action":  "start",
				"command": startCmd,
				"cwd":     projDir,
			})
			return
		}
		if _, ok := results["bg_srv_out"]; !ok {
			var startRes struct {
				JobID string `json:"job_id"`
			}
			if err := json.Unmarshal([]byte(results["bg_srv_start"]), &startRes); err != nil || startRes.JobID == "" {
				t.Fatalf("background server start failed: %s", results["bg_srv_start"])
			}
			bgJobID.Store(startRes.JobID)
			sendCall("bg_srv_out", "host_background", map[string]any{
				"action":       "output",
				"job_id":       startRes.JobID,
				"wait_seconds": 3,
			})
			return
		}
		if listenURL.Load().(string) == "" {
			var outRes struct {
				Stdout string `json:"stdout"`
			}
			_ = json.Unmarshal([]byte(results["bg_srv_out"]), &outRes)
			if m := listenRe.FindStringSubmatch(outRes.Stdout); len(m) == 2 {
				listenURL.Store(m[1])
			} else if _, ok := results["bg_srv_out2"]; !ok {
				sendCall("bg_srv_out2", "host_background", map[string]any{
					"action":       "output",
					"job_id":       bgJobID.Load().(string),
					"wait_seconds": 3,
				})
				return
			} else {
				var outRes2 struct {
					Stdout string `json:"stdout"`
				}
				_ = json.Unmarshal([]byte(results["bg_srv_out2"]), &outRes2)
				if m := listenRe.FindStringSubmatch(outRes2.Stdout); len(m) == 2 {
					listenURL.Store(m[1])
				} else {
					t.Fatalf("server listening URL not found in stdout: %q / %q", outRes.Stdout, outRes2.Stdout)
				}
			}
		}
		if _, ok := results["http_probe"]; !ok || waiting("http_probe") {
			targetURL := listenURL.Load().(string) + "/sum?a=7&b=8"
			probeCmd := fmt.Sprintf("curl -fsS '%s'", targetURL)
			if runtime.GOOS == "windows" {
				probeCmd = fmt.Sprintf("(Invoke-WebRequest -UseBasicParsing -Uri '%s').Content", targetURL)
			}
			sendCommand("http_probe", "host_exec", map[string]any{
				"command":         probeCmd,
				"cwd":             projDir,
				"timeout_seconds": 15,
			})
			return
		}
		if !strings.Contains(results["http_probe"], `\"sum\":15`) && !strings.Contains(results["http_probe"], `"sum":15`) {
			t.Fatalf("unexpected live /sum HTTP probe output: %s", results["http_probe"])
		}
		if _, ok := results["bg_srv_stop"]; !ok {
			sendCall("bg_srv_stop", "host_background", map[string]any{
				"action": "stop",
				"job_id": bgJobID.Load().(string),
			})
			return
		}
		if _, ok := results["git_edit_wait"]; !ok {
			sendCall("git_edit_wait", "host_edit", map[string]any{
				"path":     gitConfigPath,
				"old_text": "repositoryformatversion = 0",
				"new_text": "repositoryformatversion = 0\n\tfilemode = false",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "completed",
			"output": []any{
				map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "请确认修改受保护配置。"}}},
			},
		})
	}))
	defer upstream.Close()

	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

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
	initial := responseProviderSettings(upstream.URL+"/v1/responses", "coding-e2e-model", "synthetic-key")
	settings, opt, err := httpapi.NewApplicationSettings(db, dir, origin, initial, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(ctx, db, backend, opt)
	defer svc.Close()
	handler := httpapi.NewApplication(db, svc, origin, "", settings)
	inputResponses := make(chan int, 8)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/input") {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, r)
			for key, values := range response.Header() {
				w.Header()[key] = values
			}
			w.WriteHeader(response.Code)
			_, _ = w.Write(response.Body.Bytes())
			inputResponses <- response.Code
			return
		}
		handler.ServeHTTP(w, r)
	})}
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
		t.Logf("Coding E2E step start: %s", label)
		if err := chromedp.Do(panel, actions...); err != nil {
			if thread, readErr := db.Conversation("b1", 0); readErr == nil && len(thread.Turns) > 0 {
				turn := thread.Turns[len(thread.Turns)-1]
				t.Logf("fixture ended during %s: state=%s message=%s prompt=%+v", label, turn.State, turn.Message, turn.PendingInput)
				for _, event := range turn.Steps {
					if event.Type == "tool_step" || event.Type == "tool_error" || event.Type == "waiting_user" {
						t.Logf("fixture %s: %s", event.Type, event.Message)
					}
				}
			}
			cards, _ := chromedp.Run(panel, chromedp.Evaluate[[]string](`Array.from(document.querySelectorAll('.user-input-card'), el => el.innerText + "|" + Array.from(el.querySelectorAll("button"), b => b.textContent + ":" + b.disabled + ":" + b.className).join(","))`))
			t.Logf("visible fixture cards: %v", cards)
			t.Fatalf("%s: %v", label, err)
		}
		t.Logf("Coding E2E step done: %s", label)
	}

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

	step("send coding request",
		chromedp.SendKeys(`#chat-message`, "排查并修复项目中的 Add bug，跑通单测并启动服务验证后附带报告"),
		pollJS(`document.querySelector('form.chat-compose .send-button')?.disabled === false`),
		chromedp.Click(`form.chat-compose .send-button`),
	)
	backgroundPreview := "待执行命令：\n./miniapi"
	if runtime.GOOS == "windows" {
		backgroundPreview = "待执行命令：\n.\\miniapi.exe"
	}
	for _, preview := range []string{
		"go test ./...", "go test -v ./...", "go build -buildvcs=false",
		backgroundPreview, "/sum?a=7&b=8", "repositoryformatversion",
	} {
		expected, _ := json.Marshal(preview)
		activeCard := `Array.from(document.querySelectorAll('.user-input-card')).find(el => el.querySelector('.user-input-title-wrap p')?.textContent.includes(` + string(expected) + `))`
		step("submit approval for "+preview,
			pollJS(`(() => {
				const card = `+activeCard+`;
				const approve = card?.querySelector('.user-input-option');
				if (!approve || approve.disabled) return false;
				if (!approve.classList.contains('selected')) approve.click();
				return true;
			})()`, chromedp.WithPollingTimeout(40*time.Second)),
			pollJS(`(() => {
				const submit = `+activeCard+`?.querySelector('.user-input-actions button.accent');
				if (!submit || submit.disabled) return false;
				submit.click();
				return true;
			})()`),
		)
		select {
		case code := <-inputResponses:
			if code != http.StatusOK {
				t.Fatalf("approval for %s returned HTTP %d", preview, code)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("approval for %s did not reach the server", preview)
		}
	}
	step("verify test+server+report download",
		pollJS(`document.body.textContent.includes('已排查并修复 Add bug') && document.querySelectorAll('.chat-artifact a[download]').length === 1`, chromedp.WithPollingTimeout(60*time.Second)),
		chromedp.Click(`.chat-artifact a[download]`),
	)

	// Verify real source file on disk was patched cleanly.
	patchedBytes, err := os.ReadFile(calcPath)
	if err != nil || !strings.Contains(string(patchedBytes), "return a + b") {
		t.Fatalf("expected calc.go patched on disk, got %q err=%v", string(patchedBytes), err)
	}

	gitConfigBytes, err := os.ReadFile(gitConfigPath)
	if err != nil || !strings.Contains(string(gitConfigBytes), "filemode = false") {
		t.Fatalf("expected .git/config updated after approval on disk, got %q err=%v", string(gitConfigBytes), err)
	}

	// Verify downloaded coding-report.md in Chromium downloads folder.
	reportPath := filepath.Join(downloads, "coding-report.md")
	var reportData []byte
	for {
		data, readErr := os.ReadFile(reportPath)
		if readErr == nil && len(data) > 0 {
			reportData = data
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("coding-report.md missing at %s: %v", reportPath, readErr)
		case <-time.After(50 * time.Millisecond):
		}
	}
	if !strings.Contains(string(reportData), "PASS: TestAdd") || !strings.Contains(string(reportData), `{"sum":15}`) {
		t.Fatalf("unexpected coding report content: %s", string(reportData))
	}
	t.Logf("Coding workflow E2E passed: host_list/glob/grep/read -> go test fail -> approved host_edit -> go test pass -> go build -> background HTTP server live /sum=15 -> coding-report.md downloaded (%d bytes)", len(reportData))
}
