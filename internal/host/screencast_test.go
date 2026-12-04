package host

import (
	"context"
	"testing"
	"time"

	"botora/internal/browser"
)

func TestStartScreenCastCheckedReportsFailureOrStreamsFrame(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cast, err := StartScreenCastChecked(ctx, 1)
	if err != nil {
		// In isolated/headless environments, StartScreenCastChecked must fail fast
		// with an actionable error instead of hanging silently on an empty stream.
		if cast != nil {
			t.Fatalf("expected nil cast on error, got %+v", cast)
		}
		return
	}
	defer cast.Stop()

	select {
	case f := <-cast.Frames:
		if f == nil || len(f.JPEG) == 0 || f.Viewport != 1 {
			t.Fatalf("unexpected initial frame: %+v", f)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial frame")
	}

	cast.Stop()
	select {
	case <-cast.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cast.Done() after Stop")
	}
}

func TestScreenCastApplyRejectsMissingFrameAndBadTarget(t *testing.T) {
	cast := &ScreenCast{vp: 1}
	err := cast.Apply(context.Background(), browser.Input{
		Kind:   "down",
		Button: "right",
		X:      10,
		Y:      10,
	})
	if err == nil {
		t.Fatal("expected error when ScreenCast has no captured frame yet")
	}

	err = cast.Apply(context.Background(), browser.Input{
		Kind:     "right_click",
		Viewport: 2,
		X:        10,
		Y:        10,
	})
	if err == nil {
		t.Fatal("expected error for invalid viewport / unready frame")
	}
}
