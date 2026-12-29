package transfer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

var (
	small = TransferInput{Amount: 100, FromAccount: "ACC-001", ToAccount: "ACC-002"}
	large = TransferInput{Amount: 1_500, FromAccount: "ACC-001", ToAccount: "ACC-002"}
)

// fakeActivities stands in for the Activities: it records which ran, in
// order, and what the undo was given.
type fakeActivities struct {
	mu           sync.Mutex
	calls        []string
	depositFails bool
	depositHangs bool // the deposit cancels the Workflow, then waits to be cancelled itself
	undone       string
	keys         []string // the idempotency keys the withdrawal and deposit were given
}

func (f *fakeActivities) record(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
}

func (f *fakeActivities) ran() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// mock replaces each Activity in env with the fake.
func (f *fakeActivities) mock(env *testsuite.TestWorkflowEnvironment) {
	var a *Activities
	env.RegisterActivity(&Activities{})
	env.OnActivity(a.Validate, mock.Anything, mock.Anything).Return(func(context.Context, TransferInput) error {
		f.record("validate")
		return nil
	})
	env.OnActivity(a.Withdraw, mock.Anything, mock.Anything).Return(func(_ context.Context, r BankRequest) (BankConfirmation, error) {
		f.record("withdraw")
		f.keys = append(f.keys, r.IdempotencyKey)
		return BankConfirmation{ConfirmationID: "CONF-W"}, nil
	})
	env.OnActivity(a.Deposit, mock.Anything, mock.Anything).Return(func(ctx context.Context, r BankRequest) (BankConfirmation, error) {
		f.record("deposit")
		f.keys = append(f.keys, r.IdempotencyKey)
		if f.depositHangs {
			// Cancel the transfer while this Activity is running.
			env.CancelWorkflow()
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
			return BankConfirmation{}, ctx.Err()
		}
		if f.depositFails {
			return BankConfirmation{}, temporal.NewNonRetryableApplicationError("Account is invalid", "BankRejected", nil)
		}
		return BankConfirmation{ConfirmationID: "CONF-D"}, nil
	})
	env.OnActivity(a.UndoWithdraw, mock.Anything, mock.Anything).Return(func(_ context.Context, w BankConfirmation) (BankConfirmation, error) {
		f.record("undoWithdraw")
		f.undone = w.ConfirmationID
		return BankConfirmation{ConfirmationID: "CONF-U"}, nil
	})
	env.OnActivity(a.SendNotification, mock.Anything, mock.Anything).Return(func(context.Context, TransferResult) error {
		f.record("sendNotification")
		return nil
	})
	env.OnActivity(a.RegisterApproval, mock.Anything, mock.Anything).Return(func(context.Context, TransferInput) error {
		f.record("registerApproval")
		return nil
	})
	env.OnActivity(a.RemoveApproval, mock.Anything).Return(func(context.Context) error {
		f.record("removeApproval")
		return nil
	})
}

func newTransferEnv(t *testing.T) (*testsuite.TestWorkflowEnvironment, *fakeActivities) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterWorkflow(AccountTransferWorkflow)
	fake := &fakeActivities{}
	fake.mock(env)
	return env, fake
}

// failureType is the type of the ApplicationError the Workflow failed with.
func failureType(t *testing.T, err error) *temporal.ApplicationError {
	t.Helper()
	var failure *temporal.ApplicationError
	if !errors.As(err, &failure) {
		t.Fatalf("the Workflow failed with %v, want an ApplicationError", err)
	}
	return failure
}

func TestATransferRunsEachStepInOrder(t *testing.T) {
	env, fake := newTransferEnv(t)

	env.ExecuteWorkflow(AccountTransferWorkflow, small)

	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("the transfer failed: %v", err)
	}
	var result TransferResult
	if err := env.GetWorkflowResult(&result); err != nil {
		t.Fatal(err)
	}
	if want := (TransferResult{WithdrawalID: "CONF-W", DepositID: "CONF-D"}); result != want {
		t.Errorf("result = %+v, want %+v", result, want)
	}
	if want := []string{"validate", "withdraw", "deposit", "sendNotification"}; !slices.Equal(fake.ran(), want) {
		t.Errorf("Activities ran %v, want %v", fake.ran(), want)
	}
}

func TestALargeTransferWaitsForApprovalBeforeItWithdraws(t *testing.T) {
	env, fake := newTransferEnv(t)
	env.RegisterDelayedCallback(func() {
		if want := []string{"validate", "registerApproval"}; !slices.Equal(fake.ran(), want) {
			t.Errorf("while waiting, Activities ran %v, want %v", fake.ran(), want)
		}
		env.SignalWorkflow("approveTransfer", nil)
	}, 5*time.Second)

	env.ExecuteWorkflow(AccountTransferWorkflow, large)

	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("the approved transfer failed: %v", err)
	}
	if want := []string{"validate", "registerApproval", "withdraw", "deposit", "sendNotification"}; !slices.Equal(fake.ran(), want) {
		t.Errorf("Activities ran %v, want %v", fake.ran(), want)
	}
}

