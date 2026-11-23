package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

func (p *Page) trackWorkspaceNavigation() {
	var main cdp.FrameID
	pending := make(map[cdp.FrameID]int64)
	chromedp.ListenTarget(p.ctx, func(ev any) {
		p.trackWorkspaceResponseError(ev)
		switch v := ev.(type) {
		case *network.EventRequestWillBeSent:
			if v.Type == network.ResourceTypeDocument && v.FrameID == main {
				p.httpStatus.Store(0)
			}
		case *network.EventResponseReceived:
			if v.Type == network.ResourceTypeDocument {
				if v.FrameID == main {
					p.httpStatus.Store(v.Response.Status)
				} else if len(pending) < 32 {
					pending[v.FrameID] = v.Response.Status
				}
			}
		case *page.EventFrameNavigated:
			if v.Frame.ParentID == "" {
				p.clearWorkspaceResponseErrors()
				if status, ok := pending[v.Frame.ID]; ok {
					p.httpStatus.Store(status)
				} else if main != v.Frame.ID {
					p.httpStatus.Store(0)
				}
				clear(pending)
				main = v.Frame.ID
				address, _ := workspaceAddress(v.Frame.URL)
				p.manual.Store(&ManualState{URL: address})
			}
		case *page.EventNavigatedWithinDocument:
			if v.FrameID == main {
				address, _ := workspaceAddress(v.URL)
				p.manual.Store(&ManualState{URL: address})
			}
		case *page.EventJavascriptDialogOpening:
			state := p.ManualState()
			message := []rune(v.Message)
			state.Dialog, state.Message = string(v.Type), string(message[:min(len(message), 400)])
			p.manual.Store(&state)
		case *page.EventJavascriptDialogClosed:
			p.manual.Store(&ManualState{URL: p.ManualState().URL})
		}
	})
}

func workspaceAddress(address string) (string, bool) {
	address = strings.TrimSpace(address)
	u, err := url.Parse(address)
	if err != nil || len(address) > 8192 || strings.ContainsAny(address, "\\\r\n\t") || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	return u.String(), true
}

func (p *Page) WorkspaceNavigate(ctx context.Context, address string) error {
	address, ok := workspaceAddress(address)
	if !ok {
		return errors.New("请输入有效的 HTTP 或 HTTPS 地址")
	}
	err := p.run(ctx, 20*time.Second, chromedp.ActionFunc(func(c context.Context) error {
		var mu sync.Mutex
		statuses := make(map[cdp.FrameID]int64)
		chromedp.ListenTarget(c, func(ev any) {
			if response, ok := ev.(*network.EventResponseReceived); ok && response.Type == network.ResourceTypeDocument {
				mu.Lock()
				statuses[response.FrameID] = response.Response.Status
				mu.Unlock()
			}
		})
		frame, loader, message, download, err := page.Navigate(address).Do(c)
		if err != nil {
			return err
		}
		if download {
			return nil
		}
		if message != "" {
			mu.Lock()
			status := statuses[frame]
			mu.Unlock()
			return &WorkspaceNavigationError{Code: workspaceNetworkCode(message), HTTPStatus: status}
		}
		// Page.navigate can return before the new document's input handlers
		// exist. Match its loader so an old ready document cannot satisfy this
		// wait, then allow actions after DOMContentLoaded.
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			tree, err := page.GetFrameTree().Do(c)
			if err != nil {
				return err
			}
			if loader == "" || tree.Frame.LoaderID == loader {
				// Evaluate in the browser's current default context. chromedp's
				// cached execution-context ID can briefly refer to the previous
				// error document during cross-process navigation.
				result, exception, err := runtime.Evaluate(`document.readyState`).WithReturnByValue(true).Do(c)
				if err != nil {
					return err
				}
				if exception != nil || result == nil {
					return errors.New("browser_document_unavailable")
				}
				var ready string
				if err := json.Unmarshal(result.Value, &ready); err != nil {
					return errors.New("browser_document_unavailable")
				}
				if ready == "interactive" || ready == "complete" {
					return nil
				}
			}
			select {
			case <-c.Done():
				return c.Err()
			case <-ticker.C:
			}
		}
	}))
	if err != nil {
		return err
	}
	return p.ActivateWorkspace(ctx)
}

// WorkspaceNavigationError contains facts for the Bot to explain in its own
// words. Never include the requested URL, headers, or arbitrary CDP error text.
type WorkspaceNavigationError struct {
	Code       string
	HTTPStatus int64
}

