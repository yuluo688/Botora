//go:build !windows

package host

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
)

func getClipboardPlatform(ctx context.Context) (string, error) {
	if runtime.GOOS == "darwin" {
		out, err := exec.CommandContext(ctx, "pbpaste").Output()
		if err != nil {
			return "", err
		}
		return clipUTF8String(strings.ToValidUTF8(string(out), "\uFFFD"), maxClipboardBytes), nil
	}
	for _, cmd := range [][]string{
		{"wl-paste", "--no-newline"},
		{"xclip", "-selection", "clipboard", "-o"},
		{"xsel", "--clipboard", "--output"},
	} {
		if exe, err := exec.LookPath(cmd[0]); err == nil {
			out, err := exec.CommandContext(ctx, exe, cmd[1:]...).Output()
			if err == nil {
				return clipUTF8String(strings.ToValidUTF8(string(out), "\uFFFD"), maxClipboardBytes), nil
			}
		}
	}
	return "", errors.New("未找到可用的剪贴板工具（请安装 wl-clipboard / xclip / xsel）")
}

func setClipboardPlatform(ctx context.Context, text string) error {
	if runtime.GOOS == "darwin" {
		cmd := exec.CommandContext(ctx, "pbcopy")
		cmd.Stdin = bytes.NewBufferString(text)
		return cmd.Run()
	}
	for _, args := range [][]string{
		{"wl-copy"},
		{"xclip", "-selection", "clipboard"},
		{"xsel", "--clipboard", "--input"},
	} {
		if exe, err := exec.LookPath(args[0]); err == nil {
			cmd := exec.CommandContext(ctx, exe, args[1:]...)
			cmd.Stdin = bytes.NewBufferString(text)
			if err := cmd.Run(); err == nil {
				return nil
			}
		}
	}
	return errors.New("未找到可用的剪贴板工具（请安装 wl-clipboard / xclip / xsel）")
}
