package host

import (
	"errors"
	"fmt"
	"image"
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	darwinShiftMask = 1 << 17 // kCGEventFlagMaskShift
	darwinCtrlMask  = 1 << 18 // kCGEventFlagMaskControl
	darwinAltMask   = 1 << 19 // kCGEventFlagMaskAlternate
	darwinCmdMask   = 1 << 20 // kCGEventFlagMaskCommand
)

// Virtual key codes come from the macOS HIToolbox Events.h header.
var darwinKeyCodes = map[string]int{
	"a": 0, "b": 11, "c": 8, "d": 2, "e": 14, "f": 3, "g": 5, "h": 4, "i": 34,
	"j": 38, "k": 40, "l": 37, "m": 46, "n": 45, "o": 31, "p": 35, "q": 12,
	"r": 15, "s": 1, "t": 17, "u": 32, "v": 9, "w": 13, "x": 7, "y": 16, "z": 6,
	"0": 29, "1": 18, "2": 19, "3": 20, "4": 21, "5": 23, "6": 22, "7": 26, "8": 28, "9": 25,
	"-": 27, "minus": 27, "=": 24, "equal": 24, "[": 33, "]": 30, "\\": 42, ";": 41, "'": 39, ",": 43, ".": 47, "/": 44, "`": 50,
	"enter": 36, "return": 36, "tab": 48, "space": 49, " ": 49, "backspace": 51,
	"esc": 53, "escape": 53, "capslock": 57, "home": 115, "end": 119, "delete": 117, "del": 117,
	"insert": 114, "ins": 114, "help": 114,
	"pageup": 116, "pgup": 116, "pagedown": 121, "pgdn": 121,
	"left": 123, "arrowleft": 123, "right": 124, "arrowright": 124,
	"down": 125, "arrowdown": 125, "up": 126, "arrowup": 126,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97,
	"f7": 98, "f8": 100, "f9": 101, "f10": 109, "f11": 103, "f12": 111,
	"f13": 105, "f14": 107, "f15": 113, "f16": 106, "f17": 64, "f18": 79, "f19": 80, "f20": 90,
	"numpad0": 82, "numpad1": 83, "numpad2": 84, "numpad3": 85, "numpad4": 86,
	"numpad5": 87, "numpad6": 88, "numpad7": 89, "numpad8": 91, "numpad9": 92,
	"decimal": 65, "multiply": 67, "add": 69, "clear": 71, "divide": 75,
	"numpadenter": 76, "subtract": 78, "numpadequal": 81,
}

type darwinModifierKey struct {
	Code int `json:"code"`
	Mask int `json:"mask"`
}

type darwinParsedKey struct {
	Code       int                 `json:"code"`
	Flags      int                 `json:"flags"`
	IsModifier bool                `json:"is_modifier,omitempty"`
	SelfMask   int                 `json:"self_mask,omitempty"`
	Modifiers  []darwinModifierKey `json:"modifiers,omitempty"`
}

func darwinModifier(name string) (code, mask int) {
	switch name {
	case "shift", "lshift":
		return 56, darwinShiftMask
	case "rshift":
		return 60, darwinShiftMask
	case "ctrl", "control", "lctrl", "lcontrol":
		return 59, darwinCtrlMask
	case "rctrl", "rcontrol":
		return 62, darwinCtrlMask
	case "alt", "option", "lalt", "loption":
		return 58, darwinAltMask
	case "ralt", "roption":
		return 61, darwinAltMask
	case "cmd", "command", "win", "windows", "meta", "super", "lcmd", "lcommand", "lwin":
		return 55, darwinCmdMask
	case "rcmd", "rcommand", "rwin":
		return 54, darwinCmdMask
	default:
		return 0, 0
	}
}

func darwinKeyChord(chord string) (int, int, error) {
	parsed, err := darwinParseKeyChord(chord)
	if err != nil {
		return 0, 0, err
	}
	return parsed.Code, parsed.Flags, nil
}

func darwinParseKeyChord(raw string) (darwinParsedKey, error) {
	if raw == " " {
		return darwinParsedKey{Code: 49}, nil
	}
	chord := strings.TrimSpace(strings.ToLower(raw))
	if chord == "" {
		return darwinParsedKey{}, errors.New("按键组合不能为空")
	}
	if chord == "+" || strings.HasSuffix(chord, "++") {
		chord = strings.TrimSuffix(chord, "+") + "plus"
	}
	parts := strings.Split(chord, "+")
	var out darwinParsedKey
	seenMask := 0
	for _, part := range parts[:len(parts)-1] {
		part = strings.TrimSpace(part)
		if part == "" {
			return darwinParsedKey{}, fmt.Errorf("无效的 macOS 按键组合: %s", raw)
		}
		code, mask := darwinModifier(part)
		if mask == 0 {
			return darwinParsedKey{}, fmt.Errorf("不支持的 macOS 修饰键: %s", part)
		}
		out.Flags |= mask
		if seenMask&mask == 0 {
			out.Modifiers = append(out.Modifiers, darwinModifierKey{Code: code, Mask: mask})
			seenMask |= mask
		}
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	if key == "" {
		return darwinParsedKey{}, fmt.Errorf("无效的 macOS 按键组合: %s", raw)
	}
	if modifier, mask := darwinModifier(key); mask != 0 {
		out.Code = modifier
		out.IsModifier = true
		out.SelfMask = mask
		return out, nil
	}
	needShift := false
	if key == "plus" {
		key = "="
		needShift = true
	} else if len(key) == 1 {
		const shifted = "~!@#$%^&*()_{}|:\"<>?"
		const unshifted = "`1234567890-[]\\;',./"
		if index := strings.Index(shifted, key); index >= 0 {
			key = unshifted[index : index+1]
			needShift = true
		}
	}
	if needShift {
		out.Flags |= darwinShiftMask
		if seenMask&darwinShiftMask == 0 {
			out.Modifiers = append(out.Modifiers, darwinModifierKey{Code: 56, Mask: darwinShiftMask})
		}
	}
	code, ok := darwinKeyCodes[key]
	if !ok {
		return darwinParsedKey{}, fmt.Errorf("不支持的 macOS 按键名: %s", key)
	}
	out.Code = code
	return out, nil
}

func darwinNormalizeMouseButton(button string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(button)) {
	case "", "left":
		return "left", nil
	case "right":
		return "right", nil
	case "middle":
		return "middle", nil
	default:
		return "", errors.New("button 仅支持 left、right 或 middle")
	}
}

