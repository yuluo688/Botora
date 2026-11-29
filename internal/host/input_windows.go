//go:build windows

package host

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procSendInput      = user32.NewProc("SendInput")
	procMapVirtualKeyW = user32.NewProc("MapVirtualKeyW")
)

const (
	inputTypeMouse    = 0
	inputTypeKeyboard = 1

	mouseEventfMove        = 0x0001
	mouseEventfLeftDown    = 0x0002
	mouseEventfLeftUp      = 0x0004
	mouseEventfRightDown   = 0x0008
	mouseEventfRightUp     = 0x0010
	mouseEventfMiddleDown  = 0x0020
	mouseEventfMiddleUp    = 0x0040
	mouseEventfWheel       = 0x0800
	mouseEventfHWheel      = 0x1000
	mouseEventfVirtualDesk = 0x4000
	mouseEventfAbsolute    = 0x8000

	keyEventfExtendedKey = 0x0001
	keyEventfKeyUp       = 0x0002
	keyEventfUnicode     = 0x0004

	wheelDelta = 120
)

type mouseInput struct {
	dx          int32
	dy          int32
	mouseData   uint32
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
}

type inputMouse struct {
	typ uint32
	mi  mouseInput
}

type inputKeybd struct {
	typ uint32
	ki  keybdInput
	pad [8]byte
}

func sendMouseInputs(items ...inputMouse) error {
	if len(items) == 0 {
		return nil
	}
	sent, _, err := procSendInput.Call(
		uintptr(len(items)),
		uintptr(unsafe.Pointer(&items[0])),
		unsafe.Sizeof(items[0]),
	)
	if sent == 0 {
		if err != nil && !errors.Is(err, windows.ERROR_SUCCESS) {
			return desktopContextError(err)
		}
		return desktopContextError(errors.New("鼠标输入发送失败（系统可能处于锁屏或受保护桌面）"))
	}
	return nil
}

func sendKeybdInputs(items []inputKeybd) error {
	if len(items) == 0 {
		return nil
	}
	const chunkSize = 64
	for start := 0; start < len(items); start += chunkSize {
		end := min(len(items), start+chunkSize)
		batch := items[start:end]
		sent, _, err := procSendInput.Call(
			uintptr(len(batch)),
			uintptr(unsafe.Pointer(&batch[0])),
			unsafe.Sizeof(batch[0]),
		)
		if sent == 0 {
			if err != nil && !errors.Is(err, windows.ERROR_SUCCESS) {
				return desktopContextError(err)
			}
			return desktopContextError(errors.New("键盘输入发送失败（系统可能处于锁屏或受保护桌面）"))
		}
		if end < len(items) {
			time.Sleep(2 * time.Millisecond)
		}
	}
	return nil
}

func normalizeDesktopPoint(x, y, vx, vy, vw, vh int) (int32, int32) {
	nx := int32(0)
	ny := int32(0)
	if vw > 1 {
		nx = int32(math.Round(float64(x-vx) * 65535.0 / float64(vw-1)))
	}
	if vh > 1 {
		ny = int32(math.Round(float64(y-vy) * 65535.0 / float64(vh-1)))
	}
	return nx, ny
}

func validateAndMovePointer(x, y int) (int32, int32, error) {
	EnsureDPIAwareness()
	displays, err := enumDisplays()
	if err != nil {
		return 0, 0, err
	}
	vx, vy, vw, vh := virtualDesktopRect(displays)
	if vw <= 0 || vh <= 0 {
		return 0, 0, errors.New("当前会话没有可用的图形桌面")
	}
	if x < vx || y < vy || x >= vx+vw || y >= vy+vh {
		return 0, 0, errors.New("鼠标坐标超出当前桌面可见范围")
	}
	_, _, _ = procSetCursorPos.Call(uintptr(int32(x)), uintptr(int32(y)))
	nx, ny := normalizeDesktopPoint(x, y, vx, vy, vw, vh)
	return nx, ny, nil
}

