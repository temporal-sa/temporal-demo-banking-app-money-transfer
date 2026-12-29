package httpapi

import (
	"encoding/json"
	"net/http"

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

// approveSignal and denySignal are the Signals a Workflow waiting for approval
// takes: the bank employee's decision.
const (
	approveSignal = "approveTransfer"
	denySignal    = "denyTransfer"
)

// approvalStep is the step the Workers report the approval wait as; the
// server reports the employee's decision on it too.
const approvalStep = "approval_wait"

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
	t.Events.Append(newEvent(t, approvalStep, "completed", "Transfer approved by bank operations"))
	writeJSON(w, http.StatusOK, map[string]string{"status": "approved", "transfer_id": t.ID})
}

// deny Signals the Workflow to stop: it fails with ApprovalDenied at once. The
// approval comes before the withdrawal, so no money has moved. The denial ends
// the transfer's stream and frees its place among the open transfers. If the
// Signal fails, the approval stays pending so the employee can try again.
func (s *Server) deny(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	t, ok := s.pendingTransfer(w, r, sess)
	if !ok {
		return
	}
	if err := s.Temporal.SignalWorkflow(r.Context(), t.WorkflowID, denySignal); err != nil {
		s.log().Error("signalling a transfer's denial", "workflow_id", t.WorkflowID, "error", err)
		writeDetail(w, http.StatusInternalServerError, "Couldn't signal the transfer's Workflow")
		return
	}
	s.Sessions.ClearApproval(t)
	s.open.release(t.WorkflowID)
	t.Events.Append(newEvent(t, approvalStep, "failed", "Transfer denied by bank operations"))
	writeJSON(w, http.StatusOK, map[string]string{"status": "denied", "transfer_id": t.ID})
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
