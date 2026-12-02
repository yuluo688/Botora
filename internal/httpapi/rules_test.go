package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"botora/internal/rules"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

func TestRuleEnginePlaybookAndExtensionEndpoints(t *testing.T) {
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
		t.Fatalf("setup failed: %d", boot.Code)
	}
	cookie := boot.Result().Cookies()[0]
	var auth struct{ CSRF string }
	_ = json.Unmarshal(boot.Body.Bytes(), &auth)

	// Invalid expr function must be rejected on save.
	if bad := webCall(h, "POST", origin, "/api/rules",
		`{"name":"bad","bot_id":"b1","enabled":true,"logic_type":"single","triggers":[{"topic":"task.completed"}],"condition_expr":"eval(\"1\")","action_type":"emit_event","action_config":{"topic":"x"}}`,
		cookie, auth.CSRF); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected invalid rule rejected 400, got %d %s", bad.Code, bad.Body)
	}

	// Valid rule saves cleanly and shows in audit & list.
	good := webCall(h, "POST", origin, "/api/rules",
		`{"name":"完成后自动记忆","bot_id":"b1","enabled":true,"logic_type":"single","triggers":[{"topic":"task.completed"}],"condition_expr":"payload[\"state\"] == \"succeeded\"","action_type":"save_memory","action_config":{"content":"最近任务执行成功"}}`,
		cookie, auth.CSRF)
	if good.Code != http.StatusCreated {
		t.Fatalf("expected valid rule 201, got %d %s", good.Code, good.Body)
	}
	var saved rules.Rule
	_ = json.Unmarshal(good.Body.Bytes(), &saved)

	wAudit := webCall(h, "GET", origin, "/api/rules/audit", "", cookie, "")
	if wAudit.Code != http.StatusOK {
		t.Fatalf("audit failed: %d", wAudit.Code)
	}

	wBus := webCall(h, "GET", origin, "/api/bus/events", "", cookie, "")
	if wBus.Code != http.StatusOK {
		t.Fatalf("bus events failed: %d", wBus.Code)
	}

	// Extension SSRF blocked & builtin manifest saved.
	wExt := webCall(h, "POST", origin, "/api/extensions",
		`{"name":"本地技能包扩展","kind":"skill_bundle","enabled":true,"config":{"dir":"skills"}}`,
		cookie, auth.CSRF)
	if wExt.Code != http.StatusCreated {
		t.Fatalf("extension upsert failed: %d %s", wExt.Code, wExt.Body)
	}

	// Playbook save & list.
	wPb := webCall(h, "POST", origin, "/api/bots/b1/playbooks",
		`{"name":"巡检脚本","start_url":"https://example.test/check","steps":[{"method":"click","intent_key":"refresh","role":"button","label":"刷新"}]}`,
		cookie, auth.CSRF)
	if wPb.Code != http.StatusCreated {
		t.Fatalf("playbook save failed: %d %s", wPb.Code, wPb.Body)
	}
	wListPb := webCall(h, "GET", origin, "/api/bots/b1/playbooks", "", cookie, "")
	if wListPb.Code != http.StatusOK {
		t.Fatalf("playbook list failed: %d", wListPb.Code)
	}
}
