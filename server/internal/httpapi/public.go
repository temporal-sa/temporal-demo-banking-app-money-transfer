package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/eventlog"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
)

// SessionCookie names the cookie that carries a browser's session ID.
const SessionCookie = "banking_session"

// withSession resumes the caller's session, or starts one and sets its cookie.
// The cookie has no expiry, so it ends with the browser session; it is Secure
// when the HTTPS ingress in front says the request came over HTTPS.
func (s *Server) withSession(h func(http.ResponseWriter, *http.Request, *session.Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var sent string
		if c, err := r.Cookie(SessionCookie); err == nil {
			sent = c.Value
		}
		sess, started := s.Sessions.Resume(sent)
		if started {
			http.SetCookie(w, &http.Cookie{
				Name:     SessionCookie,
				Value:    sess.ID,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				Secure:   r.Header.Get("X-Forwarded-Proto") == "https",
			})
		}
		h(w, r, sess)
	}
}

// Account is one of the demo's fixed accounts.
type Account struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Owner       string  `json:"owner"`
	Balance     float64 `json:"balance"`
	AccountType string  `json:"account_type"`
}

// Accounts are the demo's accounts. ACC-999 is offered as a destination for the
// Invalid Account scenario; the failure itself comes from the Workflow Type.
var Accounts = []Account{
	{"ACC-001", "Primary Checking", "Alex Johnson", 5000, "checking"},
	{"ACC-002", "Savings", "Alex Johnson", 25000, "savings"},
	{"ACC-003", "Business Checking", "Taylor Corp", 50000, "checking"},
	{"ACC-004", "Investment Account", "Sam Lee", 100000, "savings"},
	{"ACC-999", "Invalid Test Account", "N/A", 0, "checking"},
}

func (s *Server) accounts(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, Accounts)
}

// WorkflowTypes maps each scenario to the Workflow Type that plays it. Every
// SDK's Worker registers these names.
var WorkflowTypes = map[string]string{
	"happy_path":          "AccountTransferWorkflow",
	"advanced_visibility": "AccountTransferWorkflowAdvancedVisibility",
	"human_in_the_loop":   "AccountTransferWorkflowHumanInLoop",
	"api_downtime":        "AccountTransferWorkflowAPIDowntime",
	"bug_in_workflow":     "AccountTransferWorkflowRecoverableFailure",
	"invalid_account":     "AccountTransferWorkflowInvalidAccount",
}

var presentationModes = map[string]bool{"simple": true, "detailed": true}

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	writeJSON(w, http.StatusOK, s.Sessions.Settings(sess))
}

// postSettings changes the browser's settings. A missing field takes its
// default, as before; changing settings forgets the browser's transfers.
func (s *Server) postSettings(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	settings := session.DefaultSettings
	if err := json.NewDecoder(r.Body).Decode(&settings); err != nil {
		writeDetail(w, http.StatusUnprocessableEntity, "The body must be a JSON object with scenario and presentation_mode")
		return
	}
	if _, ok := WorkflowTypes[settings.Scenario]; !ok {
		writeDetail(w, http.StatusUnprocessableEntity, "Unknown scenario")
		return
	}
	if !presentationModes[settings.PresentationMode] {
		writeDetail(w, http.StatusUnprocessableEntity, "Unknown presentation_mode")
		return
	}
	s.Sessions.SetSettings(sess, settings)
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) reset(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	s.Sessions.Clear(sess)
	writeJSON(w, http.StatusOK, map[string]string{"status": "reset"})
}

type transferRequest struct {
	FromAccount *string  `json:"from_account"`
	ToAccount   *string  `json:"to_account"`
	Amount      *float64 `json:"amount"`
}

func (s *Server) createTransfer(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var req transferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.FromAccount == nil || req.ToAccount == nil || req.Amount == nil {
		writeDetail(w, http.StatusUnprocessableEntity, "The body must be a JSON object with from_account, to_account and amount")
		return
	}

	settings := s.Sessions.Settings(sess)
	transferID := uuid.NewString()
	// The Task Queue is in the ID so Workflows from different deployments
	// sharing a Namespace don't collide; the session tag keeps browsers apart.
	workflowID := "transfer-" + s.Config.TaskQueue + "-" + sess.Tag + "-" + transferID
	t := &session.Transfer{
		ID:           transferID,
		WorkflowID:   workflowID,
		FromAccount:  *req.FromAccount,
		ToAccount:    *req.ToAccount,
		Amount:       *req.Amount,
		Scenario:     settings.Scenario,
		WorkflowType: WorkflowTypes[settings.Scenario],
		CreatedAt:    time.Now(),
		Events:       eventlog.New(),
	}

	// Record the transfer before starting its Workflow, so the first Activity's
	// update can't arrive before the transfer exists, and take the record back
	// out if the start fails.
	s.Sessions.AddTransfer(sess, t)
	runID, err := s.Temporal.StartWorkflow(r.Context(), StartRequest{
		WorkflowID:       workflowID,
		WorkflowType:     t.WorkflowType,
		TaskQueue:        s.Config.TaskQueue,
		ExecutionTimeout: s.Config.WorkflowExecutionTimeout,
		Input:            TransferInput{Amount: t.Amount, FromAccount: t.FromAccount, ToAccount: t.ToAccount},
	})
	if err != nil {
		s.Sessions.RemoveTransfer(sess, transferID)
		s.log().Error("starting a transfer Workflow", "workflow_id", workflowID, "error", err)
		writeDetail(w, http.StatusInternalServerError, "Couldn't start the transfer's Workflow")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"transfer_id":     transferID,
		"status":          "accepted",
		"workflow_id":     workflowID,
		"run_id":          runID,
		"temporal_ui_url": s.Config.WorkflowURL(workflowID, runID),
	})
}

func (s *Server) getTransfer(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	t, ok := s.Sessions.Transfer(sess, r.PathValue("transfer_id"))
	if !ok {
		writeDetail(w, http.StatusNotFound, "Transfer not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"transfer_id":   t.ID,
		"from_account":  t.FromAccount,
		"to_account":    t.ToAccount,
		"amount":        t.Amount,
		"status":        "pending",
		"scenario":      t.Scenario,
		"workflow_type": t.WorkflowType,
		"created_at":    t.CreatedAt.Format(timestampLayout),
	})
}

// timestampLayout is how the server writes times it makes itself: ISO 8601
// local time, microseconds, no offset, as the Python API wrote them.
const timestampLayout = "2006-01-02T15:04:05.000000"
