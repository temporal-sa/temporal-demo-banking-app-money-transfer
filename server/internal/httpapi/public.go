package httpapi

import (
	"fmt"
	"net/http"
	"strconv"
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
// Invalid Account scenario; the failure itself comes from the fake bank (bank.go).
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
// scenario but Bug in Workflow runs the same AccountTransferWorkflow: the fake
// bank (bank.go) makes API Downtime and Invalid Account fail, and the
// Workflow waits for approval when the amount is over the approval limit.
// Every SDK's Worker registers these names. Bug in Workflow also runs on its
// own Task Queue per browser (bugQueue).
var WorkflowTypes = map[string]string{
	"happy_path":          "AccountTransferWorkflow",
	"advanced_visibility": "AccountTransferWorkflow",
	"human_in_the_loop":   "AccountTransferWorkflow",
	"api_downtime":        "AccountTransferWorkflow",
	"bug_in_workflow":     "AccountTransferWorkflowRecoverableFailure",
	"invalid_account":     "AccountTransferWorkflow",
}

// bugScenario is the scenario whose transfers run on a browser's own queue.
const bugScenario = "bug_in_workflow"

var presentationModes = map[string]bool{"simple": true, "detailed": true}

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	writeJSON(w, http.StatusOK, s.Sessions.Settings(sess))
}

// postSettings changes the browser's settings. A missing field takes its
// default, as before; changing settings forgets the browser's transfers.
func (s *Server) postSettings(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	settings := session.DefaultSettings
	if !decodeBody(w, r, &settings, "The body must be a JSON object with scenario and presentation_mode") {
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

// transferBodyDetail refuses a transfer body that isn't the expected object.
const transferBodyDetail = "The body must be a JSON object with from_account, to_account and amount"

type transferRequest struct {
	FromAccount *string  `json:"from_account"`
	ToAccount   *string  `json:"to_account"`
	Amount      *float64 `json:"amount"`
}

// knownAccount reports whether id is one of the accounts /api/accounts lists.
func knownAccount(id string) bool {
	for _, a := range Accounts {
		if a.ID == id {
			return true
		}
	}
	return false
}

// validate checks a transfer before anything reaches Temporal: its input is
// published in the Temporal UI, so only the demo's own accounts and sensible
// amounts get there. It returns the reason the transfer is refused, or "".
func (s *Server) validate(req transferRequest) string {
	l := s.Config.Limits
	switch {
	case req.FromAccount == nil || req.ToAccount == nil || req.Amount == nil:
		return transferBodyDetail
	case !knownAccount(*req.FromAccount) || !knownAccount(*req.ToAccount):
		return "Both accounts must be demo accounts from /api/accounts"
	case *req.FromAccount == *req.ToAccount:
		return "The from and to accounts must differ"
	case !(*req.Amount >= l.MinAmount && *req.Amount <= l.MaxAmount):
		// The negated form also refuses NaN, should one ever get through.
		return fmt.Sprintf("The amount must be between %s and %s", formatAmount(l.MinAmount), formatAmount(l.MaxAmount))
	}
	return ""
}

func formatAmount(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func (s *Server) createTransfer(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var req transferRequest
	if !decodeBody(w, r, &req, transferBodyDetail) {
		return
	}
	if reason := s.validate(req); reason != "" {
		writeDetail(w, http.StatusUnprocessableEntity, reason)
		return
	}

	settings := s.Sessions.Settings(sess)
	transferID := uuid.NewString()
	// The Task Queue is in the ID so Workflows from different deployments
	// sharing a Namespace don't collide; the session tag keeps browsers apart.
	workflowID := workflowIDPrefix(s.Config.TaskQueue, sess.Tag) + transferID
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

	// Take a place among the open transfers before starting, so concurrent
	// starts can't overshoot the caps. The execution timeout closes the
	// Workflow by its deadline even if no update ever says it finished.
	l := s.Config.Limits
	deadline := t.CreatedAt.Add(s.Config.WorkflowExecutionTimeout)
	if refused := s.open.reserve(l.MaxOpenTransfersPerSession, l.MaxOpenTransfers, sess.ID, workflowID,
		t.CreatedAt, deadline); refused != nil {
		tooMany(w, refused.status, refused.wait, refused.detail)
		return
	}

	// Bug in Workflow runs on this browser's own Task Queue, so a deployed fix
	// reaches only this browser's transfers; see bugWorkers.
	taskQueue := s.Config.TaskQueue
	if settings.Scenario == bugScenario {
		taskQueue = bugQueue(s.Config.TaskQueue, sess.Tag)
		if !s.bugs().use(taskQueue, workflowID, t.CreatedAt) {
			s.open.release(workflowID)
			tooMany(w, http.StatusTooManyRequests, 5*time.Second,
				"Bug in Workflow is busy with other presenters' demos; try again shortly")
			return
		}
	}

	// Record the transfer before starting its Workflow, so the first Activity's
	// update can't arrive before the transfer exists, and take the record back
	// out if the start fails.
	s.Sessions.AddTransfer(sess, t)
	runID, err := s.Temporal.StartWorkflow(r.Context(), StartRequest{
		WorkflowID:       workflowID,
		WorkflowType:     t.WorkflowType,
		TaskQueue:        taskQueue,
		ExecutionTimeout: s.Config.WorkflowExecutionTimeout,
		TaskTimeout:      s.Config.WorkflowTaskTimeout,
		Input:            TransferInput{Amount: t.Amount, FromAccount: t.FromAccount, ToAccount: t.ToAccount},
	})
	if err != nil {
		s.Sessions.RemoveTransfer(sess, transferID)
		s.open.release(workflowID)
		s.log().Error("starting a transfer Workflow", "workflow_id", workflowID, "error", err)
		writeDetail(w, http.StatusInternalServerError, "Couldn't start the transfer's Workflow")
		return
	}
	time.AfterFunc(time.Until(deadline), func() { s.expire(t) })

	writeJSON(w, http.StatusOK, map[string]string{
		"transfer_id":     transferID,
		"status":          "accepted",
		"workflow_id":     workflowID,
		"run_id":          runID,
		"temporal_ui_url": s.Config.WorkflowURL(workflowID, runID),
	})
}

// expire runs at a transfer's deadline, when its Workflow execution timeout
// has closed the Workflow if nothing else had. It frees the transfer's place
// among the open transfers and, unless an update already ended the transfer,
// ends it as timed_out, so its streams close with a final status: no Worker
// reports a Workflow the timeout closed, such as a Bug in Workflow transfer
// stuck on its failing Workflow Task.
func (s *Server) expire(t *session.Transfer) {
	s.open.release(t.WorkflowID)
	e := newEvent(t, eventlog.WorkflowStep, eventlog.TimedOut,
		"Closed by the Workflow execution timeout")
	reason := fmt.Sprintf("The Workflow didn't finish within its %s execution timeout", s.Config.WorkflowExecutionTimeout)
	e.Error = &reason
	t.Events.AppendUnlessEnded(e)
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

// workflowIDPrefix starts the Workflow ID of every transfer a session starts:
// transfer-<task queue>-<session tag>-.
func workflowIDPrefix(taskQueue, sessionTag string) string {
	return "transfer-" + taskQueue + "-" + sessionTag + "-"
}
