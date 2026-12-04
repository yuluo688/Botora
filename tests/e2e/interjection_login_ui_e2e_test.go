package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

// Real chat UI, queue, and Chromium with a local login form and scripted model.
// No personal credentials, external websites, or paid model calls are used.
func TestWaitingLoginContinuesFromChatWithoutTakeover(t *testing.T) {
	testWaitingLoginThroughChat(t, "")
}

func TestLoginChallengeExplainsTakeoverAfterCredentials(t *testing.T) {
	testWaitingLoginThroughChat(t, "failed")
}

func TestLoginChallengeTriesAutomaticallyBeforeHandoff(t *testing.T) {
	testWaitingLoginThroughChat(t, "passed")
}

func TestLoginChallengeFallsBackWhenVisionUnavailable(t *testing.T) {
	testWaitingLoginThroughChat(t, "unavailable")
}

func TestTextVerificationUsesNormalPageInput(t *testing.T) {
	testWaitingLoginThroughChat(t, "text")
}

func TestSuppliedSMSCodeDoesNotRequireHandoff(t *testing.T) {
	testWaitingLoginThroughChat(t, "provided-code")
}

func TestMissingSMSCodeContinuesAfterInformationWithoutHandoff(t *testing.T) {
	testWaitingLoginThroughChat(t, "missing-code")
}

func TestBotProgressNoticeUsesModelWording(t *testing.T) {
	testWaitingLoginThroughChat(t, "progress")
}

