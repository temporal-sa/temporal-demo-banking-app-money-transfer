package transfer

import (
	"context"
	"encoding/json"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
)

// fakeControl is the API's Bug in Workflow list, set by the test, and the
// Worker reports it was sent.
type fakeControl struct {
	mu      sync.Mutex
	queues  []BugQueue
	reports []string
}

func (f *fakeControl) set(queues ...BugQueue) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queues = queues
}

func (f *fakeControl) BugQueues(context.Context) ([]BugQueue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.queues), nil
}

func (f *fakeControl) ReportWorker(taskQueue, identity, _, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reports = append(f.reports, taskQueue+" "+identity[:strings.Index(identity, "@")]+" "+state)
}

func (f *fakeControl) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reports)
}

// devServer starts a Temporal dev server with the temporal CLI on the PATH,
// and returns a client for it. Workers need a real server: the test
// environment runs Workflow code without one.
func devServer(t *testing.T) client.Client {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a Temporal dev server")
	}
	path, err := exec.LookPath("temporal")
	if err != nil {
		t.Skip("needs the temporal CLI on the PATH")
	}
	server, err := testsuite.StartDevServer(t.Context(), testsuite.DevServerOptions{
		ExistingPath:  path,
		LogLevel:      "error",
		ClientOptions: &client.Options{Namespace: "default"},
	})
	if err != nil {
		t.Fatalf("start the dev server: %v", err)
	}
	t.Cleanup(func() { _ = server.Stop() })
	return server.Client()
}

func newManager(t *testing.T) (*BugWorkerManager, *fakeControl, client.Client, func() []callback) {
	t.Helper()
	c := devServer(t)
	api, calls := fakeAPI(t, false)
	control := &fakeControl{}
	activities := &Activities{Backend: NewBackendClient(api.URL, nil), Bank: NewBankClient(api.URL)}
	manager := NewBugWorkerManager(c, activities, control, nil)
	t.Cleanup(func() {
		control.set()
		_ = manager.Sync(context.Background())
	})
	return manager, control, c, calls
}

// stepsRun counts the "running" events per step, and the bank calls per
// operation: what a step that ran again would repeat.
func stepsRun(t *testing.T, calls []callback) map[string]int {
	t.Helper()
	ran := map[string]int{}
	for _, call := range calls {
		if call.path == "/api/internal/events" {
			var event Event
			if err := json.Unmarshal(call.body, &event); err != nil {
				t.Fatal(err)
			}
			if event.Status == "running" {
				ran[event.Step]++
			}
		}
		if op, ok := strings.CutPrefix(call.path, "/api/internal/bank/"); ok {
			ran["bank "+op[:strings.Index(op, "/")]]++
		}
	}
	return ran
}

func TestDeployingTheFixedWorkerFinishesTheStuckTransfer(t *testing.T) {
	manager, control, c, calls := newManager(t)
	ctx := t.Context()
	control.set(BugQueue{TaskQueue: "bug-alice", Version: BugVersion})
	if err := manager.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{TaskQueue: "bug-alice"}, BugWorkflowType, small)
	if err != nil {
		t.Fatal(err)
	}
	// Stuck on the bug after the withdrawal: Running, and its Workflow Task retrying.
	deadline := time.Now().Add(30 * time.Second)
	for {
		described, err := c.DescribeWorkflow(ctx, run.GetID(), run.GetRunID())
		if err != nil {
			t.Fatal(err)
		}
		description := described.RawResponse
		if task := description.GetPendingWorkflowTask(); task != nil && task.GetAttempt() >= 2 {
			if status := description.GetWorkflowExecutionInfo().GetStatus(); status != enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING {
				t.Fatalf("the transfer is %v, want Running", status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the transfer never got stuck on the bug")
		}
		time.Sleep(200 * time.Millisecond)
	}

	control.set(BugQueue{TaskQueue: "bug-alice", Version: FixedVersion})
	if err := manager.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var result TransferResult
	if err := run.Get(waitCtx, &result); err != nil {
		t.Fatalf("the transfer didn't finish after the fix: %v", err)
	}

	if result.WithdrawalID == "" || result.DepositID == "" {
		t.Errorf("result = %+v, want both confirmations", result)
	}
	// The fixed Worker replayed validate and withdraw from history: neither ran again.
	want := map[string]int{
		"validate": 1, "withdraw": 1, "deposit": 1,
		"bank withdraw": 1, "bank deposit": 1,
	}
	if got := stepsRun(t, calls()); !maps.Equal(got, want) {
		t.Errorf("steps run = %v, want %v", got, want)
	}
	// The old Worker stopped before the new one started.
	if want := []string{"bug-alice v1-bug started", "bug-alice v1-bug stopped", "bug-alice v2-fixed started"}; !slices.Equal(control.sent(), want) {
		t.Errorf("reports = %v, want %v", control.sent(), want)
	}
}

func TestOneBrowsersDeployLeavesAnothersWorkerAlone(t *testing.T) {
	manager, control, _, _ := newManager(t)
	ctx := t.Context()
	control.set(BugQueue{"bug-alice", BugVersion}, BugQueue{"bug-bob", BugVersion})
	if err := manager.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	control.set(BugQueue{"bug-alice", FixedVersion}, BugQueue{"bug-bob", BugVersion})
	if err := manager.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	if want := map[string]string{"bug-alice": FixedVersion, "bug-bob": BugVersion}; !maps.Equal(manager.Running(), want) {
		t.Errorf("running = %v, want %v", manager.Running(), want)
	}
	bob := 0
	for _, r := range control.sent() {
		if strings.HasPrefix(r, "bug-bob") {
			bob++
		}
	}
	if bob != 1 {
		t.Errorf("bob's Worker had %d reports, want 1: started once and never stopped", bob)
	}
}

func TestAQueueThatDropsOffTheListStopsItsWorker(t *testing.T) {
	manager, control, _, _ := newManager(t)
	ctx := t.Context()
	control.set(BugQueue{"bug-alice", BugVersion})
	if err := manager.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	control.set()
	if err := manager.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	if len(manager.Running()) != 0 {
		t.Errorf("running = %v, want none", manager.Running())
	}
	if reports := control.sent(); reports[len(reports)-1] != "bug-alice v1-bug stopped" {
		t.Errorf("last report = %q, want bug-alice v1-bug stopped", reports[len(reports)-1])
	}
}

func TestRunStopsEveryWorkerWhenItsContextEnds(t *testing.T) {
	manager, control, _, _ := newManager(t)
	control.set(BugQueue{"bug-alice", BugVersion})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		manager.Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for len(manager.Running()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("Run never started the Worker")
		}
		time.Sleep(50 * time.Millisecond)
	}

	cancel()
	<-done

	if len(manager.Running()) != 0 {
		t.Errorf("running = %v after Run returned, want none", manager.Running())
	}
}
