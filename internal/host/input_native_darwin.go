//go:build cgo

package host

// #include "desktop_video_darwin.h"
import "C"

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

func requireDarwinInput() error {
	if C.botora_macos_input_allowed() == 0 {
		return errors.New("请在 macOS 系统设置中为 Botora 授予辅助功能权限")
	}
	return nil
}

func darwinNativePointVisible(x, y int) bool {
	return x >= math.MinInt32 && x <= math.MaxInt32 && y >= math.MinInt32 && y <= math.MaxInt32 &&
		C.botora_macos_point_visible(C.int(x), C.int(y)) != 0
}

func postDarwinMouseEvent(event, button C.int, x, y, clicks int) error {
	if C.botora_macos_mouse_event(event, button, C.int(x), C.int(y), C.int(clicks)) == 0 {
		return errors.New("无法发送 macOS 鼠标事件")
	}
	return nil
}

func darwinInputDelay(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func mouseControlPlatform(ctx context.Context, req MouseRequest) (MouseResult, error) {
	if req.Action == "position" {
		var x, y C.int
		if C.botora_macos_cursor_position(&x, &y) == 0 {
			return MouseResult{}, errors.New("无法读取 macOS 鼠标位置")
		}
		return MouseResult{Action: req.Action, CursorX: int(x), CursorY: int(y)}, nil
	}
	if err := requireDarwinInput(); err != nil {
		return MouseResult{}, err
	}
	if !darwinNativePointVisible(req.X, req.Y) {
		return MouseResult{}, errors.New("鼠标坐标超出当前桌面可见范围")
	}
	if req.Action == "drag" && !darwinNativePointVisible(req.EndX, req.EndY) {
		return MouseResult{}, errors.New("拖拽终点坐标超出当前桌面可见范围")
	}

	buttonName := req.Button
	switch req.Action {
	case "double_click":
		buttonName = "left"
	case "right_click":
		buttonName = "right"
	case "middle_click":
		buttonName = "middle"
	}
	name, err := darwinNormalizeMouseButton(buttonName)
	if err != nil {
		return MouseResult{}, err
	}
	var button C.int
	switch name {
	case "right":
		button = 1
	case "middle":
		button = 2
	}
	result := MouseResult{Action: req.Action, CursorX: req.X, CursorY: req.Y}
	post := func(event C.int, clicks int) error {
		return postDarwinMouseEvent(event, button, req.X, req.Y, clicks)
	}

	switch req.Action {
	case "move":
		if req.Button == "" {
			err = postDarwinMouseEvent(C.BOTORA_MOUSE_MOVE, -1, req.X, req.Y, 0)
		} else {
			err = post(C.BOTORA_MOUSE_DRAG, 0)
		}
	case "up":
		err = post(C.BOTORA_MOUSE_UP, 1)
	case "scroll":
		dx, dy := darwinScrollLines(req.DeltaX), darwinScrollLines(req.DeltaY)
		if dx == 0 && dy == 0 {
			return MouseResult{}, errors.New("scroll 需要非零 delta_y 或 delta_x")
		}
		if err = post(C.BOTORA_MOUSE_MOVE, 0); err == nil && C.botora_macos_scroll(C.int(req.X), C.int(req.Y), C.int(dx), C.int(dy)) == 0 {
			err = errors.New("无法发送 macOS 滚轮事件")
		}
	default:
		if err = post(C.BOTORA_MOUSE_MOVE, 0); err != nil {
			return MouseResult{}, err
		}
		if err = post(C.BOTORA_MOUSE_DOWN, 1); err != nil {
			return MouseResult{}, err
		}
		switch req.Action {
		case "down":
			// A subsequent packet releases the button.
		case "drag":
			err = dragDarwinMouse(ctx, button, req)
			result.CursorX, result.CursorY = req.EndX, req.EndY
		default:
			err = post(C.BOTORA_MOUSE_UP, 1)
			if req.Action == "double_click" && err == nil {
				if err = darwinInputDelay(ctx, 35*time.Millisecond); err == nil {
					if err = post(C.BOTORA_MOUSE_DOWN, 2); err == nil {
						err = post(C.BOTORA_MOUSE_UP, 2)
					}
				}
			}
		}
	}
	if err != nil {
		return MouseResult{}, err
	}
	return result, nil
}

func dragDarwinMouse(ctx context.Context, button C.int, req MouseRequest) (err error) {
	x, y := req.X, req.Y
	defer func() {
		releaseErr := postDarwinMouseEvent(C.BOTORA_MOUSE_UP, button, x, y, 1)
		if err == nil {
			err = releaseErr
		}
	}()
	const steps = 14
	for step := 1; step <= steps; step++ {
		if err := darwinInputDelay(ctx, 10*time.Millisecond); err != nil {
			return err
		}
		x = req.X + (req.EndX-req.X)*step/steps
		y = req.Y + (req.EndY-req.Y)*step/steps
		if err := postDarwinMouseEvent(C.BOTORA_MOUSE_DRAG, button, x, y, 0); err != nil {
			return err
		}
	}
	return nil
}

func postDarwinKey(code int, down bool, flags int, modifier bool, text []uint16) error {
	var pressed, flagEvent C.int
	if down {
		pressed = 1
	}
	if modifier {
		flagEvent = 1
	}
	units := (*C.uint16_t)(unsafe.Pointer(unsafe.SliceData(text)))
	if C.botora_macos_key_event(C.int(code), pressed, C.uint64_t(flags), flagEvent, units, C.size_t(len(text))) == 0 {
		return errors.New("无法发送 macOS 键盘事件")
	}
	return nil
}

func typeDarwinText(ctx context.Context, text string) error {
	count := 0
	for _, char := range text {
		var code int
		var units [2]uint16
		length := 0
		switch char {
		case '\n':
			code = 36
		case '\t':
			code = 48
		case ' ':
			code = 49
		default:
			if char <= 0xffff {
				units[0], length = uint16(char), 1
			} else {
				first, second := utf16.EncodeRune(char)
				units[0], units[1], length = uint16(first), uint16(second), 2
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := postDarwinKey(code, true, 0, false, units[:length]); err != nil {
			return err
		}
		if err := postDarwinKey(code, false, 0, false, units[:length]); err != nil {
			return err
		}
		count++
		if count%32 == 0 {
			if err := darwinInputDelay(ctx, 2*time.Millisecond); err != nil {
				return err
			}
		}
	}
	return nil
}

func postDarwinChord(action string, key darwinParsedKey) (err error) {
	if key.IsModifier {
		if action != "up" {
			if err := postDarwinKey(key.Code, true, key.Flags|key.SelfMask, true, nil); err != nil {
				return err
			}
		}
		if action != "down" {
			return postDarwinKey(key.Code, false, key.Flags, true, nil)
		}
		return nil
	}
	held := 0
	flags := 0
	if action == "up" {
		held, flags = len(key.Modifiers), key.Flags
	}
	defer func() {
		if action == "down" && err == nil {
			return
		}
		for i := held - 1; i >= 0; i-- {
			modifier := key.Modifiers[i]
			flags &^= modifier.Mask
			releaseErr := postDarwinKey(modifier.Code, false, flags, true, nil)
			if err == nil {
				err = releaseErr
			}
		}
	}()
	if action != "up" {
		for _, modifier := range key.Modifiers {
			flags |= modifier.Mask
			if err := postDarwinKey(modifier.Code, true, flags, true, nil); err != nil {
				return err
			}
			held++
		}
		if err := postDarwinKey(key.Code, true, key.Flags, false, nil); err != nil {
			return err
		}
	}
	if action != "down" {
		return postDarwinKey(key.Code, false, key.Flags, false, nil)
	}
	return nil
}

func keyboardControlPlatform(ctx context.Context, req KeyboardRequest) (KeyboardResult, error) {
	if err := requireDarwinInput(); err != nil {
		return KeyboardResult{}, err
	}
	result := KeyboardResult{Action: req.Action, Detail: req.Key}
	if req.Action == "type" {
		text := strings.ReplaceAll(strings.ReplaceAll(req.Text, "\r\n", "\n"), "\r", "\n")
		result.Detail = fmt.Sprintf("%d 字符", utf8.RuneCountInString(text))
		return result, typeDarwinText(ctx, text)
	}
	key, err := darwinParseKeyChord(req.Key)
	if err != nil {
		return KeyboardResult{}, err
	}
	return result, postDarwinChord(req.Action, key)
}
