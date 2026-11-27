//go:build !windows

package host

import (
	"context"
	"errors"
	"image"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func EnsureDPIAwareness() {}

func getScreenInfoPlatform(ctx context.Context) (ScreenInfo, error) {
	if runtime.GOOS == "darwin" {
		info := ScreenInfo{Displays: []DisplayInfo{{Index: 0, Name: "Main", Primary: true, Scale: 1}}}
		if out, err := exec.CommandContext(ctx, "osascript", "-e", `tell application "Finder" to get bounds of window of desktop`).Output(); err == nil {
			parts := strings.Split(strings.TrimSpace(string(out)), ",")
			if len(parts) == 4 {
				w, _ := strconv.Atoi(strings.TrimSpace(parts[2]))
				h, _ := strconv.Atoi(strings.TrimSpace(parts[3]))
				if w > 0 && h > 0 {
					info.VirtualWidth, info.VirtualHeight = w, h
					info.Displays[0].Width, info.Displays[0].Height = w, h
					info.Displays[0].WorkWidth, info.Displays[0].WorkHeight = w, h
				}
			}
		}
		return info, nil
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return ScreenInfo{}, errors.New("当前环境未检测到图形显示会话（DISPLAY / WAYLAND_DISPLAY 为空）")
	}
	info := ScreenInfo{Displays: []DisplayInfo{{Index: 0, Name: "Display-0", Primary: true, Scale: 1}}}
	if out, err := exec.CommandContext(ctx, "xdpyinfo").Output(); err == nil {
		for line := range strings.SplitSeq(string(out), "\n") {
			if strings.Contains(line, "dimensions:") {
				fields := strings.Fields(line)
				for _, f := range fields {
					if xIdx := strings.IndexByte(f, 'x'); xIdx > 0 {
						w, err1 := strconv.Atoi(f[:xIdx])
						h, err2 := strconv.Atoi(f[xIdx+1:])
						if err1 == nil && err2 == nil && w > 0 && h > 0 {
							info.VirtualWidth, info.VirtualHeight = w, h
							info.Displays[0].Width, info.Displays[0].Height = w, h
							info.Displays[0].WorkWidth, info.Displays[0].WorkHeight = w, h
							break
						}
					}
				}
				break
			}
		}
	}
	if out, err := exec.CommandContext(ctx, "xdotool", "getmouselocation", "--shell").Output(); err == nil {
		for line := range strings.SplitSeq(string(out), "\n") {
			if strings.HasPrefix(line, "X=") {
				info.CursorX, _ = strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(line), "X="))
			} else if strings.HasPrefix(line, "Y=") {
				info.CursorY, _ = strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(line), "Y="))
			}
		}
	}
	return info, nil
}

func captureScreenPlatform(ctx context.Context, req CaptureScreenRequest) (CaptureScreenResult, error) {
	tmpDir, err := os.MkdirTemp("", "botora-screen-*")
	if err != nil {
		return CaptureScreenResult{}, err
	}
	defer os.RemoveAll(tmpDir)
	imgPath := filepath.Join(tmpDir, "screen.png")

	var captured bool
	if runtime.GOOS == "darwin" {
		if exe, err := exec.LookPath("screencapture"); err == nil {
			if err := exec.CommandContext(ctx, exe, "-x", "-t", "png", imgPath).Run(); err == nil {
				captured = true
			}
		}
	} else {
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return CaptureScreenResult{}, errors.New("当前环境未检测到图形显示会话（DISPLAY / WAYLAND_DISPLAY 为空）")
		}
		for _, candidate := range [][]string{
			{"grim", imgPath},
			{"scrot", "-z", imgPath},
			{"import", "-window", "root", imgPath},
			{"gnome-screenshot", "-f", imgPath},
		} {
			if exe, err := exec.LookPath(candidate[0]); err == nil {
				if err := exec.CommandContext(ctx, exe, candidate[1:]...).Run(); err == nil {
					captured = true
					break
				}
			}
		}
	}
	if !captured {
		return CaptureScreenResult{}, errors.New("未找到可用的屏幕截图工具（Linux 请安装 grim/scrot/imagemagick，macOS 使用 screencapture）")
	}
	f, err := os.Open(imgPath)
	if err != nil {
		return CaptureScreenResult{}, err
	}
	defer f.Close()
	decoded, _, err := image.Decode(f)
	if err != nil {
		return CaptureScreenResult{}, err
	}
	b := decoded.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			rgba.Set(x-b.Min.X, y-b.Min.Y, decoded.At(x, y))
		}
	}
	if req.Width > 0 && req.Height > 0 {
		rect := image.Rect(req.X, req.Y, req.X+req.Width, req.Y+req.Height).Intersect(rgba.Bounds())
		if rect.Empty() {
			return CaptureScreenResult{}, errors.New("截图区域超出屏幕范围")
		}
		cropped := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			for x := rect.Min.X; x < rect.Max.X; x++ {
				cropped.Set(x-rect.Min.X, y-rect.Min.Y, rgba.RGBAAt(x, y))
			}
		}
		info, _ := getScreenInfoPlatform(ctx)
		return encodeCapturedImage(cropped, rect.Min.X, rect.Min.Y, info.CursorX, info.CursorY, req.IncludeCursor, req.MaxWidth, req.Quality, info.Displays)
	}
	info, _ := getScreenInfoPlatform(ctx)
	return encodeCapturedImage(rgba, 0, 0, info.CursorX, info.CursorY, req.IncludeCursor, req.MaxWidth, req.Quality, info.Displays)
}
