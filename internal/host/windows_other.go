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

func listWindowsPlatform(ctx context.Context, filter string, _ bool) ([]WindowInfo, error) {
	if runtime.GOOS == "darwin" {
		out, err := exec.CommandContext(ctx, "osascript", "-e", `tell application "System Events" to get {name, unix id} of every application process whose background only is false`).Output()
		if err != nil {
			return nil, errors.New("无法枚举 macOS 窗口，请确认系统辅助功能权限")
		}
		var list []WindowInfo
		needle := strings.ToLower(strings.TrimSpace(filter))
		for line := range strings.SplitSeq(string(out), "\n") {
			name := strings.TrimSpace(line)
			if name == "" {
				continue
			}
			if needle != "" && !strings.Contains(strings.ToLower(name), needle) {
				continue
			}
			list = append(list, WindowInfo{Title: name, ProcessName: name})
		}
		return list, nil
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return nil, errors.New("当前环境未检测到图形显示会话")
	}
	out, err := exec.CommandContext(ctx, "wmctrl", "-lpG").Output()
	if err != nil {
		return nil, errors.New("请安装 wmctrl 或 xdotool 以枚举和管理桌面窗口")
	}
	needle := strings.ToLower(strings.TrimSpace(filter))
	var list []WindowInfo
	for line := range strings.SplitSeq(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 8 {
			continue
		}
		pid, _ := strconv.Atoi(fields[2])
		x, _ := strconv.Atoi(fields[3])
		y, _ := strconv.Atoi(fields[4])
		w, _ := strconv.Atoi(fields[5])
		h, _ := strconv.Atoi(fields[6])
		title := strings.Join(fields[8:], " ")
		if needle != "" && !strings.Contains(strings.ToLower(title), needle) && !strings.Contains(strings.ToLower(fields[0]), needle) {
			continue
		}
		list = append(list, WindowInfo{
			HWND:   fields[0],
			PID:    pid,
			X:      x,
			Y:      y,
			Width:  w,
			Height: h,
			Title:  title,
		})
	}
	return list, nil
}

func controlWindowPlatform(ctx context.Context, req WindowActionRequest) (WindowInfo, error) {
	if runtime.GOOS == "darwin" {
		target := strings.TrimSpace(req.Title)
		if target == "" {
			target = strings.TrimSpace(req.ProcessName)
		}
		if target == "" {
			return WindowInfo{}, errors.New("macOS 请提供 title 或 process")
		}
		switch req.Action {
		case "focus", "activate":
			if err := exec.CommandContext(ctx, "osascript", "-e", `tell application "`+strings.ReplaceAll(target, `"`, `\"`)+`" to activate`).Run(); err != nil {
				return WindowInfo{}, err
			}
			return WindowInfo{Title: target, ProcessName: target, Active: true}, nil
		default:
			return WindowInfo{}, errors.New("macOS 暂仅支持 focus/activate 窗口操作")
		}
	}
	list, err := listWindowsPlatform(ctx, "", true)
	if err != nil {
		return WindowInfo{}, err
	}
	var match *WindowInfo
	for i := range list {
		w := &list[i]
		if req.HWND != "" && strings.EqualFold(w.HWND, req.HWND) {
			match = w
			break
		}
		if req.Title != "" && strings.Contains(strings.ToLower(w.Title), strings.ToLower(req.Title)) {
			match = w
			break
		}
	}
	if match == nil {
		return WindowInfo{}, errors.New("未找到匹配的桌面窗口")
	}
	switch req.Action {
	case "focus", "activate":
		if err := exec.CommandContext(ctx, "wmctrl", "-i", "-a", match.HWND).Run(); err != nil {
			return WindowInfo{}, err
		}
	case "minimize":
		if err := exec.CommandContext(ctx, "xdotool", "windowminimize", match.HWND).Run(); err != nil {
			return WindowInfo{}, err
		}
	case "maximize":
		if err := exec.CommandContext(ctx, "wmctrl", "-i", "-r", match.HWND, "-b", "add,maximized_vert,maximized_horz").Run(); err != nil {
			return WindowInfo{}, err
		}
	case "restore":
		if err := exec.CommandContext(ctx, "wmctrl", "-i", "-r", match.HWND, "-b", "remove,maximized_vert,maximized_horz").Run(); err != nil {
			return WindowInfo{}, err
		}
	case "move_resize":
		spec := strconv.Itoa(0) + "," + strconv.Itoa(req.X) + "," + strconv.Itoa(req.Y) + "," + strconv.Itoa(req.Width) + "," + strconv.Itoa(req.Height)
		if err := exec.CommandContext(ctx, "wmctrl", "-i", "-r", match.HWND, "-e", spec).Run(); err != nil {
			return WindowInfo{}, err
		}
	case "close":
		if err := exec.CommandContext(ctx, "wmctrl", "-i", "-c", match.HWND).Run(); err != nil {
			return WindowInfo{}, err
		}
	default:
		return WindowInfo{}, errors.New("未知的窗口操作")
	}
	return *match, nil
}
