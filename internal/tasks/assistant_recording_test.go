package tasks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/tools"
	"github.com/cloudwego/eino/components/tool"
)

func assistantToolMap(t *testing.T, a *assistantRun) map[string]tool.InvokableTool {
	t.Helper()
	out := make(map[string]tool.InvokableTool)
	for _, base := range a.tools(a.r.gen) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		out[info.Name] = base.(tool.InvokableTool)
	}
	return out
}

func TestRecordingToolsRegistrationAndPolicies(t *testing.T) {
	a := newTestAssistant(t)
	a.s.browser = new(browser.Manager)
	a.r.opt.WorkspaceProfiles = new(browser.Profiles)

	registered := assistantToolMap(t, a)
	for _, name := range []string{"start_browser_recording", "stop_browser_recording"} {
		inv, ok := registered[name]
		if !ok {
			t.Fatalf("missing browser recording tool %s", name)
		}
		info, err := inv.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		meta := tools.DefaultMetaForTool(name, info.Desc)
		if !meta.Core || meta.Category != "browser" || meta.ReadOnly {
			t.Fatalf("unexpected tool registry metadata for %s: %+v", name, meta)
		}
	}

	if got := toolPolicies["start_browser_recording"]; !got.needsObservedPage || !got.checkpointsWorkspace {
		t.Fatalf("unexpected start_browser_recording policy: %+v", got)
	}
	if got := toolPolicies["stop_browser_recording"]; got.needsObservedPage || !got.checkpointsWorkspace {
		t.Fatalf("unexpected stop_browser_recording policy: %+v", got)
	}

	out, err := registered["start_browser_recording"].InvokableRun(t.Context(), `{}`)
	if err != nil || !strings.Contains(out, "请先调用 open_browser_workspace") {
		t.Fatalf("expected missing browser error from start_browser_recording, got %q err=%v", out, err)
	}
	out, err = registered["stop_browser_recording"].InvokableRun(t.Context(), `{}`)
	if err != nil || !strings.Contains(out, "请先打开 Bot 浏览器") {
		t.Fatalf("expected missing browser error from stop_browser_recording, got %q err=%v", out, err)
	}

	a.workspaceNeedsInspection = true
	out, err = registered["start_browser_recording"].InvokableRun(t.Context(), `{}`)
	if err != nil || !strings.Contains(out, "先调用 inspect_browser_workspace") {
		t.Fatalf("expected inspect fence on start_browser_recording, got %q err=%v", out, err)
	}
	out, err = registered["stop_browser_recording"].InvokableRun(t.Context(), `{}`)
	if err != nil || !strings.Contains(out, "请先打开 Bot 浏览器") {
		t.Fatalf("expected stop_browser_recording not fenced by inspect gate, got %q err=%v", out, err)
	}
}

