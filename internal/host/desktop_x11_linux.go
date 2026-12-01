package host

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"strconv"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

func connectX11Desktop(ctx context.Context) (*xgb.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	display := os.Getenv("DISPLAY")
	if display == "" {
		return nil, errors.New("当前未运行桌面会话。无头服务器可为 Botora 配置独立的虚拟 X11 显示器")
	}
	conn, err := xgb.NewConnDisplay(display)
	if err != nil {
		return nil, fmt.Errorf("无法连接 X11 显示器：%w", err)
	}
	if err := xtest.Init(conn); err != nil {
		conn.Close()
		return nil, fmt.Errorf("X11 会话未启用 XTEST 键鼠输入扩展：%w", err)
	}
	return conn, nil
}

type x11Key struct {
	code  byte
	shift bool
}

type x11Desktop struct {
	conn *xgb.Conn
	root xproto.Window
	keys map[uint32]x11Key

	mu      sync.Mutex
	closed  bool
	buttons map[byte]bool
	held    map[byte]bool
}

func currentX11Bounds(conn *xgb.Conn, root xproto.Window) (image.Rectangle, error) {
	geo, err := xproto.GetGeometry(conn, xproto.Drawable(root)).Reply()
	if err != nil {
		return image.Rectangle{}, fmt.Errorf("无法读取 X11 桌面尺寸：%w", err)
	}
	screen := image.Rect(0, 0, int(geo.Width), int(geo.Height))
	if screen.Empty() || screen.Max.X > 32767 || screen.Max.Y > 32767 {
		return image.Rectangle{}, errors.New("X11 桌面尺寸超出输入范围")
	}
	if randr.Init(conn) == nil {
		primary, err := randr.GetOutputPrimary(conn, root).Reply()
		if err == nil && primary.Output != 0 {
			output, err := randr.GetOutputInfo(conn, primary.Output, xproto.TimeCurrentTime).Reply()
			if err == nil && output.Crtc != 0 {
				crtc, err := randr.GetCrtcInfo(conn, output.Crtc, xproto.TimeCurrentTime).Reply()
				if err == nil {
					x, y := int(crtc.X), int(crtc.Y)
					monitor := image.Rect(x, y, x+int(crtc.Width), y+int(crtc.Height)).Intersect(screen)
					if !monitor.Empty() {
						return monitor, nil
					}
				}
			}
		}
	}
	return screen, nil
}

func newX11Desktop(ctx context.Context) (*x11Desktop, error) {
	conn, err := connectX11Desktop(ctx)
	if err != nil {
		return nil, err
	}
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	x := &x11Desktop{
		conn: conn, root: root, keys: make(map[uint32]x11Key),
		buttons: make(map[byte]bool), held: make(map[byte]bool),
	}
	if err := x.loadKeymap(); err != nil {
		conn.Close()
		return nil, err
	}
	return x, nil
}

func (x *x11Desktop) input() desktopVideoInput {
	return desktopVideoInput{Close: x.close, Mouse: x.mouse, Keyboard: x.keyboard}
}

func openX11VideoInput(ctx context.Context, profile desktopVideoProfile) (desktopVideoInput, error) {
	x, err := newX11Desktop(ctx)
	if err != nil {
		return desktopVideoInput{}, err
	}
	bounds, err := currentX11Bounds(x.conn, x.root)
	if err != nil {
		x.close()
		return desktopVideoInput{}, err
	}
	display := fmt.Sprintf("%s+%d,%d", os.Getenv("DISPLAY"), bounds.Min.X, bounds.Min.Y)
	// FFmpeg's XCB grabber uses MIT-SHM on local displays when it is available.
	input := x.input()
	input.Args = []string{"-f", "x11grab", "-framerate", strconv.Itoa(profile.FPS), "-draw_mouse", "0",
		"-video_size", fmt.Sprintf("%dx%d", bounds.Dx(), bounds.Dy()), "-i", display}
	input.Bounds = bounds
	return input, nil
}

func (x *x11Desktop) close() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.closed {
		return
	}
	x.closed = true
	for key := range x.held {
		x.fake(xproto.KeyRelease, key)
	}
	for button := range x.buttons {
		x.fake(xproto.ButtonRelease, button)
	}
	if len(x.held) > 0 || len(x.buttons) > 0 {
		x.conn.Sync()
	}
	x.conn.Close()
}

func (x *x11Desktop) fake(kind, value byte) {
	xtest.FakeInput(x.conn, kind, value, 0, x.root, 0, 0, 0)
}

func (x *x11Desktop) move(px, py int) error {
	if px < 0 || py < 0 || px > 32767 || py > 32767 {
		return errors.New("X11 桌面坐标超出范围")
	}
	xtest.FakeInput(x.conn, xproto.MotionNotify, 0, 0, x.root, int16(px), int16(py), 0)
	return nil
}

func x11Button(button string) byte {
	switch button {
	case "right":
		return 3
	case "middle":
		return 2
	default:
		return 1
	}
}

