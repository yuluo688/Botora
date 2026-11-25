package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"bothub/internal/browser"
	"bothub/internal/tasks"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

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
		c, err = a.tasks.ConnectBot(r.Context(), bot, id, info.owner, first.Token)
	} else if bot != "" && id == "" {
		c, err = a.tasks.ConnectSavedWorkspace(r.Context(), bot, first.SavedRevision, info.owner, first.Token)
	} else {
		err = tasks.ErrControl
	}
	if err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "control unavailable")
		return
	}
	defer a.tasks.Disconnect(c)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	write := func(v any) error {
		out, done := context.WithTimeout(ctx, 5*time.Second)
		defer done()
		return wsjson.Write(out, conn, v)
	}
	type inputResult struct {
		Seq            uint64 `json:"ack"`
		Notice         string `json:"notice,omitempty"`
		PageID         string `json:"selected_page,omitempty"`
		PublicFrame    bool   `json:"public_frame,omitempty"`
		InteractiveWeb bool   `json:"interactive_web,omitempty"`
		HostDesktop    bool   `json:"host_desktop,omitempty"`
	}
	type webUpdate struct {
		Web browser.ManualState `json:"web"`
	}
	type tabUpdate struct {
		Pages []tasks.WorkspacePage `json:"workspace_pages"`
	}
	type controlInput struct {
		browser.Input
		PageID string `json:"page_id"`
	}
	inputs := make(chan controlInput, 8)
	go func() {
		defer cancel()
		for {
			var in controlInput
			if err := wsjson.Read(ctx, conn, &in); err != nil {
				return
			}
			if _, err := a.db.Session(info.owner); err != nil {
				return
			}
			select {
			case inputs <- in:
			case <-ctx.Done():
				return
			case <-c.Done():
				return
			}
		}
	}()
	if bot != "" && write(inputResult{PageID: c.PageID(), PublicFrame: c.PublicFrame(), InteractiveWeb: c.InteractiveWeb(), HostDesktop: c.HostDesktop()}) != nil {
		return
	}
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	ui := time.NewTicker(140 * time.Millisecond)
	defer ui.Stop()
	tabTicker := time.NewTicker(time.Second)
	defer tabTicker.Stop()
	var lastTabs string
	updateTabs := func() error {
		if bot == "" {
			return nil
		}
		pages, err := a.tasks.RefreshControlTabs(c)
		if errors.Is(err, tasks.ErrControl) {
			return err
		}
		if err != nil || pages == nil {
			return nil
		}
		encoded, err := json.Marshal(pages)
		if err != nil || string(encoded) == lastTabs {
			return err
		}
		lastTabs = string(encoded)
		return write(tabUpdate{Pages: pages})
	}
	var lastWeb browser.ManualState
	updateWeb := func(force bool) error {
		if !c.InteractiveWeb() {
			return nil
		}
		state := c.WebState()
		if !force && lastWeb == state {
			return nil
		}
		lastWeb = state
		return write(webUpdate{Web: state})
	}
	if updateWeb(true) != nil {
		return
	}
	if updateTabs() != nil {
		return
	}
	frameDelivered := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.Done():
			return
		case <-c.CastDone():
			return
		case <-ui.C:
			if updateWeb(false) != nil {
				return
			}
		case <-tabTicker.C:
			if updateTabs() != nil {
				return
			}
		case <-heartbeat.C:
			if _, err := a.db.Session(info.owner); err != nil {
				return
			}
		case in := <-inputs:
			result := inputResult{Seq: in.Seq}
			var err error
			if bot != "" && (in.Kind == "select_page" || in.Kind == "close_page") {
				if in.Kind == "close_page" {
					err = a.tasks.CloseControlPage(c, in.Seq, in.PageID)
				} else {
					err = a.tasks.SelectControlPage(c, in.Seq, in.PageID)
				}
				result.PageID = c.PageID()
				result.PublicFrame = c.PublicFrame()
				result.InteractiveWeb = c.InteractiveWeb()
				result.HostDesktop = c.HostDesktop()
				if err != nil {
					result.Notice = "页面操作未完成：标签可能已关闭或是最后一个标签"
				}
			} else {
				err = a.tasks.Input(c, in.Input)
				if err != nil && in.Kind != "move" && in.Kind != "hover" {
					result.Notice = "输入未确认或画面已变化，请检查页面后再操作"
				}
			}
			if errors.Is(err, tasks.ErrControl) {
				return
			}
			if result.Notice == "" && (in.Kind == "move" || in.Kind == "scroll" || in.Kind == "hover") {
				continue // High frequency gestures don't need individual receipts.
			}
			if write(result) != nil {
				return
			}
			if result.PageID != "" && updateWeb(true) != nil {
				return
			}
			if in.Kind == "close_page" && updateTabs() != nil {
				return
			}
		case frame := <-c.Frames():
			if write(frame) != nil {
				return
			}
			if !frameDelivered {
				a.tasks.ControlFrameDelivered(c)
				frameDelivered = true
			}
		}
	}
}