func TestAnApprovalTimeoutFailsTheTransferBeforeAnyMoneyMoves(t *testing.T) {
	env, fake := newTransferEnv(t)

	env.ExecuteWorkflow(AccountTransferWorkflow, large)

	if got := failureType(t, env.GetWorkflowError()).Type(); got != "ApprovalTimeout" {
		t.Errorf("failure type = %q, want ApprovalTimeout", got)
	}
	if want := []string{"validate", "registerApproval", "removeApproval"}; !slices.Equal(fake.ran(), want) {
		t.Errorf("Activities ran %v, want %v", fake.ran(), want)
	}
}

func TestADeniedTransferFailsAtOnceBeforeAnyMoneyMoves(t *testing.T) {
	env, fake := newTransferEnv(t)
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("denyTransfer", nil) }, 5*time.Second)

	env.ExecuteWorkflow(AccountTransferWorkflow, large)

	if got := failureType(t, env.GetWorkflowError()).Type(); got != "ApprovalDenied" {
		t.Errorf("failure type = %q, want ApprovalDenied", got)
	}
	// No removeApproval call: the transfer ended on the denial, not on the timeout.
	if want := []string{"validate", "registerApproval"}; !slices.Equal(fake.ran(), want) {
		t.Errorf("Activities ran %v, want %v", fake.ran(), want)
	}
}

func TestAFailedDepositUndoesTheWithdrawal(t *testing.T) {
	env, fake := newTransferEnv(t)
	fake.depositFails = true

	env.ExecuteWorkflow(AccountTransferWorkflow, small)

	failure := failureType(t, env.GetWorkflowError())
	if failure.Type() != "DepositFailed" || failure.Message() != "Account is invalid" {
		t.Errorf("failure = %q %q, want DepositFailed \"Account is invalid\"", failure.Type(), failure.Message())
	}
	if want := []string{"validate", "withdraw", "deposit", "undoWithdraw"}; !slices.Equal(fake.ran(), want) {
		t.Errorf("Activities ran %v, want %v", fake.ran(), want)
	}
	if fake.undone != "CONF-W" {
		t.Errorf("the undo was given %q, want the withdrawal's CONF-W", fake.undone)
	}
}

func TestACancelDuringTheDepositDoesntUndoTheWithdrawal(t *testing.T) {
	env, fake := newTransferEnv(t)
	fake.depositHangs = true

	env.ExecuteWorkflow(AccountTransferWorkflow, small)

	err := env.GetWorkflowError()
	var canceled *temporal.CanceledError
	if !errors.As(err, &canceled) {
		t.Fatalf("the transfer ended with %v, want a cancellation", err)
	}
	// A cancellation isn't a deposit failure, so nothing is undone.
	if slices.Contains(fake.ran(), "undoWithdraw") {
		t.Errorf("Activities ran %v, want no undoWithdraw", fake.ran())
	}
}

func TestTheIdempotencyKeyIsTheSameOnTheWithdrawalAndTheDeposit(t *testing.T) {
	env, fake := newTransferEnv(t)

	env.ExecuteWorkflow(AccountTransferWorkflow, small)

	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if len(fake.keys) != 2 || fake.keys[0] == "" || fake.keys[0] != fake.keys[1] {
		t.Errorf("idempotency keys = %q, want the same non-empty key twice", fake.keys)
	}
}

// TestSavedHistoriesReplayWithTheCurrentCode replays real transfer histories
// through the current code: a happy path, API Downtime, an approved and a
// timed-out approval, and Invalid Account. A change that would break
// transfers already running fails here. After a deliberate change to the
// Workflow, record new ones: run each scenario with `make demo WORKER=go`,
// then `temporal workflow show -w <workflow_id> -o json > transfer/testdata/histories/<name>.json`.
// bug-stuck.json is a Bug in Workflow transfer stopped on the bug; see
// TestTheFixReplaysATransferStuckOnTheBug.
func TestSavedHistoriesReplayWithTheCurrentCode(t *testing.T) {
	for _, name := range []string{"happy", "downtime", "approved", "timeout", "invalid"} {
		t.Run(name, func(t *testing.T) {
			replayer := worker.NewWorkflowReplayer()
			replayer.RegisterWorkflow(AccountTransferWorkflow)
			path := filepath.Join("testdata", "histories", name+".json")
			if err := replayer.ReplayWorkflowHistoryFromJSONFile(nil, path); err != nil {
				t.Fatalf("%s doesn't replay: %v", path, err)
			}
		})
	}
}

type callback struct {
	method string
	path   string
	body   []byte
}

