package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// BackendClient pushes step updates, approvals and Bug in Workflow Worker
// reports to the API, and asks it which Bug in Workflow queues to run. Every
// push is best effort: a missed UI update shouldn't fail the Activity.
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
func (b *BackendClient) Emit(ctx context.Context, workflowID string, event Event) {
	event.WorkflowID = workflowID
	event.Timestamp = time.Now().Format(time.RFC3339)
	if event.Attempt == 0 {
		event.Attempt = 1
	}
	if event.MaxAttempts == 0 {
		event.MaxAttempts = 1
	}
	b.send(ctx, http.MethodPost, "/api/internal/events", event)
}

// RegisterApproval adds a pending approval.
func (b *BackendClient) RegisterApproval(ctx context.Context, workflowID string, input TransferInput) {
	b.send(ctx, http.MethodPost, "/api/internal/pending-approvals/"+workflowID, map[string]any{
		"from_account": input.FromAccount,
		"to_account":   input.ToAccount,
		"amount":       input.Amount,
		"created_at":   time.Now().Format(time.RFC3339),
	})
}

// RemoveApproval drops a pending approval.
func (b *BackendClient) RemoveApproval(ctx context.Context, workflowID string) {
	b.send(ctx, http.MethodDelete, "/api/internal/pending-approvals/"+workflowID, nil)
}

// BugQueues lists the Bug in Workflow queues to run, and with which version
// of the code.
func (b *BackendClient) BugQueues(ctx context.Context) ([]BugQueue, error) {
	if b.baseURL == "" {
		return nil, nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, b.baseURL+"/api/internal/bug-queues", nil)
	if err != nil {
		return nil, err
	}
	response, err := b.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, response.Body)
		return nil, fmt.Errorf("GET /api/internal/bug-queues: %d", response.StatusCode)
	}
	var queues []BugQueue
	if err := json.NewDecoder(response.Body).Decode(&queues); err != nil {
		return nil, fmt.Errorf("GET /api/internal/bug-queues: %w", err)
	}
	return queues, nil
}

// ReportWorker tells the API a Bug in Workflow Worker started or stopped, so
// the browser can show it.
func (b *BackendClient) ReportWorker(taskQueue, identity, version, state string) {
	b.send(context.Background(), http.MethodPost, "/api/internal/bug-workers", map[string]string{
		"task_queue": taskQueue, "identity": identity, "version": version, "state": state,
	})
}

func (b *BackendClient) send(ctx context.Context, method, path string, body any) {
	if b.baseURL == "" {
		return
	}
	logger := b.logger.With("method", method, "path", path)
	payload, err := json.Marshal(body)
	if err != nil {
		logger.Error("Unable to encode an API callback", "error", err)
		return
	}
	request, err := http.NewRequestWithContext(ctx, method, b.baseURL+path, bytes.NewReader(payload))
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
