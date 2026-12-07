package host

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFileManageOpsAndSensitivity(t *testing.T) {
	dataDir := t.TempDir()
	ws := filepath.Join(dataDir, "bots", "b1", "workspace")
	if err := os.MkdirAll(ws, 0755); err != nil {
		t.Fatal(err)
	}

	// Mkdir + Copy + Move + Stat + Delete
	sub, err := Mkdir(t.Context(), ws, "docs/sub")
	if err != nil || !sub.IsDir || !sub.Exists {
		t.Fatalf("Mkdir failed: %+v %v", sub, err)
	}
	srcFile := filepath.Join(ws, "docs", "sub", "note.txt")
	if err := os.WriteFile(srcFile, []byte("hello-host"), 0644); err != nil {
		t.Fatal(err)
	}
	cp, err := CopyPath(t.Context(), ws, "docs/sub", "docs/copy_sub", false, nil)
	if err != nil || cp.Items < 2 {
		t.Fatalf("CopyPath dir failed: %+v %v", cp, err)
	}
	mv, err := MovePath(t.Context(), ws, "docs/copy_sub/note.txt", "docs/moved.txt", false, nil)
	if err != nil || !mv.Exists {
		t.Fatalf("MovePath failed: %+v %v", mv, err)
	}
	st, err := StatPath(t.Context(), ws, "docs/moved.txt")
	if err != nil || !st.Exists || st.Size != 10 {
		t.Fatalf("StatPath failed: %+v %v", st, err)
	}
	// docs/sub still contains note.txt so non-recursive delete must fail.
	if _, err := DeletePath(t.Context(), ws, "docs/sub", false); err == nil {
		t.Fatal("expected non-empty dir delete without recursive=true to fail")
	}
	if _, err := DeletePath(t.Context(), ws, "docs/sub", true); err != nil {
		t.Fatalf("recursive delete failed: %v", err)
	}
	if _, err := DeletePath(t.Context(), ws, "docs/copy_sub", false); err != nil {
		t.Fatalf("empty dir delete failed: %v", err)
	}
	if _, err := DeletePath(t.Context(), ws, ws, true); err == nil {
		t.Fatal("deleting Bot workspace root must be rejected")
	}

	// Sensitive read detection protects Botora internal state and credentials.
	if sens, _ := IsSensitiveReadPath(dataDir, ws, filepath.Join(dataDir, ".application-key")); !sens {
		t.Fatal(".application-key must be marked sensitive read")
	}
	if sens, _ := IsSensitiveReadPath(dataDir, ws, filepath.Join(ws, "docs", "moved.txt")); sens {
		t.Fatal("workspace file falsely marked sensitive read")
	}
}

func TestProcessesAndSelfProtection(t *testing.T) {
	procs, err := ListProcesses(t.Context(), "", "memory", 10)
	if err != nil || len(procs) == 0 {
		t.Fatalf("ListProcesses failed: len=%d err=%v", len(procs), err)
	}
	if _, err := KillProcess(t.Context(), os.Getpid(), "", true); err == nil {
		t.Fatal("must refuse to kill Botora itself")
	}
	if _, err := KillProcess(t.Context(), 4, "", true); err == nil {
		t.Fatal("must refuse to kill core system PID <= 4")
	}
}

func TestFileOperationsRejectCaseAliases(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "Store")
	alias := filepath.Join(dir, "STORE")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(alias); os.IsNotExist(err) {
		t.Skip("requires a case-insensitive volume")
	} else if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(data, "Note.txt")
	if err := os.WriteFile(src, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(alias, "NOTE.TXT")
	if !IsBotoraDataPath(data, "", dst) {
		t.Fatal("data directory alias was not recognized")
	}
	if _, err := CopyPath(t.Context(), dir, src, dst, true, nil); err == nil {
		t.Fatal("copy accepted an alias of its source")
	}
	if _, err := MovePath(t.Context(), dir, src, dst, true, nil); err == nil {
		t.Fatal("move accepted an alias of its source")
	}
	if text, err := os.ReadFile(src); err != nil || string(text) != "content" {
		t.Fatalf("copy or move changed the source: %q %v", text, err)
	}
}

func TestBackgroundManagerStartPollAndStop(t *testing.T) {
	ws := t.TempDir()
	mgr := NewBgManager()
	defer mgr.CloseAll()

	var cmd string
	if runtime.GOOS == "windows" {
		cmd = `Write-Output "bg-ready"; Start-Sleep -Seconds 30`
	} else {
		cmd = `echo "bg-ready"; sleep 30`
	}
	job, err := mgr.Start(t.Context(), "b1", cmd, ws)
	if err != nil || job.JobID == "" || !job.Running || job.PID <= 0 {
		t.Fatalf("BgManager.Start failed: %+v %v", job, err)
	}

	// Allow for a cold shell startup on busy CI runners while checking live output.
	pollCtx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	out := job
	for {
		current, err := mgr.Output(pollCtx, "b1", job.JobID, 1)
		if err != nil {
			t.Fatalf("waiting for background stdout: %v (last status: %+v)", err, out)
		}
		out = current
		if !out.Running {
			t.Fatalf("background job exited before its live output was observed: %+v", out)
		}
		if strings.Contains(out.Stdout, "bg-ready") {
			break
		}
	}

	listed := mgr.List("b1")
	if len(listed) != 1 || listed[0].JobID != job.JobID {
		t.Fatalf("unexpected BgManager.List: %+v", listed)
	}

	if len(mgr.List("b2")) != 0 {
		t.Fatal("another Bot can list this job")
	}
	if _, err := mgr.Output(t.Context(), "b2", job.JobID, 0); err == nil {
		t.Fatal("another Bot can read this job")
	}
	if _, err := mgr.Stop("b2", job.JobID); err == nil {
		t.Fatal("another Bot can stop this job")
	}
	stopped, err := mgr.Stop("b1", job.JobID)
	if err != nil || stopped.Running {
		t.Fatalf("BgManager.Stop failed: %+v %v", stopped, err)
	}
}

