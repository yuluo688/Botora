package host

import (
	"slices"
	"testing"
)

func TestDarwinKeyChordParsingAndModifiers(t *testing.T) {
	parsed, err := darwinParseKeyChord("Cmd+C")
	if err != nil {
		t.Fatalf("Cmd+C failed: %v", err)
	}
	if parsed.Code != 8 || parsed.Flags != darwinCmdMask || parsed.IsModifier || len(parsed.Modifiers) != 1 || parsed.Modifiers[0].Code != 55 {
		t.Fatalf("unexpected Cmd+C parse: %+v", parsed)
	}

	spaceLiteral, err := darwinParseKeyChord(" ")
	if err != nil || spaceLiteral.Code != 49 || spaceLiteral.Flags != 0 {
		t.Fatalf("space literal failed: %+v %v", spaceLiteral, err)
	}

	modOnly, err := darwinParseKeyChord("Cmd")
	if err != nil || !modOnly.IsModifier || modOnly.Code != 55 || modOnly.SelfMask != darwinCmdMask || modOnly.Flags != 0 {
		t.Fatalf("standalone Cmd failed: %+v %v", modOnly, err)
	}

	comboMod, err := darwinParseKeyChord("Ctrl+Shift")
	if err != nil || !comboMod.IsModifier || comboMod.Code != 56 || comboMod.SelfMask != darwinShiftMask || comboMod.Flags != darwinCtrlMask {
		t.Fatalf("Ctrl+Shift modifier failed: %+v %v", comboMod, err)
	}

	cmdPlus, err := darwinParseKeyChord("Cmd++")
	if err != nil || cmdPlus.Code != 24 || cmdPlus.Flags != (darwinCmdMask|darwinShiftMask) || len(cmdPlus.Modifiers) != 2 {
		t.Fatalf("Cmd++ failed: %+v %v", cmdPlus, err)
	}

	for _, name := range []string{"Insert", "F13", "F20", "numpad5", "numpadenter", "minus", "equal", "RCmd"} {
		if _, err := darwinParseKeyChord(name); err != nil {
			t.Fatalf("expected %q to be supported, got: %v", name, err)
		}
	}

	if _, err := darwinParseKeyChord("UnknownMod+A"); err == nil {
		t.Fatal("expected invalid modifier error")
	}
	if _, err := darwinParseKeyChord("Cmd+NonExistentKey"); err == nil {
		t.Fatal("expected unknown key error")
	}
}

func TestDarwinMouseBoundsScrollAndButtonValidation(t *testing.T) {
	displays := []DisplayInfo{
		{Index: 0, Primary: true, X: 0, Y: 0, Width: 1512, Height: 982, WorkX: 0, WorkY: 25, WorkWidth: 1512, WorkHeight: 900},
		{Index: 1, Primary: false, X: -1920, Y: 0, Width: 1920, Height: 1080, WorkX: -1920, WorkY: 25, WorkWidth: 1920, WorkHeight: 1055},
	}

	if !darwinPointInDisplays(500, 300, displays) || !darwinPointInDisplays(-1000, 500, displays) || !darwinPointInDisplays(-500, 1050, displays) {
		t.Fatal("expected points inside primary or left monitor to be valid")
	}
	if darwinPointInDisplays(2000, 500, displays) || darwinPointInDisplays(500, 1000, displays) || darwinPointInDisplays(-500, 1100, displays) {
		t.Fatal("expected out-of-monitor coordinates to be rejected")
	}

	if btn, err := darwinNormalizeMouseButton(""); err != nil || btn != "left" {
		t.Fatalf("unexpected default button: %q %v", btn, err)
	}
	if btn, err := darwinNormalizeMouseButton("RIGHT"); err != nil || btn != "right" {
		t.Fatalf("unexpected right button: %q %v", btn, err)
	}
	if _, err := darwinNormalizeMouseButton("side"); err == nil {
		t.Fatal("expected invalid mouse button error")
	}

	if got := darwinScrollLines(0); got != 0 {
		t.Fatalf("scroll(0) = %d, want 0", got)
	}
	if got := darwinScrollLines(-3); got != -3 {
		t.Fatalf("scroll(-3) = %d, want -3", got)
	}
	if got := darwinScrollLines(360); got != 3 {
		t.Fatalf("scroll(360) = %d, want 3", got)
	}
	if got := darwinScrollLines(-50); got != -1 {
		t.Fatalf("scroll(-50) = %d, want -1", got)
	}
	if got := darwinScrollLines(5000); got != 20 {
		t.Fatalf("scroll(5000) = %d, want 20", got)
	}
}

