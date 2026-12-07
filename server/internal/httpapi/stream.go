package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/eventlog"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
)

// transferEvents streams a transfer's step updates as server-sent events.
//
// Every event a transfer has had is kept, so each listener gets all of them:
// from the start, or from after the Last-Event-ID a reconnecting EventSource
// sends. Each update is a transfer_update event whose id is its position in the
// transfer's log. When an update ends the transfer, a transfer_complete event
// follows with its final_status and the stream closes. A stream with no event
// for Config.StreamIdleTimeout ends with a timeout event.
func (s *Server) transferEvents(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	t, ok := s.Sessions.Transfer(sess, r.PathValue("transfer_id"))
	if !ok {
		writeDetail(w, http.StatusNotFound, "Transfer not found")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeDetail(w, http.StatusInternalServerError, "Streaming isn't supported")
		return
	}

	last, _ := strconv.Atoi(r.Header.Get("Last-Event-ID"))
	if last < 0 || last > t.Events.Len() {
		last = 0
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	// Tells nginx-style proxies not to buffer the stream.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// A listener that already has the transfer's last event, and it ended the
	// transfer, only needs the ending.
	if last > 0 {
		if prev, _ := t.Events.Since(last - 1); len(prev) > 0 {
			if final, done := prev[0].Event.FinalStatus(); done {
				writeComplete(w, final)
				flusher.Flush()
				return
			}
		}
	}

	keepAlive := time.NewTicker(s.Config.StreamKeepAlive)
	defer keepAlive.Stop()
	idle := time.NewTimer(s.Config.StreamIdleTimeout)
	defer idle.Stop()

	for {
		entries, wake := t.Events.Since(last)
		for _, e := range entries {
			data, _ := json.Marshal(e.Event)
			fmt.Fprintf(w, "id: %d\nevent: transfer_update\ndata: %s\n\n", e.ID, data)
			last = e.ID
			if final, done := e.Event.FinalStatus(); done {
				writeComplete(w, final)
				flusher.Flush()
				return
			}
		}
		if len(entries) > 0 {
			flusher.Flush()
			idle.Reset(s.Config.StreamIdleTimeout)
		}

		select {
		case <-r.Context().Done():
			return
		case <-t.Events.Done():
			// The transfer was forgotten: reset, a new scenario, or its
			// session was evicted.
			return
		case <-wake:
		case <-keepAlive.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case <-idle.C:
			fmt.Fprint(w, "event: timeout\ndata: {\"timeout\": true}\n\n")
			flusher.Flush()
			return
		}
	}
}

func writeComplete(w http.ResponseWriter, final string) {
	data, _ := json.Marshal(map[string]string{"final_status": final})
	fmt.Fprintf(w, "event: transfer_complete\ndata: %s\n\n", data)
}

// newEvent is an update to a transfer, stamped now, as its step's only
// attempt. The Worker's reports override what they say otherwise.
func newEvent(t *session.Transfer, step, status, detail string) eventlog.Event {
	return eventlog.Event{
		TransferID:  t.ID,
		Step:        step,
		Status:      status,
		Attempt:     1,
		MaxAttempts: 1,
		Detail:      detail,
		Timestamp:   time.Now().Format(timestampLayout),
	}
}
