package httpapi

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"botora/internal/store"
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

func TestPasswordValidation(t *testing.T) {
	const minLength = "Abcdef1!"
	maxBytes := "Ab1!xy" + strings.Repeat("界", 22)
	for _, tc := range []struct {
		name, password string
		valid          bool
	}{
		{"eight characters", minLength, true},
		{"seven characters", "Abcde1!", false},
		{"missing uppercase", "abcdef1!", false},
		{"missing lowercase", "ABCDEF1!", false},
		{"missing digit", "Abcdefg!", false},
		{"missing symbol", "Abcdef12", false},
		{"space alone is not a symbol", "Abcde1  ", false},
		{"Unicode categories", "Àà９🔒用户密码", true},
		{"72 bytes", maxBytes, true},
		{"over 72 bytes", maxBytes + "z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validatePassword(tc.password); (err == nil) != tc.valid {
				t.Fatalf("valid = %t, want %t (error %v)", err == nil, tc.valid, err)
			}
		})
	}
}

func TestLoginAcceptsEightCharacterPasswordAcrossOrigins(t *testing.T) {
	hash, err := HashPassword("Abcdef1!")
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
	for _, origin := range []string{"http://127.0.0.1:8787", "https://botora.example.test"} {
		h := New(db, nil, origin)
		w := webCall(h, http.MethodPost, origin, "/api/session", `{"password":"Abcdef1!","new_password":"Abcdef2!","confirm_password":"Abcdef2!"}`, nil, "")
		if w.Code != http.StatusBadRequest || len(w.Result().Cookies()) != 0 {
			t.Fatalf("%s: login accepted password change fields: %d", origin, w.Code)
		}
		w = webCall(h, http.MethodPost, origin, "/api/session", `{"password":"Abcdef1!"}`, nil, "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"password_minimum":8`) {
			t.Fatalf("%s: login did not use the 8-character policy: %d %s", origin, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"chat_open":false`) || strings.Contains(w.Body.String(), `"public_browsing"`) {
			t.Fatal("default login advertises a missing browser or a retired site setting")
		}
	}
}
