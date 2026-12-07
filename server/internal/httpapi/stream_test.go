package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTwoListenersEachReceiveEveryEvent(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	transfer := b.startTransfer()
	first, second := b.stream(transfer.TransferID, ""), b.stream(transfer.TransferID, "")

	a.workerEvent(transfer.WorkflowID, "validate", "running")
	a.workerEvent(transfer.WorkflowID, "validate", "completed")
	a.workerEvent(transfer.WorkflowID, "withdraw", "running")

	for name, s := range map[string]*stream{"first": first, "second": second} {
		for _, want := range []string{"validate/running", "validate/completed", "withdraw/running"} {
			if got := step(t, s.next()); got != want {
				t.Errorf("%s listener got %s, want %s", name, got, want)
			}
		}
	}
}

func TestAListenerThatJoinsLateGetsTheWholeHistory(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	transfer := b.startTransfer()
	a.workerEvent(transfer.WorkflowID, "validate", "running")
	a.workerEvent(transfer.WorkflowID, "validate", "completed")

	s := b.stream(transfer.TransferID, "")

	if got := step(t, s.next()); got != "validate/running" {
		t.Errorf("first replayed event: %s", got)
	}
	if got := step(t, s.next()); got != "validate/completed" {
		t.Errorf("second replayed event: %s", got)
	}
}

func TestAReconnectWithLastEventIDGetsOnlyTheMissedEvents(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	transfer := b.startTransfer()
	s := b.stream(transfer.TransferID, "")
	a.workerEvent(transfer.WorkflowID, "validate", "running")
	seen := s.next()
	s.cancel()

	a.workerEvent(transfer.WorkflowID, "validate", "completed")
	a.workerEvent(transfer.WorkflowID, "withdraw", "running")
	resumed := b.stream(transfer.TransferID, seen.id)

	if seen.id == "" {
		t.Fatal("events carry no id, so a reconnect can't say where it left off")
	}
	for _, want := range []string{"validate/completed", "withdraw/running"} {
		if got := step(t, resumed.next()); got != want {
			t.Errorf("after reconnecting got %s, want %s", got, want)
		}
	}
}

func TestTheStreamEndsWithTheTransfersFinalStatus(t *testing.T) {
	for _, c := range []struct{ step, status, final string }{
		{"send_notification_success", "completed", "completed"},
		{"undo_withdraw", "completed", "reversed"},
		{"validate", "failed", "failed"},
		// The approval timed out: the Workflow fails with ApprovalTimeout.
		{"approval_wait", "failed", "failed"},
	} {
		t.Run(c.final+" after "+c.step, func(t *testing.T) {
			a := newApp(t)
			b := a.browser()
			transfer := b.startTransfer()
			s := b.stream(transfer.TransferID, "")

			a.workerEvent(transfer.WorkflowID, c.step, c.status)

			step(t, s.next())
			done := s.next()
			var payload map[string]string
			_ = json.Unmarshal([]byte(done.data), &payload)
			if done.name != "transfer_complete" || payload["final_status"] != c.final {
				t.Errorf("got %s %s, want transfer_complete with final_status %s", done.name, done.data, c.final)
			}
			if !s.closed() {
				t.Error("the stream stayed open after the transfer ended")
			}
		})
	}
}

func TestATransferPastItsExecutionTimeoutEndsAsTimedOut(t *testing.T) {
	cfg := testConfig()
	cfg.WorkflowExecutionTimeout = 300 * time.Millisecond
	a := newAppWith(t, cfg)
	b := a.browser()
	transfer := b.startTransfer()
	s := b.stream(transfer.TransferID, "")
	a.workerEvent(transfer.WorkflowID, "withdraw", "completed")

	// No update ever ends this transfer (Bug in Workflow, say), but its
	// Workflow's execution timeout closes it.
	step(t, s.next())
	update := s.next()
	if got := step(t, update); got != "workflow/timed_out" {
		t.Errorf("at the deadline the stream got %s, want workflow/timed_out", got)
	}
	var ev struct {
		Error *string `json:"error"`
	}
	_ = json.Unmarshal([]byte(update.data), &ev)
	if ev.Error == nil || *ev.Error == "" {
		t.Errorf("the timeout update %s carries no error for the phone to show", update.data)
	}
	done := s.next()
	if done.name != "transfer_complete" || !strings.Contains(done.data, `"timed_out"`) {
		t.Errorf("got %s %s, want transfer_complete with final_status timed_out", done.name, done.data)
	}
	if !s.closed() {
		t.Error("the stream stayed open after the deadline")
	}
}

