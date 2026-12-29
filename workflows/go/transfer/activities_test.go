package transfer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
)

// activityTimeout is the StartToClose timeout the Workflow gives each Activity.
const activityTimeout = 5 * time.Second

// bankReplying starts a bank that answers every call with status and body, and
// keeps the last request's path and JSON body.
func bankReplying(t *testing.T, status int, body string) (*httptest.Server, *string, map[string]any) {
	t.Helper()
	var path string
	sent := map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/internal/bank/") {
			path = r.URL.Path
			data, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(data, &sent)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(server.Close)
	return server, &path, sent
}

func activityEnvFor(server *httptest.Server) *testsuite.TestActivityEnvironment {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivity(&Activities{Backend: NewBackendClient(server.URL, nil), Bank: NewBankClient(server.URL)})
	return env
}

var deposit = BankRequest{Account: "ACC-002", Amount: 100, IdempotencyKey: "key-1"}

func TestADepositReturnsTheBanksConfirmationID(t *testing.T) {
	server, path, sent := bankReplying(t, http.StatusOK, `{"status":"ok","confirmation_id":"CONF-D"}`)

	result, err := activityEnvFor(server).ExecuteActivity((&Activities{}).Deposit, deposit)
	if err != nil {
		t.Fatal(err)
	}
	var got BankConfirmation
	if err := result.Get(&got); err != nil || got.ConfirmationID != "CONF-D" {
		t.Fatalf("Deposit returned %+v, %v; want CONF-D", got, err)
	}
	if *path != "/api/internal/bank/deposit/default-test-workflow-id" {
		t.Errorf("called %s", *path)
	}
	if sent["idempotency_key"] != "key-1" || sent["account"] != "ACC-002" || sent["attempt"] != float64(1) {
		t.Errorf("sent %v", sent)
	}
}