func darwinPointInDisplays(x, y int, displays []DisplayInfo) bool {
	if len(displays) == 0 {
		return false
	}
	pt := image.Pt(x, y)
	for _, d := range displays {
		if pt.In(image.Rect(d.X, d.Y, d.X+d.Width, d.Y+d.Height)) {
			return true
		}
	}
	return false
}

func darwinScrollLines(delta int) int {
	if delta == 0 {
		return 0
	}
	if delta >= -20 && delta <= 20 {
		return delta
	}
	lines := int(math.Round(float64(delta) / 120.0))
	if lines == 0 {
		if delta > 0 {
			lines = 1
		} else {
			lines = -1
		}
	}
	if lines > 20 {
		return 20
	}
	if lines < -20 {
		return -20
	}
	return lines
}

func darwinPrimaryTop(displays []DisplayInfo) int {
	if len(displays) == 0 {
		return 0
	}
	return displays[0].Y + displays[0].Height
}

func darwinSelectWindowCandidates(windows []WindowInfo, req WindowActionRequest) ([]WindowInfo, int, error) {
	hwnd := strings.TrimSpace(req.HWND)
	title := strings.ToLower(strings.TrimSpace(req.Title))
	process := strings.ToLower(strings.TrimSpace(req.ProcessName))
	if hwnd == "" && title == "" && process == "" {
		return nil, -1, errors.New("请提供 hwnd、title 或 process 来定位目标窗口")
	}

	var matches []WindowInfo
	for _, w := range windows {
		if hwnd != "" {
			if w.HWND == hwnd {
				matches = append(matches, w)
				break
			}
			continue
		}
		if title != "" && !strings.Contains(strings.ToLower(w.Title), title) {
			continue
		}
		if process != "" && !strings.Contains(strings.ToLower(w.ProcessName), process) {
			continue
		}
		matches = append(matches, w)
	}
	if len(matches) == 0 {
		return nil, -1, errors.New("未找到匹配的 macOS 窗口")
	}

	// Prefer active, non-minimized, titled, normal-sized windows over invisible helpers.
	sort.SliceStable(matches, func(i, j int) bool {
		score := func(w WindowInfo) int {
			s := 0
			if w.Active {
				s += 8
			}
			if !w.Minimized {
				s += 4
			}
			if strings.TrimSpace(w.Title) != "" {
				s += 2
			}
			if w.Width > 1 && w.Height > 1 {
				s += 1
			}
			return s
		}
		return score(matches[i]) > score(matches[j])
	})

	chosen := matches[0]
	samePIDIndex := 0
	for _, w := range windows {
		if w.PID != chosen.PID {
			continue
		}
		if w.HWND == chosen.HWND {
			return matches, samePIDIndex, nil
		}
		samePIDIndex++
	}
	return matches, 0, nil
}

func darwinWorkAreaForWindow(w WindowInfo, displays []DisplayInfo) (DisplayInfo, bool) {
	if len(displays) == 0 {
		return DisplayInfo{}, false
	}
	winRect := image.Rect(w.X, w.Y, w.X+w.Width, w.Y+w.Height)
	best := displays[0]
	bestArea := -1
	for _, d := range displays {
		dr := image.Rect(d.X, d.Y, d.X+d.Width, d.Y+d.Height)
		inter := winRect.Intersect(dr)
		area := inter.Dx() * inter.Dy()
		if area > bestArea {
			bestArea = area
			best = d
		}
	}
	if best.WorkWidth <= 0 || best.WorkHeight <= 0 {
		best.WorkX, best.WorkY = best.X, best.Y
		best.WorkWidth, best.WorkHeight = best.Width, best.Height
	}
	return best, true
}

func darwinParseDFDisks(out string) []DiskStatus {
	seenMount := make(map[string]bool)
	var disks []DiskStatus
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		fsName := fields[0]
		if !strings.HasPrefix(fsName, "/dev/disk") {
			continue
		}
		mount := strings.Join(fields[5:], " ")
		if darwinSkipAPFSVolume(mount) || seenMount[mount] {
			continue
		}
		totalKB, err1 := strconv.ParseUint(fields[1], 10, 64)
		availKB, err2 := strconv.ParseUint(fields[3], 10, 64)
		if err1 != nil || err2 != nil || totalKB == 0 {
			continue
		}
		seenMount[mount] = true
		disks = append(disks, buildDiskStatus(mount, totalKB*1024, availKB*1024))
	}
	return disks
}

func darwinSkipAPFSVolume(mount string) bool {
	if mount == "/System/Volumes/Data" {
		return false
	}
	if strings.HasPrefix(mount, "/System/Volumes/") {
		return true
	}
	if strings.HasPrefix(mount, "/private/var/vm") || strings.HasPrefix(mount, "/Library/Developer/CoreSimulator") {
		return true
	}
	return false
}

func darwinReplaceEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			if !replaced {
				out = append(out, prefix+value)
				replaced = true
			}
			continue
		}
		out = append(out, item)
	}
	if !replaced {
		out = append(out, prefix+value)
	}
	return out
}
