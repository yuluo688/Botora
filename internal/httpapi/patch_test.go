package httpapi

import (
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorkspacePatchAsAQueuedArtifact(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Tools []json.RawMessage
			Input []struct{ Role, Content string }
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Tools) != 0 || len(input.Input) < 2 {
			t.Error("invalid tool-less patch request")
			w.WriteHeader(400)
			return
		}
		var item map[string]string
		if json.Unmarshal([]byte(input.Input[len(input.Input)-1].Content), &item) != nil || item["path"] != "notes.txt" || item["original_text"] != "old text\n" || item["goal"] != "revise" {
			t.Error("wrong selected file or goal")
			w.WriteHeader(400)
			return
		}
		w.Write([]byte(`{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"{\"replacement\":\"new text\\n\"}"}]}]}`))
	}))
	defer upstream.Close()
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	file := filepath.Join(dir, "bots", "b1", "workspace", "notes.txt")
	if err = os.WriteFile(file, []byte("old text\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := provider.NewResponses(provider.Config{Endpoint: upstream.URL + "/responses", Model: "patch-test", Protocol: "responses", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	const session = "012345678901234567890123456789012345678901234567"
	if err = db.AddSession(digest(session), "csrf", time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{ProductionModel: m, Workspace: dir})
	defer svc.Close()
	const origin = "http://127.0.0.1:8791"
	h := New(db, svc, origin)
	call := func(method, path, body string, status int, out any) {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", "csrf")
		r.AddCookie(&http.Cookie{Name: cookie, Value: session})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("got %d expected %d (%s)", w.Code, status, w.Body)
		}
		if out != nil && json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatal("bad response")
		}
	}
	const route = "/api/bots/b1/patches"
	var task, retry store.Task
	call("POST", route, `{"client_request_id":"p","path":"../notes.txt","goal":"revise"}`, 400, nil)
	const request = `{"client_request_id":"p","path":"notes.txt","goal":"revise"}`
	call("POST", route, request, 202, &task)
	call("POST", route, request, 202, &retry)
	if task.ID != retry.ID || task.Kind != store.KindPatch {
		t.Fatal("not idempotent")
	}
	call("POST", route, `{"client_request_id":"p","path":"other.txt","goal":"revise"}`, 409, nil)
	var detail struct {
		store.Task
		Patch store.WorkPatch `json:"work_patch"`
	}
	for until := time.Now().Add(4 * time.Second); time.Now().Before(until); time.Sleep(25 * time.Millisecond) {
		call("GET", "/api/tasks/"+task.ID, "", 200, &detail)
		if detail.State == "succeeded" || detail.State == "failed" {
			break
		}
	}
	if detail.State != "succeeded" || !strings.Contains(detail.Patch.Diff, "-old text\n+new text\n") || len(detail.Patch.InputHash) != 64 {
		t.Fatal("missing verified local artifact", detail)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "old text\n" {
		t.Fatal("original was changed", err)
	}
}