func TestMoveRejectsOverwritingSourceAncestor(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "keep")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(parent, "source.txt")
	if err := os.WriteFile(source, []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := MovePath(t.Context(), dir, source, parent, true, nil); err == nil {
		t.Fatal("move accepted the source's ancestor as target")
	}
	if data, err := os.ReadFile(source); err != nil || string(data) != "retained" {
		t.Fatalf("original file was not kept: %q %v", data, err)
	}
}

func TestEncodeCapturedImageScalingAndValidation(t *testing.T) {
	if _, err := MouseControl(t.Context(), MouseRequest{Action: "invalid"}); err == nil {
		t.Fatal("expected invalid mouse action error")
	}
	if _, err := KeyboardControl(t.Context(), KeyboardRequest{Action: "type", Text: ""}); err == nil {
		t.Fatal("expected empty text error")
	}
	if _, err := CaptureScreen(t.Context(), CaptureScreenRequest{Width: 100}); err == nil {
		t.Fatal("expected mismatched crop width/height error")
	}

	src := image.NewRGBA(image.Rect(0, 0, 1600, 900))
	for y := 0; y < 900; y++ {
		for x := 0; x < 1600; x++ {
			src.SetRGBA(x, y, color.RGBA{20, 100, 180, 255})
		}
	}
	res, err := encodeCapturedImage(src, 100, 50, 500, 300, true, 800, 80, nil)
	if err != nil {
		t.Fatalf("encodeCapturedImage failed: %v", err)
	}
	if res.ImageWidth != 800 || res.ImageHeight != 450 || res.CaptureWidth != 1600 || res.CaptureHeight != 900 {
		t.Fatalf("unexpected capture dimensions: %+v", res)
	}
	if res.ScaleX != 2 || res.ScaleY != 2 || res.OriginX != 100 || res.OriginY != 50 {
		t.Fatalf("unexpected scale/origin: %+v", res)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(res.JPEG))
	if err != nil || cfg.Width != 800 || cfg.Height != 450 {
		t.Fatalf("invalid JPEG output: %+v %v", cfg, err)
	}

	if runtime.GOOS == "windows" {
		info, err := GetScreenInfo(t.Context())
		if err != nil {
			t.Skipf("interactive desktop unavailable in test environment: %v", err)
		}
		if len(info.Displays) == 0 || info.VirtualWidth <= 0 || info.VirtualHeight <= 0 {
			t.Fatalf("invalid ScreenInfo: %+v", info)
		}
		shot, err := CaptureScreen(t.Context(), CaptureScreenRequest{MaxWidth: 1280, Quality: 70, IncludeCursor: true})
		if err != nil {
			t.Skipf("desktop capture unavailable (locked/headless): %v", err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(shot.JPEG))
		if err != nil || cfg.Width != shot.ImageWidth || cfg.Height != shot.ImageHeight || shot.ScaleX <= 0 {
			t.Fatalf("invalid captured JPEG: cfg=%+v shot=%+v err=%v", cfg, shot, err)
		}
		if _, err := ListWindows(t.Context(), "", true); err != nil {
			t.Fatalf("ListWindows failed: %v", err)
		}
	}
}

func TestEncodeCapturedAreaUsesLogicalCoordinates(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 400))
	area := image.Rect(-100, 20, 300, 220)
	res, err := encodeCapturedArea(img, area, 20, 110, true, 600, 80, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.OriginX != -100 || res.OriginY != 20 || res.CaptureWidth != 400 || res.CaptureHeight != 200 {
		t.Fatalf("unexpected logical area: %+v", res)
	}
	if res.ImageWidth != 600 || res.ImageHeight != 300 || res.ScaleX != 0.6667 || res.ScaleY != 0.6667 {
		t.Fatalf("unexpected image size or scaling: %+v", res)
	}
	if got := img.RGBAAt(240, 180); got != (color.RGBA{R: 255, G: 68, B: 58, A: 255}) {
		t.Fatalf("cursor marker did not use the backing pixel coordinates: %v", got)
	}
}

func TestControlWindowRejectsInvalidActionBeforeLookup(t *testing.T) {
	if _, err := ControlWindow(t.Context(), WindowActionRequest{Action: "bogus", Title: "Missing"}); err == nil || !strings.Contains(err.Error(), "未知的窗口操作") {
		t.Fatalf("expected invalid action error before window lookup, got %v", err)
	}
	if _, err := ControlWindow(t.Context(), WindowActionRequest{Action: "move_resize", Title: "Missing"}); err == nil || !strings.Contains(err.Error(), "正数 width 和 height") {
		t.Fatalf("expected move_resize size validation before lookup, got %v", err)
	}
}
