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

	"botora/internal/limits"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

func (p *Page) handleNavigationOrDialogEvent(ev any, main *cdp.FrameID, validate func(string) (string, bool)) bool {
	switch v := ev.(type) {
	case *page.EventFrameNavigated:
		if v.Frame.ParentID == "" {
			*main = v.Frame.ID
			address, _ := validate(v.Frame.URL)
			p.manual.Store(&ManualState{URL: address})
		}
		return true
	case *page.EventNavigatedWithinDocument:
		if v.FrameID == *main {
			address, _ := validate(v.URL)
			p.manual.Store(&ManualState{URL: address})
		}
		return true
	case *page.EventJavascriptDialogOpening:
		state := p.ManualState()
		message := []rune(v.Message)
		state.Dialog, state.Message = string(v.Type), string(message[:min(len(message), 400)])
		p.manual.Store(&state)
		return true
	case *page.EventJavascriptDialogClosed:
		p.manual.Store(&ManualState{URL: p.ManualState().URL})
		return true
	default:
		return false
	}
}

func (p *Page) trackWorkspaceNavigation() {
	var main cdp.FrameID
	pending := make(map[cdp.FrameID]int64)
	_ = chromedp.Listen(p.ctx, func(ev any) {
		p.trackWorkspaceResponseError(ev)
		if nav, ok := ev.(*page.EventFrameNavigated); ok && nav.Frame.ParentID == "" {
			p.clearWorkspaceResponseErrors()
			if status, ok := pending[nav.Frame.ID]; ok {
				p.httpStatus.Store(status)
			} else if main != nav.Frame.ID {
				p.httpStatus.Store(0)
			}
			clear(pending)
		}
		if p.handleNavigationOrDialogEvent(ev, &main, WorkspaceAddress) {
			return
		}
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
		}
	})
}

// WorkspaceAddress validates and normalizes an HTTP(S) workspace address.
func WorkspaceAddress(address string) (string, bool) {
	address = strings.TrimSpace(address)
	u, err := url.Parse(address)
	if err != nil || len(address) > 8192 || strings.ContainsAny(address, "\\\r\n\t") || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	return u.String(), true
}

// WorkspaceMessageURL accepts a standalone address pasted into the chat box.
func WorkspaceMessageURL(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if strings.ContainsFunc(text, unicode.IsSpace) {
		return "", false
	}
	return WorkspaceAddress(text)
}

func isTransientWorkspaceNavError(code string) bool {
	switch code {
	case "net::ERR_CONNECTION_CLOSED",
		"net::ERR_CONNECTION_RESET",
		"net::ERR_EMPTY_RESPONSE",
		"net::ERR_HTTP2_PROTOCOL_ERROR",
		"net::ERR_TIMED_OUT":
		return true
	default:
		return false
	}
}

func shouldRetryWorkspaceNav(ctx context.Context, err error, deadlineRetries int) (retry, usedDeadline bool) {
	if err == nil || ctx.Err() != nil {
		return false, false
	}
	var navErr *WorkspaceNavigationError
	if errors.As(err, &navErr) {
		return isTransientWorkspaceNavError(navErr.Code), false
	}
	if errors.Is(err, context.DeadlineExceeded) && deadlineRetries == 0 {
		return true, true
	}
	return false, false
}

func (p *Page) WorkspaceNavigate(ctx context.Context, address string) error {
	address, ok := WorkspaceAddress(address)
	if !ok {
		return errors.New("请输入有效的 HTTP 或 HTTPS 地址")
	}
	var err error
	deadlineRetries := 0
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(300 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		err = p.workspaceNavigateOnce(ctx, address)
		if err == nil {
			break
		}
		retry, usedDeadline := shouldRetryWorkspaceNav(ctx, err, deadlineRetries)
		if !retry {
			return err
		}
		if usedDeadline {
			deadlineRetries++
		}
	}
	if err != nil {
		return err
	}
	return p.ActivateWorkspace(ctx)
}

