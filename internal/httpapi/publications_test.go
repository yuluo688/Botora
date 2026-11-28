package httpapi

import (
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"botora/internal/xpost"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fakePublisher struct{ calls chan string }

func (f fakePublisher) Account() string { return "123" }
func (f fakePublisher) Publish(_ context.Context, text string) xpost.Result {
	f.calls <- text
	return xpost.Result{State: "unknown", Message: "synthetic ambiguous submission"}
}
func (f fakePublisher) Verify(_ context.Context, post, text string, started int64) bool {
	return post == "456" && text == "approved text" && started > 0
}

func TestPublicationRequiresExactAuthenticatedApproval(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const session = "012345678901234567890123456789012345678901234567"
	if err = db.AddSession(digest(session), "csrf", time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	task, err := db.SubmitChat("b1", "draft-origin", "generate a post", "")
	if err != nil {
		t.Fatal(err)
	}
	asked, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.CompleteChat(task.ID, asked.Version, "draft"); err != nil {
		t.Fatal(err)
	}
	fake := fakePublisher{make(chan string, 4)}
	svc := tasks.New(t.Context(), db, nil, tasks.Options{X: fake})
	defer svc.Close()
	const origin = "http://127.0.0.1:8791"
	h := New(db, svc, origin)
	call := func(method, path, body, csrf string, status int, out any) {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", csrf)
		r.AddCookie(&http.Cookie{Name: cookie, Value: session})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("got %d expected %d (%s)", w.Code, status, w.Body)
		}
		if out != nil && json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatal("bad JSON response")
		}
	}
	route := "/api/tasks/" + task.ID + "/publications"
	var draft, edited store.Publication
	call("POST", route, `{"text":"initial text"}`, "csrf", 201, &draft)
	mutation := "/api/publications/" + draft.ID
	call("PATCH", mutation, `{"version":1,"text":"approved text"}`, "csrf", 200, &edited)
	call("POST", mutation+"/approve", `{"version":1,"account_id":"123"}`, "csrf", 409, nil)
	valid := `{"version":` + strconv.Itoa(edited.Version) + `,"account_id":"123"}`
	call("POST", mutation+"/approve", valid, "wrong", 403, nil)
	select {
	case <-fake.calls:
		t.Fatal("submitted without approval")
	default:
	}
	call("POST", mutation+"/approve", valid, "csrf", 200, nil)
	call("POST", mutation+"/approve", valid, "csrf", 409, nil)
	select {
	case got := <-fake.calls:
		if got != "approved text" {
			t.Fatal("body changed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("publisher did not run")
	}
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		edited, err = db.Publication(draft.ID)
		if err != nil {
			t.Fatal(err)
		}
		if edited.State == "unknown" {
			break
		}
	}
	if edited.State != "unknown" {
		t.Fatal(edited)
	}
	v := strconv.Itoa(edited.Version)
	call("POST", mutation+"/verify", `{"version":`+v+`,"post_id":"555"}`, "csrf", 409, nil)
	call("POST", mutation+"/verify", `{"version":`+v+`,"post_id":"456"}`, "csrf", 200, &edited)
	if edited.State != "published" || edited.PostID != "456" {
		t.Fatal(edited)
	}
	select {
	case <-fake.calls:
		t.Fatal("verification triggered a second submission")
	default:
	}
}
