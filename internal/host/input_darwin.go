package host

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

const darwinInputPrelude = `
ObjC.import('ApplicationServices');
ObjC.import('CoreGraphics');

function checkAccess() {
    if (!$.AXIsProcessTrusted()) throw new Error('请在 macOS 系统设置中授予辅助功能权限');
}

function postEvent(event) {
    $.CGEventPost($.kCGHIDEventTap, event);
}
`

const darwinMouseScript = darwinInputPrelude + `
function run() {
    checkAccess();
    const buttons = {
        left: { code: $.kCGMouseButtonLeft, down: $.kCGEventLeftMouseDown, up: $.kCGEventLeftMouseUp, drag: $.kCGEventLeftMouseDragged },
        right: { code: $.kCGMouseButtonRight, down: $.kCGEventRightMouseDown, up: $.kCGEventRightMouseUp, drag: $.kCGEventRightMouseDragged },
        middle: { code: $.kCGMouseButtonCenter, down: $.kCGEventOtherMouseDown, up: $.kCGEventOtherMouseUp, drag: $.kCGEventOtherMouseDragged },
    };
    let button = buttons.left;
    if (request.action === 'right_click') button = buttons.right;
    else if (request.action === 'middle_click') button = buttons.middle;
    else if (request.button === 'right') button = buttons.right;
    else if (request.button === 'middle') button = buttons.middle;
    const point = $.CGPointMake(request.x, request.y);
    function postMouse(type, position, clickCount = 0) {
        const event = $.CGEventCreateMouseEvent(null, type, position, button.code);
        if (clickCount) $.CGEventSetIntegerValueField(event, $.kCGMouseEventClickState, clickCount);
        postEvent(event);
    }
    switch (request.action) {
    case 'move': {
        const held = [buttons.left, buttons.right, buttons.middle].find(item =>
            $.CGEventSourceButtonState($.kCGEventSourceStateCombinedSessionState, item.code));
        if (held) button = held;
        postMouse(held ? held.drag : $.kCGEventMouseMoved, point);
        break;
    }
    case 'down':
        postMouse(button.down, point, 1);
        break;
    case 'up':
        postMouse(button.up, point, 1);
        break;
    case 'drag': {
        const end = $.CGPointMake(request.end_x || 0, request.end_y || 0);
        postMouse(button.down, point, 1);
        postMouse(button.drag, end);
        postMouse(button.up, end, 1);
        break;
    }
    case 'scroll': {
        const dx = request.delta_x || 0;
        const dy = request.delta_y || 0;
        if (!dx && !dy) break;
        postMouse($.kCGEventMouseMoved, point);
        const event = $.CGEventCreateScrollWheelEvent2(null, $.kCGScrollEventUnitLine, 2, dy, dx, 0);
        $.CGEventSetLocation(event, point);
        postEvent(event);
        break;
    }
    default:
        postMouse(button.down, point, 1);
        postMouse(button.up, point, 1);
        if (request.action === 'double_click') {
            postMouse(button.down, point, 2);
            postMouse(button.up, point, 2);
        }
    }
}
`

func mouseControlPlatform(ctx context.Context, req MouseRequest) (MouseResult, error) {
	if req.Action == "position" {
		info, err := darwinScreenInfo(ctx)
		if err != nil {
			return MouseResult{}, err
		}
		return MouseResult{Action: req.Action, CursorX: info.CursorX, CursorY: info.CursorY}, nil
	}
	if _, err := runDarwinScript(ctx, darwinMouseScript, req); err != nil {
		return MouseResult{}, fmt.Errorf("无法发送 macOS 鼠标事件: %w", err)
	}
	x, y := req.X, req.Y
	if req.Action == "drag" {
		x, y = req.EndX, req.EndY
	}
	return MouseResult{Action: req.Action, CursorX: x, CursorY: y}, nil
}

const darwinKeyboardScript = darwinInputPrelude + `
ObjC.import('Foundation');

function postKey(code, down, flags, text) {
    const event = $.CGEventCreateKeyboardEvent(null, code, down);
    $.CGEventSetFlags(event, flags);
    if (text) {
        const data = $(text).dataUsingEncoding($.NSUTF16LittleEndianStringEncoding);
        $.CGEventKeyboardSetUnicodeString(event, text.length, data.bytes);
    }
    postEvent(event);
}

function run() {
    checkAccess();
    if (request.action === 'type') {
        for (const char of request.text) {
            const code = char === '\n' ? 36 : char === '\t' ? 48 : 0;
            const text = code === 0 ? char : '';
            postKey(code, true, 0, text);
            postKey(code, false, 0, text);
        }
        return;
    }
    if (request.action !== 'up') postKey(request.code, true, request.flags, '');
    if (request.action !== 'down') postKey(request.code, false, request.flags, '');
}
`