func (p *Page) workspaceNavigateOnce(ctx context.Context, address string) error {
	return p.run(ctx, 25*time.Second, chromedp.Func(func(c context.Context, t *chromedp.Target) error {
		var mu sync.Mutex
		statuses := make(map[cdp.FrameID]int64)
		_ = chromedp.Listen(c, func(ev any) {
			if response, ok := ev.(*network.EventResponseReceived); ok && response.Type == network.ResourceTypeDocument {
				mu.Lock()
				statuses[response.FrameID] = response.Response.Status
				mu.Unlock()
			}
		})
		nav, err := cdp.Call(c, t, page.Navigate, page.NavigateParams{URL: address})
		if err != nil {
			return err
		}
		if nav.IsDownload {
			return nil
		}
		if nav.ErrorText != "" {
			mu.Lock()
			status := statuses[nav.FrameID]
			mu.Unlock()
			return &WorkspaceNavigationError{Code: workspaceNetworkCode(nav.ErrorText), HTTPStatus: status}
		}
		// Page.navigate can return before the new document's input handlers
		// exist. Match its loader so an old ready document cannot satisfy this
		// wait, then allow actions after DOMContentLoaded.
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			tree, err := cdp.Call(c, t, page.GetFrameTree, cdp.Empty{})
			if err != nil {
				return err
			}
			if nav.LoaderID == "" || tree.FrameTree.Frame.LoaderID == nav.LoaderID {
				// Evaluate in the browser's current default context. chromedp's
				// cached execution-context ID can briefly refer to the previous
				// error document during cross-process navigation.
				eval, err := cdp.Call(c, t, runtime.Evaluate, runtime.EvaluateParams{
					Expression:    `document.readyState`,
					ReturnByValue: new(true),
				})
				if err != nil {
					return err
				}
				if eval.ExceptionDetails != nil || eval.Result == nil {
					return errors.New("browser_document_unavailable")
				}
				var ready string
				if err := json.Unmarshal(eval.Result.Value, &ready); err != nil {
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
	return p.run(ctx, 5*time.Second, cdpDo(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
		Width:             int64(p.width),
		Height:            int64(p.height),
		DeviceScaleFactor: 1,
		Mobile:            false,
		ScreenWidth:       int64(p.width),
		ScreenHeight:      int64(p.height),
	}))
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
	return p.run(ctx, 5*time.Second, cdpDo(emulation.SetFocusEmulationEnabled, emulation.SetFocusEmulationEnabledParams{Enabled: true}))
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
	ID            string  `json:"id"`
	Role          string  `json:"role"`
	Label         string  `json:"label"`
	X             float64 `json:"x"`
	Y             float64 `json:"y"`
	BackendNodeID int64   `json:"backend_node_id,omitempty"`
	FrameID       string  `json:"frame_id,omitempty"`
}

const workspaceObservationWorld = "botora-workspace-observation"

// ObserveWorkspace observes the actual page including Shadow DOM controls and
// CDP accessibility semantics, without copying credentials or form values.
func (p *Page) ObserveWorkspace(ctx context.Context) (WorkspaceView, error) {
	if state := p.ManualState(); state.Dialog != "" {
		view := WorkspaceView{
			URL:            workspaceDisplayURL(state.URL),
			HTTPStatus:     p.httpStatus.Load(),
			ResponseErrors: p.WorkspaceResponseErrors(ctx),
		}
		state.URL = view.URL
		view.Dialog = &state
		return view, nil
	}
	view, err := pageRun(ctx, p, 5*time.Second, evaluateIsolated[WorkspaceView](workspaceObservationWorld, nil, `(() => {
		 const visible = e => {const r=e.getBoundingClientRect(); return r.width>0 && r.height>0 && r.bottom>0 && r.top<innerHeight && r.right>0 && r.left<innerWidth && (!e.checkVisibility || e.checkVisibility({visibilityProperty:true,opacityProperty:true}))};
		 const state=globalThis.__botoraWorkspace ||= {nodes:new WeakMap(), byId:new Map(), next:0};
		 const interactiveSel = 'a,button,input,textarea,select,[role="button"],[role="tab"],[role="menuitem"],[role="switch"],[role="checkbox"],[role="link"],[contenteditable="true"]';
		 const collected = [];
		 const seenEls = new Set();
		 const collectRoot = (root) => {
		  if (!root || collected.length >= 100) return;
		  for (const e of root.querySelectorAll(interactiveSel)) {
		   if (collected.length >= 100) break;
		   if (!seenEls.has(e) && visible(e)) { seenEls.add(e); collected.push(e); }
		  }
		  for (const el of root.querySelectorAll('*')) {
		   if (collected.length >= 100) break;
		   if (el.shadowRoot) collectRoot(el.shadowRoot);
		  }
		 };
		 collectRoot(document);
		 const controls = collected.map(e => {
		  const r=e.getBoundingClientRect(), x=Math.floor((Math.max(0,r.left)+Math.min(innerWidth,r.right))/2), y=Math.floor((Math.max(0,r.top)+Math.min(innerHeight,r.bottom))/2);
		  const rootNode = e.getRootNode();
		  const hit = (rootNode && rootNode.elementFromPoint) ? rootNode.elementFromPoint(x,y) : document.elementFromPoint(x,y);
		  if (!hit || !(hit===e || e.contains(hit) || (hit.contains && hit.contains(e) && e.getRootNode()!==document))) return null;
		  let id=state.nodes.get(e); if(!id) {id=String(++state.next);state.nodes.set(e,id)}
		  state.byId.set(id, e);
		  const label=e.getAttribute('aria-label') || Array.from(e.labels || []).map(l=>l.innerText).join(' ') || e.getAttribute('placeholder') || (e.tagName==='INPUT' ? '' : e.innerText) || e.getAttribute('title') || '';
		  return {id,role:(e.getAttribute('role') || e.tagName.toLowerCase()) + (e.tagName==='INPUT' ? ':'+e.type : ''),label:label.trim().slice(0,120),x,y};
		 }).filter(Boolean);
		 const lines=[]; const walker=document.createTreeWalker(document.body || document.documentElement,NodeFilter.SHOW_TEXT); let n, count=0;
		 while ((n=walker.nextNode()) && count++<5000 && lines.join(' ').length<8000) {const e=n.parentElement; if(e && !e.closest('input,textarea,select,script,style,noscript,[hidden],[aria-hidden="true"]') && visible(e)) {const t=n.data.trim();if(t) lines.push(t)}}
		 const u=new URL(location.href); u.search=''; u.hash=''; u.username=''; u.password='';
		 return {url:u.href,title:document.title.slice(0,200),text:lines.join(' ').slice(0,8000),elements:controls};
		})()`))
	if err == nil && view.Dialog == nil {
		// Enrich unique-label controls with semantic AX handles without aliasing duplicate labels.
		if axCtrls, _, axErr := p.ObserveAXControls(ctx, 100); axErr == nil && len(axCtrls) > 0 {
			elLabelCounts := make(map[string]int, len(view.Elements))
			for _, el := range view.Elements {
				if key := strings.ToLower(el.Label); key != "" {
					elLabelCounts[key]++
				}
			}
			axByName := make(map[string]AXControl, len(axCtrls))
			axNameCounts := make(map[string]int, len(axCtrls))
			for _, ax := range axCtrls {
				if key := strings.ToLower(ax.Name); key != "" {
					axNameCounts[key]++
					if axNameCounts[key] == 1 {
						axByName[key] = ax
					}
				}
			}
			for i := range view.Elements {
				el := &view.Elements[i]
				key := strings.ToLower(el.Label)
				if key != "" && elLabelCounts[key] == 1 && axNameCounts[key] == 1 {
					ax := axByName[key]
					el.BackendNodeID = ax.BackendNodeID.Int64()
					el.FrameID = ax.FrameID
				}
			}
		}
	}
	view.HTTPStatus = p.httpStatus.Load()
	view.ResponseErrors = p.WorkspaceResponseErrors(ctx)
	return view, err
}

// VerifyWorkspaceElement validates a single observed target element in-place (avoiding a full 5000-node DOM rescan)
// and resolves fresh center coordinates if the node shifted slightly.
func (p *Page) VerifyWorkspaceElement(ctx context.Context, expectedURL string, el WorkspaceElement) (float64, float64, bool, error) {
	if state := p.ManualState(); state.Dialog != "" || (expectedURL != "" && workspaceDisplayURL(state.URL) != expectedURL) {
		return 0, 0, false, nil
	}
	type probeResult struct {
		OK           bool    `json:"ok"`
		MissingState bool    `json:"missingState"`
		X            float64 `json:"x"`
		Y            float64 `json:"y"`
	}
	targetJSON, _ := json.Marshal(el)
	verifyScript := fmt.Sprintf(`((target) => {
		const state = globalThis.__botoraWorkspace;
		if (!state || !state.byId) return {ok:false,missingState:true,x:0,y:0};
		const e = state.byId.get(target.id);
		if (!e || !e.isConnected) return {ok:false,x:0,y:0};
		const r = e.getBoundingClientRect();
		if (r.width <= 0 || r.height <= 0 || r.bottom <= 0 || r.top >= innerHeight || r.right <= 0 || r.left >= innerWidth) return {ok:false,x:0,y:0};
		if (e.checkVisibility && !e.checkVisibility({visibilityProperty:true,opacityProperty:true})) return {ok:false,x:0,y:0};
		const x = Math.floor((Math.max(0, r.left) + Math.min(innerWidth, r.right)) / 2);
		const y = Math.floor((Math.max(0, r.top) + Math.min(innerHeight, r.bottom)) / 2);
		if (Math.abs(x - target.x) > 4 || Math.abs(y - target.y) > 4) return {ok:false,x,y};
		const rootNode = e.getRootNode();
		const hit = (rootNode && rootNode.elementFromPoint) ? rootNode.elementFromPoint(x, y) : document.elementFromPoint(x, y);
		if (!hit || !(hit === e || e.contains(hit) || (hit.contains && hit.contains(e) && e.getRootNode() !== document))) return {ok:false,x,y};
		return {ok: true, x, y};
	})(%s)`, string(targetJSON))
	res, err := pageRun(ctx, p, 2*time.Second, evaluateIsolated[probeResult](workspaceObservationWorld, nil, verifyScript))
	if err != nil {
		return 0, 0, false, err
	}
	if res.OK {
		return res.X, res.Y, true, nil
	}
	if res.MissingState && el.BackendNodeID > 0 {
		if x, y, err := p.ResolveBackendNodeCenter(ctx, cdp.BackendNodeID(el.BackendNodeID)); err == nil && x >= 0 && y >= 0 && x < float64(p.width) && y < float64(p.height) && math.Abs(x-el.X) <= 4 && math.Abs(y-el.Y) <= 4 {
			return x, y, true, nil
		}
	}
	return res.X, res.Y, false, nil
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
	address, ok := WorkspaceAddress(before.URL)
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
	if _, ok := WorkspaceAddress(address); !ok || state.Dialog != "" {
		return nil, "", 0, 0, errors.New("当前页面地址无效或有浏览器对话框，无法截图")
	}
	var data []byte
	var width, height int
	res, err := pageRun(ctx, p, 30*time.Second, func(c context.Context, t *chromedp.Target) ([]byte, error) {
		metrics, err := cdp.Call(c, t, page.GetLayoutMetrics, cdp.Empty{})
		if err != nil {
			return nil, err
		}
		size := metrics.CSSContentSize
		if size == nil {
			return nil, errors.New("无法获取页面大小")
		}
		// Native scrollbars reduce the reported content width. Keep the whole
		// viewport in the capture as well as any content extending beyond it.
		width, height = max(p.width, int(math.Ceil(size.Width))), max(p.height, int(math.Ceil(size.Height)))
		if width < 1 || height < 1 || width > 32767 || height > 32767 || int64(width)*int64(height) > 100_000_000 {
			return nil, errors.New("页面过大，无法截取整页")
		}
		shot, err := cdp.Call(c, t, page.CaptureScreenshot, page.CaptureScreenshotParams{
			Format:                page.CaptureScreenshotFormatJpeg,
			Quality:               new(int64(80)),
			CaptureBeyondViewport: new(true),
			Clip:                  &page.Viewport{X: 0, Y: 0, Width: float64(width), Height: float64(height), Scale: 1},
		})
		return shot.Data, err
	})
	data = res
	if err != nil {
		return nil, "", 0, 0, err
	}
	if len(data) == 0 || int64(len(data)) > limits.Default().ScreenshotMaxBytes {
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
	_ = chromedp.Listen(clickCtx, func(ev any) {
		if _, ok := ev.(*page.EventJavascriptDialogOpening); ok {
			once.Do(func() { close(dialog) })
		}
	})
	result := make(chan error, 1)
	go func() {
		result <- p.run(clickCtx, 5*time.Second,
			cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseMoved, X: x, Y: y}),
			chromedp.Func(p.waitWorkspacePaint),
			cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MousePressed, X: x, Y: y, Button: input.MouseButtonLeft, Buttons: 1, ClickCount: 1}),
			cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseReleased, X: x, Y: y, Button: input.MouseButtonLeft, ClickCount: 1}))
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
func (p *Page) waitWorkspacePaint(ctx context.Context, t *chromedp.Target) error {
	if !p.native {
		return nil
	}
	eval, err := cdp.Call(ctx, t, runtime.Evaluate, runtime.EvaluateParams{
		Expression:    `new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve(true))))`,
		AwaitPromise:  new(true),
		ReturnByValue: new(true),
	})
	if err != nil {
		return err
	}
	if eval.ExceptionDetails != nil {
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
	move := cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseMoved, X: x, Y: y})
	switch action {
	case "move":
		return p.run(ctx, 5*time.Second, move)
	case "click":
		return p.ClickWorkspace(ctx, x, y)
	case "double_click":
		return p.run(ctx, 5*time.Second, move,
			cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MousePressed, X: x, Y: y, Button: input.MouseButtonLeft, Buttons: 1, ClickCount: 1}),
			cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseReleased, X: x, Y: y, Button: input.MouseButtonLeft, ClickCount: 1}),
			cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MousePressed, X: x, Y: y, Button: input.MouseButtonLeft, Buttons: 1, ClickCount: 2}),
			cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseReleased, X: x, Y: y, Button: input.MouseButtonLeft, ClickCount: 2}))
	case "right_click":
		return p.run(ctx, 5*time.Second, move,
			cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MousePressed, X: x, Y: y, Button: input.MouseButtonRight, Buttons: 2, ClickCount: 1}),
			cdpDo(input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseReleased, X: x, Y: y, Button: input.MouseButtonRight, ClickCount: 1}))
	case "drag":
		return p.run(ctx, 5*time.Second, chromedp.Func(func(c context.Context, t *chromedp.Target) (actionErr error) {
			if _, err := cdp.Call(c, t, input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseMoved, X: x, Y: y}); err != nil {
				return err
			}
			if _, err := cdp.Call(c, t, input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MousePressed, X: x, Y: y, Button: input.MouseButtonLeft, Buttons: 1, ClickCount: 1}); err != nil {
				return err
			}
			currentX, currentY := x, y
			// Release even if the caller cancels partway through a drag. Leave
			// the browser responsive to the next Bot action or human handover.
			defer func() {
				cleanup, stop := context.WithTimeout(p.ctx, time.Second)
				defer stop()
				target := chromedp.FromContext(p.ctx).Target
				if c.Err() != nil {
					_, _ = cdp.Call(cleanup, target, input.CancelDragging, cdp.Empty{})
				}
				_, releaseErr := cdp.Call(cleanup, target, input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseReleased, X: currentX, Y: currentY, Button: input.MouseButtonLeft, ClickCount: 1})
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
				if _, err := cdp.Call(c, t, input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: chromedp.MouseMoved, X: currentX, Y: currentY, Button: input.MouseButtonLeft, Buttons: 1}); err != nil {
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
	p.workspaceScriptUsed.Store(true)
	return pageRun(ctx, p, 10*time.Second, chromedp.Evaluate[any](expression, chromedp.EvalAwaitPromise, chromedp.EvalAsValue))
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
	return p.run(ctx, 10*time.Second, chromedp.SetUploadFiles(chromedp.CSS(selector), files))
}

