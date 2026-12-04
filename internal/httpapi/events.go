package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"botora/internal/i18n"
	"botora/internal/tasks"
	"botora/internal/updater"
)

func (a *API) events(w http.ResponseWriter, r *http.Request, info authInfo) {
	loc := i18n.FromRequest(r)
	ctx, release, err := a.db.WatchSession(r.Context(), info.owner)
	if err != nil {
		a.problem(w, r, 401, "unauthorized", "会话已失效，请重新登录", nil)
		return
	}
	defer release()
	latest, err := a.db.LatestEventID(ctx)
	if err != nil {
		return
	}
	last, parseErr := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	fresh := parseErr != nil || last < 0 || last > latest
	if fresh {
		last = latest
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	rc := http.NewResponseController(w)
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	var liveSignal <-chan struct{}
	var liveDue <-chan time.Time
	var liveRevision uint64
	var updateCh <-chan updater.Status
	if a.updater != nil {
		ch, unsub := a.updater.Subscribe()
		defer unsub()
		updateCh = ch
	}
	write := func(data string) bool {
		if ctx.Err() != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_, err := io.WriteString(w, data)
		return err == nil && rc.Flush() == nil
	}
	if !write(": connected\n\n") {
		return
	}
	writeLive := func() bool {
		if turns, revision := a.tasks.LiveChatFeed(liveRevision); revision != liveRevision {
			if loc != i18n.ZhCN {
				localized := make([]tasks.LiveChatTurn, len(turns))
				copy(localized, turns)
				for i := range localized {
					if localized[i].Tool != "" {
						localized[i].Tool = i18n.Localize(loc, localized[i].Tool)
					}
				}
				turns = localized
			}
			b, _ := json.Marshal(turns)
			if !write(fmt.Sprintf("event: chat_stream\ndata: %s\n\n", b)) {
				return false
			}
			liveRevision = revision
		}
		return true
	}
	ready := false
durableEvents:
	for {
		waitCh := a.db.EventSignal()
		events, err := a.db.StreamEvents(ctx, last)
		if err != nil {
			return
		}
		if len(events) > 0 {
			for _, e := range events {
				if loc != i18n.ZhCN {
					e.Message = i18n.Localize(loc, e.Message)
				}
				b, _ := json.Marshal(e)
				if !write(fmt.Sprintf("id: %d\ndata: %s\n\n", e.ID, b)) {
					return
				}
				last = e.ID
			}
		}
		if !ready {
			if !write(fmt.Sprintf("id: %d\nevent: ready\ndata: {\"fresh\":%t}\n\n", last, fresh)) {
				return
			}
			ready = true
			if a.tasks != nil {
				liveSignal = a.tasks.LiveChatSignal()
				if !writeLive() {
					return
				}
			}
			if a.updater != nil {
				b, _ := json.Marshal(localizeUpdateStatus(loc, a.updater.Status()))
				if !write(fmt.Sprintf("event: system_update\ndata: %s\n\n", b)) {
					return
				}
			}
		}
		if len(events) == 100 {
			if a.tasks != nil && !writeLive() {
				return
			}
			continue
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-waitCh:
				continue durableEvents
			case <-liveSignal:
				liveSignal = nil
				liveDue = time.After(100 * time.Millisecond)
			case <-liveDue:
				liveDue = nil
				liveSignal = a.tasks.LiveChatSignal()
				if !writeLive() {
					return
				}
			case st := <-updateCh:
				b, _ := json.Marshal(localizeUpdateStatus(loc, st))
				if !write(fmt.Sprintf("event: system_update\ndata: %s\n\n", b)) {
					return
				}
			case <-heartbeat.C:
				if !write(": ok\n\n") {
					return
				}
			}
		}
	}
}
