package browser

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

type Input struct {
	Seq        uint64  `json:"seq"`
	FrameID    uint64  `json:"frame_id"`
	Navigation uint64  `json:"navigation"`
	Viewport   uint64  `json:"viewport"`
	Target     string  `json:"target_id"`
	Kind       string  `json:"kind"`
	Button     string  `json:"button,omitempty"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Delta      float64 `json:"delta"`
	Text       string  `json:"text"`
	Key        string  `json:"key"`
}

type Pointer struct {
	Down bool
	X, Y float64
}

func (p *Page) Apply(ctx context.Context, cast *Cast, m Input, pt *Pointer) error {
	if m.Kind == "cancel" {
		p.Reset(pt)
		return nil
	}
	f := cast.latest.Load()
	sameSurface := f != nil && p.cast.Load() == cast && m.FrameID != 0 && m.FrameID <= f.ID && m.Target == f.Target && m.Viewport == f.Viewport
	sameNav := sameSurface && m.Navigation == p.nav.Load() && m.Navigation == f.Navigation
	if m.Kind == "text" || m.Kind == "backspace" {
		sameNav = sameSurface && f.docNav == p.docNav.Load()
	}
	if !sameNav {
		p.Reset(pt)
		return errors.New("页面已变化，请等待新画面")
	}
	if math.IsNaN(m.X) || math.IsNaN(m.Y) || math.IsNaN(m.Delta) || m.X < 0 || m.Y < 0 || m.X >= float64(f.CSSWidth) || m.Y >= float64(f.CSSHeight) || math.Abs(m.Delta) > 1200 || len(m.Text) > 512 {
		return errors.New("输入超出范围")
	}
	var actions []chromedp.Action[chromedp.Void]
	switch m.Kind {
	case "down":
		if pt.Down {
			p.Reset(pt)
		}
		*pt = Pointer{true, m.X, m.Y}
		actions = append(actions, mouse(chromedp.MousePressed, m.X, m.Y, true))
	case "move":
		if !pt.Down {
			return nil
		}
		pt.X, pt.Y = m.X, m.Y
		actions = append(actions, mouse(chromedp.MouseMoved, m.X, m.Y, true))
	case "up":
		if !pt.Down {
			return nil
		}
		pt.X, pt.Y = m.X, m.Y
		actions = append(actions, mouse(chromedp.MouseReleased, m.X, m.Y, false))
	case "tap":
		if pt.Down {
			p.Reset(pt)
		}
		*pt = Pointer{true, m.X, m.Y}
		actions = append(actions, mouse(chromedp.MousePressed, m.X, m.Y, true), mouse(chromedp.MouseReleased, m.X, m.Y, false))
	case "scroll":
		actions = append(actions, cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseWheel, X: m.X, Y: m.Y, DeltaY: m.Delta}))
	case "text":
		actions = append(actions, cdpDo(input.InsertText, input.InsertTextParams{Text: m.Text}))
	case "enter":
		actions = append(actions,
			cdpDo(input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyDown, Key: "Enter", Code: "Enter", Text: "\r", WindowsVirtualKeyCode: 13}),
			cdpDo(input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyUp, Key: "Enter", Code: "Enter", WindowsVirtualKeyCode: 13}))
	case "backspace":
		actions = append(actions,
			cdpDo(input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeRawKeyDown, Key: "Backspace", Code: "Backspace", WindowsVirtualKeyCode: 8}),
			cdpDo(input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyUp, Key: "Backspace", Code: "Backspace", WindowsVirtualKeyCode: 8}))
	case "key":
		code, ok := browserKeys[m.Key]
		if !ok {
			return errors.New("不支持该按键")
		}
		actions = append(actions,
			cdpDo(input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeRawKeyDown, Key: m.Key, Code: m.Key, WindowsVirtualKeyCode: code}),
			cdpDo(input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyUp, Key: m.Key, Code: m.Key, WindowsVirtualKeyCode: code}))
	case "hover":
		if pt.Down {
			return nil
		}
		actions = append(actions, mouse(chromedp.MouseMoved, m.X, m.Y, false))
	default:
		return errors.New("不支持该输入类型")
	}
	if err := p.run(ctx, 2*time.Second, actions...); err != nil {
		p.Reset(pt)
		return err
	}
	if m.Kind == "up" || m.Kind == "tap" {
		pt.Down = false
	}
	return nil
}

var browserKeys = map[string]int64{"Tab": 9, "Escape": 27, "PageUp": 33, "PageDown": 34, "End": 35, "Home": 36, "ArrowLeft": 37, "ArrowUp": 38, "ArrowRight": 39, "ArrowDown": 40, "Delete": 46}

func mouse(typ input.DispatchMouseEventType, x, y float64, down bool) chromedp.Action[chromedp.Void] {
	m := input.DispatchMouseEventParams{Type: typ, X: x, Y: y}
	if typ != chromedp.MouseMoved {
		m.Button = input.MouseButtonLeft
		m.ClickCount = 1
	}
	if down {
		m.Buttons = 1
	}
	return cdpDo(input.DispatchMouseEvent, m)
}

func (p *Page) Reset(pt *Pointer) {
	if !pt.Down {
		return
	}
	pt.Down = false
	_ = p.run(p.ctx, 400*time.Millisecond, cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseMoved, Buttons: 1}), mouse(chromedp.MouseReleased, 0, 0, false))
}
