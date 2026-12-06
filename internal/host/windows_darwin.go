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
    const rawItems = $.CGWindowListCopyWindowInfo(options, $.kCGNullWindowID);
    let items = rawItems ? ObjC.deepUnwrap(rawItems) : [];
    if (!Array.isArray(items)) {
        if (rawItems && typeof rawItems.count === 'function' && typeof rawItems.objectAtIndex === 'function') {
            const total = Number(rawItems.count());
            items = [];
            for (let i = 0; i < total; i++) {
                items.push(ObjC.deepUnwrap(rawItems.objectAtIndex(i)));
            }
        } else {
            items = [];
        }
    }
    const frontApp = $.NSWorkspace.sharedWorkspace.frontmostApplication;
    const frontPID = frontApp ? frontApp.processIdentifier : -1;
    const ignoredHelperOwners = new Set(['Dock', 'Window Server', 'Control Center', 'Notification Center', 'SystemUIServer']);
    const windows = [];
    let foundActive = false;
    for (const item of items) {
        if (!item || typeof item !== 'object') continue;
        const rect = item.kCGWindowBounds;
        if (item.kCGWindowLayer !== 0 || !rect || rect.Width <= 1 || rect.Height <= 1) continue;
        if (typeof item.kCGWindowAlpha === 'number' && item.kCGWindowAlpha === 0) continue;
        const ownerName = item.kCGWindowOwnerName || '';
        const winName = item.kCGWindowName || '';
        if (!winName && ignoredHelperOwners.has(ownerName)) continue;
        const visible = Boolean(item.kCGWindowIsOnscreen);
        const active = !foundActive && visible && item.kCGWindowOwnerPID === frontPID;
        foundActive = foundActive || active;
        windows.push({
            hwnd: String(item.kCGWindowNumber),
            title: winName,
            pid: item.kCGWindowOwnerPID,
            process_name: ownerName,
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

const darwinWindowControlScript = `
function resolveAXWindow(app, req) {
    const windows = app.windows();
    if (!windows || windows.length === 0) {
        throw new Error('目标应用当前没有可操作的窗口');
    }
    let matches = windows.filter(window => {
        try {
            const [x, y] = window.position();
            const [width, height] = window.size();
            return Math.abs(x - req.x) <= 2 && Math.abs(y - req.y) <= 2 &&
                Math.abs(width - req.width) <= 2 && Math.abs(height - req.height) <= 2;
        } catch (_) {
            return false;
        }
    });
    if (matches.length > 1 && req.title) {
        const named = matches.filter(window => {
            try { return window.name() === req.title; } catch (_) { return false; }
        });
        if (named.length > 0) matches = named;
    }
    if (matches.length === 0 && req.title) {
        matches = windows.filter(window => {
            try { return window.name() === req.title; } catch (_) { return false; }
        });
    }
    if (matches.length > 0) {
        return matches[0];
    }
    const idx = Math.max(0, Math.min(windows.length - 1, req.same_pid_index || 0));
    return windows[idx];
}

function unminimizeAndShow(app, window) {
    try {
        if (!app.visible()) app.visible = true;
    } catch (_) {}
    try {
        const minimized = window.attributes.byName('AXMinimized');
        if (minimized && minimized.value()) minimized.value = false;
    } catch (_) {}
}

function raiseWindow(systemEvents, app, window) {
    app.frontmost = true;
    try {
        window.actions.byName('AXRaise').perform();
    } catch (_) {
        try { systemEvents.perform(window.actions.byName('AXRaise')); } catch (_) {}
    }
}

function run() {
    const systemEvents = Application('System Events');
    const processes = systemEvents.applicationProcesses.whose({ unixId: request.pid })();
    if (processes.length !== 1) throw new Error('指定窗口所属应用已退出');
    const app = processes[0];
    const window = resolveAXWindow(app, request);

    switch (request.action) {
    case 'focus':
    case 'activate':
        unminimizeAndShow(app, window);
        raiseWindow(systemEvents, app, window);
        break;
    case 'minimize':
        window.attributes.byName('AXMinimized').value = true;
        break;
    case 'maximize': {
        unminimizeAndShow(app, window);
        raiseWindow(systemEvents, app, window);
        const area = request.work_area;
        let resized = false;
        if (area && area.width > 0 && area.height > 0) {
            try {
                window.position = [area.x, area.y];
                window.size = [area.width, area.height];
                const [nw, nh] = window.size();
                resized = Math.abs(nw - request.width) > 4 || Math.abs(nh - request.height) > 4 ||
                    (Math.abs(nw - area.width) <= 20 && Math.abs(nh - area.height) <= 20);
            } catch (_) {}
        }
        if (!resized) {
            const buttons = window.buttons();
            const zoomBtn = buttons.find(b => {
                try { return b.subrole() === 'AXZoomButton'; } catch (_) { return false; }
            });
            if (zoomBtn) {
                zoomBtn.click();
            } else {
                throw new Error('目标窗口不支持调整为最大化');
            }
        }
        break;
    }
    case 'restore':
        unminimizeAndShow(app, window);
        try {
            const fs = window.attributes.byName('AXFullScreen');
            if (fs && fs.value()) fs.value = false;
        } catch (_) {}
        raiseWindow(systemEvents, app, window);
        break;
    case 'move_resize':
        unminimizeAndShow(app, window);
        window.position = [request.target_x, request.target_y];
        window.size = [request.target_width, request.target_height];
        break;
    case 'close': {
        let closeBtn = null;
        try {
            const buttons = window.buttons();
            closeBtn = buttons.find(b => {
                try { return b.subrole() === 'AXCloseButton'; } catch (_) { return false; }
            }) || window.buttons.byName('AXCloseButton');
        } catch (_) {}
        if (!closeBtn) throw new Error('目标窗口未提供关闭按钮');
        closeBtn.click();
        break;
    }
    default:
        throw new Error('未知的 macOS 窗口操作');
    }
}
`

func controlWindowPlatform(ctx context.Context, req WindowActionRequest) (WindowInfo, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "focus", "activate", "minimize", "maximize", "restore", "move_resize", "close":
	default:
		return WindowInfo{}, errors.New("未知的窗口操作，仅支持 list/focus/minimize/maximize/restore/move_resize/close")
	}
	if action == "move_resize" && (req.Width <= 0 || req.Height <= 0) {
		return WindowInfo{}, errors.New("move_resize 需要正数 width 和 height")
	}

	windows, err := listWindowsPlatform(ctx, "", true)
	if err != nil {
		return WindowInfo{}, err
	}
	matches, samePIDIndex, err := darwinSelectWindowCandidates(windows, req)
	if err != nil {
		return WindowInfo{}, err
	}
	target := matches[0]

	type workAreaRect struct {
		X      int `json:"x"`
		Y      int `json:"y"`
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	payload := struct {
		Action       string        `json:"action"`
		HWND         string        `json:"hwnd"`
		Title        string        `json:"title"`
		PID          int           `json:"pid"`
		X            int           `json:"x"`
		Y            int           `json:"y"`
		Width        int           `json:"width"`
		Height       int           `json:"height"`
		SamePIDIndex int           `json:"same_pid_index"`
		TargetX      int           `json:"target_x"`
		TargetY      int           `json:"target_y"`
		TargetWidth  int           `json:"target_width"`
		TargetHeight int           `json:"target_height"`
		WorkArea     *workAreaRect `json:"work_area,omitempty"`
	}{
		Action:       action,
		HWND:         target.HWND,
		Title:        target.Title,
		PID:          target.PID,
		X:            target.X,
		Y:            target.Y,
		Width:        target.Width,
		Height:       target.Height,
		SamePIDIndex: samePIDIndex,
		TargetX:      req.X,
		TargetY:      req.Y,
		TargetWidth:  req.Width,
		TargetHeight: req.Height,
	}
	if action == "maximize" {
		if info, sErr := darwinScreenInfo(ctx); sErr == nil {
			if best, ok := darwinWorkAreaForWindow(target, info.Displays); ok {
				payload.WorkArea = &workAreaRect{
					X: best.WorkX, Y: best.WorkY, Width: best.WorkWidth, Height: best.WorkHeight,
				}
			}
		}
	}

	if _, err := runDarwinScript(ctx, darwinWindowControlScript, payload); err != nil {
		return WindowInfo{}, fmt.Errorf("无法执行 macOS 窗口操作（%s），请检查辅助功能及自动化权限: %w", action, err)
	}
	if action == "close" {
		return target, nil
	}
	if refreshed, rErr := listWindowsPlatform(ctx, "", true); rErr == nil {
		for _, w := range refreshed {
			if w.HWND == target.HWND {
				return w, nil
			}
		}
	}
	switch action {
	case "focus", "activate", "restore":
		target.Active, target.Minimized = true, false
	case "minimize":
		target.Active, target.Minimized = false, true
	case "maximize":
		target.Active, target.Minimized, target.Maximized = true, false, true
	case "move_resize":
		target.X, target.Y, target.Width, target.Height = req.X, req.Y, req.Width, req.Height
	}
	return target, nil
}
