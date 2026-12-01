//go:build !cgo

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const darwinInputPrelude = `
ObjC.import('ApplicationServices');
ObjC.import('CoreGraphics');
ObjC.import('Foundation');

function checkAccess() {
    if (!$.AXIsProcessTrusted()) throw new Error('请在 macOS 系统设置中授予辅助功能权限');
}

function postEvent(event) {
    $.CGEventPost($.kCGHIDEventTap, event);
}
`

const darwinMouseScript = darwinInputPrelude + `
ObjC.import('AppKit');

function run() {
    checkAccess();
    const buttons = {
        left: { code: $.kCGMouseButtonLeft, down: $.kCGEventLeftMouseDown, up: $.kCGEventLeftMouseUp, drag: $.kCGEventLeftMouseDragged },
        right: { code: $.kCGMouseButtonRight, down: $.kCGEventRightMouseDown, up: $.kCGEventRightMouseUp, drag: $.kCGEventRightMouseDragged },
        middle: { code: $.kCGMouseButtonCenter, down: $.kCGEventOtherMouseDown, up: $.kCGEventOtherMouseUp, drag: $.kCGEventOtherMouseDragged },
    };
    let button = buttons[request.button] || buttons.left;
    const point = $.CGPointMake(request.x, request.y);
    function postMouse(type, position, clickCount = 0, btn = button) {
        const event = $.CGEventCreateMouseEvent(null, type, position, btn.code);
        if (clickCount) $.CGEventSetIntegerValueField(event, $.kCGMouseEventClickState, clickCount);
        postEvent(event);
    }
    switch (request.action) {
    case 'move': {
        let held = request.move_button ? buttons[request.move_button] : null;
        if (!held) {
            held = [buttons.left, buttons.right, buttons.middle].find(item =>
                $.CGEventSourceButtonState($.kCGEventSourceStateCombinedSessionState, item.code));
        }
        postMouse(held ? held.drag : $.kCGEventMouseMoved, point, 0, held || button);
        break;
    }
    case 'down':
        postMouse($.kCGEventMouseMoved, point);
        postMouse(button.down, point, 1);
        break;
    case 'up':
        postMouse(button.up, point, 1);
        break;
    case 'drag': {
        const end = $.CGPointMake(request.end_x, request.end_y);
        postMouse($.kCGEventMouseMoved, point);
        $.NSThread.sleepForTimeInterval(0.02);
        postMouse(button.down, point, 1);
        $.NSThread.sleepForTimeInterval(0.02);
        const steps = 14;
        for (let step = 1; step <= steps; step++) {
            const t = step / steps;
            const ix = Math.round(request.x + (request.end_x - request.x) * t);
            const iy = Math.round(request.y + (request.end_y - request.y) * t);
            postMouse(button.drag, $.CGPointMake(ix, iy));
            $.NSThread.sleepForTimeInterval(0.01);
        }
        postMouse(button.up, end, 1);
        break;
    }
    case 'scroll': {
        const dx = request.delta_x || 0;
        const dy = request.delta_y || 0;
        if (!dx && !dy) break;
        postMouse($.kCGEventMouseMoved, point);
        // Quartz wheel2 positive values scroll left; negate dx so +delta_x scrolls right like Windows.
        const event = $.CGEventCreateScrollWheelEvent2(null, $.kCGScrollEventUnitLine, 2, dy, -dx, 0);
        $.CGEventSetLocation(event, point);
        postEvent(event);
        break;
    }
    case 'double_click':
        postMouse($.kCGEventMouseMoved, point, 0, buttons.left);
        postMouse(buttons.left.down, point, 1, buttons.left);
        postMouse(buttons.left.up, point, 1, buttons.left);
        $.NSThread.sleepForTimeInterval(0.04);
        postMouse(buttons.left.down, point, 2, buttons.left);
        postMouse(buttons.left.up, point, 2, buttons.left);
        break;
    default:
        postMouse($.kCGEventMouseMoved, point);
        postMouse(button.down, point, 1);
        postMouse(button.up, point, 1);
    }
    const cursor = $.NSEvent.mouseLocation;
    return JSON.stringify({
        cursor_x: Math.floor(cursor.x),
        cursor_y: Math.floor(request.primary_top - cursor.y),
    });
}
`

