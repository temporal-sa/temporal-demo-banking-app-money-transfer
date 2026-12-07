package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/eventlog"
)

// workerEventBody is a step update as an Activity reports it, by Workflow ID.
// Every SDK's Worker sends these keys; the Go Worker leaves out a nil error.
type workerEventBody struct {
	WorkflowID  string  `json:"workflow_id"`
	Step        string  `json:"step"`
	Status      string  `json:"status"`
	Attempt     *int    `json:"attempt"`
	MaxAttempts *int    `json:"max_attempts"`
	Error       *string `json:"error"`
	Detail      string  `json:"detail"`
	// Timestamp is passed through as the Worker wrote it: each SDK formats it
	// differently, and the frontend only displays it.
	Timestamp *string `json:"timestamp"`
}

var stepStatuses = map[string]bool{"pending": true, "running": true, "completed": true, "failed": true, "retrying": true}

// workerEvent accepts a step update from an Activity and adds it to the
// transfer's log. Updates for a Workflow no session owns (a forgotten transfer,
// or another deployment's) are ignored. Workers ignore the response.
func (s *Server) workerEvent(w http.ResponseWriter, r *http.Request) {
	var body workerEventBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.WorkflowID == "" || body.Step == "" || !stepStatuses[body.Status] {
		writeDetail(w, http.StatusUnprocessableEntity, "The body must be a JSON object with workflow_id, step and a valid status")
		return
	}
	// An update that ends a transfer frees its place among the open transfers,
	// even when no session still has the transfer.
	if _, done := finalStatus(eventlog.Event{Step: body.Step, Status: body.Status}); done {
		s.open.release(body.WorkflowID)
	}
	t, ok := s.Sessions.TransferForWorkflow(body.WorkflowID)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "unknown transfer"})
		return
	}

	event := eventlog.Event{
		TransferID:  t.ID,
		Step:        body.Step,
		Status:      body.Status,
		Attempt:     1,
		MaxAttempts: 1,
		Error:       body.Error,
		Detail:      body.Detail,
		Timestamp:   time.Now().Format(timestampLayout),
	}
	if body.Attempt != nil {
		event.Attempt = *body.Attempt
	}
	if body.MaxAttempts != nil {
		event.MaxAttempts = *body.MaxAttempts
	}
	if body.Timestamp != nil && *body.Timestamp != "" {
		event.Timestamp = *body.Timestamp
	}
	t.Events.Append(event)
	writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
}