func mouseButtonFlags(button string) (downFlag, upFlag uint32, err error) {
	switch button {
	case "", "left":
		return mouseEventfLeftDown, mouseEventfLeftUp, nil
	case "right":
		return mouseEventfRightDown, mouseEventfRightUp, nil
	case "middle":
		return mouseEventfMiddleDown, mouseEventfMiddleUp, nil
	default:
		return 0, 0, errors.New("button 仅支持 left、right 或 middle")
	}
}

func mouseControlPlatform(ctx context.Context, req MouseRequest) (MouseResult, error) {
	EnsureDPIAwareness()
	if req.Action == "position" {
		cx, cy := getCursorPosition()
		return MouseResult{Action: req.Action, CursorX: cx, CursorY: cy}, nil
	}

	nx, ny, err := validateAndMovePointer(req.X, req.Y)
	if err != nil {
		return MouseResult{}, err
	}

	absMove := func(ax, ay int32) inputMouse {
		return inputMouse{
			typ: inputTypeMouse,
			mi: mouseInput{
				dx:      ax,
				dy:      ay,
				dwFlags: mouseEventfMove | mouseEventfAbsolute | mouseEventfVirtualDesk,
			},
		}
	}

	switch req.Action {
	case "move":
		if err := sendMouseInputs(absMove(nx, ny)); err != nil {
			return MouseResult{}, err
		}
	case "click":
		downF, upF, bErr := mouseButtonFlags(req.Button)
		if bErr != nil {
			return MouseResult{}, bErr
		}
		if err := sendMouseInputs(
			absMove(nx, ny),
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: downF | mouseEventfAbsolute | mouseEventfVirtualDesk}},
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: upF | mouseEventfAbsolute | mouseEventfVirtualDesk}},
		); err != nil {
			return MouseResult{}, err
		}
	case "double_click":
		if err := sendMouseInputs(
			absMove(nx, ny),
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: mouseEventfLeftDown | mouseEventfAbsolute | mouseEventfVirtualDesk}},
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: mouseEventfLeftUp | mouseEventfAbsolute | mouseEventfVirtualDesk}},
		); err != nil {
			return MouseResult{}, err
		}
		time.Sleep(45 * time.Millisecond)
		if err := sendMouseInputs(
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: mouseEventfLeftDown | mouseEventfAbsolute | mouseEventfVirtualDesk}},
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: mouseEventfLeftUp | mouseEventfAbsolute | mouseEventfVirtualDesk}},
		); err != nil {
			return MouseResult{}, err
		}
	case "right_click":
		if err := sendMouseInputs(
			absMove(nx, ny),
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: mouseEventfRightDown | mouseEventfAbsolute | mouseEventfVirtualDesk}},
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: mouseEventfRightUp | mouseEventfAbsolute | mouseEventfVirtualDesk}},
		); err != nil {
			return MouseResult{}, err
		}
	case "middle_click":
		if err := sendMouseInputs(
			absMove(nx, ny),
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: mouseEventfMiddleDown | mouseEventfAbsolute | mouseEventfVirtualDesk}},
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: mouseEventfMiddleUp | mouseEventfAbsolute | mouseEventfVirtualDesk}},
		); err != nil {
			return MouseResult{}, err
		}
	case "down":
		downF, _, bErr := mouseButtonFlags(req.Button)
		if bErr != nil {
			return MouseResult{}, bErr
		}
		if err := sendMouseInputs(
			absMove(nx, ny),
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: downF | mouseEventfAbsolute | mouseEventfVirtualDesk}},
		); err != nil {
			return MouseResult{}, err
		}
	case "up":
		_, upF, bErr := mouseButtonFlags(req.Button)
		if bErr != nil {
			return MouseResult{}, bErr
		}
		if err := sendMouseInputs(
			absMove(nx, ny),
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: upF | mouseEventfAbsolute | mouseEventfVirtualDesk}},
		); err != nil {
			return MouseResult{}, err
		}
	case "drag":
		displays, err := enumDisplays()
		if err != nil {
			return MouseResult{}, err
		}
		vx, vy, vw, vh := virtualDesktopRect(displays)
		if req.EndX < vx || req.EndY < vy || req.EndX >= vx+vw || req.EndY >= vy+vh {
			return MouseResult{}, errors.New("拖拽终点坐标超出当前桌面可见范围")
		}
		downF, upF, bErr := mouseButtonFlags(req.Button)
		if bErr != nil {
			return MouseResult{}, bErr
		}
		if err := sendMouseInputs(
			absMove(nx, ny),
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: nx, dy: ny, dwFlags: downF | mouseEventfAbsolute | mouseEventfVirtualDesk}},
		); err != nil {
			return MouseResult{}, err
		}
		const steps = 14
		for step := 1; step <= steps; step++ {
			if ctx.Err() != nil {
				_, _, _ = validateAndMovePointer(req.EndX, req.EndY)
				_ = sendMouseInputs(inputMouse{typ: inputTypeMouse, mi: mouseInput{dwFlags: upF}})
				return MouseResult{}, ctx.Err()
			}
			t := float64(step) / float64(steps)
			ix := int(math.Round(float64(req.X) + float64(req.EndX-req.X)*t))
			iy := int(math.Round(float64(req.Y) + float64(req.EndY-req.Y)*t))
			_, _, _ = procSetCursorPos.Call(uintptr(int32(ix)), uintptr(int32(iy)))
			mx, my := normalizeDesktopPoint(ix, iy, vx, vy, vw, vh)
			_ = sendMouseInputs(absMove(mx, my))
			time.Sleep(10 * time.Millisecond)
		}
		ex, ey := normalizeDesktopPoint(req.EndX, req.EndY, vx, vy, vw, vh)
		if err := sendMouseInputs(
			inputMouse{typ: inputTypeMouse, mi: mouseInput{dx: ex, dy: ey, dwFlags: upF | mouseEventfAbsolute | mouseEventfVirtualDesk}},
		); err != nil {
			return MouseResult{}, err
		}
	case "scroll":
		if req.DeltaY == 0 && req.DeltaX == 0 {
			return MouseResult{}, errors.New("scroll 需要非零 delta_y 或 delta_x")
		}
		var inputs []inputMouse
		inputs = append(inputs, absMove(nx, ny))
		if req.DeltaY != 0 {
			dy := clampWheelDelta(req.DeltaY)
			inputs = append(inputs, inputMouse{
				typ: inputTypeMouse,
				mi:  mouseInput{mouseData: uint32(int32(dy)), dwFlags: mouseEventfWheel},
			})
		}
		if req.DeltaX != 0 {
			dx := clampWheelDelta(req.DeltaX)
			inputs = append(inputs, inputMouse{
				typ: inputTypeMouse,
				mi:  mouseInput{mouseData: uint32(int32(dx)), dwFlags: mouseEventfHWheel},
			})
		}
		if err := sendMouseInputs(inputs...); err != nil {
			return MouseResult{}, err
		}
	}

	cx, cy := getCursorPosition()
	return MouseResult{Action: req.Action, CursorX: cx, CursorY: cy}, nil
}

