package agent

import (
	"context"
	"testing"
)

type testNoteEditor struct {
	text   string
	writes int
	stale  bool
}

func (n *testNoteEditor) Read(context.Context) (string, error) { return n.text, nil }
func (n *testNoteEditor) Replace(_ context.Context, text string) error {
	n.writes++
	if !n.stale {
		n.text = text
	}
	return nil
}

func TestEditorRequiresObservedAndVerifiedWrite(t *testing.T) {
	const write = `replace_note {"text":"已验证的新稿"}`
	for _, tc := range []struct {
		name   string
		steps  []string
		writes int
		stale  bool
		want   string
	}{
		{"claim without action", nil, 0, false, ""},
		{"write before reading", []string{write}, 0, false, ""},
		{"no host path", []string{"read_note", `replace_note {"path":"file.txt","text":"text"}`}, 0, false, ""},
		{"reject empty note", []string{"read_note", `replace_note {"text":"   "}`}, 0, false, ""},
		{"unverified write", []string{"read_note", write}, 1, true, ""},
		{"verified write", []string{"read_note", write}, 1, false, "已验证的新稿"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			editor := &testNoteEditor{stale: tc.stale}
			text, err := RunEditor(t.Context(), &scriptedModel{steps: tc.steps}, "写一份说明", editor)
			if text != tc.want || (err == nil) != (tc.want != "") || editor.writes != tc.writes {
				t.Fatalf("text=%q err=%v writes=%d", text, err, editor.writes)
			}
		})
	}
}
