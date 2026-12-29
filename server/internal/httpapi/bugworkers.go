package httpapi

import (
	"encoding/json"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
)

// Bug in Workflow runs each browser's transfers on that browser's own Task
// Queue, so "Deploy code fix" changes the Worker for that browser alone.
//
// The server decides which version of the Workflow code each queue should run
// (v1 has the bug, v2 has the fix). Each Worker process asks for that list,
// runs one Worker per queue with the matching code, and reports back as it
// starts and stops them. Nothing in the Workflow code reads this state: the
// fix reaches a stuck transfer the way a real deploy does, as new code in a
// new Worker that replays the transfer's history.
const (
	bugVersion   = "v1"
	fixedVersion = "v2"
)

// bugQueue is the Task Queue a browser's Bug in Workflow transfers run on.
func bugQueue(taskQueue, sessionTag string) string {
	return taskQueue + "-bug-" + sessionTag
}

// bugDeployment is one browser's Bug in Workflow queue: the version its
// Worker should run, and what the Worker processes last reported.
type bugDeployment struct {
	taskQueue  string
	version    string
	workflowID string // the latest Bug in Workflow transfer, which hears about deploys
	lastUsed   time.Time
	workers    map[string]WorkerReport // by identity
}

// WorkerReport is a Worker process's latest word on one of its Workers.
type WorkerReport struct {
	Identity string `json:"identity"`
	Version  string `json:"version"`
	State    string `json:"state"` // started or stopped
	At       string `json:"at"`
}

// BugQueue is what a Worker process runs for one browser's queue.
type BugQueue struct {
	TaskQueue string `json:"task_queue"`
	Version   string `json:"version"`
}

// bugWorkers holds every browser's Bug in Workflow queue. A queue is active
// until idle passes without a transfer or a deploy; at most max are active at
// once, because each one is a Worker, with its own threads, in every Worker
// process.
type bugWorkers struct {
	max  int
	idle time.Duration

	mu      sync.Mutex
	byQueue map[string]*bugDeployment
}

func newBugWorkers(max int, idle time.Duration) *bugWorkers {
	return &bugWorkers{max: max, idle: idle, byQueue: map[string]*bugDeployment{}}
}

func (b *bugWorkers) sweepLocked(now time.Time) {
	for q, d := range b.byQueue {
		if now.Sub(d.lastUsed) > b.idle {
			delete(b.byQueue, q)
		}
	}
}

// use records a new Bug in Workflow transfer on queue. The bug comes back for
// every new transfer: its queue runs v1 again. Its Worker list keeps only a v1
// Worker that is still polling, so Workers that stopped before this transfer,
// such as another language's Worker process, don't show. It reports false when
// the queue isn't active and max others are.
func (b *bugWorkers) use(queue, workflowID string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(now)
	d, ok := b.byQueue[queue]
	if !ok {
		if len(b.byQueue) >= b.max {
			return false
		}
		d = &bugDeployment{taskQueue: queue}
		b.byQueue[queue] = d
	}
	kept := map[string]WorkerReport{}
	for id, w := range d.workers {
		if w.State == "started" && w.Version == bugVersion {
			kept[id] = w
		}
	}
	d.workers = kept
	d.version = bugVersion
	d.workflowID = workflowID
	d.lastUsed = now
	return true
}

// deploy switches queue to the fixed code, and returns the transfer to tell.
func (b *bugWorkers) deploy(queue string, now time.Time) (workflowID string, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(now)
	d, ok := b.byQueue[queue]
	if !ok {
		return "", false
	}
	d.version = fixedVersion
	d.lastUsed = now
	return d.workflowID, true
}

// active lists the queues Worker processes should run, in a stable order.
func (b *bugWorkers) active(now time.Time) []BugQueue {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(now)
	queues := make([]BugQueue, 0, len(b.byQueue))
	for _, d := range b.byQueue {
		queues = append(queues, BugQueue{TaskQueue: d.taskQueue, Version: d.version})
	}
	sort.Slice(queues, func(i, j int) bool { return queues[i].TaskQueue < queues[j].TaskQueue })
	return queues
}

