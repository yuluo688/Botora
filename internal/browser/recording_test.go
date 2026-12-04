package browser

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecordingHelpersAndValidation(t *testing.T) {
	opts, err := normalizeRecordingOptions(RecordingOptions{})
	if err != nil {
		t.Fatalf("default normalizeRecordingOptions failed: %v", err)
	}
	if opts.MaxWidth != DefaultRecordingWidth || opts.MaxHeight != DefaultRecordingHeight || opts.FrameRate != DefaultRecordingFrameRate {
		t.Fatalf("unexpected defaults: %+v", opts)
	}

	custom, err := normalizeRecordingOptions(RecordingOptions{MaxWidth: 640, MaxHeight: 480, FrameRate: 15})
	if err != nil || custom.MaxWidth != 640 || custom.MaxHeight != 480 || custom.FrameRate != 15 {
		t.Fatalf("unexpected custom options: %+v err=%v", custom, err)
	}

	for _, bad := range []RecordingOptions{
		{MaxWidth: 200},
		{MaxWidth: PublicWidth + 1},
		{MaxHeight: 100},
		{MaxHeight: PublicHeight + 1},
		{FrameRate: 4},
		{FrameRate: 31},
	} {
		if _, err := normalizeRecordingOptions(bad); err == nil {
			t.Fatalf("expected invalid recording options error for %+v", bad)
		}
	}

	if err := translateRecordingStartError(nil); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
	compatErr := translateRecordingStartError(errors.New(`'Page.startScreenRecording' wasn't found (-32601)`))
	if !strings.Contains(compatErr.Error(), "153") {
		t.Fatalf("expected Chromium 153 guidance, got %v", compatErr)
	}
	wrapped := translateRecordingStartError(errors.New("boom"))
	if !strings.Contains(wrapped.Error(), "boom") {
		t.Fatalf("expected wrapped cause, got %v", wrapped)
	}

	if isValidMP4Header(nil) || isValidMP4Header([]byte("short")) || isValidMP4Header([]byte("\x89PNG\r\n\x1a\n0000")) {
		t.Fatal("expected non-MP4 bytes to fail isValidMP4Header")
	}
	if !isValidMP4Header([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00")) {
		t.Fatal("expected valid MP4 ftyp header")
	}

	var nilPage *Page
	if nilPage.IsRecording() {
		t.Fatal("nil page must not report recording")
	}
	if _, err := nilPage.StartRecording(t.Context(), RecordingOptions{}); err == nil {
		t.Fatal("nil page StartRecording must fail")
	}
	if _, err := nilPage.StopRecording(t.Context()); err == nil {
		t.Fatal("nil page StopRecording must fail")
	}
	nilPage.AbortRecording("ignored")

	var nilSession *ProfileSession
	if nilSession.IsRecordingPage(nil) {
		t.Fatal("nil session must not report recording page")
	}
	if _, err := nilSession.StartRecording(t.Context(), RecordingOptions{}); err == nil {
		t.Fatal("nil session StartRecording must fail")
	}
	if _, err := nilSession.StopRecording(t.Context()); err == nil {
		t.Fatal("nil session StopRecording must fail")
	}
	nilSession.AbortRecording("ignored")

	p := &Page{recording: &screenRecording{startedAt: time.Now()}}
	if !p.IsRecording() {
		t.Fatal("expected active recording on page")
	}
	p.AbortRecording("录屏已被人工接管中断，如需继续请重新开始录屏")
	if p.IsRecording() {
		t.Fatal("expected recording cleared after AbortRecording")
	}
	if _, err := p.StopRecording(t.Context()); err == nil || !strings.Contains(err.Error(), "人工接管中断") {
		t.Fatalf("expected abort reason on first StopRecording, got %v", err)
	}
	if _, err := p.StopRecording(t.Context()); err == nil || !strings.Contains(err.Error(), "当前没有进行中") {
		t.Fatalf("expected clean state after reporting abort once, got %v", err)
	}

	p.cast.Store(&Cast{})
	if _, err := p.StartRecording(t.Context(), RecordingOptions{}); err == nil || !strings.Contains(err.Error(), "人工接管") {
		t.Fatalf("expected screencast conflict guard, got %v", err)
	}
}

func TestNativeScreenRecordingAndTakeoverAbort(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/step2" {
			fmt.Fprint(w, `<title>Step 2</title><body style="margin:0;background:#1f6feb;color:#fff;font:32px sans-serif"><h1 id="step">Step Two</h1></body>`)
			return
		}
		fmt.Fprint(w, `<title>Step 1</title><body style="margin:0;background:#0f172a;color:#fff;font:32px sans-serif"><div id="box" style="width:120px;height:120px;background:#38bdf8;margin:40px"></div><script>let x=0;setInterval(()=>{x=(x+12)%400;document.getElementById('box').style.transform='translateX('+x+'px)';},50);</script></body>`)
	}))
	defer site.Close()

	manager := New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer manager.Close()
	profiles, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()

	session, err := profiles.OpenWorkspace(t.Context(), "b1", site.URL+"/step1")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Finish()

	status, err := session.StartRecording(t.Context(), RecordingOptions{FrameRate: 24})
	if err != nil {
		t.Fatalf("StartRecording failed: %v", err)
	}
	if status.Width != DefaultRecordingWidth || status.Height != DefaultRecordingHeight || status.FrameRate != 24 {
		t.Fatalf("unexpected recording status: %+v", status)
	}
	if !session.IsRecordingPage(session.Page) {
		t.Fatal("expected IsRecordingPage to report true")
	}
	time.Sleep(450 * time.Millisecond)
	if err := session.Page.WorkspaceNavigate(t.Context(), site.URL+"/step2"); err != nil {
		t.Fatalf("WorkspaceNavigate during recording failed: %v", err)
	}
	time.Sleep(450 * time.Millisecond)

	rec, err := session.StopRecording(t.Context())
	if err != nil {
		t.Fatalf("StopRecording failed: %v", err)
	}
	defer rec.Cleanup()
	if session.Page.IsRecording() || session.IsRecordingPage(session.Page) {
		t.Fatal("expected recording cleared after StopRecording")
	}
	video, size, err := rec.Open()
	if err != nil {
		t.Fatalf("open recording: %v", err)
	}
	defer video.Close()
	var header [12]byte
	if _, err := io.ReadFull(video, header[:]); err != nil {
		t.Fatalf("read recording header: %v", err)
	}
	if rec.MIMEType != "video/mp4" || !isValidMP4Header(header[:]) || size < 1024 || rec.Duration <= 0 {
		t.Fatalf("invalid MP4 recording result: mime=%q bytes=%d dur=%v headerOk=%v", rec.MIMEType, size, rec.Duration, isValidMP4Header(header[:]))
	}

	if _, err := session.StartRecording(t.Context(), RecordingOptions{}); err != nil {
		t.Fatalf("second StartRecording failed: %v", err)
	}
	cast, err := session.Page.Start(t.Context())
	if err != nil {
		t.Fatalf("Page.Start takeover failed while recording active: %v", err)
	}
	defer session.Page.Stop(cast)

	if session.Page.IsRecording() || session.IsRecordingPage(session.Page) {
		t.Fatal("expected recording aborted when screencast takeover started")
	}
	select {
	case frame := <-cast.Frames:
		if frame == nil || frame.JPEG == "" {
			t.Fatalf("invalid screencast frame after takeover: %+v", frame)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("screencast frame did not arrive after takeover")
	}
	if _, err := session.StopRecording(t.Context()); err == nil || !strings.Contains(err.Error(), "人工接管中断") {
		t.Fatalf("expected takeover interruption error on StopRecording, got %v", err)
	}
}
