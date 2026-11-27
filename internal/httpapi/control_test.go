package httpapi

import (
	"testing"

	"bothub/internal/browser"
)

func TestControlInputQueueCoalescesPassiveInputs(t *testing.T) {
	q := newControlInputQueue()
	ctx := t.Context()

	q.push(controlInput{Input: browser.Input{Seq: 1, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "hover", X: 10, Y: 10}})
	q.push(controlInput{Input: browser.Input{Seq: 2, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "hover", X: 30, Y: 40}})
	q.push(controlInput{Input: browser.Input{Seq: 3, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "scroll", X: 50, Y: 60, Delta: 300}})
	q.push(controlInput{Input: browser.Input{Seq: 4, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "scroll", X: 55, Y: 65, Delta: 1000}})
	q.push(controlInput{Input: browser.Input{Seq: 5, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "down", X: 55, Y: 65}})
	q.push(controlInput{Input: browser.Input{Seq: 6, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "move", X: 60, Y: 70}})
	q.push(controlInput{Input: browser.Input{Seq: 7, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "move", X: 90, Y: 110}})
	q.push(controlInput{Input: browser.Input{Seq: 8, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "up", X: 90, Y: 110}})
	q.close()

	var got []controlInput
	for {
		item, ok := q.pop(ctx)
		if !ok {
			break
		}
		got = append(got, item)
	}
	if len(got) != 5 {
		t.Fatalf("expected 5 coalesced items, got %d: %+v", len(got), got)
	}
	if got[0].Kind != "hover" || got[0].Seq != 2 || got[0].X != 30 {
		t.Fatalf("unexpected hover: %+v", got[0])
	}
	if got[1].Kind != "scroll" || got[1].Seq != 4 || got[1].Delta != 1200 {
		t.Fatalf("unexpected clamped scroll: %+v", got[1])
	}
	if got[2].Kind != "down" || got[3].Kind != "move" || got[3].Seq != 7 || got[4].Kind != "up" {
		t.Fatalf("unexpected drag sequence: %+v", got[2:])
	}
}

func TestControlInputQueueNeverDropsDiscreteEventsUnderBurst(t *testing.T) {
	q := newControlInputQueue()
	ctx := t.Context()

	for i := 1; i <= 40; i++ {
		kind := "hover"
		if i%2 == 0 {
			kind = "scroll"
		}
		q.push(controlInput{Input: browser.Input{Seq: uint64(i), FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: kind, X: float64(i), Delta: 10}})
	}
	q.push(controlInput{Input: browser.Input{Seq: 41, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "tap", X: 10, Y: 10}})
	q.close()

	var foundTap bool
	for {
		item, ok := q.pop(ctx)
		if !ok {
			break
		}
		if item.Kind == "tap" && item.Seq == 41 {
			foundTap = true
		}
	}
	if !foundTap {
		t.Fatal("tap event was dropped under passive input burst")
	}
}

func TestControlInputQueueCoalescesAdjacentTextInputs(t *testing.T) {
	q := newControlInputQueue()
	ctx := t.Context()

	q.push(controlInput{Input: browser.Input{Seq: 1, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "text", Text: "你"}})
	q.push(controlInput{Input: browser.Input{Seq: 2, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "text", Text: "好"}})
	q.push(controlInput{Input: browser.Input{Seq: 3, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "text", Text: "!"}})
	q.push(controlInput{Input: browser.Input{Seq: 4, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "backspace"}})
	q.push(controlInput{Input: browser.Input{Seq: 5, FrameID: 1, Navigation: 1, Viewport: 1, Target: "p1", Kind: "text", Text: "！"}})
	q.close()

	var got []controlInput
	for {
		item, ok := q.pop(ctx)
		if !ok {
			break
		}
		got = append(got, item)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 items after text coalescing, got %d: %+v", len(got), got)
	}
	if got[0].Kind != "text" || got[0].Seq != 3 || got[0].Text != "你好!" {
		t.Fatalf("unexpected coalesced text: %+v", got[0])
	}
	if got[1].Kind != "backspace" || got[1].Seq != 4 {
		t.Fatalf("unexpected separator event: %+v", got[1])
	}
	if got[2].Kind != "text" || got[2].Seq != 5 || got[2].Text != "！" {
		t.Fatalf("unexpected trailing text: %+v", got[2])
	}
}
