//go:build windows

package browser

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"golang.org/x/sys/windows"
)

func TestChromiumClosesOnAbruptParentExit(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	if os.Getenv("BOTORA_CHROME_HELPER") == "1" {
		m := New(context.Background(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Minute)
		m.config.DirectWorkspace = true
		m.config.NativeWorkspace = nativeWorkspaceAvailable()
		m.profile = os.Getenv("BOTORA_CHROME_PROFILE")
		root, err := m.rootContext(t.Context())
		if err != nil {
			os.Exit(2)
		}
		pid := chromedp.FromContext(root).Browser.Process().Pid
		if err := os.WriteFile(os.Getenv("BOTORA_CHROME_PID_FILE"), []byte(strconv.Itoa(pid)), 0600); err != nil {
			os.Exit(3)
		}
		select {}
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "chrome.pid")
	cmd := exec.Command(os.Args[0], "-test.run=^TestChromiumClosesOnAbruptParentExit$")
	cmd.Env = append(os.Environ(), "BOTORA_CHROME_HELPER=1", "BOTORA_CHROME_PROFILE="+filepath.Join(dir, "profile"), "BOTORA_CHROME_PID_FILE="+file)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var data []byte
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		data, _ = os.ReadFile(file)
		if len(data) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal("helper did not launch Chromium", err)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	status, err := windows.WaitForSingleObject(h, 10000)
	if err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("Chromium survived parent exit: %d %v", status, err)
	}
}

func TestBrowserJobClosesOnParentExit(t *testing.T) {
	if os.Getenv("BOTORA_JOB_HELPER") == "1" {
		cmd := exec.Command("ping.exe", "-t", "127.0.0.1")
		if err := cmd.Start(); err != nil {
			os.Exit(2)
		}
		if _, err := ownBrowserProcess(cmd.Process.Pid); err != nil {
			_ = cmd.Process.Kill()
			os.Exit(3)
		}
		if err := os.WriteFile(os.Getenv("BOTORA_JOB_PID_FILE"), []byte(strconv.Itoa(cmd.Process.Pid)), 0600); err != nil {
			os.Exit(4)
		}
		os.Exit(0)
	}
	file := filepath.Join(t.TempDir(), "child.pid")
	cmd := exec.Command(os.Args[0], "-test.run=^TestBrowserJobClosesOnParentExit$")
	cmd.Env = append(os.Environ(), "BOTORA_JOB_HELPER=1", "BOTORA_JOB_PID_FILE="+file)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("helper failed: %v %s", err, out)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return
	} // Already reaped.
	defer windows.CloseHandle(h)
	status, err := windows.WaitForSingleObject(h, uint32((5*time.Second)/time.Millisecond))
	if err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("child survived parent exit: %d %v", status, err)
	}
}
