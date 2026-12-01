package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"unicode/utf8"
)

func linuxUsesWayland() bool {
	switch strings.ToLower(os.Getenv("XDG_SESSION_TYPE")) {
	case "x11":
		return false
	case "wayland":
		return true
	default:
		return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("WAYLAND_SOCKET") != ""
	}
}

func checkDesktopTakeoverPlatform(ctx context.Context) error {
	if linuxUsesWayland() {
		return checkWaylandDesktop(ctx)
	}
	conn, err := connectX11Desktop(ctx)
	if err != nil {
		return err
	}
	conn.Close()
	for _, capture := range []string{"ffmpeg", "scrot", "import", "gnome-screenshot"} {
		if _, err := exec.LookPath(capture); err == nil {
			return nil
		}
	}
	return errors.New("X11 接管需要 FFmpeg 或可用的 JPEG 截图工具")
}

func openDesktopVideoInput(ctx context.Context, profile desktopVideoProfile) (desktopVideoInput, error) {
	return openDesktopVideoInputForCast(ctx, ctx, profile)
}

func preferDesktopJPEGInput() bool { return linuxUsesWayland() }

func openDesktopJPEGControl(ctx context.Context) (desktopVideoInput, error) {
	if linuxUsesWayland() {
		return desktopVideoInput{}, nil
	}
	desktop, err := newX11Desktop(ctx)
	if err != nil {
		return desktopVideoInput{}, err
	}
	return desktop.input(), nil
}

func openDesktopVideoInputForCast(ctx, lifetime context.Context, profile desktopVideoProfile) (desktopVideoInput, error) {
	if linuxUsesWayland() {
		return openWaylandVideoInput(ctx, lifetime, profile)
	}
	return openX11VideoInput(ctx, profile)
}

var linuxNamedKeysyms = map[string]uint32{
	"backspace": 0xff08, "tab": 0xff09, "enter": 0xff0d, "return": 0xff0d,
	"esc": 0xff1b, "escape": 0xff1b, "home": 0xff50, "end": 0xff57,
	"left": 0xff51, "arrowleft": 0xff51, "up": 0xff52, "arrowup": 0xff52,
	"right": 0xff53, "arrowright": 0xff53, "down": 0xff54, "arrowdown": 0xff54,
	"pageup": 0xff55, "pgup": 0xff55, "pagedown": 0xff56, "pgdn": 0xff56,
	"printscreen": 0xff61, "insert": 0xff63, "delete": 0xffff, "del": 0xffff,
	"shift": 0xffe1, "shiftleft": 0xffe1, "shiftright": 0xffe2,
	"ctrl": 0xffe3, "control": 0xffe3, "controlleft": 0xffe3, "controlright": 0xffe4,
	"capslock": 0xffe5, "alt": 0xffe9, "altleft": 0xffe9, "altright": 0xffea,
	"win": 0xffeb, "meta": 0xffeb, "super": 0xffeb, "metaleft": 0xffeb, "metaright": 0xffec,
	"space": 0x20, "spacebar": 0x20, "plus": 0x2b, "contextmenu": 0xff67, "pause": 0xff13,
	"numlock": 0xff7f, "scrolllock": 0xff14,
}

func linuxRuneKeysym(r rune) uint32 {
	switch r {
	case '\n', '\r':
		return 0xff0d
	case '\t':
		return 0xff09
	case '\b':
		return 0xff08
	}
	if r >= 0x20 && (r <= 0x7e || r >= 0xa0 && r <= 0xff) {
		return uint32(r)
	}
	if r >= 0x100 {
		return 0x01000000 | uint32(r)
	}
	return 0
}

func linuxKeyboardSymbols(req KeyboardRequest) ([]uint32, error) {
	if req.Action == "type" {
		if !utf8.ValidString(req.Text) || utf8.RuneCountInString(req.Text) > maxKeyboardTypeRunes {
			return nil, errors.New("桌面输入文本无效")
		}
		symbols := make([]uint32, 0, len(req.Text))
		for _, r := range req.Text {
			sym := linuxRuneKeysym(r)
			if sym == 0 {
				return nil, errors.New("桌面输入文本包含不支持的控制字符")
			}
			symbols = append(symbols, sym)
		}
		return symbols, nil
	}
	if req.Action != "press" && req.Action != "down" && req.Action != "up" {
		return nil, errors.New("不支持的键盘操作")
	}
	key := strings.TrimSpace(req.Key)
	if key == "+" || strings.HasSuffix(key, "++") {
		key = strings.TrimSuffix(key, "+") + "plus"
	}
	parts := strings.Split(key, "+")
	if len(parts) > 8 {
		return nil, errors.New("组合键过长")
	}
	symbols := make([]uint32, 0, len(parts))
	for _, part := range parts {
		name := strings.ToLower(strings.TrimSpace(part))
		sym := linuxNamedKeysyms[name]
		if sym == 0 && strings.HasPrefix(name, "f") {
			if n, err := strconv.Atoi(name[1:]); err == nil && n >= 1 && n <= 24 {
				sym = 0xffbd + uint32(n)
			}
		}
		if sym == 0 && utf8.RuneCountInString(name) == 1 {
			r, _ := utf8.DecodeRuneInString(name)
			sym = linuxRuneKeysym(r)
		}
		if sym == 0 {
			return nil, fmt.Errorf("不支持的桌面按键 %q", part)
		}
		symbols = append(symbols, sym)
	}
	return symbols, nil
}

func linuxScrollSteps(delta int) int {
	if delta > 20 {
		return min(20, max(1, delta/120))
	}
	if delta < -20 {
		return max(-20, min(-1, delta/120))
	}
	return delta
}
