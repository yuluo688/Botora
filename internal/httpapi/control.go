package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"botora/internal/browser"
	"botora/internal/host"
	"botora/internal/tasks"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/pion/webrtc/v4"
)

type controlInput struct {
	browser.Input
	PageID  string `json:"page_id"`
	SDP     string `json:"sdp,omitempty"`
	VideoID uint32 `json:"video_id,omitempty"`
}

type controlInputQueue struct {
	mu     sync.Mutex
	items  []controlInput
	ready  chan struct{}
	closed bool
}

func newControlInputQueue() *controlInputQueue {
	return &controlInputQueue{ready: make(chan struct{}, 1)}
}

func sameControlContext(a, b controlInput) bool {
	return a.PageID == b.PageID &&
		a.FrameID == b.FrameID &&
		a.Navigation == b.Navigation &&
		a.Viewport == b.Viewport &&
		a.Target == b.Target
}

func clampScrollDelta(delta float64) float64 {
	if math.IsNaN(delta) || math.IsInf(delta, 0) {
		return delta
	}
	return math.Max(-1200, math.Min(1200, delta))
}

func (q *controlInputQueue) push(in controlInput) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if n := len(q.items); n > 0 {
		tail := &q.items[n-1]
		if sameControlContext(*tail, in) {
			switch {
			case (in.Kind == "hover" || in.Kind == "move") && tail.Kind == in.Kind:
				*tail = in
				return true
			case in.Kind == "scroll" && tail.Kind == "scroll" && !math.IsNaN(tail.Delta) && !math.IsNaN(in.Delta):
				merged := clampScrollDelta(tail.Delta + in.Delta)
				*tail = in
				tail.Delta = merged
				return true
			case in.Kind == "text" && tail.Kind == "text" && len(tail.Text)+len(in.Text) <= 512:
				tail.Seq = in.Seq
				tail.Text += in.Text
				return true
			}
		}
	}
	const maxQueuedInputs = 32
	if len(q.items) >= maxQueuedInputs {
		if in.Kind == "hover" || in.Kind == "move" {
			return true
		}
		for i, item := range q.items {
			if item.Kind == "hover" || item.Kind == "move" {
				q.items = append(q.items[:i], q.items[i+1:]...)
				break
			}
		}
		if len(q.items) >= maxQueuedInputs {
			return false
		}
	}
	q.items = append(q.items, in)
	select {
	case q.ready <- struct{}{}:
	default:
	}
	return true
}

func (q *controlInputQueue) pop(ctx context.Context) (controlInput, bool) {
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			item := q.items[0]
			copy(q.items, q.items[1:])
			q.items[len(q.items)-1] = controlInput{}
			q.items = q.items[:len(q.items)-1]
			q.mu.Unlock()
			return item, true
		}
		if q.closed {
			q.mu.Unlock()
			return controlInput{}, false
		}
		q.mu.Unlock()
		select {
		case <-ctx.Done():
			return controlInput{}, false
		case <-q.ready:
		}
	}
}

