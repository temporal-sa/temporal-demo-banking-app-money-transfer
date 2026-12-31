// Package httpapi serves the banking demo over two ports: the public one, with
// the SPA and the browser API, and the internal one, with the callbacks the
// Worker's Activities make. Nothing under /api/internal/ is reachable on the
// public port.
package httpapi

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/config"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
)

// TransferInput is the Workflow's single argument, in the camelCase every
// SDK's Workflow expects.
type TransferInput struct {
	Amount      float64 `json:"amount"`
	FromAccount string  `json:"fromAccount"`
	ToAccount   string  `json:"toAccount"`
}

// StartRequest is everything needed to start one transfer's Workflow.
type StartRequest struct {
	WorkflowID       string
	WorkflowType     string
	TaskQueue        string
	ExecutionTimeout time.Duration
	TaskTimeout      time.Duration
	Input            TransferInput
}

// Temporal is what the server asks of Temporal. The temporal package adapts the
// SDK client to it; tests use a fake.
type Temporal interface {
	// StartWorkflow starts a Workflow and returns its first run's ID.
	StartWorkflow(ctx context.Context, req StartRequest) (runID string, err error)
	// SignalWorkflow sends a Signal with no arguments to a Workflow's current run.
	SignalWorkflow(ctx context.Context, workflowID, signalName string) error
}

// Server holds what the handlers need. Set every field, then serve Public()
// and Internal() on separate listeners.
type Server struct {
	Config   config.Config
	Sessions *session.Store
	Temporal Temporal
	// SPA is the built frontend: index.html and its assets at the root.
	SPA fs.FS
	// Log defaults to slog.Default().
	Log *slog.Logger

	// open counts unfinished Workflows against Config.Limits' caps.
	open openTransfers

	// bugs holds each browser's Bug in Workflow queue; see bugWorkers.
	bugsOnce sync.Once
	bugsSet  *bugWorkers
}

// bugs is made on first use, from Config.
func (s *Server) bugs() *bugWorkers {
	s.bugsOnce.Do(func() {
		// A queue stays active while its latest transfer can still be
		// running, and a little longer for the deploy that finishes it.
		s.bugsSet = newBugWorkers(s.Config.Limits.MaxBugWorkers, s.Config.WorkflowExecutionTimeout+time.Minute)
	})
	return s.bugsSet
}

func (s *Server) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Public is the handler for the public port: the SPA and the browser API.
func (s *Server) Public() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/temporal-ui", s.temporalUI)
	mux.HandleFunc("GET /api/temporal-ui/mine", s.withSession(s.myWorkflows))
	mux.HandleFunc("GET /api/accounts", s.accounts)

	mux.HandleFunc("GET /api/settings", s.withSession(s.getSettings))
	mux.HandleFunc("POST /api/settings", s.withSession(s.postSettings))
	mux.HandleFunc("POST /api/reset", s.withSession(s.reset))

	l := s.Config.Limits
	transferRate := newIPLimiter(l.TransfersPerSecond, l.TransferBurst)
	mux.Handle("POST /api/transfers", s.rateLimit(transferRate, "Too many transfers at once",
		s.withSession(s.createTransfer)))
	mux.HandleFunc("GET /api/transfers/{transfer_id}", s.withSession(s.getTransfer))
	mux.HandleFunc("GET /api/transfers/{transfer_id}/events", s.withSession(s.transferEvents))

	s.registerApprovals(mux)

	mux.HandleFunc("POST /api/bug/deploy-fix", s.withSession(s.deployFix))
	mux.HandleFunc("GET /api/bug/workers", s.withSession(s.bugStatus))

	// Anything else under /api/, /api/internal/ included, is a JSON 404 here.
	mux.HandleFunc("/api/", notFound)
	mux.Handle("/", spaHandler(s.SPA))

	// No CORS headers anywhere: the SPA and the API share an origin. A POST
	// another site makes through a visitor's browser without a preflight (a
	// form, a no-cors fetch) is refused by what the browser says of its origin.
	sameOrigin := http.NewCrossOriginProtection()
	sameOrigin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeDetail(w, http.StatusForbidden, "Cross-origin requests aren't allowed")
	}))
	requestRate := newIPLimiter(l.RequestsPerSecond, l.RequestBurst)
	return s.rateLimit(requestRate, "Too many requests",
		sameOrigin.Handler(s.limitBody(mux)))
}

// Internal is the handler for the internal port: the Worker's callbacks, and
// nothing else.
func (s *Server) Internal() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/internal/events", s.workerEvent)
	s.registerInternalApprovals(mux)
	s.registerInternalBank(mux)
	mux.HandleFunc("GET /api/internal/bug-queues", s.bugQueues)
	mux.HandleFunc("POST /api/internal/bug-workers", s.bugWorkerReport)
	mux.HandleFunc("/", notFound)
	return mux
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) temporalUI(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"base_url":      s.Config.TemporalUIURL,
		"namespace":     s.Config.TemporalUINamespace,
		"namespace_url": s.Config.NamespaceURL(),
	})
}

// myWorkflows links to the Temporal UI's Workflow list filtered to this
// browser's transfers, so presenters sharing a Namespace see only their own.
// It's a filter, not access control: anyone can clear it in the Temporal UI.
func (s *Server) myWorkflows(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	query := `WorkflowId STARTS_WITH "` + workflowIDPrefix(s.Config.TaskQueue, sess.Tag) + `"`
	writeJSON(w, http.StatusOK, map[string]string{"workflows_url": s.Config.WorkflowListURL(query)})
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	writeDetail(w, http.StatusNotFound, "Not Found")
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeDetail writes an error in the {"detail": "..."} shape the API has
// always used.
func writeDetail(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}
