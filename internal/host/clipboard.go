package host

import (
	"context"
	"errors"
	"unicode/utf8"
)

const maxClipboardBytes = 512 << 10

// GetClipboard returns current UTF-8 text from the host system clipboard.
func GetClipboard(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return getClipboardPlatform(ctx)
}

// SetClipboard writes UTF-8 text to the host system clipboard.
func SetClipboard(ctx context.Context, text string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(text) > maxClipboardBytes {
		return 0, errors.New("剪贴板写入文本不能超过 512 KiB")
	}
	if !utf8.ValidString(text) || hasNulRune(text) {
		return 0, errors.New("剪贴板内容必须是有效 UTF-8 文本且不能包含空字节")
	}
	if err := setClipboardPlatform(ctx, text); err != nil {
		return 0, err
	}
	return len(text), nil
}

func hasNulRune(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return true
		}
	}
	return false
}
