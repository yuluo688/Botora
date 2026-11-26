package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bothub/internal/appsettings"
	"bothub/internal/store"
)

func TestPasswordVaultAuthorizationAndUpdates(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const account, initial, rotated = "fixture-login-user", "fixture-initial-password", "fixture-rotated-password"
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	otherBot, err := db.CreateBot("another-bot", "其他 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	settings, opt, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := NewApplication(db, nil, origin, "", settings)
	session := store.ID()
	if err := db.AddSession(digest(session), "csrf", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	const endpoint = "/api/settings/password-vault"
	call := func(method, path, body, from, csrf string, loggedIn bool, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		if loggedIn {
			req.AddCookie(&http.Cookie{Name: cookie, Value: session})
		}
		req.Header.Set("Origin", from)
		req.Header.Set("X-CSRF-Token", csrf)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: status %d, want %d", method, path, w.Code, want)
		}
		for _, secret := range []string{account, initial, rotated, "query-secret"} {
			if bytes.Contains(w.Body.Bytes(), []byte(secret)) {
				t.Fatal("vault response disclosed a secret")
			}
		}
		return w.Body.Bytes()
	}
	create := `{"name":"工单登录","bot_id":"b1","login_url":"https://EXAMPLE.test:443/login?token=query-secret#extra","username":"` + account + `","password":"` + initial + `"}`
	call("GET", endpoint, "", origin, "", false, 401)
	call("POST", endpoint, create, "https://other.test", "csrf", true, 403)
	call("POST", endpoint, create, origin, "wrong", true, 403)
	var item store.WebsiteLogin
	if err := json.Unmarshal(call("POST", endpoint, create, origin, "csrf", true, 201), &item); err != nil {
		t.Fatal(err)
	}
	if item.LoginURL != "https://example.test/login" || item.Revision != 1 {
		t.Fatalf("unexpected vault metadata: %+v", item)
	}
	call("POST", endpoint, create, origin, "csrf", true, 409)
	call("GET", endpoint, "", origin, "", true, 200)
	sealed, err := db.WebsiteLoginByID(t.Context(), item.ID)
	if err != nil || len(sealed.Ciphertext) == 0 || bytes.Contains(sealed.Ciphertext, []byte(initial)) ||
		bytes.Contains(sealed.Ciphertext, []byte(account)) {
		t.Fatal("the credential was not stored as ciphertext")
	}

	assertUse := func(vault *appsettings.WebsiteVault, bot, url, password string) {
		t.Helper()
		called := false
		err := vault.Use(t.Context(), bot, url, func(page, user, pass string) error {
			called = true
			if page != item.LoginURL || user != account || pass != password {
				t.Error("wrong credential or page binding")
			}
			return nil
		})
		if password == "" {
			if called || !errors.Is(err, appsettings.ErrNoWebsiteLogin) {
				t.Fatal("ungranted browser received a credential")
			}
		} else if !called || err != nil {
			t.Fatal("matching browser did not receive its authorized credential", err)
		}
	}
	assertUse(opt.WebsiteVault, "b1", item.LoginURL+"?continue=1", initial)
	for _, url := range []string{"https://example.test/other", "https://sub.example.test/login", "https://example.test:8443/login", "http://example.test/login"} {
		assertUse(opt.WebsiteVault, "b1", url, "")
	}
	assertUse(opt.WebsiteVault, otherBot.ID, item.LoginURL, "")
	path := endpoint + "/" + item.ID
	call("PUT", path, `{"name":"改授权","bot_id":"`+otherBot.ID+`","login_url":"https://example.test/login","revision":1}`, origin, "csrf", true, 400)
	call("PUT", path, `{"name":"旋转密码","bot_id":"b1","login_url":"https://example.test/login","revision":1,"password":"`+rotated+`"}`, origin, "csrf", true, 200)
	call("DELETE", path, `{"revision":1}`, origin, "csrf", true, 409)
	reopenedVault := appsettings.NewVault(db, dir).WebsiteVault()
	assertUse(reopenedVault, "b1", item.LoginURL, rotated)
	if _, err := db.ArchiveBot("b1", true); err != nil {
		t.Fatal(err)
	}
	assertUse(reopenedVault, "b1", item.LoginURL, "")
	call("DELETE", path, `{"revision":2}`, origin, "csrf", true, 204)
	if items, err := db.WebsiteLogins(t.Context()); err != nil || len(items) != 0 {
		t.Fatal("deleted login remained in the vault", err)
	}
}