func (x *x11Desktop) mouse(ctx context.Context, req MouseRequest) (MouseResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return MouseResult{}, err
	}
	if x.closed {
		return MouseResult{}, errors.New("X11 键鼠会话已关闭")
	}
	if req.Action == "position" {
		pos, err := xproto.QueryPointer(x.conn, x.root).Reply()
		if err != nil {
			return MouseResult{}, err
		}
		return MouseResult{Action: req.Action, CursorX: int(pos.RootX), CursorY: int(pos.RootY)}, nil
	}
	if err := x.move(req.X, req.Y); err != nil {
		return MouseResult{}, err
	}
	button := x11Button(req.Button)
	click := func(button byte) {
		x.fake(xproto.ButtonPress, button)
		x.fake(xproto.ButtonRelease, button)
	}
	switch req.Action {
	case "move":
	case "down":
		x.fake(xproto.ButtonPress, button)
		x.buttons[button] = true
	case "up":
		x.fake(xproto.ButtonRelease, button)
		delete(x.buttons, button)
	case "click":
		click(button)
	case "double_click":
		click(button)
		xtest.FakeInput(x.conn, xproto.ButtonPress, button, 25, x.root, 0, 0, 0)
		x.fake(xproto.ButtonRelease, button)
	case "right_click":
		click(3)
	case "middle_click":
		click(2)
	case "scroll":
		for _, axis := range []struct {
			steps    int
			positive byte
			negative byte
		}{
			{linuxScrollSteps(req.DeltaY), 4, 5},
			{linuxScrollSteps(req.DeltaX), 7, 6},
		} {
			for i := 0; i < axis.steps; i++ {
				click(axis.positive)
			}
			for i := 0; i > axis.steps; i-- {
				click(axis.negative)
			}
		}
	default:
		return MouseResult{}, errors.New("不支持的 X11 鼠标输入")
	}
	return MouseResult{Action: req.Action, CursorX: req.X, CursorY: req.Y}, nil
}

func (x *x11Desktop) loadKeymap() error {
	setup := xproto.Setup(x.conn)
	first, last := byte(setup.MinKeycode), byte(setup.MaxKeycode)
	mapping, err := xproto.GetKeyboardMapping(x.conn, setup.MinKeycode, last-first+1).Reply()
	if err != nil {
		return fmt.Errorf("无法读取 X11 键盘映射：%w", err)
	}
	stride := int(mapping.KeysymsPerKeycode)
	if stride == 0 || len(mapping.Keysyms) != (int(last)-int(first)+1)*stride {
		return errors.New("X11 键盘映射无效")
	}
	for level := range min(stride, 2) {
		for offset := 0; offset < len(mapping.Keysyms); offset += stride {
			sym := uint32(mapping.Keysyms[offset+level])
			if _, exists := x.keys[sym]; sym != 0 && !exists {
				x.keys[sym] = x11Key{code: first + byte(offset/stride), shift: level == 1}
			}
		}
	}
	return nil
}

func (x *x11Desktop) keyboard(ctx context.Context, req KeyboardRequest) (KeyboardResult, error) {
	symbols, err := linuxKeyboardSymbols(req)
	if err != nil {
		return KeyboardResult{}, err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return KeyboardResult{}, err
	}
	if x.closed {
		return KeyboardResult{}, errors.New("X11 键鼠会话已关闭")
	}
	keys := make([]x11Key, len(symbols))
	for i, sym := range symbols {
		var found bool
		if keys[i], found = x.keys[sym]; !found {
			if req.Action == "type" {
				// xdotool can temporarily map characters outside the desktop's layout.
				return keyboardControlPlatform(ctx, req)
			}
			return KeyboardResult{}, fmt.Errorf("当前 X11 键盘布局不包含按键 %q", req.Key)
		}
	}
	shift := x.keys[linuxNamedKeysyms["shift"]].code
	if req.Action == "type" {
		for _, key := range keys {
			modify := key.shift && shift != 0 && !x.held[shift]
			if modify {
				x.fake(xproto.KeyPress, shift)
			}
			x.fake(xproto.KeyPress, key.code)
			x.fake(xproto.KeyRelease, key.code)
			if modify {
				x.fake(xproto.KeyRelease, shift)
			}
		}
		return KeyboardResult{Action: req.Action, Detail: strconv.Itoa(len(keys)) + " 字符"}, nil
	}
	// A printable symbol on the shifted level needs Shift unless the chord
	// already includes either Shift key.
	needShift := false
	shiftPresent := false
	rightShift := x.keys[linuxNamedKeysyms["shiftright"]].code
	for _, key := range keys {
		needShift = needShift || key.shift
		shiftPresent = shiftPresent || key.code == shift || key.code == rightShift
	}
	if needShift && !shiftPresent && shift != 0 {
		keys = append([]x11Key{{code: shift}}, keys...)
	}
	if req.Action != "up" {
		for _, key := range keys {
			if !x.held[key.code] {
				x.fake(xproto.KeyPress, key.code)
			}
			if req.Action == "down" {
				x.held[key.code] = true
			}
		}
	}
	if req.Action != "down" {
		for i := len(keys) - 1; i >= 0; i-- {
			key := keys[i]
			if req.Action == "press" && x.held[key.code] {
				continue
			}
			x.fake(xproto.KeyRelease, key.code)
			delete(x.held, key.code)
		}
	}
	return KeyboardResult{Action: req.Action, Detail: req.Key}, nil
}
