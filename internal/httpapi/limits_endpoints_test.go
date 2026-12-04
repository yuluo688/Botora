package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/limits"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/tasks"
)

func authedReq(method, target, session, csrf, origin string, body io.Reader, contentType string) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.AddCookie(&http.Cookie{Name: cookie, Value: session})
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req
}

func TestSessionLimitsEndpointAndJSONStreamingCaps(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const session = "012345678901234567890123456789012345678901234567"
	const csrf = "csrf-limits"

	// 1. Default limits exposed cleanly on /api/session and /api/limits.
	defDB, err := store.OpenWithLimits(t.TempDir(), limits.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer defDB.Close()
	if err := defDB.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	defApp := NewApplication(defDB, nil, origin, "", nil)

	for _, ep := range []string{"/api/session", "/api/limits"} {
		rec := httptest.NewRecorder()
		defApp.ServeHTTP(rec, authedReq("GET", origin+ep, session, "", origin, nil, ""))
		if rec.Code != 200 {
			t.Fatalf("GET %s: status=%d body=%s", ep, rec.Code, rec.Body.String())
		}
		var raw map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatal(err)
		}
		var limObj any = raw
		if ep == "/api/session" {
			limObj = raw["limits"]
		}
		b, _ := json.Marshal(limObj)
		var got limits.Limits
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if got != limits.Default() {
			t.Fatalf("%s limits mismatch:\n got=%+v\nwant=%+v", ep, got, limits.Default())
		}
	}

	// 2. Custom tight limits exercise streaming 413, Range download, 128 KiB standard JSON vs 4 MiB chat JSON.
	custom := limits.Default()
	custom.StandardJSONMaxBytes = 512
	custom.ChatJSONMaxBytes = 4096
	custom.WorkspaceFileMaxBytes = 1024
	custom.ChatInputFileMaxBytes = 512
	custom.ChatInputImageMaxBytes = 1024
	custom.WorkspaceTextEditorMaxBytes = 256
	custom.SkillMaxBytes = 256

	dir := t.TempDir()
	db, err := store.OpenWithLimits(dir, custom)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("test-initial-bot", "限额测试", ""); err != nil {
		t.Fatal(err)
	}
	if err := db.AddSession(digest(session), csrf, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`)
	}))
	defer upstream.Close()
	m, err := provider.NewResponses(provider.Config{
		Endpoint: upstream.URL + "/v1/responses",
		Model:    "limit-test-model",
		Protocol: "responses",
		APIKey:   "key",
	})
	if err != nil {
		t.Fatal(err)
	}
	settings, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	opts.ProductionModel = m
	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()
	app := NewApplication(db, svc, origin, "", settings)

	// 2a. Standard JSON cap vs Chat JSON cap.
	overStdJSON, _ := json.Marshal(map[string]string{"parent": "", "name": strings.Repeat("x", 600)})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, authedReq("POST", origin+"/api/bots/b1/files/directories", session, csrf, origin, bytes.NewReader(overStdJSON), "application/json"))
	if rec.Code != 413 {
		t.Fatalf("oversize standard JSON: got %d want 413 (%s)", rec.Code, rec.Body.String())
	}

	chatMidJSON, _ := json.Marshal(map[string]string{"text": strings.Repeat("c", 1200), "client_request_id": "mid-chat-1"})
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, authedReq("POST", origin+"/api/bots/b1/messages", session, csrf, origin, bytes.NewReader(chatMidJSON), "application/json"))
	if rec.Code != 202 {
		t.Fatalf("expected chat JSON > standard JSON but <= chat cap to succeed: %d %s", rec.Code, rec.Body.String())
	}

	overChatJSON, _ := json.Marshal(map[string]string{"text": strings.Repeat("c", 4500), "client_request_id": "over-chat-1"})
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, authedReq("POST", origin+"/api/bots/b1/messages", session, csrf, origin, bytes.NewReader(overChatJSON), "application/json"))
	if rec.Code != 413 {
		t.Fatalf("oversize chat JSON: got %d want 413 (%s)", rec.Code, rec.Body.String())
	}

	// 2b. Workspace streaming upload (ContentLength=-1 chunked) & Range download.
	chunkedOver := authedReq("POST", origin+"/api/bots/b1/files?path=over.bin", session, csrf, origin, bytes.NewReader(bytes.Repeat([]byte("a"), 1025)), "application/octet-stream")
	chunkedOver.ContentLength = -1
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, chunkedOver)
	if rec.Code != 413 {
		t.Fatalf("chunked workspace upload > cap: got %d want 413 (%s)", rec.Code, rec.Body.String())
	}
	// Verify no leaked file on disk after 413.
	if _, err := os.Stat(filepath.Join(dir, "bots", "b1", "workspace", "over.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("oversize upload left artifact on disk: err=%v", err)
	}

	exactWS := bytes.Repeat([]byte("z"), 1024)
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, authedReq("POST", origin+"/api/bots/b1/files?path=ok.bin", session, csrf, origin, bytes.NewReader(exactWS), "application/octet-stream"))
	if rec.Code != 201 {
		t.Fatalf("exact workspace upload: got %d want 201 (%s)", rec.Code, rec.Body.String())
	}
	dlReq := authedReq("GET", origin+"/api/bots/b1/files/download?path=ok.bin", session, "", origin, nil, "")
	dlReq.Header.Set("Range", "bytes=0-3")
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, dlReq)
	if rec.Code != 206 || rec.Body.String() != "zzzz" {
		t.Fatalf("Range workspace download failed: code=%d body=%q headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}

	// 2c. Chat file upload streaming 413.
	overChatFile := authedReq("POST", origin+"/api/chat-files?name=big.bin", session, csrf, origin, bytes.NewReader(bytes.Repeat([]byte("f"), 513)), "application/octet-stream")
	overChatFile.ContentLength = -1
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, overChatFile)
	if rec.Code != 413 {
		t.Fatalf("chat file upload > cap: got %d want 413 (%s)", rec.Code, rec.Body.String())
	}

	// 2d. Chat image upload 413.
	overChatImg := authedReq("POST", origin+"/api/chat-images?name=big.png", session, csrf, origin, bytes.NewReader(bytes.Repeat([]byte("i"), 1025)), "image/png")
	overChatImg.ContentLength = -1
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, overChatImg)
	if rec.Code != 413 {
		t.Fatalf("chat image upload > cap: got %d want 413 (%s)", rec.Code, rec.Body.String())
	}

	// 2e. Skill content > SkillMaxBytes (256 B) and JSON > SkillJSONMaxBytes both rejected cleanly.
	overSkillContent, _ := json.Marshal(map[string]any{
		"id":          "too-big-skill",
		"name":        "too-big-skill",
		"description": "oversize",
		"enabled":     true,
		"content":     strings.Repeat("s", 1024),
	})
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, authedReq("POST", origin+"/api/skills", session, csrf, origin, bytes.NewReader(overSkillContent), "application/json"))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "256 B") {
		t.Fatalf("oversize skill content: got %d (%s)", rec.Code, rec.Body.String())
	}
	overSkillJSON, _ := json.Marshal(map[string]any{
		"id":          "too-big-skill-json",
		"name":        "too-big-skill-json",
		"description": "oversize",
		"enabled":     true,
		"content":     strings.Repeat("s", int(custom.SkillJSONMaxBytes())+64),
	})
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, authedReq("POST", origin+"/api/skills", session, csrf, origin, bytes.NewReader(overSkillJSON), "application/json"))
	if rec.Code != 413 {
		t.Fatalf("oversize skill JSON: got %d want 413 (%s)", rec.Code, rec.Body.String())
	}

	if err := db.UploadWorkspaceFile("b1", "note.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	_, ver, err := db.ReadWorkspaceText("b1", "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	overTextCopy, _ := json.Marshal(map[string]string{
		"path":    "note.txt",
		"version": ver,
		"name":    "note-copy.txt",
		"content": strings.Repeat("t", int(custom.WorkspaceEditorJSONMaxBytes())+64),
	})
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, authedReq("POST", origin+"/api/bots/b1/files/text-copy", session, csrf, origin, bytes.NewReader(overTextCopy), "application/json"))
	if rec.Code != 413 {
		t.Fatalf("oversize workspace text-copy JSON: got %d want 413 (%s)", rec.Code, rec.Body.String())
	}
}