func clampWheelDelta(delta int) int {
	if delta > 2400 {
		delta = 2400
	} else if delta < -2400 {
		delta = -2400
	}
	// If small notch units (-20..20), scale by standard Windows WHEEL_DELTA (120).
	if delta >= -20 && delta <= 20 {
		return delta * wheelDelta
	}
	return delta
}

type winKeySpec struct {
	vk       uint16
	extended bool
}

var windowsKeyMap = map[string]winKeySpec{
	"ctrl":           {0x11, false},
	"control":        {0x11, false},
	"lctrl":          {0xA2, false},
	"lcontrol":       {0xA2, false},
	"rctrl":          {0xA3, true},
	"rcontrol":       {0xA3, true},
	"shift":          {0x10, false},
	"lshift":         {0xA0, false},
	"rshift":         {0xA1, true},
	"alt":            {0x12, false},
	"menu":           {0x12, false},
	"option":         {0x12, false},
	"lalt":           {0xA4, false},
	"ralt":           {0xA5, true},
	"win":            {0x5B, true},
	"windows":        {0x5B, true},
	"meta":           {0x5B, true},
	"super":          {0x5B, true},
	"cmd":            {0x5B, true},
	"command":        {0x5B, true},
	"lwin":           {0x5B, true},
	"rwin":           {0x5C, true},
	"enter":          {0x0D, false},
	"return":         {0x0D, false},
	"tab":            {0x09, false},
	"esc":            {0x1B, false},
	"escape":         {0x1B, false},
	"space":          {0x20, false},
	" ":              {0x20, false},
	"backspace":      {0x08, false},
	"clear":          {0x0C, false},
	"delete":         {0x2E, true},
	"del":            {0x2E, true},
	"insert":         {0x2D, true},
	"ins":            {0x2D, true},
	"home":           {0x24, true},
	"end":            {0x23, true},
	"pageup":         {0x21, true},
	"pgup":           {0x21, true},
	"pagedown":       {0x22, true},
	"pgdn":           {0x22, true},
	"left":           {0x25, true},
	"arrowleft":      {0x25, true},
	"up":             {0x26, true},
	"arrowup":        {0x26, true},
	"right":          {0x27, true},
	"arrowright":     {0x27, true},
	"down":           {0x28, true},
	"arrowdown":      {0x28, true},
	"capslock":       {0x14, false},
	"numlock":        {0x90, true},
	"scrolllock":     {0x91, false},
	"printscreen":    {0x2C, true},
	"prtsc":          {0x2C, true},
	"snapshot":       {0x2C, true},
	"pause":          {0x13, false},
	"apps":           {0x5D, true},
	"contextmenu":    {0x5D, true},
	"volumemute":     {0xAD, true},
	"volumedown":     {0xAE, true},
	"volumeup":       {0xAF, true},
	"medianexttrack": {0xB0, true},
	"medianext":      {0xB0, true},
	"mediaprevtrack": {0xB1, true},
	"mediaprev":      {0xB1, true},
	"mediastop":      {0xB2, true},
	"mediaplaypause": {0xB3, true},
	"numpad0":        {0x60, false},
	"numpad1":        {0x61, false},
	"numpad2":        {0x62, false},
	"numpad3":        {0x63, false},
	"numpad4":        {0x64, false},
	"numpad5":        {0x65, false},
	"numpad6":        {0x66, false},
	"numpad7":        {0x67, false},
	"numpad8":        {0x68, false},
	"numpad9":        {0x69, false},
	"multiply":       {0x6A, false},
	"add":            {0x6B, false},
	"separator":      {0x6C, false},
	"subtract":       {0x6D, false},
	"decimal":        {0x6E, false},
	"divide":         {0x6F, true},
	"-":              {0xBD, false},
	"minus":          {0xBD, false},
	"=":              {0xBB, false},
	"equal":          {0xBB, false},
	"+":              {0xBB, false},
	"plus":           {0xBB, false},
	"[":              {0xDB, false},
	"]":              {0xDD, false},
	`\`:              {0xDC, false},
	";":              {0xBA, false},
	"'":              {0xDE, false},
	",":              {0xBC, false},
	".":              {0xBE, false},
	"/":              {0xBF, false},
	"`":              {0xC0, false},
}

