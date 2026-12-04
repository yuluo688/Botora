package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const testTURNKey = "0123456789abcdef0123456789abcdef"

func TestDesktopTURNCredentials(t *testing.T) {
	settings := &ApplicationSettings{}
	if err := settings.EnableDesktopTURN(testTURNKey, "test-token"); err != nil {
		t.Fatal(err)
	}
	const path = "/v1/turn/keys/" + testTURNKey + "/credentials/generate-ice-servers"
	issuer := settings.desktopTURN
	if issuer.endpoint != "https://rtc.live.cloudflare.com"+path {
		t.Fatalf("unexpected credential endpoint %q", issuer.endpoint)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != path || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("expected an authenticated POST to the credential endpoint")
		}
		var request struct{ TTL int }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.TTL != 14400 {
			t.Errorf("credential TTL = %d, decode error = %v", request.TTL, err)
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"iceServers":[
			{"urls":["stun:stun.cloudflare.com:3478","stun:stun.cloudflare.com:53"]},
			{"urls":["turn:turn.cloudflare.com:3478?transport=udp","turn:turn.cloudflare.com:443?transport=udp",
				"turn:turn.cloudflare.com:53?transport=udp","turn:turn.cloudflare.com:3478?transport=tcp",
				"turns:turn.cloudflare.com:5349?transport=tcp","turns:turn.cloudflare.com:443?transport=tcp","invalid"],
				"username":"test-user","credential":"short-lived"}
		]}`)
	}))
	defer upstream.Close()
	issuer.endpoint = upstream.URL + path
	servers, err := issuer.iceServers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantTURN := []string{"turn:turn.cloudflare.com:3478?transport=udp", "turn:turn.cloudflare.com:443?transport=udp",
		"turns:turn.cloudflare.com:443?transport=tcp"}
	if len(servers) != 2 || !slices.Equal(servers[0].URLs, wantTURN) ||
		servers[0].Username != "test-user" || servers[0].Credential != "short-lived" ||
		!slices.Equal(servers[1].URLs, []string{"stun:stun.cloudflare.com:3478"}) {
		t.Fatalf("unexpected ICE servers %#v", servers)
	}
}

func TestDesktopTURNUnavailable(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"forbidden", http.StatusForbidden, "test-token"},
		{"redirect", http.StatusTemporaryRedirect, ""},
		{"invalid JSON", http.StatusCreated, "{"},
		{"oversized response", http.StatusCreated, `{"iceServers":[{"urls":["turn:turn.cloudflare.com"],"username":"u","credential":"c"}]}` + strings.Repeat(" ", 32<<10)},
		{"no usable relay", http.StatusCreated, `{"iceServers":[{"urls":["stun:stun.cloudflare.com","turn:turn.cloudflare.com"]}]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s := &ApplicationSettings{}
			if err := s.EnableDesktopTURN(testTURNKey, "test-token"); err != nil {
				t.Fatal(err)
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/credentials" {
					t.Error("followed redirect to another endpoint")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Location", "/redirect-target")
				w.WriteHeader(test.status)
				fmt.Fprint(w, test.body)
			}))
			defer upstream.Close()
			s.desktopTURN.endpoint = upstream.URL + "/credentials"
			servers, err := s.desktopTURN.iceServers(t.Context())
			if len(servers) != 0 || err == nil || strings.Contains(err.Error(), "test-token") {
				t.Fatalf("unexpected issuer result servers=%#v err=%v", servers, err)
			}
		})
	}
}

func TestDesktopTURNCancellation(t *testing.T) {
	s := &ApplicationSettings{}
	if err := s.EnableDesktopTURN(testTURNKey, "test-token"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if servers, err := s.desktopTURN.iceServers(ctx); len(servers) != 0 || err == nil {
		t.Fatalf("unexpected issuer result after cancellation servers=%#v err=%v", servers, err)
	}
}

func TestDesktopTURNConfigurationIsOptional(t *testing.T) {
	s := &ApplicationSettings{}
	if err := s.EnableDesktopTURN("", ""); err != nil || s.desktopTURN != nil {
		t.Fatalf("empty config enabled TURN or returned an error: %v", err)
	}
	for _, pair := range [][2]string{{testTURNKey, ""}, {"", "test-token"}, {"invalid", "test-token"}, {testTURNKey, "invalid token"}} {
		if err := s.EnableDesktopTURN(pair[0], pair[1]); err == nil || s.desktopTURN != nil {
			t.Error("invalid config enabled TURN")
		}
	}
}
