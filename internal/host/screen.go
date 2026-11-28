package host

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
)

const (
	defaultCaptureMaxWidth = 2560
	maxCaptureMaxWidth     = 3840
	defaultCaptureQuality  = 82
	maxCaptureJPEGBytes    = 3 << 20
)

// DisplayInfo describes one physical or virtual display monitor in screen coordinates.
type DisplayInfo struct {
	Index      int     `json:"index"`
	Name       string  `json:"name"`
	Primary    bool    `json:"primary"`
	X          int     `json:"x"`
	Y          int     `json:"y"`
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	WorkX      int     `json:"work_x"`
	WorkY      int     `json:"work_y"`
	WorkWidth  int     `json:"work_width"`
	WorkHeight int     `json:"work_height"`
	Scale      float64 `json:"scale"`
}

// ScreenInfo summarizes the host virtual desktop, monitors, pointer, and foreground window.
type ScreenInfo struct {
	VirtualX      int           `json:"virtual_x"`
	VirtualY      int           `json:"virtual_y"`
	VirtualWidth  int           `json:"virtual_width"`
	VirtualHeight int           `json:"virtual_height"`
	CursorX       int           `json:"cursor_x"`
	CursorY       int           `json:"cursor_y"`
	Displays      []DisplayInfo `json:"displays"`
	ActiveWindow  *WindowInfo   `json:"active_window,omitempty"`
}

// CaptureScreenRequest selects the monitor, window, or rectangle to capture.
type CaptureScreenRequest struct {
	Monitor       *int
	AllMonitors   bool
	WindowHWND    string
	X             int
	Y             int
	Width         int
	Height        int
	MaxWidth      int
	Quality       int
	IncludeCursor bool
}

// CaptureScreenResult returns the encoded JPEG plus exact coordinate mapping back to the host screen.
type CaptureScreenResult struct {
	JPEG          []byte        `json:"-"`
	ImageWidth    int           `json:"image_width"`
	ImageHeight   int           `json:"image_height"`
	OriginX       int           `json:"origin_x"`
	OriginY       int           `json:"origin_y"`
	CaptureWidth  int           `json:"capture_width"`
	CaptureHeight int           `json:"capture_height"`
	ScaleX        float64       `json:"scale_x"`
	ScaleY        float64       `json:"scale_y"`
	CursorX       int           `json:"cursor_x"`
	CursorY       int           `json:"cursor_y"`
	Displays      []DisplayInfo `json:"displays,omitempty"`
}

// GetScreenInfo inspects host monitors, cursor position, and active window.
func GetScreenInfo(ctx context.Context) (ScreenInfo, error) {
	if err := ctx.Err(); err != nil {
		return ScreenInfo{}, err
	}
	return getScreenInfoPlatform(ctx)
}

// CaptureScreen captures a monitor, virtual desktop, window, or rectangular region as JPEG.
func CaptureScreen(ctx context.Context, req CaptureScreenRequest) (CaptureScreenResult, error) {
	if err := ctx.Err(); err != nil {
		return CaptureScreenResult{}, err
	}
	if req.MaxWidth <= 0 {
		req.MaxWidth = defaultCaptureMaxWidth
	} else if req.MaxWidth > maxCaptureMaxWidth {
		req.MaxWidth = maxCaptureMaxWidth
	}
	if req.Quality <= 0 {
		req.Quality = defaultCaptureQuality
	} else if req.Quality < 25 {
		req.Quality = 25
	} else if req.Quality > 95 {
		req.Quality = 95
	}
	if req.Width < 0 || req.Height < 0 || (req.Width > 0) != (req.Height > 0) {
		return CaptureScreenResult{}, errors.New("截图区域 width 与 height 须同时为正数或同时省略")
	}
	return captureScreenPlatform(ctx, req)
}

func encodeCapturedImage(img *image.RGBA, originX, originY, cursorX, cursorY int, includeCursor bool, maxWidth, quality int, displays []DisplayInfo) (CaptureScreenResult, error) {
	area := image.Rect(originX, originY, originX+img.Bounds().Dx(), originY+img.Bounds().Dy())
	return encodeCapturedArea(img, area, cursorX, cursorY, includeCursor, maxWidth, quality, displays)
}