func TestDarwinWindowSelectionAndWorkArea(t *testing.T) {
	windows := []WindowInfo{
		{HWND: "101", PID: 42, ProcessName: "Finder", Title: "", X: 0, Y: 0, Width: 100, Height: 40, Minimized: false},
		{HWND: "102", PID: 42, ProcessName: "Finder", Title: "Downloads", X: 200, Y: 120, Width: 900, Height: 600, Active: false, Minimized: false},
		{HWND: "103", PID: 42, ProcessName: "Finder", Title: "Documents", X: 200, Y: 120, Width: 900, Height: 600, Active: true, Minimized: false},
	}

	matches, pidIdx, err := darwinSelectWindowCandidates(windows, WindowActionRequest{ProcessName: "Finder"})
	if err != nil {
		t.Fatalf("select by process failed: %v", err)
	}
	if matches[0].HWND != "103" || pidIdx != 2 {
		t.Fatalf("expected active titled window 103 at samePIDIndex 2, got %+v pidIdx=%d", matches[0], pidIdx)
	}

	exact, pidIdx2, err := darwinSelectWindowCandidates(windows, WindowActionRequest{HWND: "102"})
	if err != nil || exact[0].HWND != "102" || pidIdx2 != 1 {
		t.Fatalf("select by hwnd 102 failed: matches=%+v pidIdx=%d err=%v", exact, pidIdx2, err)
	}

	displays := []DisplayInfo{
		{Index: 0, X: 0, Y: 0, Width: 1440, Height: 900, WorkX: 0, WorkY: 25, WorkWidth: 1440, WorkHeight: 820},
		{Index: 1, X: 1440, Y: 0, Width: 1920, Height: 1080, WorkX: 1440, WorkY: 25, WorkWidth: 1920, WorkHeight: 1055},
	}
	area, ok := darwinWorkAreaForWindow(WindowInfo{X: 1600, Y: 100, Width: 800, Height: 600}, displays)
	if !ok || area.Index != 1 || area.WorkX != 1440 {
		t.Fatalf("expected display 1 work area, got %+v ok=%v", area, ok)
	}
}

func TestDarwinDFParsingEnvAndURIHandling(t *testing.T) {
	dfSample := `Filesystem 1024-blocks Used Available Capacity Mounted on
/dev/disk3s1s1 482797652 10852348 125432100 8% /
devfs 205 205 0 100% /dev
/dev/disk3s6 482797652 2097156 125432100 2% /System/Volumes/VM
/dev/disk3s2 482797652 6789012 125432100 6% /System/Volumes/Preboot
/dev/disk3s5 482797652 320123456 125432100 72% /System/Volumes/Data
/dev/disk4s1 976562500 100000000 876562500 11% /Volumes/External SSD
`
	disks := darwinParseDFDisks(dfSample)
	if len(disks) != 3 {
		t.Fatalf("expected 3 filtered disks (/, /System/Volumes/Data, /Volumes/External SSD), got %d: %+v", len(disks), disks)
	}
	if disks[2].Mount != "/Volumes/External SSD" {
		t.Fatalf("expected mount with space preserved, got %q", disks[2].Mount)
	}

	env := darwinReplaceEnv([]string{"PATH=/usr/bin", "LC_ALL=zh_CN.UTF-8", "HOME=/Users/a"}, "LC_ALL", "C")
	if count := slices.Index(env, "LC_ALL=C"); count < 0 || slices.Contains(env, "LC_ALL=zh_CN.UTF-8") {
		t.Fatalf("unexpected replaced env: %v", env)
	}

	for _, uri := range []string{
		"https://example.com",
		"obsidian://open?vault=notes",
		"vscode://file/Users/dev/app",
		"shortcuts://run-shortcut?name=Daily",
		"x-apple.systempreferences:com.apple.preference.security",
	} {
		if !looksLikeURLOrURI(uri) {
			t.Fatalf("expected %q to be treated as URL/URI", uri)
		}
	}
	for _, pathRef := range []string{`C:\Users\dev\a.txt`, `D:/proj`, `notes/readme.md`, `./run.sh`} {
		if looksLikeURLOrURI(pathRef) {
			t.Fatalf("path %q must not be misclassified as URI", pathRef)
		}
	}
}

func TestDarwinRiskCommandsAndSensitivePaths(t *testing.T) {
	safeMac := []string{
		`defaults read com.apple.dock`,
		`diskutil list`,
		`security list-keychains`,
		`pmset -g`,
		`networksetup -getwebproxy Wi-Fi`,
		`scutil --dns`,
		`tmutil status`,
		`xattr -l ~/Downloads/app.dmg`,
	}
	for _, cmd := range safeMac {
		if r := ClassifyCommand(cmd); r.HighRisk {
			t.Errorf("safe macOS command flagged high-risk: %q -> %+v", cmd, r)
		}
	}

	riskyMac := []string{
		`osascript -e 'tell application "Finder" to quit'`,
		`security find-generic-password -ga "Wi-Fi"`,
		`security dump-keychain`,
		`diskutil eraseDisk APFS Untitled disk2`,
		`defaults write com.apple.dock autohide -bool true`,
		`tccutil reset All`,
		`spctl --master-disable`,
		`pfctl -e`,
		`dscl . -create /Users/evil`,
		`networksetup -setwebproxy Wi-Fi 127.0.0.1 8080`,
		`softwareupdate -i -a`,
		`xattr -d com.apple.quarantine /Applications/Foo.app`,
	}
	for _, cmd := range riskyMac {
		if r := ClassifyCommand(cmd); !r.HighRisk {
			t.Errorf("risky macOS command NOT flagged: %q", cmd)
		}
	}

	for _, readPath := range []string{
		"/Users/alice/Library/Keychains/login.keychain-db",
		"/Users/alice/Library/Cookies/Cookies.binarycookies",
		"/Users/alice/Library/Safari/Bookmarks.plist",
		"/Users/alice/Library/Application Support/Google/Chrome/Default/Cookies",
	} {
		if darwinSensitiveReadReason(readPath) == "" {
			t.Errorf("expected sensitive read match for %q", readPath)
		}
	}

	for _, writePath := range []string{
		"/Users/alice/Library/LaunchAgents/com.evil.agent.plist",
		"/Library/LaunchDaemons/com.evil.daemon.plist",
		"/Users/alice/Library/Keychains/login.keychain-db",
		"/Applications/MyApp.app/Contents/MacOS/MyApp",
	} {
		if darwinSensitiveWriteReason(writePath) == "" {
			t.Errorf("expected sensitive write match for %q", writePath)
		}
	}
}
