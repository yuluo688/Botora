package browser

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestLiveSessionRetainsHumanPage(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("set BOTORA_E2E=1 for isolated Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const secret = "fixture-private-password"
	const body = "人工登录后在同一个页面读取的正文。"
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.Method == http.MethodPost && r.URL.Path == "/login" {
			if r.FormValue("password") != secret {
				http.Error(w, "invalid", http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "fixture-secret-cookie", Path: "/", Secure: true, HttpOnly: true})
			http.Redirect(w, r, "/article", http.StatusSeeOther)
			return
		}
		if r.URL.Path == "/article" {
			if _, err := r.Cookie("session"); err != nil {
				http.Error(w, "sign in", http.StatusUnauthorized)
				return
			}
			fmt.Fprintf(w, `<title>测试文章</title><main><h1>测试文章</h1><p>%s</p><form><input type="password" value="%s"></form><p hidden>hidden-secret-never-observe</p></main>`, body, secret)
			return
		}
		fmt.Fprint(w, `<title>登录</title><form method="post" action="/login"><input name="password" type="password"><button>登录</button></form>`)
	}))
	defer site.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "example.org:443" {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		remote, err := net.DialTimeout("tcp", site.Listener.Addr().String(), time.Second)
		if err != nil {
			return
		}
		defer remote.Close()
		local, wire, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer local.Close()
		_, _ = wire.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		if wire.Flush() != nil {
			return
		}
		done := make(chan struct{})
		go func() { _, _ = io.Copy(remote, wire.Reader); _ = remote.Close(); close(done) }()
		_, _ = io.Copy(local, remote)
		_ = local.Close()
		<-done
	}))
	defer proxy.Close()
	m := NewWithConfig(ctx, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "", time.Second, ManagerConfig{
		Allocator: []chromedp.ExecAllocatorOption{chromedp.Flag("ignore-certificate-errors", true)},
	})
	defer m.Close()
	profiles, err := NewWorkspaceProfiles(ctx, dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), proxy.URL, m)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	s, err := profiles.OpenWorkspace(ctx, "b1", "https://example.org/login")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.run(ctx, 8*time.Second, chromedp.SendKeys(chromedp.CSS(`input[name=password]`), secret), chromedp.Click(chromedp.CSS(`button`)), chromedp.WaitVisible(chromedp.CSS(`main p`))); err != nil {
		t.Fatal(err)
	}
	view, err := s.ObserveWorkspace(ctx)
	if err != nil || view.URL != "https://example.org/article" || !strings.Contains(view.Text, body) {
		t.Fatal(view, err)
	}
	for _, forbidden := range []string{secret, "fixture-secret-cookie", "hidden-secret-never-observe"} {
		if strings.Contains(view.Text, forbidden) {
			t.Fatal("private input or hidden data reached observation")
		}
	}
	if err := s.ScrollWorkspace(ctx, true); err != nil {
		t.Fatal(err)
	}
}