func testWaitingLoginThroughChat(t *testing.T, challenge string) {
	t.Helper()
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium and built UI")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	const username, password = "fixture-user", "fixture-pass-426"
	marker := store.ID()[:10]
	loginNotice := "我已经打开登录页，还缺少可用的登录信息，补充后我会继续。标记：" + marker
	failedNotice := "我按页面方式试了两轮，验证仍未通过。你可以接手这一步，完成后我继续。标记：" + marker
	visionNotice := "我试着分析当前画面，但这次视觉接口不可用，暂时无法可靠判断怎么操作。标记：" + marker
	codeNotice := "我检查了页面，还需要你收到的短信验证码。补充后由我填写和提交，不需要接管。标记：" + marker
	progressNotice := "我正在核对这个任务的实际情况，稍后给你结果。标记：" + marker
	finalNotice := "我已经完成这次检查。标记：" + marker
	releaseProgress := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseProgress) }) }
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := "<main>signed in marker 426</main>"
		if challenge != "" {
			result = `<main>Additional verification required</main><button id="verify">Verify</button><p id="attempts">verification inputs: 0</p>`
			if challenge == "text" || challenge == "provided-code" || challenge == "missing-code" {
				result = `<main>Additional verification required</main><label>Code<input id="verification-code"></label><button id="verify">Verify</button><p id="attempts">verification inputs: 0</p>`
				if challenge == "text" {
					result = strings.Replace(result, "Additional verification required", "Additional verification required: calculate 17 + 25", 1)
				}
			}
		}
		encoded, _ := json.Marshal(result)
		verifyAction := `let n=0; verify.onclick=()=>{document.querySelector('#attempts').textContent='verification inputs: '+(++n)}`
		if challenge == "passed" {
			verifyAction = `verify.onclick=()=>{document.body.innerHTML='<main>signed in marker 426</main>'}`
		}
		if challenge == "text" || challenge == "provided-code" || challenge == "missing-code" {
			code := "654321"
			if challenge == "text" {
				code = "42"
			}
			verifyAction = fmt.Sprintf(`verify.onclick=()=>{if(document.querySelector('#verification-code').value===%q){document.body.innerHTML='<main>signed in marker 426</main>'}}`, code)
		}
		fmt.Fprintf(w, `<!doctype html><title>Login fixture</title><form id="login-form"><label>Username<input id="login-user" autocomplete="username"></label><label>Password<input id="login-password" type="password" autocomplete="current-password"></label><button>Sign in</button></form><script>document.querySelector('#login-form').onsubmit=event=>{event.preventDefault();if(document.querySelector('#login-user').value==='fixture-user'&&document.querySelector('#login-password').value==='fixture-pass-426'){document.body.innerHTML=%s;const verify=document.querySelector('#verify');if(verify){%s}}}</script>`, encoded, verifyAction)
	}))
	defer site.Close()
	var inspected, submitted atomic.Bool
	var verificationPassed atomic.Bool
	var verificationInputs, visionCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var payload struct {
			Tools []struct{ Name string }
			Input []struct {
				Type    string          `json:"type"`
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
				CallID  string          `json:"call_id"`
				Output  string          `json:"output"`
			}
		}
		if json.Unmarshal(raw, &payload) != nil {
			w.WriteHeader(400)
			return
		}
		answer := func(text string) {
			writeAssistantOutput(w, map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": text}}})
		}
		call := func(id, name string, args map[string]string) {
			encoded, _ := json.Marshal(args)
			writeAssistantOutput(w, map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": string(encoded)})
		}
		clickObserved := func(id, label, output string) {
			var observed struct {
				ID   string                `json:"observation_id"`
				Page browser.WorkspaceView `json:"untrusted_page"`
			}
			if json.Unmarshal([]byte(output), &observed) == nil {
				for _, control := range observed.Page.Elements {
					if control.Label == label {
						call(id, "click_browser_workspace", map[string]string{"observation_id": observed.ID, "x": fmt.Sprint(control.X), "y": fmt.Sprint(control.Y)})
						return
					}
				}
			}
			t.Error("observed normal page control missing", label)
			w.WriteHeader(400)
		}
		if bytes.Contains(raw, []byte(`"type":"input_image"`)) {
			visionCalls.Add(1)
			if challenge == "unavailable" {
				w.WriteHeader(400)
				return
			}
			status := "ready"
			if challenge == "provided-code" || challenge == "missing-code" {
				status = "input_required"
			}
			if verificationPassed.Load() {
				status = "passed"
			}
			guidance := "通过正常页面控件点击 Verify，再核对结果。"
			if challenge == "text" {
				guidance = "算式的结果是 42，在 Code 输入框填写后点击 Verify。"
			}
			encoded, _ := json.Marshal(map[string]string{"status": status, "input_kind": "sms", "guidance": guidance})
			answer(string(encoded))
			return
		}
		if len(payload.Tools) == 0 {
			t.Error("unexpected tool-less interjection call during active chat steer")
			w.WriteHeader(400)
			return
		}
		var step, output string
		for _, item := range payload.Input {
			// Earlier complete tool exchanges are carried ahead of this
			// generation's interjection. Resume by inspecting the live page.
			var text string
			if item.Role == "user" && json.Unmarshal(item.Content, &text) == nil && strings.Contains(text, "<runtime>") && strings.Contains(text, "执行期间用户补充了以下消息") {
				step, output = "", ""
			}
			if item.Type == "function_call_output" {
				step, output = item.CallID, item.Output
			}
		}
		if challenge == "progress" {
			if step == "" {
				call("notice-progress", "report_task_progress", map[string]string{"message": progressNotice})
				return
			}
			select {
			case <-releaseProgress:
				answer(finalNotice)
			case <-r.Context().Done():
			}
			return
		}
		resumed := bytes.Contains(raw, []byte("执行期间用户补充了以下消息"))
		if !resumed {
			switch step {
			case "":
				call("open-login", "open_browser_workspace", map[string]string{"target": site.URL})
			case "open-login":
				call("help-login", "request_browser_login", map[string]string{"reason": "credentials", "message": loginNotice})
			default:
				answer("等待登录信息。")
			}
			return
		}
		if strings.Contains(output, `"error"`) {
			t.Errorf("login tool %s failed: %.400s", step, output)
			w.WriteHeader(400)
			return
		}
		switch step {
		case "":
			if !bytes.Contains(raw, []byte(password)) || !bytes.Contains(raw, []byte("当前浏览器控制权属于 Bot")) {
				t.Error("resumed task lost user information or invented human ownership")
			}
			if challenge == "missing-code" && bytes.Contains(raw, []byte("当前短信验证码")) {
				if !bytes.Contains(raw, []byte("654321")) {
					t.Error("newly supplied code was lost on resume")
				}
				call("resume-code-inspect", "inspect_browser_workspace", map[string]string{})
			} else {
				call("resume-inspect", "inspect_browser_workspace", map[string]string{})
			}
		case "resume-code-inspect":
			clickObserved("code-focus", "Code", output)
		case "resume-inspect":
			if !strings.Contains(output, "Login fixture") || strings.Contains(output, `"error"`) {
				t.Error("resumed task did not observe the original login page")
				w.WriteHeader(400)
				return
			}
			inspected.Store(true)
			call("focus-user", "evaluate_browser_workspace", map[string]string{"expression": "document.querySelector('#login-user').focus()"})
		case "focus-user":
			call("type-user", "type_browser_workspace", map[string]string{"text": username})
		case "type-user":
			call("focus-password", "evaluate_browser_workspace", map[string]string{"expression": "document.querySelector('#login-password').focus()"})
		case "focus-password":
			call("type-password", "type_browser_workspace", map[string]string{"text": password})
		case "type-password":
			var observed struct {
				ID   string                `json:"observation_id"`
				Page browser.WorkspaceView `json:"untrusted_page"`
			}
			if json.Unmarshal([]byte(output), &observed) == nil {
				for _, control := range observed.Page.Elements {
					if control.Label == "Sign in" {
						call("submit-login", "click_browser_workspace", map[string]string{"observation_id": observed.ID, "x": fmt.Sprint(control.X), "y": fmt.Sprint(control.Y)})
						return
					}
				}
			}
			t.Error("normal login submit button missing")
			w.WriteHeader(400)
		case "submit-login":
			if challenge != "" {
				if !strings.Contains(output, "Additional verification required") {
					t.Error("additional verification was not observed after submitting credentials")
					w.WriteHeader(400)
					return
				}
				submitted.Store(true)
				reason := "captcha"
				if challenge == "text" {
					reason = "verification"
				} else if challenge == "provided-code" || challenge == "missing-code" {
					reason = "sms"
				}
				call("help-captcha", "request_browser_takeover", map[string]string{"reason": reason, "message": "我先检查这个验证步骤，再决定怎样继续。"})
				return
			}
			if !strings.Contains(output, "signed in marker 426") {
				t.Errorf("normal login did not reach the verified page: %.400s", output)
				w.WriteHeader(400)
				return
			}
			submitted.Store(true)
			answer("已正常登录并核对到 signed in marker 426。")
		case "help-captcha", "verification-check-1", "verification-check-2":
			var result struct {
				Status  string                `json:"status"`
				Attempt int                   `json:"attempt"`
				ID      string                `json:"observation_id"`
				Page    browser.WorkspaceView `json:"untrusted_page"`
				Waiting bool                  `json:"waiting_for_human"`
			}
			if json.Unmarshal([]byte(output), &result) != nil {
				t.Error("invalid verification result")
				w.WriteHeader(400)
				return
			}
			if result.Waiting && challenge == "unavailable" {
				answer("已尝试查看图形验证，但当前视觉模型不可用，请接管处理。")
				return
			}
			switch result.Status {
			case "input_required":
				if challenge == "provided-code" {
					if !bytes.Contains(raw, []byte("654321")) {
						t.Error("provided code not present in task context")
					}
					clickObserved("code-focus", "Code", output)
				} else {
					call("help-missing-code", "request_browser_takeover", map[string]string{"reason": "sms", "message": codeNotice})
				}
			case "attempt_ready":
				if challenge == "text" {
					clickObserved("code-focus", "Code", output)
					return
				}
				for _, control := range result.Page.Elements {
					if control.Label == "Verify" {
						call(fmt.Sprintf("verification-input-%d", result.Attempt), "click_browser_workspace", map[string]string{"observation_id": result.ID, "x": fmt.Sprint(control.X), "y": fmt.Sprint(control.Y)})
						return
					}
				}
				t.Error("normal verification control missing")
				w.WriteHeader(400)
			case "passed":
				answer("已正常登录并核对到 signed in marker 426。")
			case "failed":
				call("help-captcha-final", "request_browser_takeover", map[string]string{"reason": "captcha", "message": failedNotice})
			case "unavailable":
				call("help-captcha-final", "request_browser_takeover", map[string]string{"reason": "captcha", "message": visionNotice})
			default:
				t.Error("unexpected verification state", result.Status)
				w.WriteHeader(400)
			}
		case "verification-input-1", "verification-input-2":
			inputs := verificationInputs.Add(1)
			if challenge == "failed" && !strings.Contains(output, fmt.Sprintf("verification inputs: %d", inputs)) {
				t.Error("normal verification input did not reach the page")
				w.WriteHeader(400)
				return
			}
			if strings.Contains(output, "signed in marker 426") {
				verificationPassed.Store(true)
			}
			call(strings.Replace(step, "input", "check", 1), "try_browser_verification", map[string]string{})
		case "help-captcha-final":
			answer("图形验证已尝试两轮仍未通过，请接管完成验证。")
		case "code-focus":
			code := "654321"
			if challenge == "text" {
				code = "42"
			}
			call("code-type", "type_browser_workspace", map[string]string{"text": code})
		case "code-type":
			clickObserved("code-submit", "Verify", output)
		case "code-submit":
			if !strings.Contains(output, "signed in marker 426") {
				t.Error("normal code entry did not pass verification")
				w.WriteHeader(400)
				return
			}
			verificationInputs.Add(1)
			verificationPassed.Store(true)
			call("verification-check-1", "try_browser_verification", map[string]string{})
		case "help-missing-code":
			answer("缺少短信中的验证码，提供后由 Bot 继续，无需接管浏览器。")
		default:
			t.Error("unexpected login tool step", step)
			w.WriteHeader(400)
		}
	}))
	defer func() { release(); upstream.Close() }()
	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Protocol: "responses", Model: "login-fixture", APIKey: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	manager := browser.New(ctx, exe, "unused", time.Minute)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, exe, "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	svc := tasks.New(ctx, db, manager, tasks.Options{ProductionModel: m, WorkspaceProfiles: profiles, Grace: time.Minute})
	defer svc.Close()
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	server.Config.Handler = httpapi.NewApplication(db, svc, origin, "", nil)
	server.Start()
	defer server.Close()
	body := strings.NewReader(`{"password":"Fixture-Panel1!","confirm_password":"Fixture-Panel1!"}`)
	req, _ := http.NewRequestWithContext(ctx, "POST", origin+"/api/setup", body)
	req.Header.Set("Origin", origin)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatal("setup", res.StatusCode)
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:len(chromedp.DefaultExecAllocatorOptions):len(chromedp.DefaultExecAllocatorOptions)], chromedp.ExecPath(exe), chromedp.Flag("no-proxy-server", true))
	alloc, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	panel, closePanel := chromedp.NewContext(alloc)
	defer closePanel()
	goal := "打开 " + site.URL + "，登录后读取内容。"
	if challenge == "progress" {
		goal = "请核对这项任务并告诉我进展。"
	}
	if err := chromedp.Do(panel, setDeviceMetrics(1280, 800, false), chromedp.Navigate(origin), chromedp.WaitVisible(`#password`), chromedp.SendKeys(`#password`, "Fixture-Panel1!"), chromedp.Click(`.login form button[type="submit"]`), chromedp.WaitEnabled(`#chat-message`), chromedp.SendKeys(`#chat-message`, goal), chromedp.WaitEnabled(`.send-button`), chromedp.Click(`.send-button`)); err != nil {
		t.Fatal("waiting login UI", err)
	}
	if challenge == "progress" {
		if err := chromedp.Do(panel, pollJS(fmt.Sprintf(`document.querySelector('.bot-notice .chat-bubble.reply')?.textContent.trim() === %q`, progressNotice))); err != nil {
			t.Fatal("model progress wording was not shown verbatim", err)
		}
		release()
		if err := chromedp.Do(panel, pollJS(fmt.Sprintf(`Array.from(document.querySelectorAll('.chat-bubble.reply')).some(e=>e.textContent.trim() === %q) && !document.querySelector('.bot-notice')`, finalNotice))); err != nil {
			t.Fatal("model result did not replace progress", err)
		}
		t.Log("the model's own progress text was displayed verbatim while running and its own final reply replaced the progress view")
		return
	}
	if err := chromedp.Do(panel, pollJS(fmt.Sprintf(`document.querySelector('.takeover-card .chat-bubble.reply')?.textContent.trim() === %q`, loginNotice), chromedp.WithPollingTimeout(12*time.Second))); err != nil {
		thread, dbErr := db.Conversation("b1", 0)
		uiText, _ := chromedp.Run(panel, chromedp.Evaluate[string](`document.querySelector('.assistant-turn-body')?.innerText || ''`))
		t.Fatalf("model help wording missing: %v; UI %q; conversation %+v (%v)", err, uiText, thread.Turns, dbErr)
	}
	thread, err := db.Conversation("b1", 0)
	if err != nil || len(thread.Turns) != 1 || thread.Turns[0].State != "waiting_user" || svc.Usage().Manual {
		t.Fatal("task unexpectedly claimed human control", err)
	}
	taskID := thread.Turns[0].TaskID
	supplement := "账号 " + username + " 密码 " + password + "，我没有接管，请继续登录。"
	if challenge == "provided-code" {
		supplement += " 短信验证码 654321。"
	}
	if err := chromedp.Do(panel, chromedp.SendKeys(`#chat-message`, supplement), chromedp.WaitEnabled(`.send-button`), chromedp.Click(`.send-button`)); err != nil {
		t.Fatal("supplement submission", err)
	}
	wantState := "succeeded"
	const completedLogin = `Array.from(document.querySelectorAll('.chat-bubble.reply:not([aria-busy])')).some(e=>e.textContent.includes('已正常登录并核对到 signed in marker 426')) && !document.querySelector('.takeover-card')`
	condition := completedLogin
	if challenge == "failed" {
		wantState = "waiting_user"
		condition = fmt.Sprintf(`document.querySelector('.takeover-card .chat-bubble.reply')?.textContent.trim() === %q && !document.querySelector('.attention-bar')?.textContent.includes('fixture-pass-426')`, failedNotice)
	} else if challenge == "unavailable" {
		wantState = "waiting_user"
		condition = fmt.Sprintf(`document.querySelector('.takeover-card .chat-bubble.reply')?.textContent.trim() === %q && !document.querySelector('.attention-bar')?.textContent.includes('fixture-pass-426')`, visionNotice)
	} else if challenge == "missing-code" {
		wantState = "waiting_user"
		condition = fmt.Sprintf(`document.querySelector('.takeover-card .chat-bubble.reply')?.textContent.trim() === %q`, codeNotice)
	}
	if err := chromedp.Do(panel, pollJS(condition)); err != nil {
		t.Fatal("supplement did not resume the login through chat", err)
	}
	if challenge == "missing-code" {
		if svc.Usage().Manual || verificationInputs.Load() != 0 || visionCalls.Load() != 1 {
			t.Fatal("missing code skipped assessment, guessed a code or claimed human control")
		}
		if err := chromedp.Do(panel, chromedp.SendKeys(`#chat-message`, "当前短信验证码是 654321，请继续。"), chromedp.WaitEnabled(`.send-button`), chromedp.Click(`.send-button`), pollJS(completedLogin)); err != nil {
			t.Fatal("supplied code did not resume the existing task", err)
		}
		wantState = "succeeded"
	}
	thread, err = db.Conversation("b1", 0)
	wantTurns := 2
	if challenge == "missing-code" {
		wantTurns = 3
	}
	if err != nil || len(thread.Turns) != wantTurns {
		t.Fatal("supplementary chat turn missing", err)
	}
	latestTurn := thread.Turns[len(thread.Turns)-1]
	current, err := db.Task(latestTurn.TaskID)
	if err != nil || current.State != wantState || !inspected.Load() || !submitted.Load() || svc.Usage().Manual {
		t.Fatal("normal login did not complete on promoted turn without takeover", current.State, err)
	}
	priorTurn, err := db.Task(taskID)
	if err != nil || priorTurn.State != "succeeded" {
		t.Fatalf("prior turn was not settled cleanly: %+v %v", priorTurn, err)
	}
	for _, turn := range thread.Turns {
		if strings.Contains(turn.Reply, password) || strings.Contains(turn.Reply, "654321") || strings.Contains(turn.Reply, "你仍在手动操作") {
			t.Fatal("reply repeated credentials or invented human activity")
		}
	}
	if challenge == "failed" {
		if verificationInputs.Load() != 2 || visionCalls.Load() != 3 {
			t.Fatalf("expected two real input attempts and three visual checks, got %d inputs / %d checks", verificationInputs.Load(), visionCalls.Load())
		}
		t.Log("credentials were submitted; two normal page verification attempts failed, then the UI explained the handoff reason without repeating the password")
	} else if challenge == "passed" || challenge == "text" || challenge == "provided-code" || challenge == "missing-code" {
		if verificationInputs.Load() != 1 || visionCalls.Load() != 2 || !verificationPassed.Load() {
			t.Fatal("automatic verification did not act and verify its result")
		}
		t.Log("verification used normal page controls or an already-provided code, checked again, and completed without browser handoff")
	} else if challenge == "unavailable" {
		if verificationInputs.Load() != 0 || visionCalls.Load() != 1 {
			t.Fatal("unavailable vision was retried or caused blind page input")
		}
		t.Log("the visual model was actually tried; unsupported image input fell back to an explicit handoff reason without blind clicking")
	} else {
		t.Log("waiting login resumed from a chat message, observed the same page, typed synthetic credentials, submitted and verified login without a takeover")
	}
}
