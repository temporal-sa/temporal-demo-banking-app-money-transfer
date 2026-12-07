package transfer

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// BackendClient pushes step updates and approvals to the API. Every call is
// best effort: a missed UI update shouldn't fail the Activity.
type BackendClient struct {
	baseURL string
	http    *http.Client
	logger  *slog.Logger
}

// maxConnectionsPerHost is how many keep-alive connections the Worker holds
// open to the API. Go's default of two would make most concurrent Activities
// open a fresh connection under load.
const maxConnectionsPerHost = 64

// callbackTimeout bounds one call to the API, connection and body included.
// An Activity makes up to two callbacks around about a second of work, so
// this keeps a slow API well inside the Activities' 5 s StartToClose timeout.
// Timing out there would retry the Activity and replay its UI events.
const callbackTimeout = time.Second

// NewBackendClient returns a client for the API. With no URL, calls do nothing.
// A nil logger logs to slog.Default.
func NewBackendClient(baseURL string, logger *slog.Logger) *BackendClient {
	if logger == nil {
		logger = slog.Default()
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = maxConnectionsPerHost
	transport.MaxIdleConnsPerHost = maxConnectionsPerHost
	return &BackendClient{
		logger:  logger,
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: callbackTimeout, Transport: transport},
	}
}

// Event is a step update for the browser.
type Event struct {
	WorkflowID  string `json:"workflow_id"`
	Step        string `json:"step"`
	Status      string `json:"status"`
	Attempt     int    `json:"attempt"`
	MaxAttempts int    `json:"max_attempts"`
	Error       string `json:"error,omitempty"`
	Detail      string `json:"detail"`
	Timestamp   string `json:"timestamp"`
}

// Emit sends a step update.
func (b *BackendClient) Emit(workflowID string, event Event) {
	event.WorkflowID = workflowID
	event.Timestamp = time.Now().Format(time.RFC3339)
	if event.Attempt == 0 {
		event.Attempt = 1
	}
	if event.MaxAttempts == 0 {
		event.MaxAttempts = 1
	}
	b.send(http.MethodPost, "/api/internal/events", event)
}

// RegisterApproval adds a pending approval.
func (b *BackendClient) RegisterApproval(workflowID string, input Input) {
	b.send(http.MethodPost, "/api/internal/pending-approvals/"+workflowID, map[string]any{
		"from_account": input.FromAccount,
		"to_account":   input.ToAccount,
		"amount":       input.Amount,
		"created_at":   time.Now().Format(time.RFC3339),
	})
}

// RemoveApproval drops a pending approval.
func (b *BackendClient) RemoveApproval(workflowID string) {
	b.send(http.MethodDelete, "/api/internal/pending-approvals/"+workflowID, nil)
}

func (b *BackendClient) send(method, path string, body any) {
	if b.baseURL == "" {
		return
	}
	logger := b.logger.With("method", method, "path", path)
	payload, err := json.Marshal(body)
	if err != nil {
		logger.Error("Unable to encode an API callback", "error", err)
		return
	}
	request, err := http.NewRequest(method, b.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		logger.Error("Unable to build an API callback", "error", err)
		return
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := b.http.Do(request)
	if err != nil {
		logger.Warn("API callback failed", "error", err)
		return
	}
	// Read to the end so the connection goes back to the pool.
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode < 200 || response.StatusCode > 299 {
		logger.Warn("API callback was rejected", "status", response.StatusCode)
	}
}
