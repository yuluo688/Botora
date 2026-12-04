package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

func EnsureDPIAwareness() {}

func getScreenInfoPlatform(ctx context.Context) (ScreenInfo, error) {
	info, err := darwinScreenInfo(ctx)
	if err != nil {
		return ScreenInfo{}, err
	}
	if windows, err := listWindowsPlatform(ctx, "", false); err == nil {
		for _, window := range windows {
			if window.Active {
				info.ActiveWindow = &window
				break
			}
		}
	}
	return info, nil
}

const darwinScreenScript = `
ObjC.import('AppKit');

function run() {
    const screens = $.NSScreen.screens;
    if (!screens || screens.count === 0) return '{}';
    const primary = screens.objectAtIndex(0).frame;
    // AppKit's vertical axis points up. Quartz mouse events measure from the top.
    const top = primary.origin.y + primary.size.height;
    const cursor = $.NSEvent.mouseLocation;
    const displays = [];
    for (let i = 0; i < screens.count; i++) {
        const screen = screens.objectAtIndex(i);
        const frame = screen.frame;
        const work = screen.visibleFrame;
        displays.push({
            index: i,
            name: ObjC.unwrap(screen.localizedName),
            primary: i === 0,
            x: Math.round(frame.origin.x),
            y: Math.round(top - frame.origin.y - frame.size.height),
            width: Math.round(frame.size.width),
            height: Math.round(frame.size.height),
            work_x: Math.round(work.origin.x),
            work_y: Math.round(top - work.origin.y - work.size.height),
            work_width: Math.round(work.size.width),
            work_height: Math.round(work.size.height),
            scale: screen.backingScaleFactor,
        });
    }
    return JSON.stringify({ cursor_x: Math.floor(cursor.x), cursor_y: Math.floor(top - cursor.y), displays });
}
`

func darwinScreenInfo(ctx context.Context) (ScreenInfo, error) {
	out, err := runDarwinScript(ctx, darwinScreenScript, nil)
	if err != nil {
		return ScreenInfo{}, fmt.Errorf("无法读取 macOS 显示器信息: %w", err)
	}
	var info ScreenInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return ScreenInfo{}, err
	}
	var bounds image.Rectangle
	for _, d := range info.Displays {
		bounds = bounds.Union(darwinDisplayBounds(d))
	}
	if bounds.Empty() {
		return ScreenInfo{}, errors.New("当前 macOS 会话没有可用的图形显示器")
	}
	info.VirtualX, info.VirtualY = bounds.Min.X, bounds.Min.Y
	info.VirtualWidth, info.VirtualHeight = bounds.Dx(), bounds.Dy()
	return info, nil
}

func darwinDisplayBounds(d DisplayInfo) image.Rectangle {
	return image.Rect(d.X, d.Y, d.X+d.Width, d.Y+d.Height)
}

func captureScreenPlatform(ctx context.Context, req CaptureScreenRequest) (CaptureScreenResult, error) {
	info, err := darwinScreenInfo(ctx)
	if err != nil {
		return CaptureScreenResult{}, err
	}
	area, err := darwinCaptureBounds(ctx, req, info)
	if err != nil {
		return CaptureScreenResult{}, err
	}
	if area.Empty() || int64(area.Dx())*int64(area.Dy()) > 64_000_000 {
		return CaptureScreenResult{}, errors.New("截图区域超出屏幕范围或尺寸过大")
	}
	work, err := os.MkdirTemp("", "botora-screen-*")
	if err != nil {
		return CaptureScreenResult{}, err
	}
	defer os.RemoveAll(work)
	path := filepath.Join(work, "screen.png")
	var img *image.RGBA
	if req.WindowHWND != "" {
		img, err = darwinScreenshot(ctx, path, "-l", req.WindowHWND, "-o")
	} else {
		img, err = captureDarwinDisplays(ctx, path, area, info.Displays)
	}
	if err != nil {
		return CaptureScreenResult{}, err
	}
	return encodeCapturedArea(img, area, info.CursorX, info.CursorY, req.IncludeCursor, req.MaxWidth, req.Quality, info.Displays)
}

