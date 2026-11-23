package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/config"
	"bothub/internal/fixture"
	"bothub/internal/httpapi"
	"bothub/internal/platform"
	"bothub/internal/sites"
	"bothub/internal/store"
	"bothub/internal/tasks"
)

func TestThreeBotsLiveChatBrowsing(t *testing.T) {
	const configEnv, keyEnv = "BOTHUB_CHAT_E2E_CONFIG", "BOTHUB_MODEL_API_KEY"
	path := os.Getenv(configEnv)
	if path == "" {
		t.Skipf("set %s to exercise public websites with a real browser and model", configEnv)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	key := os.Getenv(keyEnv)
	t.Setenv(keyEnv, "")
	m, err := cfg.NewProductionModel(key)
	if err != nil || m == nil {
		t.Fatal("a real production model is required", err)
	}
	list := strings.Split(os.Getenv("BOTHUB_CHAT_E2E_URLS"), ",")
	if len(list) != 3 {
		t.Fatal("BOTHUB_CHAT_E2E_URLS must contain three comma-separated authorized public HTTPS URLs")
	}
	destinations := make([]sites.Site, len(list))
	for i, address := range list {
		site, ok := sites.PublicWeb(strings.TrimSpace(address))
		if !ok {
			t.Fatalf("invalid public HTTPS URL at position %d", i+1)
		}
		destinations[i] = site
	}
	counts := &modelCounts{}
	live := &countedModel{ToolCallingChatModel: m, counts: counts}
	start := time.Now()
	defer func() {
		t.Logf("real model: calls=%d peak_in_flight=%d failures=%d timeouts=%d http_429=%d elapsed=%.2fs", counts.calls.Load(), counts.peak.Load(), counts.failed.Load(), counts.timeouts.Load(), counts.throttled.Load(), time.Since(start).Seconds())
		if err := counts.lastError.Load(); err != nil {
			t.Logf("last model error: %s", *err)
		}
	}()
	exe, err := platform.BrowserPath(os.Getenv("BOTHUB_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	addTestBots(t, db)
	const password = "local integration test password"
	hash, err := httpapi.HashPassword(password, "http://127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetPassword(hash); err != nil {
		t.Fatal(err)
	}
	proxy, stopProxy, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer stopProxy()
	ctx, cancel := context.WithTimeout(t.Context(), 145*time.Second)
	defer cancel()
	b := browser.New(ctx, exe, proxy, time.Second)
	defer b.Close()
	svc := tasks.New(ctx, db, b, tasks.Options{ProductionModel: live})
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
	var auth struct {
		CSRF     string
		ChatOpen bool `json:"chat_open"`
	}
	call := func(method, route string, body, out any, status int) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, method, origin+route, bytes.NewReader(data))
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
		if res.StatusCode != status {
			t.Fatalf("%s %s: got HTTP %d, want %d", method, route, res.StatusCode, status)
		}
		if out != nil {
			if err := json.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	call("POST", "/api/session", map[string]string{"password": password}, &auth, 200)
	if !auth.ChatOpen {
		t.Fatal("site browsing feature was not advertised")
	}
	type detail struct {
		store.Task
		Events   []store.Event `json:"recent_events"`
		Browse   string        `json:"browse_artifact_url"`
		Evidence string        `json:"browse_evidence"`
	}
	ids := make(map[string]string, 3)
	var runtimeInfo struct {
		Usage tasks.Usage `json:"limits_and_usage"`
	}
	call("GET", "/api/runtime", nil, &runtimeInfo, 200)
	if runtimeInfo.Usage.WorkerLimit != 3 {
		t.Fatalf("expected product worker limit 3, got %d", runtimeInfo.Usage.WorkerLimit)
	}
	for i, bot := range []string{"b1", "b2", "b3"} {
		site := destinations[i]
		goal := "打开 " + site.URL + "，先读取当前公开页面；优先选择相关的站内链接，找不到就向下滚动一屏。总结操作后实际看到的一个具体主题，附上一小段可见原文，不登录。"
		var task store.Task
		call("POST", "/api/bots/"+bot+"/messages", map[string]string{"text": goal, "client_request_id": bot}, &task, 202)
		if task.Site != "" || task.Kind != store.KindChat || task.Goal != goal {
			t.Fatal("API did not queue the raw user request for the model")
		}
		ids[bot] = task.ID
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	completed := 0
	verifiedSites := make(map[string]bool)
	defer func() {
		t.Logf("product worker limit=%d; verified tasks=%d/3; distinct verified sites=%d; peak model requests=%d", runtimeInfo.Usage.WorkerLimit, completed, len(verifiedSites), counts.peak.Load())
	}()
	for len(ids) != 0 {
		for i, bot := range []string{"b1", "b2", "b3"} {
			id, ok := ids[bot]
			if !ok {
				continue
			}
			var d detail
			call("GET", "/api/tasks/"+id, nil, &d, 200)
			switch d.State {
			case "succeeded", "failed", "interrupted", "cancelled":
			default:
				continue
			}
			delete(ids, bot)
			t.Logf("%s %s: %s", bot, destinations[i].Name, d.State)
			var changed bool
			for _, e := range d.Events {
				if e.Type == "public_ready" || e.Type == "browse_error" || e.Type == "browse_action" || e.Type == "browse_progress" {
					t.Logf("  %s: %s", e.Type, e.Message)
				}
				if e.Type == "browse_progress" {
					changed = true
				}
			}
			verified := d.State == "succeeded" && changed
			if !verified {
				t.Errorf("%s %s: no verified public browser action and result (%s)", bot, destinations[i].Name, d.Message)
			}
			if d.State == "succeeded" {
				if _, ok := destinations[i].BrowseURL(d.Browse); !ok || d.Site != "" {
					verified = false
					t.Error("missing observed browser URL in persisted output")
				}
				var c store.Conversation
				call("GET", "/api/bots/"+bot+"/conversation", nil, &c, 200)
				if len(c.Turns) != 1 || c.Turns[0].TaskID != id || c.Turns[0].Kind != store.KindChatBrowse || c.Turns[0].Reply == "" || d.Evidence == "" || c.Turns[0].Evidence != d.Evidence || c.Turns[0].Browse != d.Browse {
					verified = false
					t.Errorf("%s: no correlated browsing reply in the conversation", bot)
				}
			}
			if verified {
				completed++
				verifiedSites[destinations[i].Name] = true
			}
		}
		if len(ids) == 0 {
			break
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("public browsing timed out", ids)
		}
	}
	if len(verifiedSites) < 2 {
		t.Error("release acceptance requires verified results from at least two authorized real site workflows; a single-site run is diagnostic only")
	}
	if peak := counts.peak.Load(); peak != 3 {
		t.Errorf("expected 3 concurrent real model calls, got %d", peak)
	}
}
