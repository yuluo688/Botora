package host

import (
	"botora/internal/limits"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestGetStatusReturnsSystemMetrics(t *testing.T) {
	ws := t.TempDir()
	st, err := GetStatus(t.Context(), ws)
	if err != nil {
		t.Fatalf("GetStatus failed: %v", err)
	}
	if st.OS != runtime.GOOS || st.Arch != runtime.GOARCH {
		t.Fatalf("unexpected os/arch: %+v", st)
	}
	if st.NumCPU <= 0 || st.PID <= 0 || st.DefaultWorkspace != ws {
		t.Fatalf("unexpected process/cpu info: %+v", st)
	}
	if st.Memory.TotalBytes == 0 || st.Memory.TotalGiB <= 0 {
		t.Fatalf("missing memory status: %+v", st.Memory)
	}
	if st.CPUUsagePercent == nil || *st.CPUUsagePercent < 0 || *st.CPUUsagePercent > 100 {
		t.Fatalf("missing/invalid CPU usage: %v", st.CPUUsagePercent)
	}
	if len(st.Disks) == 0 {
		t.Fatalf("expected at least one disk, got %+v", st.Disks)
	}
	if len(st.TopMemoryProcesses) == 0 || st.TopMemoryProcesses[0].MemoryMB <= 0 {
		t.Fatalf("expected top memory processes, got %+v", st.TopMemoryProcesses)
	}
}

func TestHostFilesReadWriteEditAndSensitivity(t *testing.T) {
	dataDir := t.TempDir()
	ws := filepath.Join(dataDir, "bots", "b1", "workspace")
	if err := os.MkdirAll(ws, 0700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()

	// Relative write goes into Bot workspace and is not sensitive.
	w1, err := WriteFile(t.Context(), ws, "notes/hello.txt", "line1\nline2\nline3\n", "overwrite")
	if err != nil || !w1.Created {
		t.Fatalf("workspace write failed: %+v %v", w1, err)
	}
	if sensitive, _ := IsSensitiveWritePath(dataDir, ws, w1.Path); sensitive {
		t.Fatal("workspace path falsely marked sensitive")
	}

	// Read with offset & limit.
	rd, err := ReadFile(t.Context(), ws, "notes/hello.txt", 2, 1, nil)
	if err != nil || rd.TotalLines != nil || rd.StartLine != 2 || rd.EndLine != 2 || !rd.HasMore || strings.TrimSpace(rd.Content) != "line2" {
		t.Fatalf("unexpected ReadFile result: %+v %v", rd, err)
	}

	// Edit file.
	ed, err := EditFile(t.Context(), ws, "notes/hello.txt", "line2", "line2-updated", false)
	if err != nil || ed.Replacements != 1 {
		t.Fatalf("EditFile failed: %+v %v", ed, err)
	}
	rd2, err := ReadFile(t.Context(), ws, "notes/hello.txt", 1, 10, nil)
	if err != nil || !strings.Contains(rd2.Content, "line2-updated") {
		t.Fatalf("edit did not persist: %+v %v", rd2, err)
	}

	// List outside host directory.
	extFile := filepath.Join(outside, "report.txt")
	if _, err := WriteFile(t.Context(), ws, extFile, "external ok", "create_only"); err != nil {
		t.Fatalf("outside user write failed: %v", err)
	}
	if sensitive, _ := IsSensitiveWritePath(dataDir, ws, extFile); sensitive {
		t.Fatal("normal external directory falsely marked sensitive")
	}
	listRes, err := ListDir(t.Context(), ws, outside, 50)
	if err != nil || len(listRes.Entries) != 1 || listRes.Entries[0].Name != "report.txt" {
		t.Fatalf("ListDir failed: %+v %v", listRes, err)
	}

	// Sensitive paths: Botora internal files, .ssh, system directories.
	if sensitive, _ := IsSensitiveWritePath(dataDir, ws, filepath.Join(dataDir, "botora.sqlite")); !sensitive {
		t.Fatal("botora.sqlite not marked sensitive")
	}
	if sensitive, _ := IsSensitiveWritePath(dataDir, ws, filepath.Join(outside, ".ssh", "authorized_keys")); !sensitive {
		t.Fatal(".ssh not marked sensitive")
	}
	if sensitive, _ := IsSensitiveReadPath(dataDir, ws, filepath.Join(outside, ".env")); !sensitive {
		t.Fatal(".env outside workspace not marked sensitive read")
	}
	if sensitive, _ := IsSensitiveReadPath(dataDir, ws, filepath.Join(outside, "id_rsa")); !sensitive {
		t.Fatal("id_rsa outside workspace not marked sensitive read")
	}
	if sensitive, _ := IsSensitiveReadPath(dataDir, ws, filepath.Join(ws, ".env")); sensitive {
		t.Fatal("Bot workspace .env should remain readable")
	}
	if runtime.GOOS == "windows" {
		if sensitive, _ := IsSensitiveWritePath(dataDir, ws, `C:\Windows\System32\drivers\etc\hosts`); !sensitive {
			t.Fatal("Windows System32 path not marked sensitive")
		}
	} else {
		if sensitive, _ := IsSensitiveWritePath(dataDir, ws, `/etc/hosts`); !sensitive {
			t.Fatal("/etc/hosts not marked sensitive")
		}
	}

	// Binary file detection.
	binPath := filepath.Join(ws, "data.bin")
	if err := os.WriteFile(binPath, []byte{0x01, 0x00, 0x02}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(t.Context(), ws, binPath, 1, 10, nil); err == nil {
		t.Fatal("binary file should be rejected by ReadFile")
	}
}

func TestExecRunsReadOnlyAndHandlesTimeoutAndEnvStripping(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("BOTORA_MODEL_API_KEY", "secret-should-not-leak")
	t.Setenv("BOTORA_UPDATE_GITHUB_TOKEN", "github-token-should-not-leak")

	var cmd string
	if runtime.GOOS == "windows" {
		cmd = `Write-Output "中文输出:${env:BOTORA_MODEL_API_KEY}:${env:BOTORA_UPDATE_GITHUB_TOKEN}:$(Get-Location)"`
	} else {
		cmd = `printf '中文输出:%s:%s:%s\n' "$BOTORA_MODEL_API_KEY" "$BOTORA_UPDATE_GITHUB_TOKEN" "$(pwd)"`
	}
	res, err := Exec(t.Context(), ws, ExecRequest{Command: cmd, TimeoutSeconds: 10})
	if err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if res.ExitCode != 0 || res.TimedOut {
		t.Fatalf("unexpected Exec result: %+v", res)
	}
	if !strings.Contains(res.Stdout, "中文输出:::") || strings.Contains(res.Stdout, "should-not-leak") {
		t.Fatalf("unexpected stdout or leaked secret: %q", res.Stdout)
	}
	resolvedWS, _ := filepath.EvalSymlinks(ws)
	lowerStdout := strings.ToLower(res.Stdout)
	if !strings.Contains(lowerStdout, strings.ToLower(ws)) &&
		(resolvedWS == "" || !strings.Contains(lowerStdout, strings.ToLower(resolvedWS))) {
		t.Fatalf("expected default cwd %q in stdout %q", ws, res.Stdout)
	}

	// Timeout test.
	var sleepCmd string
	if runtime.GOOS == "windows" {
		sleepCmd = `Start-Sleep -Seconds 5`
	} else {
		sleepCmd = `sleep 5`
	}
	timeoutRes, err := Exec(context.Background(), ws, ExecRequest{Command: sleepCmd, TimeoutSeconds: 1})
	if err != nil {
		t.Fatalf("Exec timeout returned error: %v", err)
	}
	if !timeoutRes.TimedOut {
		t.Fatalf("expected TimedOut=true, got %+v", timeoutRes)
	}
}

func TestGlobFilesGrepTextAndHeadTailBuffer(t *testing.T) {
	ws := t.TempDir()
	sub := filepath.Join(ws, "src")
	ignored := filepath.Join(ws, "node_modules", "pkg")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ignored, 0755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(sub, "app.ts")
	f2 := filepath.Join(ws, "README.md")
	fIgnored := filepath.Join(ignored, "lib.ts")
	if err := os.WriteFile(f1, []byte("const port = 8796\nconsole.log('ready')\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("Botora README\nPORT=8796\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fIgnored, []byte("const ignored = 8796\n"), 0644); err != nil {
		t.Fatal(err)
	}

	globRes, err := GlobFiles(t.Context(), ws, "", "**/*.ts", 50)
	if err != nil || globRes.Count != 1 || globRes.Files[0].RelativePath != "src/app.ts" {
		t.Fatalf("unexpected GlobFiles result: %+v %v", globRes, err)
	}

	grepRes, err := GrepText(t.Context(), ws, "", "8796", "*.ts", false, true, 20, nil)
	if err != nil || grepRes.Count != 1 || grepRes.Matches[0].File != "src/app.ts" || grepRes.Matches[0].Line != 1 {
		t.Fatalf("unexpected GrepText result: %+v %v", grepRes, err)
	}
	if _, err := GrepText(t.Context(), ws, f1, "[", "", false, false, 20, nil); err == nil {
		t.Fatal("invalid regex was silently interpreted as literal text")
	}
	if _, err := GrepText(t.Context(), ws, f1, "[", "", false, true, 20, nil); err != nil {
		t.Fatal("literal search should accept '['", err)
	}

	// Head+Tail buffer preserves both start and end when exceeding 16 KiB.
	buf := newHeadTailBuffer()
	headMarker := "HEAD_START_中文\n"
	tailMarker := "\nTAIL_END_中文"
	_, _ = buf.Write([]byte(headMarker))
	_, _ = buf.Write([]byte(strings.Repeat("x", 24<<10)))
	_, _ = buf.Write([]byte(tailMarker))
	rendered, truncated := buf.render()
	if !truncated || !strings.HasPrefix(rendered, headMarker) || !strings.HasSuffix(rendered, tailMarker) || !strings.Contains(rendered, "已省略中间") {
		t.Fatalf("headTailBuffer failed: truncated=%v len=%d", truncated, len(rendered))
	}
}

func TestHostReadStopsAtRequestedRangeAndBoundsLongLine(t *testing.T) {
	ws := t.TempDir()
	path := filepath.Join(ws, "large.txt")
	body := "first\n" + strings.Repeat("你", 256<<10) + "\nlast"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := ReadFile(t.Context(), ws, path, 1, 1, nil)
	if err != nil || first.Content != "first\n" || first.TotalLines != nil || !first.HasMore {
		t.Fatal(first, err)
	}
	long, err := ReadFile(t.Context(), ws, path, 2, 1, nil)
	if err != nil || !long.TruncatedLine || int64(len(long.Content)) > limits.Default().HostReadMaxBytes || !utf8.ValidString(long.Content) {
		t.Fatalf("long line was not bounded: len=%d truncated=%t err=%v", len(long.Content), long.TruncatedLine, err)
	}
	last, err := ReadFile(t.Context(), ws, path, 3, 1, nil)
	if err != nil || last.Content != "last" || last.HasMore || last.TotalLines == nil || *last.TotalLines != 3 {
		t.Fatal(last, err)
	}
}
