//go:build !windows

package host

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

func mouseControlPlatform(ctx context.Context, req MouseRequest) (MouseResult, error) {
	if runtime.GOOS == "darwin" {
		return mouseControlDarwin(ctx, req)
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return MouseResult{}, errors.New("当前环境未检测到图形显示会话")
	}
	exe, err := exec.LookPath("xdotool")
	if err != nil {
		return MouseResult{}, errors.New("Linux 桌面鼠标控制需要安装 xdotool")
	}
	switch req.Action {
	case "position":
		info, err := getScreenInfoPlatform(ctx)
		if err != nil {
			return MouseResult{}, err
		}
		return MouseResult{Action: "position", CursorX: info.CursorX, CursorY: info.CursorY}, nil
	case "move":
		err = exec.CommandContext(ctx, exe, "mousemove", "--sync", strconv.Itoa(req.X), strconv.Itoa(req.Y)).Run()
	case "click":
		btn := xdotoolButton(req.Button)
		err = exec.CommandContext(ctx, exe, "mousemove", "--sync", strconv.Itoa(req.X), strconv.Itoa(req.Y), "click", btn).Run()
	case "double_click":
		err = exec.CommandContext(ctx, exe, "mousemove", "--sync", strconv.Itoa(req.X), strconv.Itoa(req.Y), "click", "--repeat", "2", "--delay", "50", "1").Run()
	case "right_click":
		err = exec.CommandContext(ctx, exe, "mousemove", "--sync", strconv.Itoa(req.X), strconv.Itoa(req.Y), "click", "3").Run()
	case "middle_click":
		err = exec.CommandContext(ctx, exe, "mousemove", "--sync", strconv.Itoa(req.X), strconv.Itoa(req.Y), "click", "2").Run()
	case "down":
		err = exec.CommandContext(ctx, exe, "mousemove", "--sync", strconv.Itoa(req.X), strconv.Itoa(req.Y), "mousedown", xdotoolButton(req.Button)).Run()
	case "up":
		err = exec.CommandContext(ctx, exe, "mousemove", "--sync", strconv.Itoa(req.X), strconv.Itoa(req.Y), "mouseup", xdotoolButton(req.Button)).Run()
	case "drag":
		btn := xdotoolButton(req.Button)
		err = exec.CommandContext(ctx, exe, "mousemove", "--sync", strconv.Itoa(req.X), strconv.Itoa(req.Y), "mousedown", btn, "mousemove", "--sync", strconv.Itoa(req.EndX), strconv.Itoa(req.EndY), "mouseup", btn).Run()
	case "scroll":
		_ = exec.CommandContext(ctx, exe, "mousemove", "--sync", strconv.Itoa(req.X), strconv.Itoa(req.Y)).Run()
		if req.DeltaY != 0 {
			btn := "4"
			clicks := req.DeltaY
			if clicks < 0 {
				btn = "5"
				clicks = -clicks
			}
			if clicks > 20 {
				clicks = max(1, clicks/120)
			}
			err = exec.CommandContext(ctx, exe, "click", "--repeat", strconv.Itoa(clicks), btn).Run()
		}
	}
	if err != nil {
		return MouseResult{}, err
	}
	info, _ := getScreenInfoPlatform(ctx)
	return MouseResult{Action: req.Action, CursorX: info.CursorX, CursorY: info.CursorY}, nil
}

func xdotoolButton(b string) string {
	switch b {
	case "right":
		return "3"
	case "middle":
		return "2"
	default:
		return "1"
	}
}

func keyboardControlPlatform(ctx context.Context, req KeyboardRequest) (KeyboardResult, error) {
	if runtime.GOOS == "darwin" {
		return keyboardControlDarwin(ctx, req)
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return KeyboardResult{}, errors.New("当前环境未检测到图形显示会话")
	}
	exe, err := exec.LookPath("xdotool")
	if err != nil {
		return KeyboardResult{}, errors.New("Linux 桌面键盘控制需要安装 xdotool")
	}
	switch req.Action {
	case "type":
		if err := exec.CommandContext(ctx, exe, "type", "--clearmodifiers", "--delay", "2", "--", req.Text).Run(); err != nil {
			return KeyboardResult{}, err
		}
		return KeyboardResult{Action: "type", Detail: strconv.Itoa(len([]rune(req.Text))) + " 字符"}, nil
	case "press":
		if err := exec.CommandContext(ctx, exe, "key", mapX11Key(req.Key)).Run(); err != nil {
			return KeyboardResult{}, err
		}
		return KeyboardResult{Action: "press", Detail: req.Key}, nil
	case "down":
		if err := exec.CommandContext(ctx, exe, "keydown", mapX11Key(req.Key)).Run(); err != nil {
			return KeyboardResult{}, err
		}
		return KeyboardResult{Action: "down", Detail: req.Key}, nil
	case "up":
		if err := exec.CommandContext(ctx, exe, "keyup", mapX11Key(req.Key)).Run(); err != nil {
			return KeyboardResult{}, err
		}
		return KeyboardResult{Action: "up", Detail: req.Key}, nil
	}
	return KeyboardResult{}, errors.New("不支持的键盘操作")
}

