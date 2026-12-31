package transfer

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// The Bug in Workflow code versions: v1 has the bug, v2 has the fix.
const (
	BugVersion   = "v1"
	FixedVersion = "v2"
)

// syncInterval is how often the manager asks the API which queues to run.
const syncInterval = 2 * time.Second

// BugQueue is one queue to run, as the API lists it.
type BugQueue struct {
	TaskQueue string `json:"task_queue"`
	Version   string `json:"version"`
}

// BugControl is the API, as the manager uses it.
type BugControl interface {
	BugQueues(ctx context.Context) ([]BugQueue, error)
	ReportWorker(taskQueue, identity, version, state string)
}

type bugWorker struct {
	version  string
	identity string
	worker   worker.Worker
}

// BugWorkerManager runs the Bug in Workflow scenario's Workers: one per
// browser, each on that browser's own Task Queue, so "Deploy code fix" in one
// browser changes only that browser's Worker.
//
// Every couple of seconds it asks the API which queues to run and with which
// version of the code. For a new queue it starts a Worker. When a queue's
// version changes, it stops the old Worker before it starts the new one, so
// the two versions never poll the same queue at once. When a queue drops off
// the list, it stops its Worker. The main Worker, on the shared queue, isn't
// touched.
type BugWorkerManager struct {
	client     client.Client
	activities *Activities
	control    BugControl
	logger     *slog.Logger

	mu      sync.Mutex
	running map[string]bugWorker
}

// NewBugWorkerManager returns a manager whose Workers use this client and
// these Activities. A nil logger logs to slog.Default.
func NewBugWorkerManager(c client.Client, activities *Activities, control BugControl, logger *slog.Logger) *BugWorkerManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &BugWorkerManager{
		client: c, activities: activities, control: control, logger: logger,
		running: map[string]bugWorker{},
	}
}

// Run checks the API every two seconds until ctx is done, then stops every
// Worker it started.
func (m *BugWorkerManager) Run(ctx context.Context) {
	defer m.stopAll()
	ticker := time.NewTicker(syncInterval)
	defer ticker.Stop()
	for {
		if err := m.Sync(ctx); err != nil && ctx.Err() == nil {
			// The API may be restarting; the next check tries again.
			m.logger.Warn("Bug in Workflow Workers: couldn't check the API", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Sync makes one check: it starts, swaps and stops Workers to match the API's
// list.
func (m *BugWorkerManager) Sync(ctx context.Context) error {
	queues, err := m.control.BugQueues(ctx)
	if err != nil {
		return err
	}
	wanted := make(map[string]string, len(queues))
	for _, q := range queues {
		wanted[q.TaskQueue] = q.Version
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for queue, running := range m.running {
		if version, ok := wanted[queue]; !ok || version != running.version {
			m.stop(queue)
		}
	}
	for queue, version := range wanted {
		if _, ok := m.running[queue]; ok {
			continue
		}
		if err := m.start(queue, version); err != nil {
			m.logger.Error("Bug in Workflow: couldn't start a Worker", "task_queue", queue, "error", err)
		}
	}
	return nil
}

// Running lists the queues with a Worker now, and each one's version.
func (m *BugWorkerManager) Running() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	versions := make(map[string]string, len(m.running))
	for queue, r := range m.running {
		versions[queue] = r.version
	}
	return versions
}

func (m *BugWorkerManager) start(queue, version string) error {
	prefix, code := "v1-bug@", any(AccountTransferWorkflowRecoverableFailure)
	if version == FixedVersion {
		prefix, code = "v2-fixed@", any(AccountTransferWorkflowRecoverableFailureFixed)
	}
	identity := prefix + processName()
	// Few slots and pollers: one browser's transfers need little, and each of
	// these Workers holds open long polls to Temporal, up to
	// BANKING_MAX_BUG_WORKERS of them per process.
	w := worker.New(m.client, queue, worker.Options{
		Identity:                               identity,
		MaxConcurrentWorkflowTaskExecutionSize: 2,
		MaxConcurrentActivityExecutionSize:     5,
		MaxConcurrentWorkflowTaskPollers:       2,
		MaxConcurrentActivityTaskPollers:       1,
		WorkerStopTimeout:                      5 * time.Second,
	})
	w.RegisterWorkflowWithOptions(code, workflow.RegisterOptions{Name: BugWorkflowType})
	w.RegisterActivity(m.activities)
	if err := w.Start(); err != nil {
		return err
	}
	m.running[queue] = bugWorker{version: version, identity: identity, worker: w}
	m.control.ReportWorker(queue, identity, version, "started")
	m.logger.Info("Bug in Workflow: started a Worker", "identity", identity, "task_queue", queue)
	return nil
}

func (m *BugWorkerManager) stop(queue string) {
	r := m.running[queue]
	delete(m.running, queue)
	r.worker.Stop()
	m.control.ReportWorker(queue, r.identity, r.version, "stopped")
	m.logger.Info("Bug in Workflow: stopped a Worker", "identity", r.identity, "task_queue", queue)
}

func (m *BugWorkerManager) stopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Deleting from a map while ranging over it is safe in Go.
	for queue := range m.running {
		m.stop(queue)
	}
}

// processName is pid@host, as the SDK's own default Worker identity has it.
func processName() string {
	host, _ := os.Hostname()
	return fmt.Sprintf("%d@%s", os.Getpid(), host)
}
