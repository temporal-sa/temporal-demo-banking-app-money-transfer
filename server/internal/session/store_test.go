package session_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/eventlog"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
)

// clock is a fake clock the test moves by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newStore(limits session.Limits) (*session.Store, *clock) {
	c := &clock{now: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)}
	s := session.NewStore()
	s.Now = c.Now
	s.Limits = limits
	return s, c
}

var testLimits = session.Limits{
	SessionTTL:             30 * time.Minute,
	MaxSessions:            100,
	MaxTransfersPerSession: 20,
	TransferLifetime:       5 * time.Minute,
}

var transferSeq int

func addTransfer(s *session.Store, sess *session.Session, c *clock) *session.Transfer {
	transferSeq++
	t := &session.Transfer{
		ID:         fmt.Sprintf("t%d", transferSeq),
		WorkflowID: fmt.Sprintf("wf-%d", transferSeq),
		CreatedAt:  c.Now(),
		Events:     eventlog.New(),
	}
	s.AddTransfer(sess, t)
	return t
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestSweepEvictsAnIdleSessionAndEverythingItOwns(t *testing.T) {
	s, c := newStore(testLimits)
	sess, _ := s.Resume("")
	tr := addTransfer(s, sess, c)

	c.Advance(31 * time.Minute)
	s.Sweep()

	if n := s.Len(); n != 0 {
		t.Errorf("%d sessions after the sweep, want 0", n)
	}
	if _, ok := s.TransferForWorkflow(tr.WorkflowID); ok {
		t.Error("the idle session's transfer is still indexed by Workflow ID")
	}
	if _, ok := s.Transfer(sess, tr.ID); ok {
		t.Error("the idle session still holds its transfer")
	}
	if !closed(tr.Events.Done()) {
		t.Error("the transfer's event stream wasn't closed")
	}
	if again, started := s.Resume(sess.ID); !started || again.ID == sess.ID {
		t.Error("the evicted session's cookie still resumes it")
	}
}

func TestSweepKeepsASessionThatHadARequestWithinItsTTL(t *testing.T) {
	s, c := newStore(testLimits)
	sess, _ := s.Resume("")
	tr := addTransfer(s, sess, c)

	c.Advance(20 * time.Minute)
	s.Resume(sess.ID)
	c.Advance(20 * time.Minute) // 40 minutes old, 20 idle
	s.Sweep()

	if again, started := s.Resume(sess.ID); started || again != sess {
		t.Fatal("an active session was evicted")
	}
	if got, ok := s.TransferForWorkflow(tr.WorkflowID); !ok || got != tr {
		t.Error("an active session's transfer was dropped from the index")
	}
	if closed(tr.Events.Done()) {
		t.Error("an active session's event stream was closed")
	}
}

func TestAtTheSessionCapANewSessionEvictsTheMostIdleOne(t *testing.T) {
	limits := testLimits
	limits.MaxSessions = 3
	s, c := newStore(limits)
	oldest, _ := s.Resume("")
	c.Advance(time.Second)
	middle, _ := s.Resume("")
	c.Advance(time.Second)
	newest, _ := s.Resume("")
	c.Advance(time.Second)
	s.Resume(oldest.ID) // oldest is now the most recently seen
	tr := addTransfer(s, middle, c)
	c.Advance(time.Second)

	newcomer, started := s.Resume("")

	if !started {
		t.Fatal("the new visitor didn't get a session")
	}
	if n := s.Len(); n != 3 {
		t.Errorf("%d sessions, want the cap of 3", n)
	}
	for name, sess := range map[string]*session.Session{"oldest": oldest, "newest": newest, "newcomer": newcomer} {
		if again, started := s.Resume(sess.ID); started || again != sess {
			t.Errorf("the %s session was evicted", name)
		}
	}
	if _, ok := s.TransferForWorkflow(tr.WorkflowID); ok {
		t.Error("the evicted session's transfer is still indexed")
	}
	if !closed(tr.Events.Done()) {
		t.Error("the evicted session's event stream wasn't closed")
	}
}

func TestAFloodOfNewSessionsStaysAtTheCap(t *testing.T) {
	limits := testLimits
	limits.MaxSessions = 50
	s, c := newStore(limits)
	for range 10_000 {
		sess, _ := s.Resume("")
		addTransfer(s, sess, c)
		c.Advance(time.Millisecond)
	}
	if n := s.Len(); n != 50 {
		t.Errorf("%d sessions, want the cap of 50", n)
	}
	if n := s.IndexedTransfers(); n != 50 {
		t.Errorf("%d transfers indexed by Workflow ID, want 50", n)
	}
}

// A request that resumed a session just before it was evicted can still add a
// transfer to it; that transfer mustn't outlive the session in the index.
func TestATransferAddedToAnEvictedSessionIsntIndexed(t *testing.T) {
	s, c := newStore(testLimits)
	sess, _ := s.Resume("")
	c.Advance(31 * time.Minute)
	s.Sweep()

	tr := addTransfer(s, sess, c)

	if _, ok := s.TransferForWorkflow(tr.WorkflowID); ok {
		t.Error("an evicted session's new transfer was indexed")
	}
}

func finish(tr *session.Transfer) {
	tr.Events.Append(eventlog.Event{Step: "send_notification_success", Status: "completed"})
}

func TestPastTheTransferCapTheOldestFinishedTransferIsEvicted(t *testing.T) {
	limits := testLimits
	limits.MaxTransfersPerSession = 3
	s, c := newStore(limits)
	sess, _ := s.Resume("")
	running := addTransfer(s, sess, c) // the oldest, still running
	c.Advance(time.Second)
	oldestFinished := addTransfer(s, sess, c)
	finish(oldestFinished)
	c.Advance(time.Second)
	newerFinished := addTransfer(s, sess, c)
	finish(newerFinished)
	c.Advance(time.Second)

	latest := addTransfer(s, sess, c)

	if _, ok := s.Transfer(sess, oldestFinished.ID); ok {
		t.Error("the oldest finished transfer was kept")
	}
	if _, ok := s.TransferForWorkflow(oldestFinished.WorkflowID); ok {
		t.Error("the oldest finished transfer is still indexed")
	}
	if !closed(oldestFinished.Events.Done()) {
		t.Error("the evicted transfer's stream wasn't closed")
	}
	for name, tr := range map[string]*session.Transfer{"running": running, "newer finished": newerFinished, "latest": latest} {
		if _, ok := s.Transfer(sess, tr.ID); !ok {
			t.Errorf("the %s transfer was evicted", name)
		}
	}
}

func TestARunningTransferIsNeverEvictedForTheCap(t *testing.T) {
	limits := testLimits
	limits.MaxTransfersPerSession = 2
	s, c := newStore(limits)
	sess, _ := s.Resume("")
	var all []*session.Transfer
	for range 4 {
		all = append(all, addTransfer(s, sess, c))
		c.Advance(time.Second)
	}
	for i, tr := range all {
		if _, ok := s.Transfer(sess, tr.ID); !ok {
			t.Errorf("running transfer %d was evicted", i)
		}
	}
}

// A Workflow that never reports an ending, like Bug in Workflow, is closed by
// its execution timeout; after that its transfer counts as finished.
func TestATransferPastItsWorkflowsLifetimeCountsAsFinished(t *testing.T) {
	limits := testLimits
	limits.MaxTransfersPerSession = 2
	s, c := newStore(limits)
	sess, _ := s.Resume("")
	stuck := addTransfer(s, sess, c)
	c.Advance(time.Second)
	running := addTransfer(s, sess, c)
	c.Advance(5 * time.Minute)

	addTransfer(s, sess, c)

	if _, ok := s.Transfer(sess, stuck.ID); ok {
		t.Error("the transfer past its Workflow's lifetime was kept")
	}
	if _, ok := s.Transfer(sess, running.ID); !ok {
		t.Error("the transfer still within its lifetime was evicted")
	}
}

func TestTheSweeperSweepsOnEveryTickAndStopsOnShutdown(t *testing.T) {
	s, c := newStore(testLimits)
	s.Resume("")
	ticks := make(chan time.Time)
	swept := make(chan [2]int)
	ctx, shutdown := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		s.RunSweeper(ctx, ticks, func(evicted, left int) { swept <- [2]int{evicted, left} })
	}()

	ticks <- c.Now()
	if got := <-swept; got != [2]int{0, 1} {
		t.Errorf("first sweep evicted %d and left %d, want 0 and 1", got[0], got[1])
	}
	c.Advance(31 * time.Minute)
	ticks <- c.Now()
	if got := <-swept; got != [2]int{1, 0} {
		t.Errorf("second sweep evicted %d and left %d, want 1 and 0", got[0], got[1])
	}

	shutdown()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("the sweeper didn't stop on shutdown")
	}
}