func (e *WorkspaceNavigationError) Error() string {
	if e.HTTPStatus != 0 {
		return fmt.Sprintf("browser_navigation_failed: %s (HTTP %d)", e.Code, e.HTTPStatus)
	}
	return "browser_navigation_failed: " + e.Code
}

func workspaceNetworkCode(message string) string {
	code, ok := strings.CutPrefix(message, "net::ERR_")
	if ok && len(code) > 0 && len(code) <= 80 {
		for _, c := range code {
			if c != '_' && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
				return "unknown_network_error"
			}
		}
		return message
	}
	return "unknown_network_error"
}

func (p *Page) configureWorkspace(ctx context.Context) error {
	if p.native {
		return p.ActivateWorkspace(ctx)
	}
	return p.run(ctx, 5*time.Second, emulation.SetDeviceMetricsOverride(int64(p.width), int64(p.height), 1, false).
		WithScreenWidth(int64(p.width)).WithScreenHeight(int64(p.height)))
}

// ActivateWorkspace enables native page rendering and input without activating
// its desktop window. Headless pages need no activation.
func (p *Page) ActivateWorkspace(ctx context.Context) error {
	if !p.native || p.ManualState().Dialog != "" {
		return nil
	}
	pid := chromedp.FromContext(p.ctx).Browser.Process().Pid
	if err := prepareNativeWindows(pid); err != nil {
		return err
	}
	// Chromium's background-input support keeps renderer focus/visibility
	// independent of the user's foreground application. No DOM property or
	// website script is replaced.
	return p.run(ctx, 5*time.Second, emulation.SetFocusEmulationEnabled(true))
}

// WorkspaceView contains the visible viewport and bounded numeric API failure
// facts, never instructions. Form values and response contents are omitted.
type WorkspaceView struct {
	URL            string                   `json:"url"`
	HTTPStatus     int64                    `json:"http_status,omitempty"`
	ResponseErrors []WorkspaceResponseError `json:"response_errors,omitempty"`
	Title          string                   `json:"title"`
	Text           string                   `json:"text"`
	Elements       []WorkspaceElement       `json:"elements"`
	Dialog         *ManualState             `json:"dialog,omitempty"`
}

