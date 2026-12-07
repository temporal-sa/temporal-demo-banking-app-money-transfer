package transfer

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.temporal.io/sdk/testsuite"
)

// activityTimeout is the StartToClose timeout the Workflow gives each Activity.
const activityTimeout = 5 * time.Second

func TestErrorStatusIsLoggedAndTheActivitySucceeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"Unknown session"}`, http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	var logs bytes.Buffer
	backend := NewBackendClient(server.URL, slog.New(slog.NewTextHandler(&logs, nil)))

	var env testsuite.WorkflowTestSuite
	activityEnv := env.NewTestActivityEnvironment()
	activityEnv.RegisterActivity(&Activities{Backend: backend})
	result, err := activityEnv.ExecuteActivity((&Activities{}).RegisterApproval, Input{Amount: 10, FromAccount: "a", ToAccount: "b"})
	if err != nil {
		t.Fatalf("RegisterApproval failed on a 503 from the API: %v", err)
	}
	var got string
	if err := result.Get(&got); err != nil || got != "SUCCESS" {
		t.Fatalf("RegisterApproval returned %q, %v; want SUCCESS", got, err)
	}

	for _, want := range []string{
		"status=503",
		"path=/api/internal/events",
		"path=/api/internal/pending-approvals/default-test-workflow-id",
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs don't mention %q:\n%s", want, logs.String())
		}
	}
}

func TestHungAPIDoesNotTimeOutTheActivity(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release // The API never answers while the test runs.
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	backend := NewBackendClient(server.URL, nil)

	start := time.Now()
	backend.Emit("transfer-1", Event{Step: "validate", Status: "running"})
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("a callback to a hung API took %v, want well under %v", elapsed, activityTimeout)
	}

	// Validate makes two callbacks around a second of work, and must still
	// finish inside its StartToClose timeout so a retry doesn't replay its
	// UI events.
	var env testsuite.WorkflowTestSuite
	activityEnv := env.NewTestActivityEnvironment()
	activityEnv.RegisterActivity(&Activities{Backend: backend})
	start = time.Now()
	result, err := activityEnv.ExecuteActivity((&Activities{}).Validate, Input{Amount: 10, FromAccount: "a", ToAccount: "b"})
	if err != nil {
		t.Fatalf("Validate failed against a hung API: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= activityTimeout {
		t.Fatalf("Validate took %v against a hung API, want under %v", elapsed, activityTimeout)
	}
	var got string
	if err := result.Get(&got); err != nil || got != "SUCCESS" {
		t.Fatalf("Validate returned %q, %v; want SUCCESS", got, err)
	}
}