func (q *controlInputQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (a *API) control(w http.ResponseWriter, r *http.Request, info authInfo) {
	if r.Header.Get("Origin") != a.origin {
		a.problem(w, r, 403, "forbidden", "控制通道来源无效", nil)
		return
	}
	bot := r.PathValue("bot")
	if bot != "" && !a.requireBot(w, r, bot) {
		return
	}
	// Exact Origin was checked above; this also permits reverse-proxy Host overrides.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4096)
	var first struct {
		Token         string `json:"token"`
		TaskID        string `json:"task_id"`
		SavedRevision string `json:"saved_revision"`
		DesktopVideo  bool   `json:"desktop_video"`
	}
	authCtx, stop := context.WithTimeout(r.Context(), 4*time.Second)
	err = wsjson.Read(authCtx, conn, &first)
	stop()
	if err != nil {
		return
	}
	id := r.PathValue("id")
	if bot != "" {
		id = first.TaskID
	}
	var c *tasks.Control
	if first.SavedRevision == "" {
		if bot != "" && first.DesktopVideo {
			c, err = a.tasks.ConnectBotVideo(r.Context(), bot, id, info.owner, first.Token)
		} else {
			c, err = a.tasks.ConnectBot(r.Context(), bot, id, info.owner, first.Token)
		}
	} else if bot != "" && id == "" {
		c, err = a.tasks.ConnectSavedWorkspace(r.Context(), bot, first.SavedRevision, info.owner, first.Token)
	} else {
		err = tasks.ErrControl
	}
	if err != nil {
		noticeCtx, noticeCancel := context.WithTimeout(context.Background(), time.Second)
		_ = wsjson.Write(noticeCtx, conn, struct {
			Seq    uint64 `json:"ack"`
			Notice string `json:"notice,omitempty"`
		}{Notice: err.Error()})
		noticeCancel()
		_ = conn.Close(websocket.StatusPolicyViolation, "control unavailable")
		return
	}
	if first.DesktopVideo {
		conn.SetReadLimit(40 << 10)
	}
	defer conn.CloseNow()
	defer a.tasks.Disconnect(c)
	ctx, cancel := context.WithCancel(r.Context())
	var closeNotice string
	defer func() {
		if closeNotice == "" || r.Context().Err() != nil {
			return
		}
		noticeCtx, noticeCancel := context.WithTimeout(context.Background(), time.Second)
		_ = wsjson.Write(noticeCtx, conn, struct {
			Seq    uint64 `json:"ack"`
			Notice string `json:"notice,omitempty"`
		}{Notice: closeNotice})
		noticeCancel()
		_ = conn.Close(websocket.StatusPolicyViolation, "control unavailable")
	}()
	var wg sync.WaitGroup
	inputs := newControlInputQueue()
	defer wg.Wait()
	defer inputs.close()
	defer cancel()

	write := func(v any) error {
		out, done := context.WithTimeout(ctx, 5*time.Second)
		defer done()
		return wsjson.Write(out, conn, v)
	}
	type inputResult struct {
		Seq             uint64             `json:"ack"`
		Notice          string             `json:"notice,omitempty"`
		PageID          string             `json:"selected_page,omitempty"`
		PublicFrame     bool               `json:"public_frame,omitempty"`
		InteractiveWeb  bool               `json:"interactive_web,omitempty"`
		HostDesktop     bool               `json:"host_desktop,omitempty"`
		HostOS          string             `json:"host_os,omitempty"`
		DesktopVideo    bool               `json:"desktop_video,omitempty"`
		DesktopVideoICE []webrtc.ICEServer `json:"desktop_video_ice_servers,omitempty"`
	}
	type webUpdate struct {
		Web browser.ManualState `json:"web"`
	}
	type tabUpdate struct {
		Pages []tasks.WorkspacePage `json:"workspace_pages"`
	}
	var lastInputAt atomic.Int64
	desktopSignals := make(chan controlInput, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer inputs.close()
		defer cancel()
		for {
			var in controlInput
			if err := wsjson.Read(ctx, conn, &in); err != nil {
				return
			}
			if _, err := a.db.Session(info.owner); err != nil {
				return
			}
			if in.Kind == "desktop_video_offer" || in.Kind == "desktop_video_fallback" {
				select {
				case desktopSignals <- in:
				default:
					return
				}
				continue
			}
			if in.Kind != "hover" {
				lastInputAt.Store(time.Now().UnixMilli())
			}
			if !inputs.push(in) {
				return
			}
		}
	}()
	var iceServers []webrtc.ICEServer
	var refreshICEAfter time.Time
	pageResult := func(seq uint64) inputResult {
		cast := c.DesktopVideoCast()
		result := inputResult{Seq: seq, PageID: c.PageID(), PublicFrame: c.PublicFrame(),
			InteractiveWeb: c.InteractiveWeb(), HostDesktop: c.HostDesktop(), DesktopVideo: cast != nil}
		if result.HostDesktop {
			result.HostOS = runtime.GOOS
		}
		if cast != nil && a.settings != nil && a.settings.desktopTURN != nil {
			if !time.Now().Before(refreshICEAfter) {
				issueCtx, cancelIssue := context.WithCancel(ctx)
				stopOnCastEnd := context.AfterFunc(cast.Context(), cancelIssue)
				servers, err := a.settings.desktopTURN.iceServers(issueCtx)
				stopOnCastEnd()
				cancelIssue()
				iceServers = servers
				refreshICEAfter = time.Now().Add(desktopTURNLifetime - 5*time.Minute)
				if err != nil {
					refreshICEAfter = time.Now().Add(10 * time.Second)
					if ctx.Err() == nil && cast.Context().Err() == nil {
						slog.Warn("无法取得桌面视频中继凭据，尝试直连", "error", err)
					}
				}
			}
			result.DesktopVideoICE = iceServers
		}
		return result
	}
	if bot != "" && write(pageResult(0)) != nil {
		return
	}
	var lastTabs string
	prepareTabs := func() (any, bool, error) {
		if bot == "" {
			return nil, false, nil
		}
		pages, err := a.tasks.RefreshControlTabs(c)
		if errors.Is(err, tasks.ErrControl) {
			return nil, false, err
		}
		if err != nil || pages == nil {
			return nil, false, nil
		}
		encoded, err := json.Marshal(pages)
		if err != nil || string(encoded) == lastTabs {
			return nil, false, err
		}
		lastTabs = string(encoded)
		return tabUpdate{Pages: pages}, true, nil
	}
	var lastWeb browser.ManualState
	prepareWeb := func(force bool) (any, bool) {
		if !c.InteractiveWeb() {
			return nil, false
		}
		state := c.WebState()
		if !force && lastWeb == state {
			return nil, false
		}
		lastWeb = state
		return webUpdate{Web: state}, true
	}
	if msg, ok := prepareWeb(true); ok && write(msg) != nil {
		return
	}
	if msg, ok, err := prepareTabs(); err != nil {
		return
	} else if ok && write(msg) != nil {
		return
	}

	priorityOut := make(chan any, 64)
	frameCh := make(chan *browser.Frame, 1)
	frameDone := make(chan struct{}, 1)
	enqueueMsg := func(v any) bool {
		select {
		case priorityOut <- v:
			return true
		case <-ctx.Done():
			return false
		}
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer cancel()
		for {
			// Drain priority control receipts and UI state updates ahead of
			// video frames so slow frame writes never stall input acks.
			select {
			case <-ctx.Done():
				return
			case msg := <-priorityOut:
				if write(msg) != nil {
					return
				}
			default:
				select {
				case <-ctx.Done():
					return
				case msg := <-priorityOut:
					if write(msg) != nil {
						return
					}
				case frame := <-frameCh:
					err := write(frame)
					select {
					case frameDone <- struct{}{}:
					default:
					}
					if err != nil {
						return
					}
				}
			}
		}
	}()

	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	ui := time.NewTicker(140 * time.Millisecond)
	defer ui.Stop()
	tabTicker := time.NewTicker(4 * time.Second)
	defer tabTicker.Stop()
	type tabAction struct {
		input controlInput
		done  chan struct{}
	}
	tabActions := make(chan tabAction)
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer cancel()
		for {
			in, ok := inputs.pop(ctx)
			if !ok {
				return
			}
			if bot != "" && (in.Kind == "select_page" || in.Kind == "close_page") {
				action := tabAction{input: in, done: make(chan struct{})}
				select {
				case tabActions <- action:
				case <-ctx.Done():
					return
				}
				select {
				case <-action.done:
					continue
				case <-ctx.Done():
					return
				}
			}
			err := a.tasks.Input(c, in.Input)
			if errors.Is(err, tasks.ErrControl) {
				return
			}
			result := inputResult{Seq: in.Seq}
			if err != nil && in.Kind != "move" && in.Kind != "hover" {
				result.Notice = "输入未确认或画面已变化，请检查页面后再操作"
			}
			if result.Notice == "" && (in.Kind == "move" || in.Kind == "scroll" || in.Kind == "hover") {
				continue // High frequency gestures don't need individual receipts.
			}
			if !enqueueMsg(result) {
				return
			}
		}
	}()
	frameDelivered := false
	activeFrames := c.Frames()
	var videoCancel context.CancelFunc
	var videoDone <-chan struct{}
	stopVideo := func() {
		if videoCancel != nil {
			videoCancel()
			<-videoDone
			videoCancel, videoDone = nil, nil
		}
	}
	defer stopVideo()
	var videoID uint32
	var jpegFallback bool
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.Done():
			return
		case <-c.CastDone():
			if err := c.CastError(); err != nil {
				closeNotice = err.Error()
			}
			return
		case <-videoDone:
			stopVideo()
		case in := <-desktopSignals:
			cast := c.DesktopVideoCast()
			if cast == nil || jpegFallback || in.VideoID == 0 || in.VideoID < videoID {
				continue
			}
			stopVideo()
			videoID = in.VideoID
			if in.Kind == "desktop_video_fallback" {
				jpegFallback = true
				cast.EnableJPEG()
				continue
			}
			videoCtx, end := context.WithCancel(ctx)
			done := make(chan struct{})
			videoCancel, videoDone = end, done
			go func(offer string, id uint32, servers []webrtc.ICEServer) {
				defer close(done)
				sendPacket := func(packet desktopVideoPacket) bool {
					if videoCtx.Err() != nil {
						return false
					}
					packet.ID = id
					select {
					case <-videoCtx.Done():
						return false
					case priorityOut <- packet:
						return true
					}
				}
				err := a.runDesktopPeer(videoCtx, c, cast, offer, servers, sendPacket)
				if err != nil && videoCtx.Err() == nil && cast.Context().Err() == nil {
					packet := desktopVideoPacket{Unavailable: true}
					if errors.Is(err, host.ErrDesktopConsent) {
						packet = desktopVideoPacket{Blocked: err.Error()}
					}
					_ = sendPacket(packet)
				}
			}(in.SDP, in.VideoID, iceServers)
		case action := <-tabActions:
			// Switch the capture in the same loop that watches its lifetime.
			// The old cast ends during a switch without ending the control stream.
			in := action.input
			oldPage := c.PageID()
			var err error
			if in.Kind == "close_page" {
				err = a.tasks.CloseControlPage(c, in.Seq, in.PageID)
			} else {
				err = a.tasks.SelectControlPage(c, in.Seq, in.PageID)
			}
			if errors.Is(err, tasks.ErrControl) {
				return
			}
			if oldPage != c.PageID() {
				stopVideo()
				videoID, jpegFallback = 0, false
			}
			if activeFrames != nil {
				activeFrames = c.Frames()
			}
			result := pageResult(in.Seq)
			if err != nil {
				result.Notice = "页面操作未完成：标签可能已关闭或是最后一个标签"
			}
			if !enqueueMsg(result) {
				return
			}
			if msg, ok := prepareWeb(true); ok && !enqueueMsg(msg) {
				return
			}
			if in.Kind == "close_page" {
				if msg, ok, err := prepareTabs(); err != nil || (ok && !enqueueMsg(msg)) {
					return
				}
			}
			close(action.done)
		case <-ui.C:
			if msg, ok := prepareWeb(false); ok && !enqueueMsg(msg) {
				return
			}
		case <-tabTicker.C:
			if time.Now().UnixMilli()-lastInputAt.Load() < 1500 {
				continue
			}
			if msg, ok, err := prepareTabs(); err != nil {
				return
			} else if ok && !enqueueMsg(msg) {
				return
			}
		case <-heartbeat.C:
			if _, err := a.db.Session(info.owner); err != nil {
				return
			}
		case <-frameDone:
			activeFrames = c.Frames()
		case frame := <-activeFrames:
			activeFrames = nil
			frameCh <- frame
			if !frameDelivered {
				a.tasks.ControlFrameDelivered(c)
				frameDelivered = true
			}
		}
	}
}