func mouseControlPlatform(ctx context.Context, req MouseRequest) (MouseResult, error) {
	info, err := darwinScreenInfo(ctx)
	if err != nil {
		return MouseResult{}, err
	}
	if req.Action == "position" {
		return MouseResult{Action: req.Action, CursorX: info.CursorX, CursorY: info.CursorY}, nil
	}

	effectiveBtn := req.Button
	switch req.Action {
	case "right_click":
		effectiveBtn = "right"
	case "middle_click":
		effectiveBtn = "middle"
	}
	btn, err := darwinNormalizeMouseButton(effectiveBtn)
	if err != nil {
		return MouseResult{}, err
	}
	if !darwinPointInDisplays(req.X, req.Y, info.Displays) {
		return MouseResult{}, errors.New("鼠标坐标超出当前桌面可见范围")
	}
	if req.Action == "drag" && !darwinPointInDisplays(req.EndX, req.EndY, info.Displays) {
		return MouseResult{}, errors.New("拖拽终点坐标超出当前桌面可见范围")
	}
	deltaX := darwinScrollLines(req.DeltaX)
	deltaY := darwinScrollLines(req.DeltaY)
	if req.Action == "scroll" && deltaX == 0 && deltaY == 0 {
		return MouseResult{}, errors.New("scroll 需要非零 delta_y 或 delta_x")
	}

	moveBtn := ""
	if req.Action == "move" && strings.TrimSpace(req.Button) != "" {
		moveBtn = btn
	}
	payload := struct {
		Action     string `json:"action"`
		Button     string `json:"button"`
		MoveButton string `json:"move_button,omitempty"`
		X          int    `json:"x"`
		Y          int    `json:"y"`
		EndX       int    `json:"end_x,omitempty"`
		EndY       int    `json:"end_y,omitempty"`
		DeltaX     int    `json:"delta_x,omitempty"`
		DeltaY     int    `json:"delta_y,omitempty"`
		PrimaryTop int    `json:"primary_top"`
	}{
		Action:     req.Action,
		Button:     btn,
		MoveButton: moveBtn,
		X:          req.X,
		Y:          req.Y,
		EndX:       req.EndX,
		EndY:       req.EndY,
		DeltaX:     deltaX,
		DeltaY:     deltaY,
		PrimaryTop: darwinPrimaryTop(info.Displays),
	}

	out, err := runDarwinScript(ctx, darwinMouseScript, payload)
	if err != nil {
		return MouseResult{}, fmt.Errorf("无法发送 macOS 鼠标事件: %w", err)
	}
	var pos struct {
		CursorX int `json:"cursor_x"`
		CursorY int `json:"cursor_y"`
	}
	if json.Unmarshal(out, &pos) == nil {
		return MouseResult{Action: req.Action, CursorX: pos.CursorX, CursorY: pos.CursorY}, nil
	}
	x, y := req.X, req.Y
	if req.Action == "drag" {
		x, y = req.EndX, req.EndY
	}
	return MouseResult{Action: req.Action, CursorX: x, CursorY: y}, nil
}

const darwinKeyboardScript = darwinInputPrelude + `
function postKey(code, down, flags, text) {
    const event = $.CGEventCreateKeyboardEvent(null, code, down);
    $.CGEventSetFlags(event, flags);
    if (text) {
        const data = $(text).dataUsingEncoding($.NSUTF16LittleEndianStringEncoding);
        $.CGEventKeyboardSetUnicodeString(event, text.length, data.bytes);
    }
    postEvent(event);
}

function postModifier(code, flags) {
    const event = $.CGEventCreateKeyboardEvent(null, code, true);
    $.CGEventSetType(event, $.kCGEventFlagsChanged);
    $.CGEventSetFlags(event, flags);
    postEvent(event);
}

function run() {
    checkAccess();
    if (request.action === 'type') {
        const delay = request.text.length > 1 ? 0.0015 : 0;
        for (const char of request.text) {
            const code = char === '\n' ? 36 : char === '\t' ? 48 : char === ' ' ? 49 : 0;
            const text = code === 0 ? char : '';
            postKey(code, true, 0, text);
            postKey(code, false, 0, text);
            if (delay > 0) $.NSThread.sleepForTimeInterval(delay);
        }
        return;
    }
    const p = request.parsed;
    const mods = p.modifiers || [];
    if (p.is_modifier) {
        if (request.action === 'down') {
            postModifier(p.code, p.flags | p.self_mask);
        } else if (request.action === 'up') {
            postModifier(p.code, p.flags);
        } else {
            postModifier(p.code, p.flags | p.self_mask);
            $.NSThread.sleepForTimeInterval(0.015);
            postModifier(p.code, p.flags);
        }
        return;
    }
    if (request.action === 'press') {
        let curFlags = 0;
        for (const m of mods) {
            curFlags |= m.mask;
            postModifier(m.code, curFlags);
        }
        if (mods.length > 0) $.NSThread.sleepForTimeInterval(0.01);
        postKey(p.code, true, p.flags, '');
        postKey(p.code, false, p.flags, '');
        if (mods.length > 0) $.NSThread.sleepForTimeInterval(0.01);
        for (let i = mods.length - 1; i >= 0; i--) {
            curFlags &= ~mods[i].mask;
            postModifier(mods[i].code, curFlags);
        }
        return;
    }
    if (request.action === 'down') {
        let curFlags = 0;
        for (const m of mods) {
            curFlags |= m.mask;
            postModifier(m.code, curFlags);
        }
        postKey(p.code, true, p.flags, '');
        return;
    }
    if (request.action === 'up') {
        postKey(p.code, false, p.flags, '');
        let curFlags = p.flags;
        for (let i = mods.length - 1; i >= 0; i--) {
            curFlags &= ~mods[i].mask;
            postModifier(mods[i].code, curFlags);
        }
    }
}
`

func keyboardControlPlatform(ctx context.Context, req KeyboardRequest) (KeyboardResult, error) {
	input := struct {
		Action string           `json:"action"`
		Text   string           `json:"text,omitempty"`
		Parsed *darwinParsedKey `json:"parsed,omitempty"`
	}{Action: req.Action}
	detail := req.Key
	if req.Action == "type" {
		input.Text = strings.ReplaceAll(strings.ReplaceAll(req.Text, "\r\n", "\n"), "\r", "\n")
		detail = fmt.Sprintf("%d 字符", utf8.RuneCountInString(input.Text))
	} else {
		parsed, err := darwinParseKeyChord(req.Key)
		if err != nil {
			return KeyboardResult{}, err
		}
		input.Parsed = &parsed
	}
	if _, err := runDarwinScript(ctx, darwinKeyboardScript, input); err != nil {
		return KeyboardResult{}, fmt.Errorf("无法发送 macOS 键盘事件: %w", err)
	}
	return KeyboardResult{Action: req.Action, Detail: detail}, nil
}
