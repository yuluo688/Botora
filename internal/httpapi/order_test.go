package httpapi

import (
	"encoding/json"
	"slices"
	"testing"

	"botora/internal/store"
)

func TestReorderBotsAndGroupsEndpoints(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	b1, err := db.CreateBot("ord-b1", "一号", "")
	if err != nil {
		t.Fatal(err)
	}
	b2, err := db.CreateBot("ord-b2", "二号", "")
	if err != nil {
		t.Fatal(err)
	}
	b3, err := db.CreateBot("ord-b3", "三号", "")
	if err != nil {
		t.Fatal(err)
	}
	g1, err := db.CreateGroup("ord-g1", "群一", "", "discuss", 0, []string{b1.ID, b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	g2, err := db.CreateGroup("ord-g2", "群二", "", "discuss", 0, []string{b1.ID, b3.ID})
	if err != nil {
		t.Fatal(err)
	}

	const origin = "http://127.0.0.1:8792"
	h := NewApplication(db, nil, origin, "", nil)
	login := webCall(h, "POST", origin, "/api/setup", `{"password":"Ui-Test1!","confirm_password":"Ui-Test1!"}`, nil, "")
	if login.Code != 201 {
		t.Fatalf("setup: %d %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	var session struct{ CSRF string }
	if err := json.Unmarshal(login.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}

	// CSRF protection check.
	if w := webCall(h, "PUT", origin, "/api/bots/order", `{"ids":["b3","b1","b2"]}`, cookie, ""); w.Code != 403 {
		t.Fatalf("expected 403 without CSRF for bots order, got %d", w.Code)
	}
	if w := webCall(h, "PUT", origin, "/api/groups/order", `{"ids":["g2","g1"]}`, cookie, ""); w.Code != 403 {
		t.Fatalf("expected 403 without CSRF for groups order, got %d", w.Code)
	}

	// Invalid payloads return 400.
	for _, body := range []string{`{"ids":[]}`, `{"ids":["b1","b1"]}`, `{"ids":["invalid"]}`, `{"ids":["b1"],"pinned":{"b2":true}}`, `{"ids":["b1"],"extra":1}`} {
		if w := webCall(h, "PUT", origin, "/api/bots/order", body, cookie, session.CSRF); w.Code != 400 {
			t.Fatalf("expected 400 for bots order %s, got %d (%s)", body, w.Code, w.Body.String())
		}
	}
	for _, body := range []string{`{"ids":[]}`, `{"ids":["g1","g1"]}`, `{"ids":["b1"]}`, `{"ids":["g1"],"pinned":{"g2":true}}`} {
		if w := webCall(h, "PUT", origin, "/api/groups/order", body, cookie, session.CSRF); w.Code != 400 {
			t.Fatalf("expected 400 for groups order %s, got %d (%s)", body, w.Code, w.Body.String())
		}
	}

	// Non-existent active entries return 409.
	if w := webCall(h, "PUT", origin, "/api/bots/order", `{"ids":["b99"]}`, cookie, session.CSRF); w.Code != 409 {
		t.Fatalf("expected 409 for unknown bot IDs, got %d", w.Code)
	}
	if w := webCall(h, "PUT", origin, "/api/groups/order", `{"ids":["g99"]}`, cookie, session.CSRF); w.Code != 409 {
		t.Fatalf("expected 409 for unknown group IDs, got %d", w.Code)
	}

	// Valid bot reorder with pin update.
	w := webCall(h, "PUT", origin, "/api/bots/order", `{"ids":["b3","b1","b2"],"pinned":{"b3":true}}`, cookie, session.CSRF)
	if w.Code != 200 {
		t.Fatalf("reorder bots failed: %d %s", w.Code, w.Body.String())
	}
	var bots []store.Bot
	if err := json.Unmarshal(w.Body.Bytes(), &bots); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal([]string{bots[0].ID, bots[1].ID, bots[2].ID}, []string{b3.ID, b1.ID, b2.ID}) || !bots[0].Pinned {
		t.Fatalf("unexpected bot order response: %+v", bots)
	}

	wGetBots := webCall(h, "GET", origin, "/api/bots", "", cookie, "")
	if wGetBots.Code != 200 {
		t.Fatalf("GET /api/bots: %d", wGetBots.Code)
	}
	var fetchedBots []store.Bot
	_ = json.Unmarshal(wGetBots.Body.Bytes(), &fetchedBots)
	if !slices.Equal([]string{fetchedBots[0].ID, fetchedBots[1].ID, fetchedBots[2].ID}, []string{b3.ID, b1.ID, b2.ID}) {
		t.Fatalf("GET /api/bots did not persist order: %+v", fetchedBots)
	}

	// Valid group reorder with pin update.
	w = webCall(h, "PUT", origin, "/api/groups/order", `{"ids":["g2","g1"],"pinned":{"g2":true}}`, cookie, session.CSRF)
	if w.Code != 200 {
		t.Fatalf("reorder groups failed: %d %s", w.Code, w.Body.String())
	}
	var groups []store.ChatGroup
	if err := json.Unmarshal(w.Body.Bytes(), &groups); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal([]string{groups[0].ID, groups[1].ID}, []string{g2.ID, g1.ID}) || !groups[0].Pinned {
		t.Fatalf("unexpected group order response: %+v", groups)
	}

	wGetGroups := webCall(h, "GET", origin, "/api/groups", "", cookie, "")
	if wGetGroups.Code != 200 {
		t.Fatalf("GET /api/groups: %d", wGetGroups.Code)
	}
	var fetchedGroups []store.ChatGroup
	_ = json.Unmarshal(wGetGroups.Body.Bytes(), &fetchedGroups)
	if !slices.Equal([]string{fetchedGroups[0].ID, fetchedGroups[1].ID}, []string{g2.ID, g1.ID}) {
		t.Fatalf("GET /api/groups did not persist order: %+v", fetchedGroups)
	}
}
