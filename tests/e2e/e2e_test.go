package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/config"
	"botora/internal/fixture"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func requireControlDenied(t *testing.T, ctx context.Context, ws *websocket.Conn) {
	t.Helper()
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	defer ws.CloseNow()
	_, data, err := ws.Read(wait)
	if err == nil {
		var refusal map[string]json.RawMessage
		var notice string
		if json.Unmarshal(data, &refusal) != nil || string(refusal["ack"]) != "0" ||
			len(refusal) != 2 || json.Unmarshal(refusal["notice"], &notice) != nil || notice == "" {
			t.Fatal("unauthorized control stream received unexpected data")
		}
		_, _, err = ws.Read(wait)
	}
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatal("unauthorized control stream was not denied", err)
	}
}

func TestThreeBotsTakeover(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 to use a real local browser")
	}
	testThreeBotsTakeover(t, nil)
}

func TestThreeBotsLiveModelTakeover(t *testing.T) {
	path := os.Getenv("BOTORA_LIVE_E2E_CONFIG")
	if path == "" {
		t.Skip("set BOTORA_LIVE_E2E_CONFIG to a Botora config with fixture_model to use the real provider and browser")
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal("could not load live test config")
	}
	key := os.Getenv("RAINCPA_API_KEY")
	t.Setenv("RAINCPA_API_KEY", "")
	m, err := cfg.NewFixtureModel(key)
	if err != nil {
		t.Fatal(err)
	}
	if m == nil {
		t.Fatal("real fixture_model must be explicitly configured")
	}
	live := &countedModel{ToolCallingChatModel: m, counts: &modelCounts{}}
	testThreeBotsTakeover(t, live)
	if peak := live.counts.peak.Load(); peak != 3 {
		t.Fatalf("expected 3 concurrent real model calls, got %d", peak)
	}
}

type modelCounts struct {
	active, peak, calls, failed, timeouts, throttled atomic.Int32
	lastError                                        atomic.Pointer[string]
}

type countedModel struct {
	model.ToolCallingChatModel
	counts *modelCounts
}

func (m *countedModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := m.ToolCallingChatModel.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &countedModel{ToolCallingChatModel: bound, counts: m.counts}, nil
}

func (m *countedModel) start() {
	m.counts.calls.Add(1)
	inFlight := m.counts.active.Add(1)
	for peak := m.counts.peak.Load(); inFlight > peak; peak = m.counts.peak.Load() {
		if m.counts.peak.CompareAndSwap(peak, inFlight) {
			break
		}
	}
}

func (m *countedModel) finish(err error) {
	m.counts.active.Add(-1)
	if err != nil {
		// Responses returns sanitized errors, never HTTP response bodies.
		message := err.Error()
		m.counts.lastError.Store(&message)
		m.counts.failed.Add(1)
		if errors.Is(err, context.DeadlineExceeded) {
			m.counts.timeouts.Add(1)
		}
		var e provider.HTTPError
		if errors.As(err, &e) && e.Status == http.StatusTooManyRequests {
			m.counts.throttled.Add(1)
		}
	}
}

func (m *countedModel) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (_ *schema.Message, err error) {
	m.start()
	defer func() { m.finish(err) }()
	return m.ToolCallingChatModel.Generate(ctx, in, opts...)
}

