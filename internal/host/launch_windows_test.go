//go:build windows

package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseWinKeyChordHandlesPlusAndNumpad(t *testing.T) {
	plusOnly, err := parseWinKeyChord("+")
	if err != nil {
		t.Fatalf("parseWinKeyChord(+): %v", err)
	}
	plusWord, err := parseWinKeyChord("plus")
	if err != nil {
		t.Fatalf("parseWinKeyChord(plus): %v", err)
	}
	if len(plusOnly) != 1 || len(plusWord) != 1 || plusOnly[0] != plusWord[0] {
		t.Fatalf("expected '+' (%+v) to match 'plus' (%+v)", plusOnly, plusWord)
	}

	ctrlPlus, err := parseWinKeyChord("Ctrl++")
	if err != nil {
		t.Fatalf("parseWinKeyChord(Ctrl++): %v", err)
	}
	ctrlWord, err := parseWinKeyChord("Ctrl+plus")
	if err != nil {
		t.Fatalf("parseWinKeyChord(Ctrl+plus): %v", err)
	}
	if len(ctrlPlus) != 2 || len(ctrlWord) != 2 || ctrlPlus[0] != ctrlWord[0] || ctrlPlus[1] != ctrlWord[1] {
		t.Fatalf("expected Ctrl++ (%+v) to match Ctrl+plus (%+v)", ctrlPlus, ctrlWord)
	}

	numpad5, err := parseWinKeyChord("numpad5")
	if err != nil {
		t.Fatalf("parseWinKeyChord(numpad5): %v", err)
	}
	if len(numpad5) != 1 || numpad5[0].vk != 0x65 {
		t.Fatalf("expected numpad5 vk=0x65, got %+v", numpad5)
	}
}

func TestFindAppShortcutSkipsUninstallersAndMatchesTarget(t *testing.T) {
	root := t.TempDir()
	qqDir := filepath.Join(root, "Tencent", "QQ")
	if err := os.MkdirAll(qqDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	uninstallPath := filepath.Join(qqDir, "00 Uninstall QQ.lnk")
	readmePath := filepath.Join(qqDir, "01 QQ ReadMe.url")
	realShortcut := filepath.Join(qqDir, "QQ.lnk")
	for _, p := range []string{uninstallPath, readmePath, realShortcut} {
		if err := os.WriteFile(p, []byte("stub"), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	got := findAppShortcut([]string{root}, "QQ")
	if !strings.EqualFold(got, realShortcut) {
		t.Fatalf("expected %q, got %q", realShortcut, got)
	}

	gotExeQuery := findAppShortcut([]string{root}, "qq.exe")
	if !strings.EqualFold(gotExeQuery, realShortcut) {
		t.Fatalf("expected %q for qq.exe query, got %q", realShortcut, gotExeQuery)
	}

	if missing := findAppShortcut([]string{root}, "NonExistentDesktopApp"); missing != "" {
		t.Fatalf("expected empty result for unknown target, got %q", missing)
	}
}

func TestDesktopContextErrorPreservesFallback(t *testing.T) {
	base := errors.New("句柄无效")
	err := desktopContextError(base)
	if err == nil {
		t.Fatal("expected non-nil error")
	}
	if desk := currentThreadDesktopName(); desk != "" && !strings.EqualFold(desk, "Default") {
		if !strings.Contains(err.Error(), desk) {
			t.Fatalf("expected isolated desktop name %q in error %q", desk, err.Error())
		}
		return
	}
	if !errors.Is(err, base) && err.Error() != base.Error() {
		t.Fatalf("expected fallback error %q, got %q", base.Error(), err.Error())
	}
}