type WorkspaceElement struct {
	ID    string  `json:"id"`
	Role  string  `json:"role"`
	Label string  `json:"label"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
}

// ObserveWorkspace observes the actual page including controls, without
// copying credentials, hidden content, or form values into the model context.
func (p *Page) ObserveWorkspace(ctx context.Context) (WorkspaceView, error) {
	var view WorkspaceView
	if state := p.ManualState(); state.Dialog != "" {
		view.URL = workspaceDisplayURL(state.URL)
		view.HTTPStatus = p.httpStatus.Load()
		view.ResponseErrors = p.WorkspaceResponseErrors(ctx)
		state.URL = view.URL
		view.Dialog = &state
		return view, nil
	}
	err := p.run(ctx, 5*time.Second, chromedp.ActionFunc(func(c context.Context) error {
		root, err := page.GetFrameTree().Do(c)
		if err != nil {
			return err
		}
		world, err := page.CreateIsolatedWorld(root.Frame.ID).WithWorldName("bothub-workspace-observation").Do(c)
		if err != nil {
			return err
		}
		return chromedp.Evaluate(`(() => {
		 const visible = e => {const r=e.getBoundingClientRect(); return r.width>0 && r.height>0 && r.bottom>0 && r.right>0 && r.top<innerHeight && r.left<innerWidth && e.checkVisibility({visibilityProperty:true,opacityProperty:true})};
		 const state=globalThis.__bothubWorkspace ||= {nodes:new WeakMap(), next:0};
		 const controls = Array.from(document.querySelectorAll('a,button,input,textarea,select,[role="button"],[contenteditable="true"]')).filter(visible).slice(0,100).map(e => {
		  const r=e.getBoundingClientRect(), x=Math.floor((Math.max(0,r.left)+Math.min(innerWidth,r.right))/2), y=Math.floor((Math.max(0,r.top)+Math.min(innerHeight,r.bottom))/2);
		  const hit=document.elementFromPoint(x,y); if(!hit || !(hit===e || e.contains(hit))) return null;
		  let id=state.nodes.get(e); if(!id) {id=String(++state.next);state.nodes.set(e,id)}
		  const label=e.getAttribute('aria-label') || Array.from(e.labels || []).map(l=>l.innerText).join(' ') || e.getAttribute('placeholder') || (e.tagName==='INPUT' ? '' : e.innerText) || e.getAttribute('title') || '';
		  return {id,role:(e.getAttribute('role') || e.tagName.toLowerCase()) + (e.tagName==='INPUT' ? ':'+e.type : ''),label:label.trim().slice(0,120),x,y};
		 }).filter(Boolean);
		 const lines=[]; const walker=document.createTreeWalker(document.body || document.documentElement,NodeFilter.SHOW_TEXT); let n, count=0;
		 while ((n=walker.nextNode()) && count++<5000 && lines.join(' ').length<8000) {const e=n.parentElement; if(e && !e.closest('input,textarea,select,script,style,noscript,[hidden],[aria-hidden="true"]') && visible(e)) {const t=n.data.trim();if(t) lines.push(t)}}
		 const u=new URL(location.href); u.search=''; u.hash=''; u.username=''; u.password='';
		 return {url:u.href,title:document.title.slice(0,200),text:lines.join(' ').slice(0,8000),elements:controls};
		})()`, &view, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithContextID(world).WithReturnByValue(true)
		}).Do(c)
	}))
	view.HTTPStatus = p.httpStatus.Load()
	view.ResponseErrors = p.WorkspaceResponseErrors(ctx)
	return view, err
}

func workspaceDisplayURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.RawQuery, u.ForceQuery, u.Fragment, u.User = "", false, "", nil
	return u.String()
}

// ScreenshotWorkspace captures the current workspace viewport. The source
// URL is stripped of query strings and fragments before it is stored.
func (p *Page) ScreenshotWorkspace(ctx context.Context) ([]byte, string, error) {
	before, err := p.ObserveWorkspace(ctx)
	if err != nil {
		return nil, "", err
	}
	address, ok := workspaceAddress(before.URL)
	if !ok || before.Dialog != nil {
		return nil, "", errors.New("当前页面地址无效或有浏览器对话框，无法截图")
	}
	state := p.ManualState()
	image, err := p.capture(ctx, 2*time.Second, 84)
	if errors.Is(err, errFrameTooLarge) {
		image, err = p.capture(ctx, 2*time.Second, 66)
	}
	if err != nil {
		return nil, "", err
	}
	after := p.ManualState()
	if state.URL == "" || state.URL != after.URL || after.Dialog != "" {
		return nil, "", errors.New("截图时页面发生导航，未保存截图")
	}
	return image, address, nil
}

// ScreenshotFullWorkspace captures the entire scrollable page as JPEG.
func (p *Page) ScreenshotFullWorkspace(ctx context.Context) ([]byte, string, int, int, error) {
	state := p.ManualState()
	address := workspaceDisplayURL(state.URL)
	if _, ok := workspaceAddress(address); !ok || state.Dialog != "" {
		return nil, "", 0, 0, errors.New("当前页面地址无效或有浏览器对话框，无法截图")
	}
	var data []byte
	var width, height int
	err := p.run(ctx, 30*time.Second, chromedp.ActionFunc(func(c context.Context) error {
		_, _, _, _, _, size, err := page.GetLayoutMetrics().Do(c)
		if err != nil {
			return err
		}
		if size == nil {
			return errors.New("无法获取页面大小")
		}
		// Native scrollbars reduce the reported content width. Keep the whole
		// viewport in the capture as well as any content extending beyond it.
		width, height = max(p.width, int(math.Ceil(size.Width))), max(p.height, int(math.Ceil(size.Height)))
		if width < 1 || height < 1 || width > 32767 || height > 32767 || int64(width)*int64(height) > 100_000_000 {
			return errors.New("页面过大，无法截取整页")
		}
		data, err = page.CaptureScreenshot().WithFormat(page.CaptureScreenshotFormatJpeg).WithQuality(80).WithCaptureBeyondViewport(true).WithClip(&page.Viewport{X: 0, Y: 0, Width: float64(width), Height: float64(height), Scale: 1}).Do(c)
		return err
	}))
	if err != nil {
		return nil, "", 0, 0, err
	}
	if len(data) == 0 || len(data) > 8<<20 {
		return nil, "", 0, 0, errors.New("整页截图超过大小限制")
	}
	after := p.ManualState()
	if state.URL != after.URL || after.Dialog != "" {
		return nil, "", 0, 0, errors.New("截图时页面发生导航，未保存截图")
	}
	return data, address, width, height, nil
}

// ClickWorkspace dispatches actual pointer input. Coordinates must be obtained
// from a fresh observation and the caller must serialize against human control.
func (p *Page) ClickWorkspace(ctx context.Context, x, y float64) error {
	if math.IsNaN(x) || math.IsNaN(y) || x < 0 || y < 0 || x >= float64(p.width) || y >= float64(p.height) {
		return errors.New("点击坐标不在浏览器视口内")
	}
	// A modal JavaScript dialog can keep the dispatch command pending. Detect it
	// concurrently and cancel only the command, leaving the tab and dialog open.
	clickCtx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	dialog := make(chan struct{})
	var once sync.Once
	chromedp.ListenTarget(clickCtx, func(ev any) {
		if _, ok := ev.(*page.EventJavascriptDialogOpening); ok {
			once.Do(func() { close(dialog) })
		}
	})
	result := make(chan error, 1)
	go func() {
		result <- p.run(clickCtx, 5*time.Second,
			input.DispatchMouseEvent(input.MouseMoved, x, y),
			chromedp.ActionFunc(p.waitWorkspacePaint),
			input.DispatchMouseEvent(input.MousePressed, x, y).WithButton(input.Left).WithButtons(1).WithClickCount(1),
			input.DispatchMouseEvent(input.MouseReleased, x, y).WithButton(input.Left).WithClickCount(1))
	}()
	select {
	case err := <-result:
		return err
	case <-dialog:
		cancel()
		<-result
		return nil
	case <-clickCtx.Done():
		<-result
		return clickCtx.Err()
	}
}

// Native Chromium can expose a new DOM before the compositor's hit-test data
// catches up. Cross two animation frames before pressing, so a first click on
// a cold page is delivered to its visible control rather than an old surface.
func (p *Page) waitWorkspacePaint(ctx context.Context) error {
	if !p.native {
		return nil
	}
	_, exception, err := runtime.Evaluate(`new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve(true))))`).WithAwaitPromise(true).WithReturnByValue(true).Do(ctx)
	if err != nil {
		return err
	}
	if exception != nil {
		return errors.New("browser_frame_unavailable")
	}
	return nil
}

// PointerWorkspace operates on viewport coordinates supplied by the model.
// The caller must serialize the operation against human control.
func (p *Page) PointerWorkspace(ctx context.Context, action string, x, y, endX, endY float64) error {
	valid := func(x, y float64) bool {
		return !math.IsNaN(x) && !math.IsNaN(y) && x >= 0 && y >= 0 && x < float64(p.width) && y < float64(p.height)
	}
	if !valid(x, y) || (action == "drag" && !valid(endX, endY)) {
		return errors.New("坐标不在浏览器视口内")
	}
	move := input.DispatchMouseEvent(input.MouseMoved, x, y)
	switch action {
	case "move":
		return p.run(ctx, 5*time.Second, move)
	case "click":
		return p.ClickWorkspace(ctx, x, y)
	case "double_click":
		return p.run(ctx, 5*time.Second, move,
			input.DispatchMouseEvent(input.MousePressed, x, y).WithButton(input.Left).WithButtons(1).WithClickCount(1),
			input.DispatchMouseEvent(input.MouseReleased, x, y).WithButton(input.Left).WithClickCount(1),
			input.DispatchMouseEvent(input.MousePressed, x, y).WithButton(input.Left).WithButtons(1).WithClickCount(2),
			input.DispatchMouseEvent(input.MouseReleased, x, y).WithButton(input.Left).WithClickCount(2))
	case "right_click":
		return p.run(ctx, 5*time.Second, move,
			input.DispatchMouseEvent(input.MousePressed, x, y).WithButton(input.Right).WithButtons(2).WithClickCount(1),
			input.DispatchMouseEvent(input.MouseReleased, x, y).WithButton(input.Right).WithClickCount(1))
	case "drag":
		return p.run(ctx, 5*time.Second, chromedp.ActionFunc(func(c context.Context) (actionErr error) {
			if err := move.Do(c); err != nil {
				return err
			}
			if err := input.DispatchMouseEvent(input.MousePressed, x, y).WithButton(input.Left).WithButtons(1).WithClickCount(1).Do(c); err != nil {
				return err
			}
			currentX, currentY := x, y
			// Release even if the caller cancels partway through a drag. Leave
			// the browser responsive to the next Bot action or human handover.
			defer func() {
				cleanup, stop := context.WithTimeout(p.ctx, time.Second)
				defer stop()
				cleanup = cdp.WithExecutor(cleanup, chromedp.FromContext(p.ctx).Target)
				if c.Err() != nil {
					_ = input.CancelDragging().Do(cleanup)
				}
				releaseErr := input.DispatchMouseEvent(input.MouseReleased, currentX, currentY).WithButton(input.Left).WithClickCount(1).Do(cleanup)
				actionErr = errors.Join(actionErr, releaseErr)
			}()
			// UI controls commonly sample pointer movement on animation frames.
			// A single jump can skip their normal drag updates entirely.
			const steps = 24
			ticker := time.NewTicker(time.Second / 60)
			defer ticker.Stop()
			for i := 1; i <= steps; i++ {
				select {
				case <-c.Done():
					return c.Err()
				case <-ticker.C:
				}
				fraction := float64(i) / steps
				currentX, currentY = x+(endX-x)*fraction, y+(endY-y)*fraction
				if err := input.DispatchMouseEvent(input.MouseMoved, currentX, currentY).WithButton(input.Left).WithButtons(1).Do(c); err != nil {
					return err
				}
			}
			return nil
		}))
	default:
		return errors.New("未知的鼠标操作")
	}
}

// EvaluateWorkspace executes a JavaScript expression in the current page.
func (p *Page) EvaluateWorkspace(ctx context.Context, expression string) (any, error) {
	var result any
	err := p.run(ctx, 10*time.Second, chromedp.Evaluate(expression, &result, func(params *runtime.EvaluateParams) *runtime.EvaluateParams {
		return params.WithAwaitPromise(true).WithReturnByValue(true)
	}))
	return result, err
}

// UploadWorkspace selects files accessible to the Chromium host for a file input.
func (p *Page) UploadWorkspace(ctx context.Context, selector string, files []string) error {
	if selector == "" || len(files) == 0 {
		return errors.New("请提供文件输入框选择器和文件路径")
	}
	for i, name := range files {
		path, err := filepath.Abs(name)
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("上传路径必须是普通文件")
		}
		files[i] = path
	}
	return p.run(ctx, 10*time.Second, chromedp.SetUploadFiles(selector, files, chromedp.ByQuery))
}

func (p *Page) TypeWorkspace(ctx context.Context, text string) error {
	if len(text) > 16<<10 {
		return errors.New("输入内容过长")
	}
	return p.run(ctx, 5*time.Second, input.InsertText(text))
}

func (p *Page) KeyWorkspace(ctx context.Context, key string) error {
	parts := strings.Split(key, "+")
	key = parts[len(parts)-1]
	var modifiers input.Modifier
	for _, part := range parts[:len(parts)-1] {
		switch strings.ToLower(part) {
		case "ctrl", "control":
			modifiers |= input.ModifierCtrl
		case "shift":
			modifiers |= input.ModifierShift
		case "alt":
			modifiers |= input.ModifierAlt
		case "meta", "cmd", "command":
			modifiers |= input.ModifierMeta
		default:
			return errors.New("不支持该组合键")
		}
	}
	code, ok := browserKeys[key]
	switch key {
	case "Enter":
		code, ok = 13, true
	case "Backspace":
		code, ok = 8, true
	case "Space":
		key, code, ok = " ", 32, true
	}
	keyCode := key
	if len(key) == 1 {
		r := unicode.ToUpper(rune(key[0]))
		if r >= 'A' && r <= 'Z' {
			code, ok, keyCode = int64(r), true, "Key"+string(r)
			key = string(unicode.ToLower(r))
			if modifiers&input.ModifierShift != 0 {
				key = string(r)
			}
		}
		if r >= '0' && r <= '9' {
			code, ok, keyCode = int64(r), true, "Digit"+string(r)
		}
	}
	if !ok {
		return errors.New("不支持该按键")
	}
	d := input.DispatchKeyEvent(input.KeyRawDown).WithKey(key).WithCode(keyCode).WithModifiers(modifiers).WithWindowsVirtualKeyCode(code)
	return p.run(ctx, 5*time.Second, d, input.DispatchKeyEvent(input.KeyUp).WithKey(key).WithCode(keyCode).WithModifiers(modifiers).WithWindowsVirtualKeyCode(code))
}

func (p *Page) ScrollWorkspace(ctx context.Context, down bool) error {
	distance := `-Math.round(innerHeight*.8)`
	if down {
		distance = `Math.round(innerHeight*.8)`
	}
	return p.run(ctx, 5*time.Second, chromedp.Evaluate(`scrollBy(0,`+distance+`)`, nil))
}