func TestAnUndoSendsTheWithdrawalsConfirmationID(t *testing.T) {
	server, path, sent := bankReplying(t, http.StatusOK, `{"status":"ok","confirmation_id":"CONF-U"}`)

	if _, err := activityEnvFor(server).ExecuteActivity((&Activities{}).UndoWithdraw, BankConfirmation{ConfirmationID: "CONF-W"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(*path, "/api/internal/bank/undo-withdraw/") {
		t.Errorf("called %s", *path)
	}
	if sent["withdrawal_id"] != "CONF-W" || sent["idempotency_key"] != "CONF-W" {
		t.Errorf("sent %v, want the withdrawal's ID as withdrawal_id and idempotency_key", sent)
	}
}

// bankFailure is the ApplicationError an Activity failed with.
func bankFailure(t *testing.T, err error) *temporal.ApplicationError {
	t.Helper()
	var failure *temporal.ApplicationError
	if !errors.As(err, &failure) {
		t.Fatalf("the Activity returned %v, want an ApplicationError", err)
	}
	return failure
}

func TestABankOutageIsRetried(t *testing.T) {
	server, _, _ := bankReplying(t, http.StatusServiceUnavailable, `{"detail":"Bank API unavailable"}`)

	_, err := activityEnvFor(server).ExecuteActivity((&Activities{}).Deposit, deposit)

	failure := bankFailure(t, err)
	if failure.NonRetryable() || failure.Type() != "BankUnavailable" || failure.Message() != "Bank API unavailable" {
		t.Errorf("failure = %q %q non-retryable=%v, want a retryable BankUnavailable", failure.Type(), failure.Message(), failure.NonRetryable())
	}
}

func TestAnInvalidAccountIsntRetried(t *testing.T) {
	server, _, _ := bankReplying(t, http.StatusUnprocessableEntity, `{"detail":"Account is invalid"}`)

	_, err := activityEnvFor(server).ExecuteActivity((&Activities{}).Deposit, deposit)

	failure := bankFailure(t, err)
	if !failure.NonRetryable() || failure.Type() != "BankRejected" || failure.Message() != "Account is invalid" {
		t.Errorf("failure = %q %q non-retryable=%v, want a non-retryable BankRejected", failure.Type(), failure.Message(), failure.NonRetryable())
	}
}

func TestAReplyThatIsntJSONStillFailsByItsStatus(t *testing.T) {
	server, _, _ := bankReplying(t, http.StatusBadGateway, `<html>Bad Gateway</html>`)

	_, err := activityEnvFor(server).ExecuteActivity((&Activities{}).Withdraw, deposit)

	failure := bankFailure(t, err)
	if failure.NonRetryable() || failure.Message() != "The bank refused the withdraw" {
		t.Errorf("failure = %q non-retryable=%v, want a retryable \"The bank refused the withdraw\"", failure.Message(), failure.NonRetryable())
	}
}

func TestErrorStatusIsLoggedAndTheActivitySucceeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"detail":"Unknown session"}`, http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	var logs bytes.Buffer
	backend := NewBackendClient(server.URL, slog.New(slog.NewTextHandler(&logs, nil)))

	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivity(&Activities{Backend: backend})
	if _, err := env.ExecuteActivity((&Activities{}).RegisterApproval, small); err != nil {
		t.Fatalf("RegisterApproval failed on a 503 from the API: %v", err)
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
	backend.Emit(t.Context(), "transfer-1", Event{Step: "validate", Status: "running"})
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("a callback to a hung API took %v, want well under %v", elapsed, activityTimeout)
	}

	// Validate makes two callbacks around a second of work, and must still
	// finish inside its StartToClose timeout so a retry doesn't replay its
	// UI events.
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivity(&Activities{Backend: backend})
	start = time.Now()
	if _, err := env.ExecuteActivity((&Activities{}).Validate, small); err != nil {
		t.Fatalf("Validate failed against a hung API: %v", err)
	}
	if elapsed := time.Since(start); elapsed >= activityTimeout {
		t.Fatalf("Validate took %v against a hung API, want under %v", elapsed, activityTimeout)
	}
}

func TestAHungBankFailsTheCallInsideTheActivityTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/internal/bank/") {
			<-release // The bank never answers while the test runs.
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	start := time.Now()
	_, err := activityEnvFor(server).ExecuteActivity((&Activities{}).Withdraw, deposit)

	if elapsed := time.Since(start); elapsed >= activityTimeout {
		t.Fatalf("Withdraw took %v against a hung bank, want under %v", elapsed, activityTimeout)
	}
	if failure := bankFailure(t, err); failure.NonRetryable() {
		t.Errorf("a hung bank failed the withdrawal for good: %v", failure)
	}
}

func TestHungAPIAndBankStillFailTheCallInsideTheActivityTimeout(t *testing.T) {
	// The API and the bank are one server in this demo, so they slow down together.
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	start := time.Now()
	_, err := activityEnvFor(server).ExecuteActivity((&Activities{}).Withdraw, deposit)

	if elapsed := time.Since(start); elapsed >= activityTimeout {
		t.Fatalf("Withdraw took %v against a hung server, want under %v", elapsed, activityTimeout)
	}
	if failure := bankFailure(t, err); failure.NonRetryable() {
		t.Errorf("a hung server failed the withdrawal for good: %v", failure)
	}
}

func TestARateLimitIsRetried(t *testing.T) {
	server, _, _ := bankReplying(t, http.StatusTooManyRequests, `{"detail":"Slow down"}`)

	_, err := activityEnvFor(server).ExecuteActivity((&Activities{}).Withdraw, deposit)

	if failure := bankFailure(t, err); failure.NonRetryable() {
		t.Errorf("a 429 failed the withdrawal for good: %v", failure)
	}
}

func TestASuccessWithoutAConfirmationIDIsRetried(t *testing.T) {
	server, _, _ := bankReplying(t, http.StatusOK, `{"status":"ok"}`)

	_, err := activityEnvFor(server).ExecuteActivity((&Activities{}).Withdraw, deposit)

	failure := bankFailure(t, err)
	if failure.NonRetryable() || failure.Message() != "The bank's reply had no confirmation ID" {
		t.Errorf("failure = %q non-retryable=%v, want a retryable missing-ID failure", failure.Message(), failure.NonRetryable())
	}
}
