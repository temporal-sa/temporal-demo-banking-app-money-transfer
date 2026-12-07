package httpapi

import (
	"net/http"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
)

// The Human in the Loop scenario's approval routes, stubbed: no approval is
// ever pending yet, so the Bank Operations page shows none and every decision
// is a 404. The Worker's register and remove callbacks are accepted and
// dropped. Issue #7 replaces these with the real flow.

func (s *Server) registerApprovals(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bank/pending-approvals", s.withSessionStub(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	}))
	noPending := s.withSessionStub(func(w http.ResponseWriter, _ *http.Request) {
		writeDetail(w, http.StatusNotFound, "No pending approval for this transfer")
	})
	mux.HandleFunc("POST /api/bank/approve/{transfer_id}", noPending)
	mux.HandleFunc("POST /api/bank/deny/{transfer_id}", noPending)
}

func (s *Server) registerInternalApprovals(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/internal/pending-approvals/{workflow_id}", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "approvals aren't implemented yet"})
	})
	mux.HandleFunc("DELETE /api/internal/pending-approvals/{workflow_id}", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
	})
}

// withSessionStub binds a stub to the caller's session, as the real routes are.
func (s *Server) withSessionStub(h http.HandlerFunc) http.HandlerFunc {
	return s.withSession(func(w http.ResponseWriter, r *http.Request, _ *session.Session) { h(w, r) })
}
