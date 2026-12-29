package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

// bugQueues is what a Worker process asks for: the queues to run, and with which code.
func (a *app) bugQueues() map[string]string {
	a.t.Helper()
	var queues []struct {
		TaskQueue string `json:"task_queue"`
		Version   string `json:"version"`
	}
	do(a.t, http.DefaultClient, http.MethodGet, a.internal.URL+"/api/internal/bug-queues", nil, nil).json(a.t, &queues)
	byQueue := map[string]string{}
	for _, q := range queues {
		byQueue[q.TaskQueue] = q.Version
	}
	return byQueue
}

// reportWorker posts a Worker process's report on one Worker, as the Worker does.
func (a *app) reportWorker(queue, identity, version, state string) response {
	a.t.Helper()
	return do(a.t, http.DefaultClient, http.MethodPost, a.internal.URL+"/api/internal/bug-workers",
		map[string]string{"task_queue": queue, "identity": identity, "version": version, "state": state}, nil)
}

// bugTransfer starts a Bug in Workflow transfer and returns it with its Task Queue.
func (a *app) bugTransfer(b *browser) (started, string) {
	a.t.Helper()
	b.useScenario("bug_in_workflow")
	s := b.startTransfer()
	starts := a.temporal.starts()
	return s, starts[len(starts)-1].TaskQueue
}

func TestBugInWorkflowRunsOnEachBrowsersOwnQueue(t *testing.T) {
	a := newApp(t)
	alice, bob := a.browser(), a.browser()

	_, aliceQueue := a.bugTransfer(alice)
	_, bobQueue := a.bugTransfer(bob)
	alice.useScenario("happy_path")
	alice.startTransfer()
	starts := a.temporal.starts()

	if !strings.HasPrefix(aliceQueue, "MoneyTransfer-bug-") || aliceQueue == bobQueue {
		t.Errorf("bug queues: alice %q, bob %q", aliceQueue, bobQueue)
	}
	if q := starts[len(starts)-1].TaskQueue; q != "MoneyTransfer" {
		t.Errorf("Happy Path ran on %q, want the shared queue", q)
	}
	if got := a.bugQueues(); got[aliceQueue] != "v1" || got[bobQueue] != "v1" || len(got) != 2 {
		t.Errorf("Worker processes are told to run %v, want both queues on v1", got)
	}
}

func TestDeployingTheFixChangesOnlyThatBrowsersQueue(t *testing.T) {
	a := newApp(t)
	alice, bob := a.browser(), a.browser()
	_, aliceQueue := a.bugTransfer(alice)
	_, bobQueue := a.bugTransfer(bob)

	if r := alice.post("/api/bug/deploy-fix", nil); r.status != 200 {
		t.Fatalf("deploy: %d %s", r.status, r.body)
	}

	if got := a.bugQueues(); got[aliceQueue] != "v2" || got[bobQueue] != "v1" {
		t.Errorf("after alice's deploy: %v, want alice on v2 and bob on v1", got)
	}
}

func TestTheBugComesBackForTheNextTransfer(t *testing.T) {
	a := newApp(t)
	alice := a.browser()
	_, queue := a.bugTransfer(alice)
	alice.post("/api/bug/deploy-fix", nil)

	alice.startTransfer()

	if got := a.bugQueues()[queue]; got != "v1" {
		t.Errorf("the next transfer's queue runs %q, want v1", got)
	}
}

func TestTheStuckTransferHearsAboutTheDeploy(t *testing.T) {
	a := newApp(t)
	alice := a.browser()
	transfer, queue := a.bugTransfer(alice)
	s := alice.stream(transfer.TransferID, "")
	a.reportWorker(queue, "v1-bug@host", "v1", "started")

	alice.post("/api/bug/deploy-fix", nil)
	a.reportWorker(queue, "v1-bug@host", "v1", "stopped")
	a.reportWorker(queue, "v2-fixed@host", "v2", "started")

	if got := step(t, s.next()); got != "deploy_fix/running" {
		t.Errorf("first event %q, want deploy_fix/running", got)
	}
	if got := step(t, s.next()); got != "deploy_fix/completed" {
		t.Errorf("second event %q, want deploy_fix/completed", got)
	}
	var status struct {
		TaskQueue string `json:"task_queue"`
		Version   string `json:"version"`
		Workers   []struct {
			Identity, Version, State string
		} `json:"workers"`
	}
	alice.get("/api/bug/workers").json(t, &status)
	if status.TaskQueue != queue || status.Version != "v2" || len(status.Workers) != 2 ||
		status.Workers[0].State != "stopped" || status.Workers[1].State != "started" {
		t.Errorf("alice's Workers: %+v", status)
	}
}

func TestABrowserSeesOnlyItsOwnWorkers(t *testing.T) {
	a := newApp(t)
	alice, bob := a.browser(), a.browser()
	_, aliceQueue := a.bugTransfer(alice)
	a.reportWorker(aliceQueue, "v1-bug@host", "v1", "started")

	if r := bob.get("/api/bug/workers"); r.status != 404 {
		t.Errorf("bob, with no bug transfer, got %d %s", r.status, r.body)
	}
	if r := bob.post("/api/bug/deploy-fix", nil); r.status != 409 {
		t.Errorf("bob's deploy with no bug transfer: %d %s", r.status, r.body)
	}
	if got := a.bugQueues()[aliceQueue]; got != "v1" {
		t.Errorf("bob's refused deploy changed alice's queue to %q", got)
	}
}

func TestBugInWorkflowIsCappedAcrossBrowsers(t *testing.T) {
	cfg := testConfig()
	cfg.Limits.MaxBugWorkers = 1
	cfg.Limits.TransferBurst = 20 // every test browser shares one IP
	a := newAppWith(t, cfg)
	alice, bob := a.browser(), a.browser()
	a.bugTransfer(alice)

	bob.useScenario("bug_in_workflow")
	r := bob.post("/api/transfers", transferBody)
	if r.status != 429 || !strings.Contains(string(r.body), "Bug in Workflow is busy") {
		t.Errorf("bob's bug transfer past the cap: %d %s", r.status, r.body)
	}
	// Alice's queue is already running, so she can start another.
	if r := alice.post("/api/transfers", transferBody); r.status != 200 {
		t.Errorf("alice's second bug transfer: %d %s", r.status, r.body)
	}
	// Bob's refusal didn't keep a place among the open transfers.
	bob.useScenario("happy_path")
	for i := range 3 {
		if r := bob.post("/api/transfers", transferBody); r.status != 200 {
			t.Fatalf("bob's transfer %d after the refusal: %d %s", i+1, r.status, r.body)
		}
	}
}

func TestAWorkerReportMustBeComplete(t *testing.T) {
	a := newApp(t)
	alice := a.browser()
	_, queue := a.bugTransfer(alice)

	for _, body := range []map[string]string{
		{"identity": "w", "version": "v1", "state": "started"},
		{"task_queue": queue, "version": "v1", "state": "started"},
		{"task_queue": queue, "identity": "w", "version": "v3", "state": "started"},
		{"task_queue": queue, "identity": "w", "version": "v1", "state": "paused"},
	} {
		r := do(t, http.DefaultClient, http.MethodPost, a.internal.URL+"/api/internal/bug-workers", body, nil)
		if r.status != 422 {
			t.Errorf("report %v: %d, want 422", body, r.status)
		}
	}
}

func TestTheBugWorkerRoutesAreInternalOnly(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	for _, path := range []string{"/api/internal/bug-queues", "/api/internal/bug-workers"} {
		if r := b.get(path); r.status != 404 {
			t.Errorf("public GET %s: %d", path, r.status)
		}
	}
}