func TestSanitizeRecordingFilenameAndWorkspaceSave(t *testing.T) {
	fixedNow := time.Date(2026, 12, 3, 14, 15, 16, 0, time.UTC)

	cases := []struct {
		raw  string
		want string
	}{
		{"", "recording-20261203-141516.mp4"},
		{"   ", "recording-20261203-141516.mp4"},
		{"Demo Flow.MP4", "Demo-Flow.mp4"},
		{"login_check.webm", "login_check.mp4"},
		{"中文录屏演示.mp4", "recording-20261203-141516.mp4"},
		{"step 01! demo", "step-01-demo.mp4"},
	}
	for _, tc := range cases {
		got, err := sanitizeRecordingFilename(tc.raw, fixedNow)
		if err != nil {
			t.Fatalf("sanitizeRecordingFilename(%q) unexpected error: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("sanitizeRecordingFilename(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	for _, bad := range []string{"../escape.mp4", "sub/demo.mp4", `a\b.mp4`, "bad\x00.mp4"} {
		var inputErr *toolInputError
		if _, err := sanitizeRecordingFilename(bad, fixedNow); !errors.As(err, &inputErr) {
			t.Fatalf("expected toolInputError for %q, got %v", bad, err)
		}
	}

	a := newTestAssistant(t)
	sample1 := []byte("\x00\x00\x00\x18ftypisomdemo1")
	sample2 := []byte("\x00\x00\x00\x18ftypisomdemo2")

	rel1, name1, err := a.saveRecordingToWorkspace("flow.mp4", bytes.NewReader(sample1), int64(len(sample1)))
	if err != nil {
		t.Fatalf("first saveRecordingToWorkspace failed: %v", err)
	}
	if rel1 != "recordings/flow.mp4" || name1 != "flow.mp4" {
		t.Fatalf("unexpected first save path: %q %q", rel1, name1)
	}

	rel2, name2, err := a.saveRecordingToWorkspace("flow.mp4", bytes.NewReader(sample2), int64(len(sample2)))
	if err != nil {
		t.Fatalf("second saveRecordingToWorkspace failed: %v", err)
	}
	if rel2 != "recordings/flow-2.mp4" || name2 != "flow-2.mp4" {
		t.Fatalf("unexpected disambiguated save path: %q %q", rel2, name2)
	}

	got1, err := a.s.db.DownloadWorkspaceFile(a.r.t.BotID, rel1)
	if err != nil || !bytes.Equal(got1, sample1) {
		t.Fatalf("first recording overwritten or unreadable: err=%v got=%x", err, got1)
	}
	got2, err := a.s.db.DownloadWorkspaceFile(a.r.t.BotID, rel2)
	if err != nil || !bytes.Equal(got2, sample2) {
		t.Fatalf("second recording unreadable: err=%v got=%x", err, got2)
	}

	maxCount := a.s.Limits().BotAttachmentMaxCount
	for i := 0; i < maxCount; i++ {
		if err := a.appendReplyAttachment(fmt.Sprintf("rec-%d.mp4", i+1), sample1); err != nil {
			t.Fatalf("appendReplyAttachment #%d failed: %v", i+1, err)
		}
	}
	if err := a.appendReplyAttachment("rec-overflow.mp4", sample1); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%d 个文件", maxCount)) {
		t.Fatalf("expected %d-attachment limit error, got %v", maxCount, err)
	}
}

func TestWorkspaceBrowserRecordingEndToEnd(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}

	a := newTestAssistant(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/step2" {
			fmt.Fprint(w, `<title>Recorded Step 2</title><body style="margin:0;background:#166534;color:#fff;font:32px sans-serif"><h1>Finished</h1></body>`)
			return
		}
		fmt.Fprint(w, `<title>Recorded Step 1</title><body style="margin:0;background:#1e293b;color:#fff;font:32px sans-serif"><div id="mover" style="width:100px;height:100px;background:#38bdf8"></div><script>let x=0;setInterval(()=>{x=(x+15)%360;document.getElementById('mover').style.transform='translateX('+x+'px)';},50);</script></body>`)
	}))
	defer site.Close()

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	manager := browser.New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	a.s.browser = manager
	a.r.opt.WorkspaceProfiles = profiles
	defer a.close()

	registered := assistantToolMap(t, a)

	openArgs1, _ := json.Marshal(map[string]string{"target": site.URL + "/step1"})
	if _, err := registered["open_browser_workspace"].InvokableRun(t.Context(), string(openArgs1)); err != nil {
		t.Fatalf("open_browser_workspace step1 failed: %v", err)
	}

	startOut, err := registered["start_browser_recording"].InvokableRun(t.Context(), `{"frame_rate":24}`)
	if err != nil {
		t.Fatalf("start_browser_recording failed: %v", err)
	}
	var startRes struct {
		Recording bool   `json:"recording"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		FrameRate int    `json:"frame_rate"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal([]byte(startOut), &startRes); err != nil || !startRes.Recording || startRes.Width == 0 || startRes.Height == 0 || startRes.FrameRate != 24 {
		t.Fatalf("unexpected start_browser_recording result: %s (%v)", startOut, err)
	}

	time.Sleep(450 * time.Millisecond)
	openArgs2, _ := json.Marshal(map[string]string{"target": site.URL + "/step2"})
	if _, err := registered["open_browser_workspace"].InvokableRun(t.Context(), string(openArgs2)); err != nil {
		t.Fatalf("open_browser_workspace step2 failed: %v", err)
	}
	time.Sleep(450 * time.Millisecond)

	stopOut, err := registered["stop_browser_recording"].InvokableRun(t.Context(), `{"name":"demo-flow.mp4"}`)
	if err != nil {
		t.Fatalf("stop_browser_recording failed: %v", err)
	}
	var stopRes struct {
		Saved           bool   `json:"saved"`
		WorkspacePath   string `json:"workspace_path"`
		Name            string `json:"name"`
		MIMEType        string `json:"mime_type"`
		Size            int    `json:"size"`
		AttachedOnReply bool   `json:"attached_on_reply"`
		Error           string `json:"error"`
	}
	if err := json.Unmarshal([]byte(stopOut), &stopRes); err != nil || !stopRes.Saved || stopRes.WorkspacePath != "recordings/demo-flow.mp4" || stopRes.Name != "demo-flow.mp4" || stopRes.MIMEType != "video/mp4" || stopRes.Size < 1024 || !stopRes.AttachedOnReply {
		t.Fatalf("unexpected stop_browser_recording result: %s (%v)", stopOut, err)
	}

	entries, err := a.s.db.ListWorkspaceFiles("b1", "recordings")
	if err != nil || len(entries) != 1 || entries[0].Name != "demo-flow.mp4" {
		t.Fatalf("expected recordings/demo-flow.mp4 in workspace, got %+v err=%v", entries, err)
	}
	wsData, err := a.s.db.DownloadWorkspaceFile("b1", "recordings/demo-flow.mp4")
	if err != nil || len(wsData) != stopRes.Size || !bytes.Equal(wsData[4:8], []byte("ftyp")) {
		t.Fatalf("workspace recording invalid: len=%d want=%d err=%v", len(wsData), stopRes.Size, err)
	}

	if !a.s.finishAssistantGeneration(a, a.r.gen, "已完成操作并附上录屏。", nil) || a.r.t.State != "succeeded" {
		t.Fatalf("finishAssistantGeneration did not succeed: %+v", a.r.t)
	}

	att, err := a.s.db.ChatAttachment("b1", a.r.t.ID)
	if err != nil || att.Name != "demo-flow.mp4" || !bytes.Equal(att.Data, wsData) {
		t.Fatalf("expected reply attachment matching workspace recording, got name=%q len=%d err=%v", att.Name, len(att.Data), err)
	}

	unified, err := a.s.db.AllUnifiedFiles("b1")
	if err != nil {
		t.Fatalf("AllUnifiedFiles failed: %v", err)
	}
	videoCount := 0
	for _, item := range unified {
		if item.Name == "demo-flow.mp4" && item.Kind == "video" && strings.Contains(item.PreviewURL, "inline=1") {
			videoCount++
		}
	}
	if videoCount < 2 {
		t.Fatalf("expected workspace + reply attachment video entries in unified files, got %+v", unified)
	}
}