func TestATransferThatFinishedInTimeGetsNoTimeout(t *testing.T) {
	cfg := testConfig()
	cfg.WorkflowExecutionTimeout = 200 * time.Millisecond
	a := newAppWith(t, cfg)
	b := a.browser()
	transfer := b.startTransfer()
	a.workerEvent(transfer.WorkflowID, "send_notification_success", "completed")
	time.Sleep(300 * time.Millisecond)

	s := b.stream(transfer.TransferID, "")

	step(t, s.next())
	if done := s.next(); done.name != "transfer_complete" || !strings.Contains(done.data, `"completed"`) {
		t.Errorf("got %s %s, want transfer_complete completed", done.name, done.data)
	}
	if !s.closed() {
		t.Error("the stream stayed open")
	}
}

func TestReconnectingToAnEndedTransferGetsTheEndingAgain(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	transfer := b.startTransfer()
	a.workerEvent(transfer.WorkflowID, "validate", "failed")
	first := b.stream(transfer.TransferID, "")
	last := first.next()

	s := b.stream(transfer.TransferID, last.id)

	if e := s.next(); e.name != "transfer_complete" {
		t.Errorf("got %s %s, want transfer_complete", e.name, e.data)
	}
	if !s.closed() {
		t.Error("the stream stayed open")
	}
}

func TestAnIdleStreamEndsWithATimeoutEvent(t *testing.T) {
	cfg := testConfig()
	cfg.StreamIdleTimeout = 200 * time.Millisecond
	a := newAppWith(t, cfg)
	b := a.browser()
	transfer := b.startTransfer()

	s := b.stream(transfer.TransferID, "")

	if e := s.next(); e.name != "timeout" {
		t.Errorf("got %s %s, want timeout", e.name, e.data)
	}
	if !s.closed() {
		t.Error("the stream stayed open")
	}
}

func TestAStreamIsAnEventStream(t *testing.T) {
	b := newApp(t).browser()
	s := b.stream(b.startTransfer().TransferID, "")
	if s.status != 200 || s.contentType != "text/event-stream" {
		t.Errorf("stream: %d %q", s.status, s.contentType)
	}
}

func TestAWorkerUpdateReachesTheBrowserInTheFrontendsShape(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	transfer := b.startTransfer()
	s := b.stream(transfer.TransferID, "")

	// The Go Worker leaves out a nil error and writes RFC 3339 times.
	r := do(t, http.DefaultClient, http.MethodPost, a.internal.URL+"/api/internal/events", map[string]any{
		"workflow_id": transfer.WorkflowID, "step": "withdraw", "status": "retrying",
		"attempt": 2, "max_attempts": 10, "detail": "Bank API unavailable",
		"timestamp": "2026-12-07T10:00:00+01:00",
	}, nil)
	if r.status != 200 || string(r.body) != "{\"status\":\"accepted\"}\n" {
		t.Fatalf("POST /api/internal/events: %d %s", r.status, r.body)
	}

	var got map[string]any
	if err := json.Unmarshal([]byte(s.next().data), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"transfer_id": transfer.TransferID, "step": "withdraw", "status": "retrying",
		"attempt": 2.0, "max_attempts": 10.0, "error": nil, "detail": "Bank API unavailable",
		"timestamp": "2026-12-07T10:00:00+01:00",
	}
	if len(got) != len(want) {
		t.Errorf("event %v, want exactly %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("event[%q] = %v, want %v", k, got[k], v)
		}
	}
}

func TestAWorkerUpdateReachesOnlyTheTransferThatOwnsTheWorkflow(t *testing.T) {
	a := newApp(t)
	alice, bob := a.browser(), a.browser()
	alices, bobs := alice.startTransfer(), bob.startTransfer()
	bobsStream := bob.stream(bobs.TransferID, "")

	a.workerEvent(alices.WorkflowID, "validate", "running")
	a.workerEvent(bobs.WorkflowID, "withdraw", "running")

	if got := step(t, bobsStream.next()); got != "withdraw/running" {
		t.Errorf("bob's stream got %s first, want only his own withdraw/running", got)
	}
}

func TestAMalformedWorkerUpdateIsA422(t *testing.T) {
	a := newApp(t)
	for _, body := range []map[string]any{
		{"step": "validate", "status": "running"},
		{"workflow_id": "w", "step": "validate", "status": "sleeping"},
	} {
		r := do(t, http.DefaultClient, http.MethodPost, a.internal.URL+"/api/internal/events", body, nil)
		if r.status != 422 {
			t.Errorf("POST %v: %d, want 422", body, r.status)
		}
	}
}