func encodeCapturedArea(img *image.RGBA, area image.Rectangle, cursorX, cursorY int, includeCursor bool, maxWidth, quality int, displays []DisplayInfo) (CaptureScreenResult, error) {
	b := img.Bounds()
	capW, capH := area.Dx(), area.Dy()
	if b.Empty() || area.Empty() {
		return CaptureScreenResult{}, errors.New("截图尺寸无效")
	}
	if includeCursor && image.Pt(cursorX, cursorY).In(area) {
		drawCursorMarker(img, (cursorX-area.Min.X)*b.Dx()/capW, (cursorY-area.Min.Y)*b.Dy()/capH)
	}
	outImg := img
	if maxWidth > 0 && b.Dx() > maxWidth {
		targetW := maxWidth
		targetH := max(1, int(math.Round(float64(b.Dy())*float64(targetW)/float64(b.Dx()))))
		outImg = downscaleRGBA(img, targetW, targetH)
	}
	outBounds := outImg.Bounds()
	imgW, imgH := outBounds.Dx(), outBounds.Dy()

	var jpegBytes []byte
	for _, q := range []int{quality, min(quality, 68), min(quality, 52), 38} {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, outImg, &jpeg.Options{Quality: q}); err != nil {
			return CaptureScreenResult{}, err
		}
		jpegBytes = buf.Bytes()
		if len(jpegBytes) <= maxCaptureJPEGBytes {
			break
		}
	}
	if len(jpegBytes) > maxCaptureJPEGBytes {
		return CaptureScreenResult{}, errors.New("截图编码体积过大，请缩小区域或降低 max_width")
	}
	return CaptureScreenResult{
		JPEG:          jpegBytes,
		ImageWidth:    imgW,
		ImageHeight:   imgH,
		OriginX:       area.Min.X,
		OriginY:       area.Min.Y,
		CaptureWidth:  capW,
		CaptureHeight: capH,
		ScaleX:        round4(float64(capW) / float64(imgW)),
		ScaleY:        round4(float64(capH) / float64(imgH)),
		CursorX:       cursorX,
		CursorY:       cursorY,
		Displays:      displays,
	}, nil
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func downscaleRGBA(src *image.RGBA, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		sy := (y * srcH) / dstH
		sy2 := min(srcH-1, ((y+1)*srcH)/dstH)
		if sy2 < sy {
			sy2 = sy
		}
		for x := 0; x < dstW; x++ {
			sx := (x * srcW) / dstW
			sx2 := min(srcW-1, ((x+1)*srcW)/dstW)
			if sx2 < sx {
				sx2 = sx
			}
			var rSum, gSum, bSum, count uint32
			for py := sy; py <= sy2; py++ {
				rowOff := py * src.Stride
				for px := sx; px <= sx2; px++ {
					off := rowOff + px*4
					rSum += uint32(src.Pix[off])
					gSum += uint32(src.Pix[off+1])
					bSum += uint32(src.Pix[off+2])
					count++
				}
			}
			if count == 0 {
				count = 1
			}
			doff := y*dst.Stride + x*4
			dst.Pix[doff] = uint8(rSum / count)
			dst.Pix[doff+1] = uint8(gSum / count)
			dst.Pix[doff+2] = uint8(bSum / count)
			dst.Pix[doff+3] = 255
		}
	}
	return dst
}

// drawCursorMarker overlays a small high-contrast crosshair at the live pointer coordinates.
func drawCursorMarker(img *image.RGBA, cx, cy int) {
	b := img.Bounds()
	if cx < 0 || cy < 0 || cx >= b.Dx() || cy >= b.Dy() {
		return
	}
	set := func(x, y int, c color.RGBA) {
		if x >= 0 && y >= 0 && x < b.Dx() && y < b.Dy() {
			img.SetRGBA(b.Min.X+x, b.Min.Y+y, c)
		}
	}
	outer := color.RGBA{0, 0, 0, 255}
	inner := color.RGBA{255, 68, 58, 255}
	for d := -7; d <= 7; d++ {
		if d >= -2 && d <= 2 {
			continue
		}
		set(cx+d, cy-1, outer)
		set(cx+d, cy+1, outer)
		set(cx-1, cy+d, outer)
		set(cx+1, cy+d, outer)
		set(cx+d, cy, inner)
		set(cx, cy+d, inner)
	}
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			set(cx+dx, cy+dy, inner)
		}
	}
}
