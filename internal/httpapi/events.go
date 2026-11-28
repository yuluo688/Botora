package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"botora/internal/updater"
)

func (a *API) events(w http.ResponseWriter, r *http.Request, info authInfo) {
	last, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	rc := http.NewResponseController(w)
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	var updateCh <-chan updater.Status
	if a.updater != nil {
		ch, unsub := a.updater.Subscribe()
		defer unsub()
		updateCh = ch
	}
	write := func(data string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_, err := io.WriteString(w, data)
		return err == nil && rc.Flush() == nil
	}
	if !write(": connected\n\n") {
		return
	}
	ready := false
	for {
		waitCh := a.db.EventSignal()
		events, err := a.db.Events("", last)
		if err != nil {
			return
		}
		if len(events) > 0 {
			for _, e := range events {
				b, _ := json.Marshal(e)
				if !write(fmt.Sprintf("id: %d\ndata: %s\n\n", e.ID, b)) {
					return
				}
				last = e.ID
			}
			continue
		}
		if !ready {
			if !write("event: ready\ndata: {}\n\n") {
				return
			}
			ready = true
		}
		select {
		case <-r.Context().Done():
			return
		case <-waitCh:
		case st := <-updateCh:
			b, _ := json.Marshal(st)
			if !write(fmt.Sprintf("event: system_update\ndata: %s\n\n", b)) {
				return
			}
		case <-heartbeat.C:
			if _, err = a.db.Session(info.owner); err != nil || !write(": ok\n\n") {
				return
			}
		}
	}
}