func (p *Page) TypeWorkspace(ctx context.Context, text string) error {
	if len(text) > 16<<10 {
		return errors.New("输入内容过长")
	}
	return p.run(ctx, 5*time.Second, cdpDo(input.InsertText, input.InsertTextParams{Text: text}))
}

func (p *Page) KeyWorkspace(ctx context.Context, key string) error {
	parts := strings.Split(key, "+")
	key = parts[len(parts)-1]
	var modifiers chromedp.Modifier
	for _, part := range parts[:len(parts)-1] {
		switch strings.ToLower(part) {
		case "ctrl", "control":
			modifiers |= chromedp.ModifierCtrl
		case "shift":
			modifiers |= chromedp.ModifierShift
		case "alt":
			modifiers |= chromedp.ModifierAlt
		case "meta", "cmd", "command":
			modifiers |= chromedp.ModifierMeta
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
			if modifiers&chromedp.ModifierShift != 0 {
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
	return p.run(ctx, 5*time.Second,
		cdpDo(input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeRawKeyDown, Key: key, Code: keyCode, Modifiers: int64(modifiers), WindowsVirtualKeyCode: code}),
		cdpDo(input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyUp, Key: key, Code: keyCode, Modifiers: int64(modifiers), WindowsVirtualKeyCode: code}))
}

func (p *Page) ScrollWorkspace(ctx context.Context, down bool) error {
	distance := `-Math.round(innerHeight*.8)`
	if down {
		distance = `Math.round(innerHeight*.8)`
	}
	return p.run(ctx, 5*time.Second, chromedp.Evaluate[chromedp.Void](`scrollBy(0,`+distance+`)`))
}

// ManualState describes the current URL and active JS dialog on a workspace page.
type ManualState struct {
	URL     string `json:"url"`
	Dialog  string `json:"dialog,omitempty"`
	Message string `json:"message,omitempty"`
}

func (p *Page) ManualState() ManualState {
	if state := p.manual.Load(); state != nil {
		return *state
	}
	return ManualState{}
}

func (p *Page) ManualHistory(ctx context.Context, direction int64) error {
	return p.run(ctx, 5*time.Second, chromedp.Func(func(c context.Context, t *chromedp.Target) error {
		hist, err := cdp.Call(c, t, page.GetNavigationHistory, cdp.Empty{})
		if err != nil {
			return err
		}
		index := hist.CurrentIndex + direction
		if index < 0 || index >= int64(len(hist.Entries)) {
			return nil
		}
		_, err = cdp.Call(c, t, page.NavigateToHistoryEntry, page.NavigateToHistoryEntryParams{EntryID: hist.Entries[index].ID})
		return err
	}))
}

func (p *Page) ManualReload(ctx context.Context) error {
	return p.run(ctx, 5*time.Second, cdpDo(page.Reload, page.ReloadParams{}))
}

func (p *Page) ManualDialog(ctx context.Context, accept bool, text string) error {
	if len(text) > 512 {
		return errors.New("输入超出范围")
	}
	return p.run(ctx, 2*time.Second, cdpDo(page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: accept, PromptText: text}))
}
