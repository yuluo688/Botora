//go:build windows

package host

import (
	"testing"
	"unsafe"
)

func TestWindowsInputStructSizesAndKeyChordParsing(t *testing.T) {
	if unsafe.Sizeof(inputMouse{}) != unsafe.Sizeof(inputKeybd{}) {
		t.Fatalf("inputMouse size (%d) != inputKeybd size (%d)", unsafe.Sizeof(inputMouse{}), unsafe.Sizeof(inputKeybd{}))
	}
	wantSize := uintptr(40)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		wantSize = 28
	}
	if unsafe.Sizeof(inputMouse{}) != wantSize {
		t.Fatalf("sizeof(INPUT) = %d, want %d", unsafe.Sizeof(inputMouse{}), wantSize)
	}

	specs, err := parseWinKeyChord("Ctrl+Shift+S")
	if err != nil || len(specs) != 3 || specs[0].vk != 0x11 || specs[1].vk != 0x10 || specs[2].vk != 'S' {
		t.Fatalf("parseWinKeyChord Ctrl+Shift+S unexpected: %+v %v", specs, err)
	}
	if specs, err := parseWinKeyChord("Win+R"); err != nil || len(specs) != 2 || !specs[0].extended || specs[1].vk != 'R' {
		t.Fatalf("parseWinKeyChord Win+R unexpected: %+v %v", specs, err)
	}
	if _, err := parseWinKeyChord("Ctrl+UnknownKeyXYZ"); err == nil {
		t.Fatal("expected unknown key error")
	}
}

func TestWindowsAbsoluteMouseCoordinatesAcrossVirtualDesktop(t *testing.T) {
	const vx, vy, vw, vh = -2560, -500, 4480, 1940
	for _, p := range [][2]int{{vx, vy}, {0, 0}, {-1920, 100}, {vx + vw - 1, vy + vh - 1}} {
		nx, ny := normalizeDesktopPoint(p[0], p[1], vx, vy, vw, vh)
		x := vx + int(nx)*vw/65536
		y := vy + int(ny)*vh/65536
		if x != p[0] || y != p[1] {
			t.Errorf("normalized (%d, %d) to adjacent pixel (%d, %d)", p[0], p[1], x, y)
		}
	}
}
