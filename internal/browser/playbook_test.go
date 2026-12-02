package browser

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"botora/internal/store"
	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
)

func TestExtractInteractiveAXControlsFiltersIgnoredHiddenAndKeepsInteractive(t *testing.T) {
	val := func(s string) *accessibility.Value {
		b, _ := json.Marshal(s)
		return &accessibility.Value{Value: b}
	}
	boolProp := func(name accessibility.PropertyName, v bool) *accessibility.Property {
		b, _ := json.Marshal(v)
		return &accessibility.Property{Name: name, Value: &accessibility.Value{Value: b}}
	}

	nodes := []*accessibility.Node{
		{NodeID: "1", Ignored: true, Role: val("button"), Name: val("Ignored"), BackendDOMNodeID: cdp.BackendNodeID(10)},
		{NodeID: "2", Role: val("button"), Name: val("Disabled"), BackendDOMNodeID: cdp.BackendNodeID(11), Properties: []*accessibility.Property{boolProp(accessibility.PropertyNameDisabled, true)}},
		{NodeID: "3", Role: val("button"), Name: val("提交订单"), BackendDOMNodeID: cdp.BackendNodeID(42), FrameID: "frame-main"},
		{NodeID: "4", Role: val("textbox"), Name: val("搜索框"), BackendDOMNodeID: cdp.BackendNodeID(43)},
	}

	controls := ExtractInteractiveAXControls(nodes, 20)
	if len(controls) != 2 {
		t.Fatalf("expected 2 interactive controls, got %+v", controls)
	}
	if controls[0].BackendNodeID != 42 || controls[0].Name != "提交订单" || controls[1].Role != "textbox" {
		t.Fatalf("unexpected AX controls: %+v", controls)
	}
}

func TestPlaybookActionCacheHitAndSelfHealingUpdate(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("BrowserBot", "BrowserBot", ""); err != nil {
		t.Fatal(err)
	}

	ps, err := NewPlaybookStore(db.DB())
	if err != nil {
		t.Fatal(err)
	}

	// Cache an element under URL ignoring dynamic query string token.
	err = ps.UpsertActionCache(t.Context(), ActionCacheEntry{
		BotID:      "b1",
		URLPattern: "https://example.test/orders?session=abc&ts=123",
		IntentKey:  "export_csv",
		Method:     "click",
		Role:       "button",
		Name:       "导出 CSV 报表",
	})
	if err != nil {
		t.Fatal(err)
	}

	cached, err := ps.LookupActionCache(t.Context(), "b1", "https://example.test/orders?session=xyz", "export_csv")
	if err != nil || cached.URLPattern != "https://example.test/orders" {
		t.Fatalf("normalized URL lookup failed: %+v err=%v", cached, err)
	}

	// Exact DOM match -> cached hit, healed=false.
	liveExact := []WorkspaceElement{
		{ID: "1", Role: "link", Label: "返回首页", X: 20, Y: 20},
		{ID: "2", Role: "button", Label: "导出 CSV 报表", X: 140, Y: 220},
	}
	got, healed, ok := ps.MatchOrHealElement(t.Context(), "b1", "https://example.test/orders", "export_csv", cached, liveExact)
	if !ok || healed || got.ID != "2" {
		t.Fatalf("expected clean cache hit on #2, got=%+v healed=%v ok=%v", got, healed, ok)
	}

	// Website shifts button copy slightly ("导出全部 CSV 报表") -> self-heals & updates cache!
	liveDrifted := []WorkspaceElement{
		{ID: "8", Role: "link", Label: "取消", X: 40, Y: 20},
		{ID: "9", Role: "button", Label: "立即导出 CSV 报表数据", X: 160, Y: 250},
	}
	gotHealed, healed, ok := ps.MatchOrHealElement(t.Context(), "b1", "https://example.test/orders", "export_csv", cached, liveDrifted)
	if !ok || !healed || gotHealed.ID != "9" {
		t.Fatalf("expected self-heal match to #9, got=%+v healed=%v ok=%v", gotHealed, healed, ok)
	}

	updated, err := ps.LookupActionCache(t.Context(), "b1", "https://example.test/orders", "export_csv")
	if err != nil || updated.HealCount != 1 || !strings.Contains(updated.Name, "立即导出") {
		t.Fatalf("expected cache auto-updated after heal, got %+v err=%v", updated, err)
	}

	// Save & record multi-step playbook cleanly.
	pb, err := ps.SavePlaybook(t.Context(), Playbook{
		BotID:    "b1",
		Name:     "订单导出标准流程",
		StartURL: "https://example.test/orders?token=secret",
		Source:   "takeover",
		Steps: []PlaybookStep{
			{Method: "click", IntentKey: "export_csv", Role: "button", Label: "立即导出 CSV 报表数据"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ps.RecordPlaybookRun(t.Context(), pb.ID, true); err != nil {
		t.Fatal(err)
	}
	list, err := ps.ListPlaybooks(t.Context(), "b1")
	if err != nil || len(list) != 1 || list[0].Successes != 1 {
		t.Fatalf("unexpected playbooks list: %+v err=%v", list, err)
	}
}
