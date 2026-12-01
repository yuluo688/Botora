package browser

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"botora/internal/fixture"
	"botora/internal/platform"
	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestLoginProfileDirectoriesArePrivateAndExclusive(t *testing.T) {
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("other", "Second", ""); err != nil {
		t.Fatal(err)
	}
	const proxy = "http://127.0.0.1:12345"
	shared := New(t.Context(), "", proxy, time.Second)
	defer shared.Close()
	one, err := NewLoginProfiles(t.Context(), dir, "", proxy, "login.example.org", shared)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	if session, err := one.OpenAt(t.Context(), "b1", "https://other.example.org/login"); err == nil || session != nil {
		t.Fatal("a different site used this profile family")
	}
	b1, err := one.reserve(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := one.reserve(t.Context(), "b1"); err == nil {
		t.Fatal("duplicate session did not respect the exclusive reservation")
	}
	b2, err := one.reserve(t.Context(), "b2")
	if err != nil || b1.profile == b2.profile || b1.stream != b2.stream || filepath.Dir(b1.profile) != filepath.Join(dir, "bots", "b1", "browser-login") {
		t.Fatal("Bot profiles are not separated or did not share the stream cap", err)
	}
	one.release("b1")
	again, err := one.reserve(t.Context(), "b1")
	if err != nil || again.profile != b1.profile {
		t.Fatal("a new session did not reuse the same Bot/host directory", err)
	}
	two, err := NewLoginProfiles(t.Context(), dir, "", proxy, "other.example.org", shared)
	if err != nil {
		t.Fatal(err)
	}
	defer two.Close()
	changed, err := two.reserve(t.Context(), "b1")
	if err != nil || changed.profile == b1.profile {
		t.Fatal("another host reused the first site's profile", err)
	}
	legacy, err := NewProfiles(t.Context(), dir, "", proxy, shared)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	old, err := legacy.reserve(t.Context(), "b1")
	if err != nil || old.profile == b1.profile || filepath.Base(old.profile) != "browser-profile" {
		t.Fatal("legacy profile changed or shares the new profile", err)
	}
}

func TestPersistentProfilesStaySeparate(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires real local Chromium")
	}
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	proxy, stop, err := fixture.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Second", "Third", "Fourth"} {
		if _, err = db.CreateBot(name, name, ""); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	db.Close()
	m := New(t.Context(), exe, proxy, time.Minute)
	defer m.Close()
	for round := range 2 {
		p, err := NewProfiles(t.Context(), dir, exe, proxy, m)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		for _, bot := range []string{"b1", "b4"} {
			page, err := p.open(t.Context(), bot, fixture.URL+"?bot="+bot)
			if err != nil {
				t.Fatal(err)
			}
			var value string
			if round == 0 {
				err = page.run(t.Context(), time.Second, chromedp.Evaluate[chromedp.Void](`document.cookie='testMarker='+localStorage.getItem('account')+'; Max-Age=7200; SameSite=Strict'`))
			} else {
				value, err = pageRun(t.Context(), page, time.Second, chromedp.Evaluate[string](`localStorage.getItem('account') + ':' + (new URLSearchParams(document.cookie.replaceAll('; ', '&')).get('testMarker') || '')`))
				if value != bot+":"+bot {
					t.Errorf("profile not retained or crossed: want %s, got %q", bot, value)
				}
			}
			page.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}
