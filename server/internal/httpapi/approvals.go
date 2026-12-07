package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/eventlog"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
)

// The Human in the Loop scenario's routes. The Worker registers and removes a
// transfer's pending approval on the internal port; on the public port a
// browser sees, approves and denies the approvals of its own transfers only.

func (s *Server) registerApprovals(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bank/pending-approvals", s.withSession(s.pendingApprovals))
	mux.HandleFunc("POST /api/bank/approve/{transfer_id}", s.withSession(s.approve))
	mux.HandleFunc("POST /api/bank/deny/{transfer_id}", s.withSession(s.deny))
}

func (s *Server) registerInternalApprovals(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/internal/pending-approvals/{workflow_id}", s.registerApproval)
	mux.HandleFunc("DELETE /api/internal/pending-approvals/{workflow_id}", s.removeApproval)
}

// pendingApprovals lists the browser's transfers that wait for approval: each
// is the Worker's payload with the transfer's ID.
func (s *Server) pendingApprovals(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	list := []map[string]any{}
	for _, a := range s.Sessions.PendingApprovals(sess) {
		item := make(map[string]any, len(a.Payload)+1)
		for k, v := range a.Payload {
			item[k] = v
		}
		item["transfer_id"] = a.Transfer.ID
		list = append(list, item)
	}
	writeJSON(w, http.StatusOK, list)
}

// approveSignal is the Signal every SDK's Human in the Loop Workflow waits on.
const approveSignal = "approveTransfer"

// pendingTransfer returns the browser's own transfer if it waits for approval,
// or writes the 404 the browser gets for anything else, another browser's
// transfer included.
func (s *Server) pendingTransfer(w http.ResponseWriter, r *http.Request, sess *session.Session) (*session.Transfer, bool) {
	t, ok := s.Sessions.PendingTransfer(sess, r.PathValue("transfer_id"))
	if !ok {
		writeDetail(w, http.StatusNotFound, "No pending approval for this transfer")
	}
	return t, ok
}

// approve Signals the Workflow to go on with the transfer. If the Signal
// fails, the approval stays pending so the employee can try again.
func (s *Server) approve(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	t, ok := s.pendingTransfer(w, r, sess)
	if !ok {
		return
	}
	if err := s.Temporal.SignalWorkflow(r.Context(), t.WorkflowID, approveSignal); err != nil {
		s.log().Error("signalling a transfer's approval", "workflow_id", t.WorkflowID, "error", err)
		writeDetail(w, http.StatusInternalServerError, "Couldn't signal the transfer's Workflow")
		return
	}
	s.Sessions.ClearApproval(t)
	t.Events.Append(approvalEvent(t, "completed", "Transfer approved by bank operations"))
	writeJSON(w, http.StatusOK, map[string]string{"status": "approved", "transfer_id": t.ID})
}

// deny takes the transfer off the pending approvals and sends nothing: the
// Workflow waits out its approval time and fails with ApprovalTimeout, and the
// withdrawal isn't reversed. The denial ends the transfer's stream at once; its
// place among the open transfers is freed when the Worker reports the timeout.
func (s *Server) deny(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	t, ok := s.pendingTransfer(w, r, sess)
	if !ok {
		return
	}
	s.Sessions.ClearApproval(t)
	t.Events.Append(approvalEvent(t, "failed", "Transfer denied — the Workflow fails with ApprovalTimeout when the approval window closes"))
	writeJSON(w, http.StatusOK, map[string]string{"status": "denied", "transfer_id": t.ID})
}

// approvalEvent is the approval step's update when the server, not the Worker,
// knows the outcome first.
func approvalEvent(t *session.Transfer, status, detail string) eventlog.Event {
	return newEvent(t, "approval_wait", status, detail)
}

// newEvent is a transfer's update, stamped now, as a single attempt.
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

// removeApproval takes a transfer off its browser's pending approvals when the
// Workflow stops waiting. The body, if any, is ignored: the Go Worker sends a
// JSON null.
func (s *Server) removeApproval(w http.ResponseWriter, r *http.Request) {
	s.Sessions.RemoveApproval(r.PathValue("workflow_id"))
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

// registerApproval puts a transfer on its browser's pending approvals. The body
// is the Worker's JSON object (from_account, to_account, amount, created_at),
// kept as sent. A Workflow no session owns is ignored.
func (s *Server) registerApproval(w http.ResponseWriter, r *http.Request) {
	var payload map[string]any
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload == nil {
		writeDetail(w, http.StatusUnprocessableEntity, "The body must be a JSON object")
		return
	}
	if !s.Sessions.RegisterApproval(r.PathValue("workflow_id"), payload) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "unknown transfer"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
}