func lookupWinKey(token string) (winKeySpec, bool) {
	norm := strings.ToLower(strings.TrimSpace(token))
	if spec, ok := windowsKeyMap[norm]; ok {
		return spec, true
	}
	if len(norm) == 1 {
		ch := norm[0]
		if ch >= 'a' && ch <= 'z' {
			return winKeySpec{vk: uint16('A' + (ch - 'a'))}, true
		}
		if ch >= '0' && ch <= '9' {
			return winKeySpec{vk: uint16(ch)}, true
		}
	}
	if strings.HasPrefix(norm, "f") && len(norm) <= 3 {
		if n, err := strconv.Atoi(norm[1:]); err == nil && n >= 1 && n <= 24 {
			return winKeySpec{vk: uint16(0x70 + (n - 1))}, true
		}
	}
	return winKeySpec{}, false
}

func parseWinKeyChord(combo string) ([]winKeySpec, error) {
	raw := strings.TrimSpace(combo)
	if raw == "" {
		return nil, errors.New("按键组合不能为空")
	}
	if spec, ok := lookupWinKey(raw); ok {
		return []winKeySpec{spec}, nil
	}
	trailingPlus := false
	if strings.HasSuffix(raw, "++") {
		raw = strings.TrimSuffix(raw, "++")
		trailingPlus = true
	}
	parts := strings.Split(raw, "+")
	if trailingPlus {
		parts = append(parts, "+")
	}
	specs := make([]winKeySpec, 0, len(parts))
	for _, part := range parts {
		p := strings.TrimSpace(part)
		if p == "" {
			return nil, errors.New("无效的按键组合：" + combo)
		}
		spec, ok := lookupWinKey(p)
		if !ok {
			return nil, errors.New("不支持的按键名：" + p)
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func makeVKInput(spec winKeySpec, keyUp bool) inputKeybd {
	var flags uint32
	if spec.extended {
		flags |= keyEventfExtendedKey
	}
	if keyUp {
		flags |= keyEventfKeyUp
	}
	scan, _, _ := procMapVirtualKeyW.Call(uintptr(spec.vk), 0)
	return inputKeybd{
		typ: inputTypeKeyboard,
		ki: keybdInput{
			wVk:     spec.vk,
			wScan:   uint16(scan),
			dwFlags: flags,
		},
	}
}

func keyboardControlPlatform(_ context.Context, req KeyboardRequest) (KeyboardResult, error) {
	switch req.Action {
	case "type":
		normalized := strings.ReplaceAll(req.Text, "\r\n", "\n")
		normalized = strings.ReplaceAll(normalized, "\r", "\n")
		inputs := make([]inputKeybd, 0, len(normalized)*2)
		for _, r := range normalized {
			switch r {
			case '\n':
				spec := winKeySpec{vk: 0x0D}
				inputs = append(inputs, makeVKInput(spec, false), makeVKInput(spec, true))
			case '\t':
				spec := winKeySpec{vk: 0x09}
				inputs = append(inputs, makeVKInput(spec, false), makeVKInput(spec, true))
			default:
				u16 := utf16.Encode([]rune{r})
				for _, unit := range u16 {
					inputs = append(inputs,
						inputKeybd{
							typ: inputTypeKeyboard,
							ki: keybdInput{
								wScan:   unit,
								dwFlags: keyEventfUnicode,
							},
						},
						inputKeybd{
							typ: inputTypeKeyboard,
							ki: keybdInput{
								wScan:   unit,
								dwFlags: keyEventfUnicode | keyEventfKeyUp,
							},
						},
					)
				}
			}
		}
		if err := sendKeybdInputs(inputs); err != nil {
			return KeyboardResult{}, err
		}
		return KeyboardResult{Action: "type", Detail: strconv.Itoa(len([]rune(normalized))) + " 字符"}, nil

	case "press":
		specs, err := parseWinKeyChord(req.Key)
		if err != nil {
			return KeyboardResult{}, err
		}
		inputs := make([]inputKeybd, 0, len(specs)*2)
		for _, spec := range specs {
			inputs = append(inputs, makeVKInput(spec, false))
		}
		for i := len(specs) - 1; i >= 0; i-- {
			inputs = append(inputs, makeVKInput(specs[i], true))
		}
		if err := sendKeybdInputs(inputs); err != nil {
			return KeyboardResult{}, err
		}
		return KeyboardResult{Action: "press", Detail: req.Key}, nil

	case "down":
		specs, err := parseWinKeyChord(req.Key)
		if err != nil {
			return KeyboardResult{}, err
		}
		inputs := make([]inputKeybd, 0, len(specs))
		for _, spec := range specs {
			inputs = append(inputs, makeVKInput(spec, false))
		}
		if err := sendKeybdInputs(inputs); err != nil {
			return KeyboardResult{}, err
		}
		return KeyboardResult{Action: "down", Detail: req.Key}, nil

	case "up":
		specs, err := parseWinKeyChord(req.Key)
		if err != nil {
			return KeyboardResult{}, err
		}
		inputs := make([]inputKeybd, 0, len(specs))
		for i := len(specs) - 1; i >= 0; i-- {
			inputs = append(inputs, makeVKInput(specs[i], true))
		}
		if err := sendKeybdInputs(inputs); err != nil {
			return KeyboardResult{}, err
		}
		return KeyboardResult{Action: "up", Detail: req.Key}, nil
	}
	return KeyboardResult{}, errors.New("不支持的键盘操作")
}