func (m *countedModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (_ *schema.StreamReader[*schema.Message], err error) {
	m.start()
	defer func() { m.finish(err) }()
	return m.ToolCallingChatModel.Stream(ctx, in, opts...)
}

func testThreeBotsTakeover(t *testing.T, live *countedModel) {
	t.Helper()
	start := time.Now()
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
	const password = "Test-Only1234!"
	hash, err := httpapi.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetPassword(hash); err != nil {
		t.Fatal(err)
	}
	proxy, closeProxy, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer closeProxy()
	timeout, progressWindow, grace := 90*time.Second, 6*time.Second, 2*time.Second
	target := 45
	opt := tasks.Options{Interval: 240 * time.Millisecond}
	if live != nil {
		timeout, progressWindow, grace = 220*time.Second, 50*time.Second, 12*time.Second
		target = 6
		opt.FixtureModel = live
		defer func() {
			c := live.counts
			t.Logf("real model: calls=%d peak_in_flight=%d failures=%d timeouts=%d http_429=%d elapsed=%.2fs", c.calls.Load(), c.peak.Load(), c.failed.Load(), c.timeouts.Load(), c.throttled.Load(), time.Since(start).Seconds())
			if last := c.lastError.Load(); last != nil {
				t.Logf("last model error: %s", *last)
			}
		}()
	}
	opt.Target, opt.Grace = target, grace
	ctx, stop := context.WithTimeout(context.Background(), timeout)
	defer stop()
	b := browser.New(ctx, exe, proxy, time.Second)
	defer b.Close()
	svc := tasks.New(ctx, db, b, opt)
	defer svc.Close()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + l.Addr().String()
	srv := &http.Server{Handler: httpapi.New(db, svc, origin)}
	defer srv.Close()
	go srv.Serve(l)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 4 * time.Second}
	call := func(method, path, csrf string, in, out any, want int) {
		t.Helper()
		var data []byte
		if in != nil {
			data, _ = json.Marshal(in)
		}
		req, err := http.NewRequestWithContext(ctx, method, origin+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", csrf)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, res.StatusCode, want, raw)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	call("GET", "/api/bots", "", nil, nil, 401)
	var auth struct{ CSRF string }
	call("POST", "/api/session", "", map[string]string{"password": password}, &auth, 200)
	call("POST", "/api/bots/b1/tasks", "", map[string]string{"goal": "invalid", "client_request_id": "csrf"}, nil, 403)
	ids := map[string]string{}
	for _, bot := range []string{"b1", "b2", "b3"} {
		var task store.Task
		in := map[string]string{"goal": "测试并行 " + bot, "client_request_id": bot}
		call("POST", "/api/bots/"+bot+"/tasks", auth.CSRF, in, &task, 202)
		ids[bot] = task.ID
		var repeated store.Task
		call("POST", "/api/bots/"+bot+"/tasks", auth.CSRF, in, &repeated, 202)
		if repeated.ID != task.ID {
			t.Fatal("request ID was not idempotent")
		}
	}
	read := func(bot string) store.Task {
		var task store.Task
		call("GET", "/api/tasks/"+ids[bot], "", nil, &task, 200)
		return task
	}
	wait := func(bot, want string) store.Task {
		t.Helper()
		var last store.Task
		for ctx.Err() == nil {
			last = read(bot)
			if last.State == want {
				return last
			}
			if last.State == "failed" || last.State == "interrupted" || last.State == "cancelled" || last.State == "succeeded" {
				break
			}
			time.Sleep(70 * time.Millisecond)
		}
		t.Fatalf("%s expected %s, got %s (%s)", bot, want, last.State, last.Message)
		return last
	}
	parked := wait("b2", "waiting_user")
	var claim struct {
		store.Task
		Token string
	}
	call("POST", "/api/tasks/"+parked.ID+"/takeover", auth.CSRF, map[string]int{"version": parked.Version}, &claim, 200)
	for _, bot := range []string{"b1", "b3"} {
		other := wait(bot, "running")
		call("POST", "/api/tasks/"+other.ID+"/takeover", auth.CSRF, map[string]int{"version": other.Version}, nil, 409)
	}
	wsURL := "ws" + strings.TrimPrefix(origin, "http") + "/api/tasks/" + parked.ID + "/control"
	dial := func(token string) *websocket.Conn {
		t.Helper()
		ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {origin}}})
		if err != nil {
			t.Fatal(err)
		}
		ws.SetReadLimit(1 << 20)
		if err = wsjson.Write(ctx, ws, map[string]string{"token": token}); err != nil {
			ws.CloseNow()
			t.Fatal(err)
		}
		return ws
	}
	requireControlDenied(t, ctx, dial("wrong"))
	ws := dial(claim.Token)
	defer ws.CloseNow()
	firstCtx, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	var frame browser.Frame
	if err := wsjson.Read(firstCtx, ws, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.ID == 0 || len(frame.JPEG) < 100 || frame.CSSWidth != browser.Width {
		t.Fatalf("invalid frame metadata id=%d css=%d", frame.ID, frame.CSSWidth)
	}
	requireControlDenied(t, ctx, dial(claim.Token))
	var seq uint64
	var progress = func(bot string) int {
		event, err := db.Events(ids[bot], 0)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, e := range event {
			if e.Type == "progress" {
				fmt.Sscanf(e.Message, bot+" 自动进度 %d", &count)
			}
		}
		return count
	}
	start1, start3 := progress("b1"), progress("b3")
	stale := browser.Input{Seq: 1, FrameID: frame.ID, Target: "another-target", Navigation: frame.Navigation, Viewport: frame.Viewport, Kind: "tap", X: 140, Y: 190}
	if err := wsjson.Write(ctx, ws, stale); err != nil {
		t.Fatal(err)
	}
	seq = 1
	awaitInput := func(wantNotice bool) {
		t.Helper()
		inputCtx, doneInput := context.WithTimeout(ctx, 3*time.Second)
		defer doneInput()
		for {
			var received struct {
				Notice string
				Ack    uint64
			}
			if err := wsjson.Read(inputCtx, ws, &received); err != nil {
				t.Fatal(err)
			}
			if received.Ack == 0 {
				continue
			}
			if (received.Notice != "") != wantNotice {
				t.Fatalf("input %d notice: %q", received.Ack, received.Notice)
			}
			if received.Ack == seq {
				return
			}
		}
	}
	awaitInput(true)
	send := func(in browser.Input) {
		t.Helper()
		seq++
		in.Seq = seq
		in.FrameID = frame.ID
		in.Target = frame.Target
		in.Navigation = frame.Navigation
		in.Viewport = frame.Viewport
		if err := wsjson.Write(ctx, ws, in); err != nil {
			t.Fatal(err)
		}
	}
	// Fixed CSS viewport and built-in fixture; exercise CDP click, Unicode, and Enter.
	send(browser.Input{Kind: "tap", X: 140, Y: 319})
	send(browser.Input{Kind: "text", Text: "确认"})
	send(browser.Input{Kind: "enter"})
	awaitInput(false)
	// Keep consuming frames as a real operator would, then check both counters.
	readFrames, stopFrames := context.WithCancel(ctx)
	frameReader := make(chan struct{})
	go func() {
		defer close(frameReader)
		for {
			if _, _, err := ws.Read(readFrames); err != nil {
				return
			}
		}
	}()
	defer func() { stopFrames(); <-frameReader }()
	end1, end3 := start1, start3
	need := 2
	if live != nil {
		need = 1
	}
	for deadline := time.Now().Add(progressWindow); ctx.Err() == nil && time.Now().Before(deadline); {
		time.Sleep(160 * time.Millisecond)
		end1, end3 = progress("b1"), progress("b3")
		if end1-start1 >= need && end3-start3 >= need {
			break
		}
	}
	if end1 <= start1 || end3 <= start3 {
		t.Fatalf("background bots did not both progress under an open control stream: %d→%d, %d→%d", start1, end1, start3, end3)
	}
	select {
	case <-frameReader:
		t.Fatal("control stream disconnected during the progress window")
	default:
	}
	t.Logf("while the control stream stayed open: b1 %d→%d, b3 %d→%d", start1, end1, start3, end3)
	_ = ws.CloseNow()
	time.Sleep(400 * time.Millisecond)
	if t2 := read("b2"); t2.State != "manual" {
		t.Fatalf("disconnect resumed task: %s", t2.State)
	}
	reconnect := dial(claim.Token)
	defer reconnect.CloseNow()
	retryCtx, stopRetry := context.WithTimeout(ctx, 5*time.Second)
	defer stopRetry()
	if err := wsjson.Read(retryCtx, reconnect, &frame); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	var handed store.Task
	call("POST", "/api/tasks/"+parked.ID+"/release", auth.CSRF, map[string]int{"version": claim.Version}, &handed, 200)
	if !strings.Contains(handed.Message, "进度 2，确认 1 次") {
		t.Fatalf("expected exactly one confirmation before replan: %s", handed.Message)
	}
	closeCtx, stopClose := context.WithTimeout(ctx, 2*time.Second)
	defer stopClose()
	for {
		if _, _, err := reconnect.Read(closeCtx); err != nil {
			break
		}
	}
	if closeCtx.Err() != nil {
		t.Fatal("control channel did not close after release")
	}
	for _, bot := range []string{"b1", "b2", "b3"} {
		task := wait(bot, "succeeded")
		if !strings.Contains(task.Message, fmt.Sprintf("隔离标记 %s；自动进度 %d", bot, target)) {
			t.Fatalf("unexpected result: %s", task.Message)
		}
		if bot == "b2" && !strings.Contains(task.Message, "人工确认 1 次") {
			t.Fatal("confirmation not preserved")
		}
		if live != nil && progress(bot) != target {
			t.Fatalf("%s did not record all tool-driven browser actions", bot)
		}
	}
	if live != nil {
		t.Logf("all three isolated browser tasks reached %d; bot 2 retained exactly one confirmation", target)
		return
	}

}