func mapX11Key(key string) string {
	parts := strings.Split(key, "+")
	for i, p := range parts {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "ctrl", "control":
			parts[i] = "ctrl"
		case "alt", "menu":
			parts[i] = "alt"
		case "shift":
			parts[i] = "shift"
		case "win", "meta", "super":
			parts[i] = "Super_L"
		case "enter", "return":
			parts[i] = "Return"
		case "esc", "escape":
			parts[i] = "Escape"
		case "backspace":
			parts[i] = "BackSpace"
		case "tab":
			parts[i] = "Tab"
		case "space":
			parts[i] = "space"
		case "delete", "del":
			parts[i] = "Delete"
		case "up", "arrowup":
			parts[i] = "Up"
		case "down", "arrowdown":
			parts[i] = "Down"
		case "left", "arrowleft":
			parts[i] = "Left"
		case "right", "arrowright":
			parts[i] = "Right"
		case "pageup", "pgup":
			parts[i] = "Prior"
		case "pagedown", "pgdn":
			parts[i] = "Next"
		default:
			parts[i] = strings.TrimSpace(p)
		}
	}
	return strings.Join(parts, "+")
}

func mouseControlDarwin(ctx context.Context, req MouseRequest) (MouseResult, error) {
	if req.Action == "position" {
		return MouseResult{Action: "position"}, nil
	}
	script := `ObjC.import("Cocoa"); ObjC.import("CoreGraphics");`
	switch req.Action {
	case "move":
		script += `var p = $.CGPointMake(` + strconv.Itoa(req.X) + `,` + strconv.Itoa(req.Y) + `); $.CGEventPost($.kCGHIDEventTap, $.CGEventCreateMouseEvent(null, $.kCGEventMouseMoved, p, $.kCGMouseButtonLeft));`
	case "click":
		script += `var p = $.CGPointMake(` + strconv.Itoa(req.X) + `,` + strconv.Itoa(req.Y) + `); $.CGEventPost($.kCGHIDEventTap, $.CGEventCreateMouseEvent(null, $.kCGEventLeftMouseDown, p, $.kCGMouseButtonLeft)); $.CGEventPost($.kCGHIDEventTap, $.CGEventCreateMouseEvent(null, $.kCGEventLeftMouseUp, p, $.kCGMouseButtonLeft));`
	case "right_click":
		script += `var p = $.CGPointMake(` + strconv.Itoa(req.X) + `,` + strconv.Itoa(req.Y) + `); $.CGEventPost($.kCGHIDEventTap, $.CGEventCreateMouseEvent(null, $.kCGEventRightMouseDown, p, $.kCGMouseButtonRight)); $.CGEventPost($.kCGHIDEventTap, $.CGEventCreateMouseEvent(null, $.kCGEventRightMouseUp, p, $.kCGMouseButtonRight));`
	default:
		return MouseResult{}, errors.New("macOS 请结合 AppleScript 或 host_exec 使用此鼠标动作")
	}
	if err := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", script).Run(); err != nil {
		return MouseResult{}, err
	}
	return MouseResult{Action: req.Action, CursorX: req.X, CursorY: req.Y}, nil
}

func keyboardControlDarwin(ctx context.Context, req KeyboardRequest) (KeyboardResult, error) {
	if req.Action == "type" {
		escaped := strings.ReplaceAll(req.Text, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		err := exec.CommandContext(ctx, "osascript", "-e", `tell application "System Events" to keystroke "`+escaped+`"`).Run()
		return KeyboardResult{Action: "type"}, err
	}
	return KeyboardResult{}, errors.New("macOS 请通过 osascript 按键或使用 text 输入")
}
