package xpost

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublishAndVerify(t *testing.T) {
	for _, tc := range []struct {
		name, identity string
		status         int
		body, state    string
		post           bool
	}{
		{"wrong account", "99", 201, `{"data":{"id":"100"}}`, "rejected", false},
		{"receipt", "25", 201, `{"data":{"id":"100"}}`, "published", true},
		{"malformed receipt", "25", 201, `{"data":{"id":"x"}}`, "unknown", true},
		{"timeout or server error", "25", 503, `secret msg`, "unknown", true},
		{"throttle", "25", 429, `secret msg`, "rejected", true},
		{"do not follow redirect", "25", 307, "", "unknown", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts, redirects atomic.Int32
			stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer synthetic" {
					t.Error("token was not provided to X transport")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /2/users/me":
					fmt.Fprintf(w, `{"data":{"id":%q}}`, tc.identity)
				case "POST /2/tweets":
					posts.Add(1)
					var body map[string]string
					if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || body["text"] != "approved draft" {
						t.Error("did not send exact approved text")
					}
					w.Header().Set("Retry-After", "300")
					w.Header().Set("Location", "/redirect")
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.body)
				case "GET /2/tweets/100":
					fmt.Fprintf(w, `{"data":{"id":"100","author_id":"25","text":"approved draft","created_at":%q}}`, time.Now().UTC().Format(time.RFC3339))
				default:
					redirects.Add(1)
					w.WriteHeader(404)
				}
			}))
			defer stub.Close()
			c, err := New("25", "synthetic")
			if err != nil {
				t.Fatal(err)
			}
			c.base = stub.URL
			res := c.Publish(t.Context(), "approved draft")
			if res.State != tc.state || (posts.Load() == 1) != tc.post || redirects.Load() != 0 || strings.Contains(res.Message, "secret") {
				t.Fatalf("unexpected result %+v, posts=%d redirect=%d", res, posts.Load(), redirects.Load())
			}
			if tc.status == 429 && res.RetryAt < time.Now().Add(295*time.Second).Unix() {
				t.Fatal("ignored Retry-After")
			}
			if !c.Verify(t.Context(), "100", "approved draft", time.Now().Unix()) || c.Verify(t.Context(), "100", "different", time.Now().Unix()) || c.Verify(t.Context(), "100", "approved draft", time.Now().Add(time.Minute).Unix()) {
				t.Fatal("bad result verification")
			}
		})
	}
}
