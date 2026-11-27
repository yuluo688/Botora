package browser

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScreencastRecoversAfterStaticPushState(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<title>SPA</title><body style="margin:0;background:#a4daff"><button id="btn" style="position:fixed;left:20px;top:20px;width:120px;height:60px" onclick="window.__clicked=true">Go</button></body>`)
	}))
	defer site.Close()

	manager := New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer manager.Close()
	profiles, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()

	session, err := profiles.OpenWorkspace(t.Context(), "b1", site.URL+"/start")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Finish()

	cast, err := session.Page.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Page.Stop(cast)

	var first *Frame
	select {
	case first = <-cast.Frames:
	case <-time.After(5 * time.Second):
		t.Fatal("initial screencast frame did not arrive")
	}
	if first == nil || first.JPEG == "" {
		t.Fatalf("invalid initial frame: %+v", first)
	}

	if _, err := session.EvaluateWorkspace(t.Context(), `history.pushState({}, '', '/next')`); err != nil {
		t.Fatal(err)
	}

	var synced *Frame
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for synced == nil {
		select {
		case frame := <-cast.Frames:
			if frame != nil && frame.Navigation > first.Navigation && frame.Navigation == session.Page.nav.Load() {
				synced = frame
			}
		case <-deadline.C:
			t.Fatalf("screencast stalled after static pushState: firstNav=%d currentNav=%d latest=%+v", first.Navigation, session.Page.nav.Load(), cast.latest.Load())
		}
	}

	var pt Pointer
	err = session.Page.Apply(t.Context(), cast, Input{
		Seq:        1,
		FrameID:    synced.ID,
		Navigation: synced.Navigation,
		Viewport:   synced.Viewport,
		Target:     synced.Target,
		Kind:       "tap",
		X:          60,
		Y:          50,
	}, &pt)
	if err != nil {
		t.Fatalf("input rejected after pushState recovery: %v", err)
	}
	clicked, err := session.EvaluateWorkspace(t.Context(), `Boolean(window.__clicked)`)
	if err != nil || clicked != true {
		t.Fatalf("button tap after pushState did not execute: clicked=%v err=%v", clicked, err)
	}
}
