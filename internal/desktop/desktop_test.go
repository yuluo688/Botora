package desktop

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"botora/internal/browser"
)

func TestLinuxEditorContainer(t *testing.T) {
	image := os.Getenv("BOTORA_DESKTOP_E2E_IMAGE")
	if image == "" {
		t.Skip("requires a local rootless Podman editor image ID")
	}
	r, err := New(image)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 35*time.Second)
	defer stop()
	s, err := r.Open(ctx, strings.Repeat("a", 48), "初始段落")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cast := s.Start(ctx)
	defer cast.Stop()
	var frame *browser.Frame
	select {
	case frame = <-cast.Frames:
	case <-cast.Done():
		t.Fatal("editor did not produce a frame")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if frame.Width != 520 || frame.Height != 760 {
		t.Fatal("wrong display size")
	}
	in := browser.Input{Kind: "text", Text: "用户修改", FrameID: frame.ID, Navigation: frame.Navigation, Viewport: frame.Viewport, Target: "other"}
	if err = s.Apply(ctx, cast, in); err == nil {
		t.Fatal("accepted wrong display")
	}
	in.Target = frame.Target
	if err = s.Apply(ctx, cast, in); err != nil {
		t.Fatal(err)
	}
	cast.Stop()
	text, err := s.Read(ctx)
	if err != nil || strings.Count(text, "用户修改") != 1 || !strings.Contains(text, "初始段落") {
		t.Fatal(text, err)
	}
	const replacement = "模型写入的独立编辑器正文"
	if err := s.Replace(ctx, replacement); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Read(ctx); err != nil || got != replacement {
		t.Fatal(got, err)
	}
}
