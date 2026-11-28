package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/fixture"
	"botora/internal/httpapi"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestPublicLessonOnLivePage(t *testing.T) {
	if os.Getenv("BOTORA_LESSON_E2E") != "1" {
		t.Skip("set BOTORA_LESSON_E2E=1 and BOTORA_LESSON_E2E_URL to exercise a public page without a model or login")
	}
	const targetEnv = "BOTORA_LESSON_E2E_URL"
	target := os.Getenv(targetEnv)
	if target == "" {
		t.Fatalf("set %s to an authorized public HTTPS page with scrollable content", targetEnv)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 95*time.Second)
	defer cancel()
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const password = "Local-Integration1!"
	hash, err := httpapi.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetPassword(hash); err != nil {
		t.Fatal(err)
	}
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	proxy, stopProxy, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer stopProxy()
	b := browser.New(ctx, exe, proxy, time.Second)
	defer b.Close()
	// A nil embedded provider makes the test fail on any unintended model call.
	counts := &modelCounts{}
	svc := tasks.New(ctx, db, b, tasks.Options{FixtureModel: &countedModel{counts: counts}})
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
	client := &http.Client{Jar: jar, Timeout: 32 * time.Second}
	var auth struct{ CSRF string }
	call := func(method, path string, in, out any, want int) {
		t.Helper()
		data, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, method, origin+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", auth.CSRF)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(res.Body, 128<<10))
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Fatalf("%s %s: got HTTP %d want %d: %s", method, path, res.StatusCode, want, raw)
		}
		if out != nil {
			if err = json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	call("POST", "/api/session", map[string]string{"password": password}, &auth, 200)
	const lessonPath = "/api/bots/b1/lessons"
	var task, retry store.Task
	start := map[string]string{"client_request_id": "lesson-test", "site": target}
	call("POST", lessonPath, start, &task, 202)
	call("POST", lessonPath, start, &retry, 202)
	if task.ID != retry.ID || task.Kind != store.KindLesson || retry.Kind != store.KindLesson {
		t.Fatal(task, retry)
	}
	type detail struct {
		store.Task
		CanTeach bool `json:"can_teach"`
		Lesson   []store.LessonStep
		Events   []store.Event `json:"recent_events"`
		Reply    string
	}
	wait := func(id, state string) detail {
		t.Helper()
		var d detail
		for ctx.Err() == nil {
			d = detail{}
			call("GET", "/api/tasks/"+id, nil, &d, 200)
			if d.State == state {
				return d
			}
			if strings.Contains("|failed|interrupted|cancelled|succeeded|", "|"+d.State+"|") {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("wanted %s got %s (%s)", state, d.State, d.Message)
		return d
	}
	parked := wait(task.ID, "waiting_user")
	if !parked.CanTeach {
		t.Fatal("teaching was not advertised")
	}
	path := "/api/tasks/" + task.ID
	var claim struct {
		store.Task
		Token string
	}
	call("POST", path+"/takeover", map[string]int{"version": parked.Version}, &claim, 200)
	var panel tasks.LessonPanel
	teach := func(action, token string, want int) {
		t.Logf("teaching %s (want HTTP %d)", action, want)
		panel = tasks.LessonPanel{}
		call("POST", path+"/teaching", map[string]any{"version": claim.Version, "action": action, "token": token}, &panel, want)
	}
	teach("start", claim.Token, 409) // Lease without a live control connection cannot record.
	dial := func(token string) *websocket.Conn {
		t.Helper()
		ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(origin, "http")+path+"/control", &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {origin}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.CloseNow() })
		ws.SetReadLimit(1 << 20)
		if err = wsjson.Write(ctx, ws, map[string]string{"token": token}); err != nil {
			t.Fatal(err)
		}
		var frame browser.Frame
		if err = wsjson.Read(ctx, ws, &frame); err != nil || frame.ID == 0 {
			t.Fatal("missing control frame", err)
		}
		return ws
	}
	ws := dial(claim.Token)
	teach("start", strings.Repeat("x", 48), 409)
	teach("start", claim.Token, 200)
	if !panel.Recording || panel.URL != task.Site {
		t.Fatal(panel)
	}
	teach("down", claim.Token, 200)
	if len(panel.Steps) != 1 {
		t.Fatal(panel)
	}
	if err = ws.Close(websocket.StatusNormalClosure, "test reconnect"); err != nil {
		t.Fatal(err)
	}
	// Wait on the product API for the old connection to finish cleanup.
	for {
		req, err := http.NewRequestWithContext(ctx, "POST", origin+path+"/takeover", strings.NewReader(`{"version":`+strconv.Itoa(claim.Version)+`}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", auth.CSRF)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode == 200 {
			err = json.NewDecoder(res.Body).Decode(&claim)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		res.Body.Close()
		if res.StatusCode != 409 {
			t.Fatal(res.StatusCode)
		}
		time.Sleep(80 * time.Millisecond)
	}
	ws = dial(claim.Token)
	defer ws.CloseNow()
	teach("status", claim.Token, 200)
	if panel.Recording || len(panel.Steps) != 0 {
		t.Fatal("unsaved trace survived disconnect", panel)
	}
	teach("start", claim.Token, 200)
	teach("down", claim.Token, 200)
	teach("save", claim.Token, 200)
	call("POST", path+"/release", map[string]int{"version": claim.Version}, nil, 200)
	saved := wait(task.ID, "succeeded")
	if len(saved.Lesson) != 1 {
		t.Fatal(saved)
	}
	var list []store.SavedLesson
	call("GET", lessonPath, nil, &list, 200)
	if len(list) != 1 || list[0].Task != task.ID {
		t.Fatal(list)
	}
	call("POST", path+"/lesson-test", map[string]string{"client_request_id": "one-replay"}, &retry, 202)
	result := wait(retry.ID, "succeeded")
	for _, ev := range result.Events {
		if ev.Type == "lesson_progress" && strings.Contains(ev.Message, task.Site) && counts.calls.Load() == 0 && strings.Contains(result.Reply, "已核对 1 个") {
			t.Log(ev.Message)
			return
		}
	}
	t.Fatal("no verified replay receipt", result)
}
