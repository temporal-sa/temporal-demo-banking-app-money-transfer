package httpapi

import (
	"testing"
	"time"
)

func TestAnIdleBugQueueStopsAndFreesItsPlace(t *testing.T) {
	b := newBugWorkers(1, 6*time.Minute)
	start := time.Now()
	b.use("q-alice", "wf-alice", start)

	if b.use("q-bob", "wf-bob", start.Add(5*time.Minute)) {
		t.Fatal("bob got a place while alice's queue was active")
	}
	if got := b.active(start.Add(6*time.Minute + time.Second)); len(got) != 0 {
		t.Errorf("alice's idle queue is still active: %v", got)
	}
	if !b.use("q-bob", "wf-bob", start.Add(7*time.Minute)) {
		t.Error("bob didn't get the place alice's idle queue freed")
	}
}

func TestADeployKeepsTheQueueActive(t *testing.T) {
	b := newBugWorkers(1, 6*time.Minute)
	start := time.Now()
	b.use("q", "wf", start)
	b.deploy("q", start.Add(5*time.Minute))

	if got := b.active(start.Add(8 * time.Minute)); len(got) != 1 || got[0].Version != "v2" {
		t.Errorf("after a deploy at 5 min, at 8 min: %v", got)
	}
}
