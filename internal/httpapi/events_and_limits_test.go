package httpapi

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func TestSettingsAllowsMoreThan32Models(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin = "http://127.0.0.1:8793"
	settings, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", settings)

	w := webCall(h, "POST", origin, "/api/setup", `{"password":"Web1!Old","confirm_password":"Web1!Old"}`, nil, "")
	if w.Code != 201 {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	session := w.Result().Cookies()[0]
	var info struct{ CSRF string }
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}

	models := make([]appsettings.ProviderModel, 40)
	for i := range models {
		models[i].ID = fmt.Sprintf("model-%02d", i+1)
	}
	payload, _ := json.Marshal(appsettings.Settings{
		Providers: []appsettings.ModelProvider{{
			ID: "test", Name: "测试提供商", Protocol: "responses",
			Endpoint: "https://models.example/v1", Models: models, Key: "secret-key",
		}},
		DefaultProvider: "test", DefaultModel: models[0].ID,
	})
	res := webCall(h, "PUT", origin, "/api/settings", string(payload), session, info.CSRF)
	if res.Code != 200 {
		t.Fatalf("saving 40 models failed: %d %s", res.Code, res.Body.String())
	}
}

func TestEventsStreamWakesImmediatelyOnDBWrite(t *testing.T) {
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := db.AddSession(digest(token), "csrf", time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	h := NewApplication(db, nil, "http://127.0.0.1:8794", "", nil)
	srv := httptest.NewServer(h)
	defer srv.Close()

	req, err := http.NewRequestWithContext(t.Context(), "GET", srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: cookie, Value: token})
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	lines := make(chan string, 16)
	go func() {
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()

	// Wait for initial SSE comment before writing the event.
	select {
	case line := <-lines:
		if line != ": connected" {
			t.Fatalf("unexpected initial SSE line: %q", line)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SSE handshake")
	}

	started := time.Now()
	task, err := db.SubmitChat("b1", "sse-wake", "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("SSE stream closed early")
			}
			if strings.Contains(line, task.ID) {
				if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
					t.Fatalf("SSE event arrived too slowly (%v), appears to be polling", elapsed)
				}
				return
			}
		case <-deadline:
			t.Fatal("SSE stream did not wake promptly after SubmitChat")
		}
	}
}
