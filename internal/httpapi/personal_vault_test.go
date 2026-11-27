package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/store"
)

func TestPersonalVaultCRUD(t *testing.T) {
	const origin = "http://127.0.0.1:8787"
	const path = "/api/settings/password-vault/personal"
	const name = "测试个人资料"
	const label = "样例证件号码"
	const number = "000000200001010001"
	const fields = `[{"label":"姓名","value":"测试姓名"},{"label":"` + label + `","value":"` + number + `"},{"label":"备注","value":"第一行\n第二行  "}]`
	const payload = `{"name":" ` + name + ` ","fields":` + fields + `}`
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings, _, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := NewApplication(db, nil, origin, "", settings)
	session := &http.Cookie{Name: cookie, Value: store.ID()}
	if err := db.AddSession(digest(session.Value), "csrf", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	check := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected vault response: status %d, want %d, cache %q", w.Code, status, w.Header().Get("Cache-Control"))
		}
	}
	call := func(method, path, body string, status int) []byte {
		t.Helper()
		w := webCall(h, method, origin, path, body, session, "csrf")
		check(w, status)
		return w.Body.Bytes()
	}
	check(webCall(h, "GET", origin, path, "", nil, ""), 401)
	check(webCall(h, "POST", origin, path, payload, session, "wrong"), 403)
	check(webCall(h, "POST", "http://other.test", path, payload, session, "csrf"), 403)
	call("POST", path, `{"name":"空资料","fields":[]}`, 400)
	call("POST", path, `{"name":"空字段","fields":[{"label":"姓名","value":"  "}]}`, 400)
	if got := call("GET", path, "", 200); string(bytes.TrimSpace(got)) != "[]" {
		t.Fatal("new vault should contain no personal entries")
	}
	assertSummary := func(body []byte) {
		t.Helper()
		if bytes.Contains(body, []byte(`"fields"`)) || bytes.Contains(body, []byte(number)) || bytes.Contains(body, []byte(label)) {
			t.Fatal("summary disclosed personal fields")
		}
	}
	created := call("POST", path, payload, 201)
	assertSummary(created)
	var item appsettings.PersonalVaultSummary
	if err := json.Unmarshal(created, &item); err != nil || item.Name != name || item.ID == "" || item.Revision != 1 {
		t.Fatal("invalid personal vault summary", err)
	}
	listed := call("GET", path, "", 200)
	assertSummary(listed)
	var list []appsettings.PersonalVaultSummary
	if err := json.Unmarshal(listed, &list); err != nil || !slices.Equal(list, []appsettings.PersonalVaultSummary{item}) {
		t.Fatal("list did not contain the saved summary", err)
	}
	if got := call("GET", "/api/settings/password-vault", "", 200); string(bytes.TrimSpace(got)) != "[]" {
		t.Fatal("personal entry appeared in the website login list")
	}
	sealed, err := db.PersonalVaultEntry(t.Context(), item.ID)
	if err != nil || len(sealed.Ciphertext) == 0 {
		t.Fatal("personal vault ciphertext is missing", err)
	}
	for _, secret := range []string{name, label, number, "测试姓名"} {
		if bytes.Contains(sealed.Ciphertext, []byte(secret)) {
			t.Fatal("personal vault ciphertext contains plaintext")
		}
	}
	detail := path + "/" + item.ID
	check(webCall(h, "GET", origin, detail, "", nil, ""), 401)
	var entry appsettings.PersonalVaultEntry
	wantFields := []appsettings.PersonalVaultField{
		{Label: "姓名", Value: "测试姓名"}, {Label: label, Value: number}, {Label: "备注", Value: "第一行\n第二行  "},
	}
	if err := json.Unmarshal(call("GET", detail, "", 200), &entry); err != nil ||
		entry.PersonalVaultSummary != item || !slices.Equal(entry.Fields, wantFields) {
		t.Fatal("personal data did not round-trip", err)
	}
	const update = `{"name":"更新后的资料","revision":1,"fields":[{"label":"姓名","value":"更新后的测试姓名"}]}`
	check(webCall(h, "PUT", "http://other.test", detail, update, session, "csrf"), 403)
	assertSummary(call("PUT", detail, update, 200))
	call("PUT", detail, update, 409)
	call("DELETE", detail, `{"revision":1}`, 409)
	check(webCall(h, "DELETE", origin, detail, `{"revision":2}`, session, ""), 403)
	reopened := appsettings.NewVault(db, dir)
	saved, err := reopened.PersonalVaultEntry(t.Context(), item.ID)
	if err != nil || saved.Revision != 2 || saved.Name != "更新后的资料" ||
		!slices.Equal(saved.Fields, []appsettings.PersonalVaultField{{Label: "姓名", Value: "更新后的测试姓名"}}) {
		t.Fatal("update did not persist", err)
	}
	call("DELETE", detail, `{"revision":2}`, 204)
	call("GET", detail, "", 404)
}
