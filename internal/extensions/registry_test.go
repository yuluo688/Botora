package extensions

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"botora/internal/hooks"
	"botora/internal/store"
)

func TestExtensionSSRFGuardAndWebhookHook(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	hookReg := hooks.NewRegistry()
	reg, err := NewRegistry(s.DB(), hookReg)
	if err != nil {
		t.Fatal(err)
	}

	// Private / loopback webhook must be rejected by default.
	if _, err := reg.Upsert(t.Context(), Manifest{
		Name:    "bad-hook",
		Kind:    KindHookWebhook,
		Enabled: true,
		Config:  map[string]any{"url": "http://127.0.0.1:8080/hook"},
	}); err == nil {
		t.Fatal("expected loopback webhook to fail SSRF validation")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["tool_name"] == "restricted_tool" {
			_ = json.NewEncoder(w).Encode(map[string]any{"action": "deny", "reason": "插件策略拦截"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"action": "allow"})
	}))
	defer srv.Close()

	reg.allowInt = true
	m, err := reg.Upsert(t.Context(), Manifest{
		Name:    "policy-webhook",
		Kind:    KindHookWebhook,
		Enabled: true,
		Config:  map[string]any{"url": srv.URL},
	})
	if err != nil {
		t.Fatal(err)
	}

	dec, err := hookReg.RunBeforeTool(t.Context(), &hooks.ToolBeforeInput{ToolName: "restricted_tool"})
	if err != nil || dec.Action != hooks.ActionDeny || dec.Reason != "插件策略拦截" {
		t.Fatalf("expected deny from webhook hook, got %+v err=%v", dec, err)
	}

	// Disabling or deleting cleanly unmounts hook.
	if err := reg.Delete(t.Context(), m.ID); err != nil {
		t.Fatal(err)
	}
	dec, err = hookReg.RunBeforeTool(t.Context(), &hooks.ToolBeforeInput{ToolName: "restricted_tool"})
	if err != nil || dec.Action != hooks.ActionAllow {
		t.Fatalf("expected allow after extension delete, got %+v err=%v", dec, err)
	}
}
