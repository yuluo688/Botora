package tasks

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"botora/internal/host"
	"botora/internal/store"
	"botora/internal/teststore"

	"github.com/cloudwego/eino/components/tool"
)

func desktopToolNames(t *testing.T, a *assistantRun) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	for _, bt := range a.appendHostTools(1, nil) {
		info, err := bt.Info(context.Background())
		if err != nil {
			t.Fatalf("tool.Info error: %v", err)
		}
		names[info.Name] = true
	}
	return names
}

func newHostTestRun(t *testing.T, hostControl string) (*Service, *store.Store, *run, *assistantRun) {
	t.Helper()
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	b, err := db.CreateBot("bot-ctrl", "电脑控制测试", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if hostControl != "" {
		if b, err = db.UpdateBotHostControl(b.ID, hostControl); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SubmitMessage(b.ID, "k1", "control desktop", true, ""); err != nil {
		t.Fatal(err)
	}
	claimed, err := db.Claim(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(t.Context(), db, nil, Options{Interval: time.Hour})
	t.Cleanup(func() { svc.Close() })
	runCtx, cancelRun := context.WithCancel(t.Context())
	t.Cleanup(cancelRun)
	r := &run{
		t:                      claimed,
		opt:                    svc.opt.Load(),
		ctx:                    runCtx,
		cancel:                 cancelRun,
		gen:                    1,
		wake:                   make(chan struct{}, 1),
		approvedHostKeys:       map[string]bool{},
		approvedHostCategories: map[string]bool{},
		closed:                 make(chan struct{}),
	}
	svc.mu.Lock()
	svc.active[claimed.ID] = r
	svc.mu.Unlock()
	t.Cleanup(func() {
		svc.mu.Lock()
		delete(svc.active, claimed.ID)
		svc.mu.Unlock()
	})
	a := &assistantRun{
		s:           svc,
		r:           r,
		runID:       claimed.ID,
		goal:        claimed.Goal,
		hostControl: b.HostControl,
	}
	return svc, db, r, a
}

func TestHostControlModesExposeToolsAndBypassRules(t *testing.T) {
	_, _, _, offRun := newHostTestRun(t, store.HostControlOff)
	if got := desktopToolNames(t, offRun); len(got) != 0 {
		t.Fatalf("host_control=off should hide all host tools, got %v", got)
	}

	_, _, _, stdRun := newHostTestRun(t, store.HostControlStandard)
	expected := []string{
		"get_host_status", "host_list", "host_glob", "host_grep",
		"host_read", "host_write", "host_edit", "host_exec",
		"host_screen", "host_mouse", "host_keyboard", "host_windows",
		"host_launch", "host_clipboard", "host_file_manage", "host_attach_file",
		"host_process", "host_background", "request_host_takeover",
	}
	stdNames := desktopToolNames(t, stdRun)
	for _, name := range expected {
		if !stdNames[name] {
			t.Fatalf("missing host tool %q in standard mode", name)
		}
	}

	stdRun.loginDelivery = "auth"
	if got := desktopToolNames(t, stdRun); len(got) != 0 {
		t.Fatalf("login read run must not expose host tools, got %v", got)
	}
	stdRun.loginDelivery = ""

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "temp.txt")
	if err := os.WriteFile(outsideFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Standard mode pauses for outside-workspace deletion.
	res, err := stdRun.runHostFileManage(t.Context(), hostFileManageInput{Action: "delete", Path: outsideFile})
	if err != nil {
		t.Fatal(err)
	}
	m, ok := res.(map[string]any)
	if !ok || m["waiting_for_user_confirmation"] != true {
		t.Fatalf("expected waiting_for_user_confirmation in standard mode, got %#v", res)
	}
	if _, statErr := os.Stat(outsideFile); statErr != nil {
		t.Fatalf("outsideFile should remain untouched before confirmation: %v", statErr)
	}

	// Full mode deletes regular outside-workspace files directly without confirmation.
	_, dbFull, _, fullRun := newHostTestRun(t, store.HostControlFull)
	outsideFull := filepath.Join(t.TempDir(), "removable.txt")
	if err := os.WriteFile(outsideFull, []byte("bye"), 0o600); err != nil {
		t.Fatal(err)
	}
	resFull, err := fullRun.runHostFileManage(t.Context(), hostFileManageInput{Action: "delete", Path: outsideFull})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := resFull.(host.FileManageResult); !ok {
		t.Fatalf("expected direct FileManageResult in full mode, got %#v", resFull)
	}
	if _, statErr := os.Stat(outsideFull); !os.IsNotExist(statErr) {
		t.Fatalf("expected outsideFull deleted in full mode, statErr=%v", statErr)
	}

	// Even in full mode, Botora internal dataDir files require explicit confirmation.
	internalSecret := filepath.Join(dbFull.DataDir(), "internal-secret.txt")
	if err := os.WriteFile(internalSecret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	resInternal, err := fullRun.runHostFileManage(t.Context(), hostFileManageInput{Action: "delete", Path: internalSecret})
	if err != nil {
		t.Fatal(err)
	}
	mInt, ok := resInternal.(map[string]any)
	if !ok || mInt["waiting_for_user_confirmation"] != true {
		t.Fatalf("internal dataDir delete must still pause in full mode, got %#v", resInternal)
	}

	// Also verify host_attach_file pauses in full mode for internal dataDir files.
	_, dbAttachFull, _, attachFullRun := newHostTestRun(t, store.HostControlFull)
	internalAttach := filepath.Join(dbAttachFull.DataDir(), "attach-secret.txt")
	if err := os.WriteFile(internalAttach, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	resAttach, err := attachFullRun.runHostAttachFile(t.Context(), hostAttachFileInput{Path: internalAttach})
	if err != nil {
		t.Fatal(err)
	}
	mAtt, ok := resAttach.(map[string]any)
	if !ok || mAtt["waiting_for_user_confirmation"] != true {
		t.Fatalf("internal dataDir attach must still pause in full mode, got %#v", resAttach)
	}
}

func TestDesktopGUICategoryApprovalStandardVsFull(t *testing.T) {
	svc, _, r, stdRun := newHostTestRun(t, store.HostControlStandard)

	res, paused, err := stdRun.confirmDesktopGUI(t.Context(), "mouse\x00click\x0010,20", "点击屏幕 (10, 20)", "测试鼠标点击")
	if err != nil || !paused {
		t.Fatalf("expected desktop_gui confirmation pause, paused=%v err=%v", paused, err)
	}
	m, ok := res.(map[string]any)
	if !ok || m["waiting_for_user_confirmation"] != true {
		t.Fatalf("unexpected confirmation response: %#v", res)
	}
	if r.pendingHostApproval == nil || r.pendingHostApproval.Category != "desktop_gui" {
		t.Fatalf("expected pendingHostApproval category=desktop_gui, got %#v", r.pendingHostApproval)
	}
	promptID := r.pendingHostApproval.PromptID
	if _, err := svc.SubmitTaskInput(r.t.ID, r.t.Version, store.UserInputSubmission{
		PromptID:        promptID,
		SelectedOptions: []string{"approve_category"},
	}); err != nil {
		t.Fatalf("SubmitTaskInput approve_category failed: %v", err)
	}

	// Subsequent different desktop GUI key should now pass in the same task run.
	_, paused2, err := stdRun.confirmDesktopGUI(t.Context(), "keyboard\x00abc", "输入文本", "测试键盘")
	if err != nil || paused2 {
		t.Fatalf("expected category approval to allow subsequent desktop_gui action, paused=%v err=%v", paused2, err)
	}

	// Full mode bypasses desktop_gui confirmation completely.
	_, _, _, fullRun := newHostTestRun(t, store.HostControlFull)
	_, pausedFull, err := fullRun.confirmDesktopGUI(t.Context(), "mouse\x00click\x005,5", "点击", "测试")
	if err != nil || pausedFull {
		t.Fatalf("expected full mode to bypass desktop_gui confirmation, paused=%v err=%v", pausedFull, err)
	}
}

func TestHostFileManageAndAttachQuota(t *testing.T) {
	_, _, _, a := newHostTestRun(t, store.HostControlStandard)
	ws := a.botWorkspaceDir()
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := a.runHostFileManage(t.Context(), hostFileManageInput{Action: "mkdir", Path: "sub/dir"}); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	src := filepath.Join(ws, "sub", "dir", "a.txt")
	if err := os.WriteFile(src, []byte("alpha"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.runHostFileManage(t.Context(), hostFileManageInput{Action: "copy", Path: "sub/dir/a.txt", Dest: "sub/dir/b.txt"}); err != nil {
		t.Fatalf("copy failed: %v", err)
	}
	if _, err := a.runHostFileManage(t.Context(), hostFileManageInput{Action: "move", Path: "sub/dir/b.txt", Dest: "sub/dir/c.txt"}); err != nil {
		t.Fatalf("move failed: %v", err)
	}
	statRes, err := a.runHostFileManage(t.Context(), hostFileManageInput{Action: "stat", Path: "sub/dir/c.txt"})
	if err != nil {
		t.Fatalf("stat failed: %v", err)
	}
	if st, ok := statRes.(host.FileManageResult); !ok || !st.Exists || st.Size != 5 {
		t.Fatalf("unexpected stat result: %#v", statRes)
	}
	if _, err := a.runHostFileManage(t.Context(), hostFileManageInput{Action: "delete", Path: "sub", Recursive: true}); err != nil {
		t.Fatalf("delete recursive failed: %v", err)
	}

	// Attach files from outside workspace up to store.MaxChatAttachments (4).
	attachDir := t.TempDir()
	for i := 0; i < store.MaxChatAttachments; i++ {
		p := filepath.Join(attachDir, "file-"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(p, []byte("payload"), 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := a.runHostAttachFile(t.Context(), hostAttachFileInput{Path: p})
		if err != nil {
			t.Fatalf("attach #%d failed: %v", i, err)
		}
		m, _ := res.(map[string]any)
		if m["prepared_for_reply"] != true {
			t.Fatalf("unexpected attach result: %#v", res)
		}
	}
	if a.attachment == nil || len(a.extraAttachments) != store.MaxChatAttachments-1 {
		t.Fatalf("unexpected attachment count: primary=%v extras=%d", a.attachment != nil, len(a.extraAttachments))
	}
	fifth := filepath.Join(attachDir, "file-e.txt")
	if err := os.WriteFile(fifth, []byte("fifth"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.runHostAttachFile(t.Context(), hostAttachFileInput{Path: fifth}); err == nil {
		t.Fatal("expected quota error on 5th attachment")
	}

	// Test duplicate filename and oversized attachment checks on a fresh run.
	_, _, _, fresh := newHostTestRun(t, store.HostControlStandard)
	dupDir := filepath.Join(attachDir, "dup")
	if err := os.MkdirAll(dupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(attachDir, "same.txt")
	f2 := filepath.Join(dupDir, "same.txt")
	_ = os.WriteFile(f1, []byte("1"), 0o600)
	_ = os.WriteFile(f2, []byte("2"), 0o600)
	if _, err := fresh.runHostAttachFile(t.Context(), hostAttachFileInput{Path: f1}); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.runHostAttachFile(t.Context(), hostAttachFileInput{Path: f2}); err == nil {
		t.Fatal("expected duplicate filename error")
	}

	bigPath := filepath.Join(attachDir, "too-big.bin")
	bigFile, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = bigFile.Truncate(store.MaxChatAttachmentBytes + 1)
	_ = bigFile.Close()
	if _, err := fresh.runHostAttachFile(t.Context(), hostAttachFileInput{Path: bigPath}); err == nil {
		t.Fatal("expected >8 MiB rejection")
	}
}

func TestHostProcessAndBackgroundLifecycle(t *testing.T) {
	_, _, _, a := newHostTestRun(t, store.HostControlStandard)

	listRes, err := a.runHostProcess(t.Context(), hostProcessInput{Action: "list", Limit: 20})
	if err != nil {
		t.Fatalf("process list failed: %v", err)
	}
	listMap, ok := listRes.(map[string]any)
	if !ok {
		t.Fatalf("unexpected process list response: %#v", listRes)
	}
	if count, _ := listMap["count"].(int); count <= 0 {
		t.Fatalf("expected non-empty process list, got %#v", listRes)
	}

	// Force full mode so KillProcess runs directly and rejects critical PID <= 4.
	a.hostControl = store.HostControlFull
	if _, err := a.runHostProcess(t.Context(), hostProcessInput{Action: "kill", PID: 4}); err == nil {
		t.Fatal("expected critical PID=4 kill to be rejected")
	}

	cmd := `sh -c "echo bg-ok"`
	if runtime.GOOS == "windows" {
		cmd = "echo bg-ok"
	}
	startRes, err := a.runHostBackground(t.Context(), hostBackgroundInput{Action: "start", Command: cmd})
	if err != nil {
		t.Fatalf("background start failed: %v", err)
	}
	job, ok := startRes.(host.BgJobStatus)
	if !ok || job.JobID == "" {
		t.Fatalf("unexpected start response: %#v", startRes)
	}
	outRes, err := a.runHostBackground(t.Context(), hostBackgroundInput{Action: "output", JobID: job.JobID, WaitSeconds: 5})
	if err != nil {
		t.Fatalf("background output failed: %v", err)
	}
	outSnap, ok := outRes.(host.BgJobStatus)
	if !ok || !strings.Contains(outSnap.Stdout, "bg-ok") {
		t.Fatalf("expected bg-ok in stdout, got %#v", outRes)
	}

	listBg, err := a.runHostBackground(t.Context(), hostBackgroundInput{Action: "list"})
	if err != nil {
		t.Fatalf("background list failed: %v", err)
	}
	if m, _ := listBg.(map[string]any); m["count"] == 0 {
		t.Fatalf("expected background job in list, got %#v", listBg)
	}
}

func TestHostTakeoverPauseAndReleaseResume(t *testing.T) {
	svc, _, r, a := newHostTestRun(t, store.HostControlStandard)

	a.markHostScreenActive(true)
	if err := a.publishNotice(t.Context(), "请手动完成弹窗确认", true); err != nil {
		t.Fatalf("publishNotice waiting failed: %v", err)
	}
	if r.t.State != "waiting_user" {
		t.Fatalf("expected task waiting_user, got %q", r.t.State)
	}
	ws, err := svc.Workspace(r.t.BotID, "owner")
	if err != nil {
		t.Fatalf("Workspace failed: %v", err)
	}
	foundHostPage := false
	for _, p := range ws.Pages {
		if p.ID == host.HostScreenTarget && p.HostDesktop && !p.ReadOnly {
			foundHostPage = true
		}
	}
	if !foundHostPage {
		js, _ := json.Marshal(ws)
		t.Fatalf("expected writable host-desktop page in workspace, got %s", js)
	}

	// Owner takes over then releases desktop control back to the Bot.
	if _, _, err := svc.TakeoverBot(r.t.BotID, r.t.ID, r.t.Version, "owner"); err != nil {
		t.Fatalf("TakeoverBot failed: %v", err)
	}
	resumed, err := svc.ReleaseBot(r.t.BotID, r.t.ID, r.t.Version, "owner")
	if err != nil {
		t.Fatalf("ReleaseBot failed: %v", err)
	}
	if resumed.State != "running" {
		t.Fatalf("expected released task back to running, got %q", resumed.State)
	}
	if !r.hostResumeHandback {
		t.Fatal("expected hostResumeHandback flag set on release")
	}
}

func TestStageCurrentTaskInputsSavesImagesAndFilesForHostControl(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	b, err := db.CreateBot("b-img", "图片处理", "resize")
	if err != nil {
		t.Fatal(err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	imgInfo, err := db.SaveUploadedImage("owner1", "shot.png", "image/png", pngBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	fileInfo, err := db.SaveUploadedFile("owner1", "../bad:name?.bin", "application/octet-stream", []byte{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	submitted, err := db.SubmitMessageWithMedia(b.ID, "owner1", "k-media", "转为1080p", []string{imgInfo.ID}, []string{fileInfo.ID}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := db.Claim(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(t.Context(), db, nil, Options{Interval: time.Hour})
	defer svc.Close()

	runCtx, cancelRun := context.WithCancel(t.Context())
	defer cancelRun()
	r := &run{t: claimed, opt: svc.opt.Load(), ctx: runCtx, cancel: cancelRun}
	a := &assistantRun{s: svc, r: r, runID: claimed.ID, hostControl: store.HostControlStandard}

	note := a.stageCurrentTaskInputs(submitted, false, true, true)
	if !strings.Contains(note, "shot.png") || !strings.Contains(note, "bad_name_.bin") {
		t.Fatalf("expected staged file paths in runtime note, got %q", note)
	}
	prefix := claimed.ID[:8]
	stagedImgPath := filepath.Join(a.botWorkspaceDir(), "inputs", prefix, "shot.png")
	gotBytes, err := os.ReadFile(stagedImgPath)
	if err != nil || !bytes.Equal(gotBytes, pngBuf.Bytes()) {
		t.Fatalf("staged image mismatch: err=%v len=%d", err, len(gotBytes))
	}

	// Workspace access is available independently of host control.
	a.hostControl = store.HostControlOff
	if got := a.stageCurrentTaskInputs(submitted, false, true, true); got != note {
		t.Fatalf("expected the same workspace paths when host_control=off, got %q", got)
	}
}

func TestHostToolsWarnAgainstReplacingBuiltInBrowser(t *testing.T) {
	_, _, _, stdRun := newHostTestRun(t, store.HostControlStandard)
	infos := map[string]string{}
	targetDescs := map[string]string{}
	for _, bt := range stdRun.appendHostTools(1, nil) {
		info, err := bt.Info(t.Context())
		if err != nil {
			t.Fatalf("tool.Info error: %v", err)
		}
		infos[info.Name] = info.Desc
		if info.ParamsOneOf != nil {
			if sc, err := info.ParamsOneOf.ToJSONSchema(); err == nil && sc != nil && sc.Properties != nil {
				if prop, ok := sc.Properties.Get("target"); ok && prop != nil {
					targetDescs[info.Name] = prop.Description
				}
			}
		}
	}
	if !strings.Contains(infos["host_launch"], "not a browser/URL") {
		t.Fatalf("host_launch description should exclude browsers/URLs by default: %q", infos["host_launch"])
	}
	if strings.Contains(targetDescs["host_launch"], "URL") {
		t.Fatalf("host_launch target schema should not invite URLs: %q", targetDescs["host_launch"])
	}
	if !strings.Contains(infos["request_host_takeover"], "request_browser_takeover") {
		t.Fatalf("request_host_takeover description should defer web takeover to request_browser_takeover: %q", infos["request_host_takeover"])
	}
}

var _ tool.InvokableTool