// report records a Worker process's word on one Worker, and returns the
// transfer to tell. A report for a queue that isn't active is dropped, and so
// is a stop for a Worker this transfer's list never showed.
func (b *bugWorkers) report(queue string, r WorkerReport) (workflowID string, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	d, ok := b.byQueue[queue]
	if !ok {
		return "", false
	}
	if _, shown := d.workers[r.Identity]; r.State == "stopped" && !shown {
		return d.workflowID, true
	}
	d.workers[r.Identity] = r
	return d.workflowID, true
}

// BugStatus is a browser's view of its Bug in Workflow queue.
type BugStatus struct {
	TaskQueue string         `json:"task_queue"`
	Version   string         `json:"version"`
	Workers   []WorkerReport `json:"workers"`
}

func (b *bugWorkers) status(queue string, now time.Time) (BugStatus, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(now)
	d, ok := b.byQueue[queue]
	if !ok {
		return BugStatus{}, false
	}
	workers := make([]WorkerReport, 0, len(d.workers))
	for _, w := range d.workers {
		workers = append(workers, w)
	}
	sort.Slice(workers, func(i, j int) bool { return workers[i].Identity < workers[j].Identity })
	return BugStatus{TaskQueue: d.taskQueue, Version: d.version, Workers: workers}, true
}

// deployFixStep is the step the deploy adds to the stuck transfer.
const deployFixStep = "deploy_fix"

// deployFix switches this browser's Bug in Workflow queue to the fixed code.
func (s *Server) deployFix(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	queue := bugQueue(s.Config.TaskQueue, sess.Tag)
	workflowID, ok := s.bugs().deploy(queue, time.Now())
	if !ok {
		writeDetail(w, http.StatusConflict, "Start a Bug in Workflow transfer first")
		return
	}
	if t, ok := s.Sessions.TransferForWorkflow(workflowID); ok {
		t.Events.Append(newEvent(t, deployFixStep, "running", "Stopping Worker v1, starting Worker v2 with the fix"))
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deploying", "task_queue": queue, "version": fixedVersion})
}

// bugStatus shows this browser's Bug in Workflow queue and its Workers.
func (s *Server) bugStatus(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	status, ok := s.bugs().status(bugQueue(s.Config.TaskQueue, sess.Tag), time.Now())
	if !ok {
		writeDetail(w, http.StatusNotFound, "No Bug in Workflow transfer yet")
		return
	}
	writeJSON(w, http.StatusOK, status)
}

// bugQueues tells a Worker process which queues to run, and with which code.
func (s *Server) bugQueues(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.bugs().active(time.Now()))
}

type workerReportBody struct {
	TaskQueue string `json:"task_queue"`
	WorkerReport
}

// bugWorkerReport records a Worker process starting or stopping a queue's
// Worker. When the fixed Worker starts, the stuck transfer hears about it.
func (s *Server) bugWorkerReport(w http.ResponseWriter, r *http.Request) {
	var body workerReportBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.TaskQueue == "" || body.Identity == "" ||
		(body.Version != bugVersion && body.Version != fixedVersion) ||
		(body.State != "started" && body.State != "stopped") {
		writeDetail(w, http.StatusUnprocessableEntity,
			"The body must be a JSON object with task_queue, identity, version (v1 or v2) and state (started or stopped)")
		return
	}
	body.At = time.Now().Format(timestampLayout)
	workflowID, ok := s.bugs().report(body.TaskQueue, body.WorkerReport)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "unknown queue"})
		return
	}
	if body.Version == fixedVersion && body.State == "started" {
		if t, ok := s.Sessions.TransferForWorkflow(workflowID); ok {
			t.Events.Append(newEvent(t, deployFixStep, "completed", "Worker v2 with the fix is polling "+body.TaskQueue))
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
}
