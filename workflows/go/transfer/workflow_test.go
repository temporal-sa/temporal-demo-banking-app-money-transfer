package transfer

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

type callback struct {
	method string
	path   string
	body   []byte
}

// recordCallbacks starts an API stand-in that answers 200 and keeps every
// request the Worker sends it.
func recordCallbacks(t *testing.T) (*httptest.Server, func() []callback) {
	t.Helper()
	var mu sync.Mutex
	var calls []callback
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, callback{method: r.Method, path: r.URL.Path, body: body})
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(server.Close)
	return server, func() []callback {
		mu.Lock()
		defer mu.Unlock()
		return append([]callback(nil), calls...)
	}
}

func TestEveryCallbackCarriesTheWorkflowID(t *testing.T) {
	// Between them these scenarios run every Activity: the happy path, an
	// approval that times out, and a deposit that fails and is undone.
	for _, workflowType := range []string{happyPath, needsApproval, invalidAccount} {
		t.Run(workflowType, func(t *testing.T) {
			t.Parallel()
			const workflowID = "transfer-7f3a"
			server, calls := recordCallbacks(t)

			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.SetTestTimeout(30 * time.Second)
			env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: workflowID})
			env.RegisterWorkflowWithOptions(AccountTransfer, workflow.RegisterOptions{Name: workflowType})
			env.RegisterActivity(&Activities{Backend: NewBackendClient(server.URL, nil)})
			env.ExecuteWorkflow(workflowType, Input{Amount: 10, FromAccount: "checking", ToAccount: "savings"})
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
				default:
					t.Errorf("unexpected callback %s %s", call.method, call.path)
				}
			}

			if seen["event"] == 0 {
				t.Error("the Workflow sent no events")
			}
			if workflowType == needsApproval && (seen["POST approval"] != 1 || seen["DELETE approval"] != 1) {
				t.Errorf("want one approval registered and one removed, got %v", seen)
			}
		})
	}
}
