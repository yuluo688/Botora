package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/store"
	"botora/internal/tasks"
)

func TestSystemManagementPreferences(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const logURL = "/api/settings/system-log"
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings, opt, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var applied []bool
	apply := func(enabled bool) error {
		applied = append(applied, enabled)
		return nil
	}
	if err := settings.SetAutoStart(apply); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, opt)
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", settings)
	session := &http.Cookie{Name: cookie, Value: store.ID()}
	const csrf = "fixture-csrf"
	if err := db.AddSession(digest(session.Value), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := webCall(h, method, origin, path, body, session, csrf)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	var response struct {
		Settings           appsettings.Settings
		AutoStartSupported bool `json:"auto_start_supported"`
	}
	w := call("GET", "/api/settings", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if s := response.Settings; !response.AutoStartSupported || s.AutoStart == nil || !*s.AutoStart ||
		s.TokenUsage == nil || !*s.TokenUsage || s.SystemLog == nil || *s.SystemLog {
		t.Fatalf("unexpected defaults: %s", w.Body)
	}
	call("GET", logURL, "", 403)
	if w := webCall(h, "GET", origin, logURL, "", nil, ""); w.Code != 401 {
		t.Fatalf("unauthenticated log download status: %d", w.Code)
	}
	if w := webCall(h, "PUT", origin, "/api/settings", `{"auto_start":false}`, session, ""); w.Code != 403 {
		t.Fatalf("settings mutation without a CSRF token returned %d", w.Code)
	}
	call("PUT", "/api/settings", `{"auto_start":"no"}`, 400)
	call("PUT", "/api/settings", `{"auto_start":false,"token_usage_enabled":false,"system_log_enabled":true}`, 200)
	logger := slog.New(slog.NewTextHandler(settings.SystemLog(), nil))
	logger.Info("记录测试事件")
	w = call("GET", logURL, "", 200)
	if w.Header().Get("Content-Disposition") != `attachment; filename="botora.log"` || !strings.Contains(w.Body.String(), "记录测试事件") {
		t.Fatalf("unexpected log download: %v %s", w.Header(), w.Body)
	}
	call("PUT", "/api/settings", `{"revision":1,"system_log_enabled":false}`, 200)
	call("GET", logURL, "", 403)
	reopened, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.SetAutoStart(apply); err != nil {
		t.Fatal(err)
	}
	if !opts.TokenUsageDisabled || reopened.current.SystemLogEnabled() || !slices.Equal(applied, []bool{true, false, false}) {
		t.Fatalf("stored preferences not applied: usage disabled %v, log enabled %v, startup history %v", opts.TokenUsageDisabled, reopened.current.SystemLogEnabled(), applied)
	}
}
