package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const darwinWindowListScript = `
ObjC.import('AppKit');
ObjC.import('CoreGraphics');

function run() {
    let options = $.kCGWindowListExcludeDesktopElements;
    if (!request) options |= $.kCGWindowListOptionOnScreenOnly;
    const items = ObjC.deepUnwrap($.CGWindowListCopyWindowInfo(options, $.kCGNullWindowID)) || [];
    const frontPID = $.NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier;
    const windows = [];
    let foundActive = false;
    for (const item of items) {
        const rect = item.kCGWindowBounds;
        if (item.kCGWindowLayer !== 0 || !rect || rect.Width <= 0 || rect.Height <= 0) continue;
        const visible = Boolean(item.kCGWindowIsOnscreen);
        const active = !foundActive && visible && item.kCGWindowOwnerPID === frontPID;
        foundActive = foundActive || active;
        windows.push({
            hwnd: String(item.kCGWindowNumber),
            title: item.kCGWindowName || '',
            pid: item.kCGWindowOwnerPID,
            process_name: item.kCGWindowOwnerName || '',
            x: Math.round(rect.X),
            y: Math.round(rect.Y),
            width: Math.round(rect.Width),
            height: Math.round(rect.Height),
            active,
            minimized: !visible,
        });
    }
    return JSON.stringify(windows);
}
`

func listWindowsPlatform(ctx context.Context, filter string, includeMinimized bool) ([]WindowInfo, error) {
	out, err := runDarwinScript(ctx, darwinWindowListScript, includeMinimized)
	if err != nil {
		return nil, fmt.Errorf("无法枚举 macOS 窗口: %w", err)
	}
	var windows []WindowInfo
	if err := json.Unmarshal(out, &windows); err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(filter))
	if needle == "" {
		return windows, nil
	}
	filtered := windows[:0]
	for _, w := range windows {
		if strings.Contains(strings.ToLower(w.Title), needle) || strings.Contains(strings.ToLower(w.ProcessName), needle) || w.HWND == needle {
			filtered = append(filtered, w)
		}
	}
	return filtered, nil
}

const darwinWindowFocusScript = `
function run() {
    const systemEvents = Application('System Events');
    const processes = systemEvents.applicationProcesses.whose({ unixId: request.pid })();
    if (processes.length !== 1) throw new Error('指定窗口所属应用已退出');
    const app = processes[0];
    const windows = app.windows();
    let matches = windows.filter(window => {
        const [x, y] = window.position();
        const [width, height] = window.size();
        return Math.abs(x - request.x) <= 1 && Math.abs(y - request.y) <= 1 &&
            Math.abs(width - request.width) <= 1 && Math.abs(height - request.height) <= 1;
    });
    if (matches.length !== 1 && request.title) {
        matches = windows.filter(window => window.name() === request.title);
    }
    if (matches.length !== 1) throw new Error('无法唯一定位要聚焦的窗口');
    const window = matches[0];
    if (request.minimized) {
        const minimized = window.attributes.byName('AXMinimized');
        if (minimized.value()) minimized.value = false;
    }
    app.frontmost = true;
    systemEvents.perform(window.actions.byName('AXRaise'));
}
`

func controlWindowPlatform(ctx context.Context, req WindowActionRequest) (WindowInfo, error) {
	if req.Action != "focus" && req.Action != "activate" {
		return WindowInfo{}, errors.New("macOS 的窗口操作支持 focus 和 activate")
	}
	title := strings.ToLower(strings.TrimSpace(req.Title))
	process := strings.ToLower(strings.TrimSpace(req.ProcessName))
	hwnd := strings.TrimSpace(req.HWND)
	if hwnd == "" && title == "" && process == "" {
		return WindowInfo{}, errors.New("请提供 hwnd、title 或 process 来定位目标窗口")
	}
	windows, err := listWindowsPlatform(ctx, "", true)
	if err != nil {
		return WindowInfo{}, err
	}
	for _, window := range windows {
		if hwnd != "" && window.HWND != hwnd {
			continue
		}
		if hwnd == "" && (!strings.Contains(strings.ToLower(window.Title), title) || !strings.Contains(strings.ToLower(window.ProcessName), process)) {
			continue
		}
		if _, err := runDarwinScript(ctx, darwinWindowFocusScript, window); err != nil {
			return WindowInfo{}, fmt.Errorf("无法聚焦 macOS 窗口，请检查辅助功能及自动化权限: %w", err)
		}
		window.Active, window.Minimized = true, false
		return window, nil
	}
	return WindowInfo{}, errors.New("未找到匹配的 macOS 窗口")
}