// Virtual key codes come from the macOS HIToolbox Events.h header.
var darwinKeyCodes = map[string]int{
	"a": 0, "b": 11, "c": 8, "d": 2, "e": 14, "f": 3, "g": 5, "h": 4, "i": 34,
	"j": 38, "k": 40, "l": 37, "m": 46, "n": 45, "o": 31, "p": 35, "q": 12,
	"r": 15, "s": 1, "t": 17, "u": 32, "v": 9, "w": 13, "x": 7, "y": 16, "z": 6,
	"0": 29, "1": 18, "2": 19, "3": 20, "4": 21, "5": 23, "6": 22, "7": 26, "8": 28, "9": 25,
	"-": 27, "=": 24, "[": 33, "]": 30, "\\": 42, ";": 41, "'": 39, ",": 43, ".": 47, "/": 44, "`": 50,
	"enter": 36, "return": 36, "tab": 48, "space": 49, "backspace": 51,
	"esc": 53, "escape": 53, "capslock": 57, "home": 115, "end": 119, "delete": 117, "del": 117,
	"pageup": 116, "pgup": 116, "pagedown": 121, "pgdn": 121,
	"left": 123, "arrowleft": 123, "right": 124, "arrowright": 124,
	"down": 125, "arrowdown": 125, "up": 126, "arrowup": 126,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97,
	"f7": 98, "f8": 100, "f9": 101, "f10": 109, "f11": 103, "f12": 111,
}

const darwinShiftMask = 1 << 17 // kCGEventFlagMaskShift

func darwinModifier(name string) (code, mask int) {
	switch name {
	case "shift":
		return 56, darwinShiftMask
	case "ctrl", "control":
		return 59, 1 << 18
	case "alt", "option":
		return 58, 1 << 19
	case "cmd", "command", "win", "meta", "super":
		return 55, 1 << 20
	default:
		return 0, 0
	}
}

func darwinKeyChord(chord string) (code, flags int, err error) {
	chord = strings.TrimSpace(strings.ToLower(chord))
	if chord == "+" || strings.HasSuffix(chord, "++") {
		chord = strings.TrimSuffix(chord, "+") + "plus"
	}
	parts := strings.Split(chord, "+")
	for _, part := range parts[:len(parts)-1] {
		part = strings.TrimSpace(part)
		_, mask := darwinModifier(part)
		if mask == 0 {
			return 0, 0, fmt.Errorf("不支持的 macOS 修饰键: %s", part)
		}
		flags |= mask
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	if modifier, mask := darwinModifier(key); mask != 0 {
		return modifier, flags, nil
	}
	if key == "plus" {
		key = "="
		flags |= darwinShiftMask
	} else if len(key) == 1 {
		const shifted = "~!@#$%^&*()_{}|:\"<>?"
		const unshifted = "`1234567890-[]\\;',./"
		if index := strings.Index(shifted, key); index >= 0 {
			key = unshifted[index : index+1]
			flags |= darwinShiftMask
		}
	}
	code, ok := darwinKeyCodes[key]
	if !ok {
		return 0, 0, fmt.Errorf("不支持的 macOS 按键名: %s", key)
	}
	return code, flags, nil
}

func keyboardControlPlatform(ctx context.Context, req KeyboardRequest) (KeyboardResult, error) {
	input := struct {
		Action string `json:"action"`
		Text   string `json:"text,omitempty"`
		Code   int    `json:"code"`
		Flags  int    `json:"flags"`
	}{Action: req.Action}
	detail := req.Key
	if req.Action == "type" {
		input.Text = strings.ReplaceAll(strings.ReplaceAll(req.Text, "\r\n", "\n"), "\r", "\n")
		detail = fmt.Sprintf("%d 字符", utf8.RuneCountInString(input.Text))
	} else {
		var err error
		input.Code, input.Flags, err = darwinKeyChord(req.Key)
		if err != nil {
			return KeyboardResult{}, err
		}
	}
	if _, err := runDarwinScript(ctx, darwinKeyboardScript, input); err != nil {
		return KeyboardResult{}, fmt.Errorf("无法发送 macOS 键盘事件: %w", err)
	}
	return KeyboardResult{Action: req.Action, Detail: detail}, nil
}
