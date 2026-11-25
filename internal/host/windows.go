package host

import "context"

// WindowInfo describes a top-level desktop window in screen coordinates.
type WindowInfo struct {
	HWND        string `json:"hwnd"`
	Title       string `json:"title"`
	ClassName   string `json:"class_name,omitempty"`
	PID         int    `json:"pid"`
	ProcessName string `json:"process_name,omitempty"`
	X           int    `json:"x"`
	Y           int    `json:"y"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Active      bool   `json:"active"`
	Minimized   bool   `json:"minimized"`
	Maximized   bool   `json:"maximized"`
}

// WindowActionRequest targets a desktop window by HWND, title substring, or process name.
type WindowActionRequest struct {
	Action      string
	HWND        string
	Title       string
	ProcessName string
	X           int
	Y           int
	Width       int
	Height      int
}

// ListWindows returns visible top-level windows matching the optional filter.
func ListWindows(ctx context.Context, filter string, includeMinimized bool) ([]WindowInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return listWindowsPlatform(ctx, filter, includeMinimized)
}

// ControlWindow focuses, minimizes, maximizes, restores, resizes/moves, or closes a window.
func ControlWindow(ctx context.Context, req WindowActionRequest) (WindowInfo, error) {
	if err := ctx.Err(); err != nil {
		return WindowInfo{}, err
	}
	return controlWindowPlatform(ctx, req)
}
