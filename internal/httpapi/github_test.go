package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"botora/internal/provider"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func TestGitHubHookSignatureScopeAndReplay(t *testing.T) {
	const origin = "https://botora.example.test"
	const secret = "only-a-synthetic-32-byte-signing-secret"
	hook, err := NewGitHubHook("demo/botora", "b2", secret, origin)
	if err != nil {
		t.Fatal(err)
	}
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.CreateBot("hook-bot", "GitHub Bot", ""); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "synthetic", 503) }))
	defer upstream.Close()
	model, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Model: "mock", Protocol: "responses", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: model})
	defer svc.Close()
	h := NewWithHook(db, svc, origin, hook)
	const body = `{"ref":"refs/heads/main","before":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","after":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","repository":{"full_name":"demo/botora","default_branch":"main"},"commits":[{"message":"do not forward this payload"}]}`
	call := func(body, delivery, event string, signed bool, status int) string {
		t.Helper()
		r := httptest.NewRequest("POST", origin+"/api/hooks/github", strings.NewReader(body))
		r.Header.Set("X-GitHub-Event", event)
		r.Header.Set("X-GitHub-Delivery", delivery)
		if signed {
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write([]byte(body))
			r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("got %d want %d (%s)", w.Code, status, w.Body.String())
		}
		var out map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out["task_id"]
	}
	call(body, "a", "push", false, 403)
	call(body, "a", "issues", true, 204)
	call(strings.ReplaceAll(body, "demo/botora", "another/botora"), "a", "push", true, 204)
	id := call(body, "a", "push", true, 202)
	if id == "" || id != call(body, "a", "push", true, 202) || id != call(body, "header-replaced", "push", true, 202) {
		t.Fatal("replay created another task")
	}
	call(strings.ReplaceAll(body, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccccccccccc"), "a", "push", true, 409)
	thread, err := db.Conversation("b2", 0)
	if err != nil || len(thread.Turns) != 1 || strings.Contains(thread.Turns[0].Prompt, "do not forward") {
		t.Fatal("unexpected queue or raw webhook content in chat", thread, err)
	}
}
