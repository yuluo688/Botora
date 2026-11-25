package host

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

const maxKeyboardTypeRunes = 4096

// MouseRequest describes a desktop mouse action in virtual screen pixel coordinates.
type MouseRequest struct {
	Action string `json:"action"`
	Button string `json:"button,omitempty"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	EndX   int    `json:"end_x,omitempty"`
	EndY   int    `json:"end_y,omitempty"`
	DeltaX int    `json:"delta_x,omitempty"`
	DeltaY int    `json:"delta_y,omitempty"`
}

// MouseResult reports the pointer coordinates after a desktop mouse action.
type MouseResult struct {
	Action  string `json:"action"`
	CursorX int    `json:"cursor_x"`
	CursorY int    `json:"cursor_y"`
}

// KeyboardRequest describes either UTF-8 text typing or a key/shortcut action.
type KeyboardRequest struct {
	Action string `json:"action"`
	Text   string `json:"text,omitempty"`
	Key    string `json:"key,omitempty"`
}

// KeyboardResult reports the completed keyboard action.
type KeyboardResult struct {
	Action string `json:"action"`
	Detail string `json:"detail,omitempty"`
}

// MouseControl dispatches a native mouse action on the host desktop.
func MouseControl(ctx context.Context, req MouseRequest) (MouseResult, error) {
	if err := ctx.Err(); err != nil {
		return MouseResult{}, err
	}
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	req.Button = strings.ToLower(strings.TrimSpace(req.Button))
	if req.Action == "" {
		return MouseResult{}, errors.New("mouse action 不能为空")
	}
	switch req.Action {
	case "position", "move", "click", "double_click", "right_click", "middle_click", "down", "up", "drag", "scroll":
	default:
		return MouseResult{}, errors.New("不支持的鼠标操作，仅支持 position/move/click/double_click/right_click/middle_click/down/up/drag/scroll")
	}
	return mouseControlPlatform(ctx, req)
}

// KeyboardControl dispatches Unicode text typing or key chords on the host desktop.
func KeyboardControl(ctx context.Context, req KeyboardRequest) (KeyboardResult, error) {
	if err := ctx.Err(); err != nil {
		return KeyboardResult{}, err
	}
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	if req.Action == "" {
		return KeyboardResult{}, errors.New("keyboard action 不能为空")
	}
	switch req.Action {
	case "type":
		if req.Text == "" {
			return KeyboardResult{}, errors.New("type 操作需要非空 text")
		}
		if !utf8.ValidString(req.Text) || hasNulRune(req.Text) {
			return KeyboardResult{}, errors.New("输入文本必须是有效的 UTF-8 且不能包含空字节")
		}
		if utf8.RuneCountInString(req.Text) > maxKeyboardTypeRunes {
			return KeyboardResult{}, errors.New("单次键盘输入文本不能超过 4096 个字符")
		}
	case "press", "down", "up":
		if strings.TrimSpace(req.Key) == "" {
			return KeyboardResult{}, errors.New(req.Action + " 操作需要 key 参数（如 Enter 或 Ctrl+C）")
		}
	default:
		return KeyboardResult{}, errors.New("不支持的键盘操作，仅支持 type/press/down/up")
	}
	return keyboardControlPlatform(ctx, req)
}
