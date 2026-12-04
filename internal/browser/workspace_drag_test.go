package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkspaceDragDeliversContinuousInputAndReleasesOnCancel(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<title>Drag fixture</title><div style="height:300px;background:#eee;user-select:none">Drag here</div><script>
		window.drag={down:false,moves:0,frames:0,pressed:0,released:0,start:0,end:0,lastX:0};
		addEventListener('pointerdown',e=>{drag.down=true;drag.pressed++;drag.start=performance.now()});
		addEventListener('pointermove',e=>{if(drag.down&&e.buttons===1){drag.moves++;drag.lastX=e.clientX}});
		addEventListener('pointerup',e=>{drag.down=false;drag.released++;drag.end=performance.now()});
		(function frame(){if(drag.down)drag.frames++;requestAnimationFrame(frame)})();</script>`)
	}))
	defer site.Close()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer m.Close()
	p, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", m)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s, err := p.OpenWorkspace(t.Context(), "b1", site.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Finish()
	if err := s.PointerWorkspace(t.Context(), "drag", 40, 70, 340, 70); err != nil {
		t.Fatal(err)
	}
	read := func() map[string]any {
		result, err := s.EvaluateWorkspace(t.Context(), `drag`)
		if err != nil {
			t.Fatal(err)
		}
		return result.(map[string]any)
	}
	state := read()
	if state["down"] != false || state["pressed"] != float64(1) || state["released"] != float64(1) || state["moves"].(float64) < 8 || state["frames"].(float64) < 3 || state["lastX"] != float64(340) || state["end"].(float64)-state["start"].(float64) < 200 {
		t.Fatal("drag skipped normal updates or release", state)
	}
	canceled, stop := context.WithTimeout(t.Context(), 140*time.Millisecond)
	defer stop()
	err = s.PointerWorkspace(canceled, "drag", 40, 70, 340, 70)
	if err == nil || (!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)) {
		t.Fatal("drag did not respect cancellation", err)
	}
	state = read()
	if state["down"] != false || state["released"] != float64(2) {
		t.Fatal("mouse stuck after cancellation", state)
	}
	if err := s.ClickWorkspace(t.Context(), 40, 70); err != nil {
		t.Fatal(err)
	}
	state = read()
	if state["released"] != float64(3) {
		t.Fatal("next input did not work", state)
	}
}
