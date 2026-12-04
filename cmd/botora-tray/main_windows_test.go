package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"botora/internal/launcher"
	"golang.org/x/sys/windows"
)

const testOrigin = "http://127.0.0.1:8798"

func TestMain(m *testing.M) {
	if os.Getenv("BOTORA_TEST_TRAY_CHILD") != "1" {
		os.Exit(m.Run())
	}
	console, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow").Call()
	if console != 0 {
		visible, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("IsWindowVisible").Call(console)
		if visible != 0 {
			fmt.Fprintln(os.Stderr, "the tray child opened a visible console")
			os.Exit(1)
		}
	}
	if len(os.Args) != 3 || os.Args[1] != "serve" || os.Args[2] != "-"+launcher.PipeFlag {
		fmt.Fprintln(os.Stderr, "the tray child received unexpected arguments")
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(launcher.Ready{Origin: testOrigin}); err != nil {
		os.Exit(1)
	}
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestTrayBackendStartsWithoutConsoleAndStopsOnEOF(t *testing.T) {
	t.Setenv("BOTORA_TEST_TRAY_CHILD", "1")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "botora.exe"), program, 0700); err != nil {
		t.Fatal(err)
	}
	server, err := startBackend(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer server.input.Close()
	select {
	case message := <-server.ready:
		if message.err != nil || message.origin != testOrigin {
			_ = server.input.Close()
			select {
			case err := <-server.exited:
				t.Fatalf("unexpected startup message %q: %v, process status %v, %s", message.origin, message.err, err, server.stderr.data)
			case <-time.After(5 * time.Second):
				t.Fatalf("unexpected startup message %q: %v", message.origin, message.err)
			}
		}
	case err := <-server.exited:
		t.Fatalf("backend stopped before notifying the tray: %v %s", err, server.stderr.data)
	case <-time.After(5 * time.Second):
		t.Fatal("backend did not notify the tray")
	}
	if err := server.input.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-server.exited:
		if err != nil {
			t.Fatalf("backend didn't stop cleanly: %v %s", err, server.stderr.data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("backend ignored launcher input closure")
	}
}

func TestTrayValidOriginAcceptsTailscaleAndRejectsLAN(t *testing.T) {
	for _, tc := range []struct {
		origin string
		want   bool
	}{
		{"http://127.0.0.1:8787", true},
		{"http://[::1]:8787", true},
		{"https://botora.tail123.ts.net", true},
		{"http://100.64.5.9:8787", true},
		{"http://[fd7a:115c:a1e0::1]:8787", true},
		{"http://botora.tail123.ts.net", true},
		{"http://192.168.1.50:8787", false},
		{"http://example.com", false},
		{"http://127.0.0.1:8787/", false},
	} {
		if got := validOrigin(tc.origin); got != tc.want {
			t.Errorf("validOrigin(%q) = %t, want %t", tc.origin, got, tc.want)
		}
	}
}