func darwinCaptureBounds(ctx context.Context, req CaptureScreenRequest, info ScreenInfo) (image.Rectangle, error) {
	virtual := image.Rect(info.VirtualX, info.VirtualY, info.VirtualX+info.VirtualWidth, info.VirtualY+info.VirtualHeight)
	switch {
	case req.WindowHWND != "":
		windows, err := listWindowsPlatform(ctx, "", true)
		if err != nil {
			return image.Rectangle{}, err
		}
		for _, w := range windows {
			if w.HWND == req.WindowHWND {
				if w.Minimized {
					return image.Rectangle{}, errors.New("目标窗口已最小化或不在当前桌面空间，请先恢复或聚焦窗口再截图")
				}
				return image.Rect(w.X, w.Y, w.X+w.Width, w.Y+w.Height), nil
			}
		}
		return image.Rectangle{}, errors.New("未找到可截图的 macOS 窗口")
	case req.Width > 0:
		area := image.Rectangle{Min: image.Pt(req.X, req.Y), Max: image.Pt(req.X+req.Width, req.Y+req.Height)}
		inter := area.Intersect(virtual)
		if inter.Empty() {
			return image.Rectangle{}, errors.New("目标截图区域不在当前桌面可见范围内")
		}
		return inter, nil
	case req.AllMonitors || (req.Monitor != nil && *req.Monitor < 0):
		return virtual, nil
	case req.Monitor != nil:
		if *req.Monitor < 0 || *req.Monitor >= len(info.Displays) {
			return image.Rectangle{}, errors.New("显示器编号超出范围")
		}
		return darwinDisplayBounds(info.Displays[*req.Monitor]), nil
	default:
		return darwinDisplayBounds(info.Displays[0]), nil
	}
}

func captureDarwinDisplays(ctx context.Context, path string, area image.Rectangle, displays []DisplayInfo) (*image.RGBA, error) {
	var combined *image.RGBA
	for _, d := range displays {
		frame := darwinDisplayBounds(d)
		part := frame.Intersect(area)
		if part.Empty() {
			continue
		}
		// Prefer -R x,y,w,h in Quartz screen coordinates so multi-display ordering
		// mismatches between NSScreen.screens and screencapture -D never grab the wrong monitor.
		rectArg := fmt.Sprintf("%d,%d,%d,%d", part.Min.X, part.Min.Y, part.Dx(), part.Dy())
		shot, err := darwinScreenshot(ctx, path, "-R", rectArg)
		if err != nil {
			full, dErr := darwinScreenshot(ctx, path, "-D", strconv.Itoa(d.Index+1))
			if dErr != nil {
				return nil, err
			}
			pixels := darwinPixelBounds(part.Sub(frame.Min), frame.Size(), full.Bounds().Size())
			shot = full.SubImage(pixels).(*image.RGBA)
		}
		if part == area {
			return shot, nil
		}
		if combined == nil {
			combined = image.NewRGBA(area.Sub(area.Min))
		}
		if shot.Bounds().Size() != part.Size() {
			shot = downscaleRGBA(shot, part.Dx(), part.Dy())
		}
		draw.Draw(combined, part.Sub(area.Min), shot, shot.Bounds().Min, draw.Src)
	}
	if combined == nil {
		return nil, errors.New("截图区域未与显示器重叠")
	}
	return combined, nil
}

func darwinPixelBounds(area image.Rectangle, screen, pixels image.Point) image.Rectangle {
	return image.Rect(
		area.Min.X*pixels.X/screen.X, area.Min.Y*pixels.Y/screen.Y,
		(area.Max.X*pixels.X+screen.X-1)/screen.X, (area.Max.Y*pixels.Y+screen.Y-1)/screen.Y,
	)
}

func darwinScreenshot(ctx context.Context, path string, selection ...string) (*image.RGBA, error) {
	args := append([]string{"-x", "-t", "png"}, selection...)
	cmd := exec.CommandContext(ctx, "/usr/sbin/screencapture", append(args, path)...)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("macOS 截图失败，请检查屏幕录制权限和图形会话: %w", err)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("macOS 未生成截图，请检查屏幕录制权限: %w", err)
	}
	defer os.Remove(path)
	defer file.Close()
	decoded, err := png.Decode(file)
	if err != nil {
		return nil, err
	}
	if rgba, ok := decoded.(*image.RGBA); ok {
		return rgba, nil
	}
	rgba := image.NewRGBA(decoded.Bounds())
	draw.Draw(rgba, rgba.Bounds(), decoded, decoded.Bounds().Min, draw.Src)
	return rgba, nil
}
