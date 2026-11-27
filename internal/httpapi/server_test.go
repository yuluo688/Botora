package httpapi

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bothub/internal/store"
)

func TestPanelStaticAndUnauthenticatedAPI(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	h := New(nil, nil, origin)
	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest("GET", origin+"/", nil))
	if _, err := fs.Stat(assets, "ui/dist/index.html"); err == nil {
		if page.Code != 200 || !strings.Contains(page.Body.String(), "<title>Botora</title>") || !strings.Contains(page.Body.String(), "/assets/") {
			t.Fatalf("embedded panel unavailable: %d", page.Code)
		}
	} else if page.Code != 503 {
		t.Fatalf("expected build instructions, got %d", page.Code)
	}
	for _, path := range []string{"/api/bots", "/api/tasks/t/control", "/api/events"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", origin+path, nil))
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"request_id"`) {
			t.Fatalf("%s: expected structured 401", path)
		}
	}
}

func TestLocalPasswordPolicy(t *testing.T) {
	const local = "http://127.0.0.1:8787"
	const remote = "https://bothub.example.test"
	const sample = "testonly"
	for _, tt := range []struct{ password, origin string }{{sample[:7], local}, {sample, remote}} {
		if _, err := HashPassword(tt.password, tt.origin); err == nil {
			t.Fatalf("accepted short password for %s", tt.origin)
		}
	}
	hash, err := HashPassword(sample, local)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.SetPassword(hash); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		origin string
		code   int
	}{{local, 200}, {remote, 403}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", tt.origin+"/api/session", strings.NewReader(`{"password":"testonly"}`))
		r.Header.Set("Origin", tt.origin)
		New(db, nil, tt.origin).ServeHTTP(w, r)
		if w.Code != tt.code {
			t.Fatalf("%s: got %d want %d", tt.origin, w.Code, tt.code)
		}
		if w.Code == 200 && (!strings.Contains(w.Body.String(), `"chat_open":false`) || strings.Contains(w.Body.String(), `"public_browsing"`)) {
			t.Fatal("default login advertises a missing browser or a retired site setting")
		}
	}
}
