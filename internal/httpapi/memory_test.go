package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"botora/internal/memory"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func TestBotAndGroupStructuredMemoryAPIAndCSRF(t *testing.T) {
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := tasks.New(t.Context(), db, nil, tasks.Options{})
	defer svc.Close()

	const origin = "http://127.0.0.1:8787"
	h := NewApplication(db, svc, origin, "", nil)
	boot := webCall(h, "POST", origin, "/api/setup", `{"password":"Synthetic-Test1!","confirm_password":"Synthetic-Test1!"}`, nil, "")
	if boot.Code != http.StatusCreated {
		t.Fatalf("setup failed: %d %s", boot.Code, boot.Body)
	}
	cookie := boot.Result().Cookies()[0]
	var auth struct{ CSRF string }
	_ = json.Unmarshal(boot.Body.Bytes(), &auth)

	// Unauthenticated / missing CSRF must fail.
	if w := webCall(h, "POST", origin, "/api/bots/b1/memories", `{"content":"test"}`, cookie, ""); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", w.Code)
	}

	// Create memory with secret scrubbing + pin + search.
	w := webCall(h, "POST", origin, "/api/bots/b1/memories",
		`{"content":"默认部署目标为 2核2G Linux 服务器，避免使用 sk-1234567890abcdef123456 泄露。","kind":"preference","pinned":true}`,
		cookie, auth.CSRF)
	if w.Code != http.StatusCreated {
		t.Fatalf("create memory failed: %d %s", w.Code, w.Body)
	}
	var created memory.Memory
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.ID == "" || !created.Pinned {
		t.Fatalf("unexpected created memory: %+v", created)
	}

	wSearch := webCall(h, "GET", origin, "/api/bots/b1/memories?q=Linux", "", cookie, "")
	if wSearch.Code != http.StatusOK {
		t.Fatalf("search failed: %d %s", wSearch.Code, wSearch.Body)
	}
	var listResp struct{ Items []memory.Memory }
	_ = json.Unmarshal(wSearch.Body.Bytes(), &listResp)
	if len(listResp.Items) != 1 || listResp.Items[0].ID != created.ID {
		t.Fatalf("unexpected search items: %+v", listResp.Items)
	}

	// Update + check history.
	wPatch := webCall(h, "PATCH", origin, "/api/memories/"+created.ID,
		`{"content":"默认部署目标为 2核2G 容器，内存限制设为 1600MB。","pinned":true}`, cookie, auth.CSRF)
	if wPatch.Code != http.StatusOK {
		t.Fatalf("patch memory failed: %d %s", wPatch.Code, wPatch.Body)
	}
	wHist := webCall(h, "GET", origin, "/api/memories/"+created.ID+"/history", "", cookie, "")
	if wHist.Code != http.StatusOK {
		t.Fatalf("history failed: %d", wHist.Code)
	}
	var histResp struct{ Items []memory.HistoryEntry }
	_ = json.Unmarshal(wHist.Body.Bytes(), &histResp)
	if len(histResp.Items) < 2 || histResp.Items[0].Event != "UPDATE" {
		t.Fatalf("unexpected history: %+v", histResp.Items)
	}

	// Legacy PUT /api/bots/b1/memory syncs cleanly into memories table.
	if wPut := webCall(h, "PUT", origin, "/api/bots/b1/memory", `{"text":"偏好使用简体中文回答"}`, cookie, auth.CSRF); wPut.Code != http.StatusOK {
		t.Fatalf("legacy PUT memory failed: %d", wPut.Code)
	}
	wAll := webCall(h, "GET", origin, "/api/bots/b1/memories", "", cookie, "")
	_ = json.Unmarshal(wAll.Body.Bytes(), &listResp)
	if len(listResp.Items) != 2 {
		t.Fatalf("expected 2 memories after legacy sync, got %d", len(listResp.Items))
	}
}