// fakeAPI starts a stand-in for the app's server: it plays the bank, failing
// deposits with 422 when depositFails is set, answers every other call with
// 200, and keeps every request.
func fakeAPI(t *testing.T, depositFails bool) (*httptest.Server, func() []callback) {
	t.Helper()
	var mu sync.Mutex
	var calls []callback
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, callback{method: r.Method, path: r.URL.Path, body: body})
		mu.Unlock()
		switch {
		case depositFails && strings.HasPrefix(r.URL.Path, "/api/internal/bank/deposit/"):
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"detail":"Account is invalid"}`))
		case strings.HasPrefix(r.URL.Path, "/api/internal/bank/"):
			_, _ = w.Write([]byte(`{"status":"ok","confirmation_id":"CONF-1"}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	t.Cleanup(server.Close)
	return server, func() []callback {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

func TestEveryCallbackCarriesTheWorkflowID(t *testing.T) {
	// Between them these cases run every Activity for real: a happy path, an
	// approval that times out, and a deposit that fails and is undone.
	cases := map[string]struct {
		input        TransferInput
		depositFails bool
	}{
		"happy":    {small, false},
		"timeout":  {large, false},
		"rejected": {small, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const workflowID = "transfer-7f3a"
			server, calls := fakeAPI(t, c.depositFails)

			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.SetTestTimeout(30 * time.Second)
			env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: workflowID})
			env.RegisterWorkflow(AccountTransferWorkflow)
			env.RegisterActivity(&Activities{Backend: NewBackendClient(server.URL, nil), Bank: NewBankClient(server.URL)})
			env.ExecuteWorkflow(AccountTransferWorkflow, c.input)
			if !env.IsWorkflowCompleted() {
				t.Fatal("the Workflow didn't complete")
			}

			seen := map[string]int{}
			for _, call := range calls() {
				switch {
				case call.method == http.MethodPost && call.path == "/api/internal/events":
					seen["event"]++
					var event Event
					if err := json.Unmarshal(call.body, &event); err != nil {
						t.Fatalf("event body isn't JSON: %v: %s", err, call.body)
					}
					if event.WorkflowID != workflowID {
						t.Errorf("%s/%s event carries Workflow ID %q, want %q", event.Step, event.Status, event.WorkflowID, workflowID)
					}
				case strings.HasPrefix(call.path, "/api/internal/pending-approvals/"):
					seen[call.method+" approval"]++
					if got := strings.TrimPrefix(call.path, "/api/internal/pending-approvals/"); got != workflowID {
						t.Errorf("%s approval is for Workflow ID %q, want %q", call.method, got, workflowID)
					}
				case strings.HasPrefix(call.path, "/api/internal/bank/"):
					seen["bank"]++
					if !strings.HasSuffix(call.path, "/"+workflowID) {
						t.Errorf("bank call %s isn't for Workflow ID %q", call.path, workflowID)
					}
				default:
					t.Errorf("unexpected callback %s %s", call.method, call.path)
				}
			}

			if seen["event"] == 0 {
				t.Error("the Workflow sent no events")
			}
			if name == "timeout" && (seen["POST approval"] != 1 || seen["DELETE approval"] != 1) {
				t.Errorf("want one approval registered and one removed, got %v", seen)
			}
			if name == "rejected" && seen["bank"] != 3 {
				t.Errorf("want a withdraw, a deposit and an undo at the bank, got %d bank calls", seen["bank"])
			}
		})
	}
}

func TestTheBugStopsTheTransferAfterTheWithdrawal(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterWorkflowWithOptions(AccountTransferWorkflowRecoverableFailure, workflow.RegisterOptions{Name: BugWorkflowType})
	fake := &fakeActivities{}
	fake.mock(env)

	env.ExecuteWorkflow(BugWorkflowType, small)

	// A panic fails the Workflow Task; on a real Worker the transfer stays Running.
	var panicked *temporal.PanicError
	if err := env.GetWorkflowError(); !errors.As(err, &panicked) {
		t.Fatalf("the bug ended the transfer with %v, want a panic", err)
	}
	if want := []string{"validate", "withdraw"}; !slices.Equal(fake.ran(), want) {
		t.Errorf("Activities ran %v, want %v", fake.ran(), want)
	}
}

// TestTheFixReplaysATransferStuckOnTheBug replays a transfer recorded while
// stuck on the bug (validate and withdraw done, Workflow Task failing) through
// version 2. "Deploy code fix" depends on this: v2 must make the same
// commands as v1 up to the bug, or the stuck transfer can't carry on.
func TestTheFixReplaysATransferStuckOnTheBug(t *testing.T) {
	replayer := worker.NewWorkflowReplayer()
	replayer.RegisterWorkflowWithOptions(AccountTransferWorkflowRecoverableFailureFixed, workflow.RegisterOptions{Name: BugWorkflowType})
	path := filepath.Join("testdata", "histories", "bug-stuck.json")
	if err := replayer.ReplayWorkflowHistoryFromJSONFile(nil, path); err != nil {
		t.Fatalf("version 2 doesn't replay %s: %v", path, err)
	}
}
