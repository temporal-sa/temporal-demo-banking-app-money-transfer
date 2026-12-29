// Package eventlog keeps one transfer's step updates, in order, for every
// browser tab that follows it.
//
// Nothing is consumed by reading: each reader asks for the events after the
// last ID it saw, so two tabs both get every event and a reconnect resumes
// where it left off.
package eventlog

import "sync"

// Event is a step update as the browser receives it, in the shape the
// frontend's TransferEvent type expects.
type Event struct {
	TransferID  string  `json:"transfer_id"`
	Step        string  `json:"step"`
	Status      string  `json:"status"`
	Attempt     int     `json:"attempt"`
	MaxAttempts int     `json:"max_attempts"`
	Error       *string `json:"error"`
	Detail      string  `json:"detail"`
	Timestamp   string  `json:"timestamp"`
}

// WorkflowStep and TimedOut make the update the server adds when a
// transfer's Workflow execution timeout closes it before any update ended it.
// No Worker sends that status.
const (
	WorkflowStep = "workflow"
	TimedOut     = "timed_out"
)

// FinalStatus reports whether the update ends the transfer, and how:
// completed, reversed, failed or timed_out.
func (e Event) FinalStatus() (string, bool) {
	switch {
	case e.Status == "completed" && e.Step == "send_notification_success":
		return "completed", true
	case e.Status == "completed" && e.Step == "undo_withdraw":
		// Compensation finished: the withdrawal was reversed.
		return "reversed", true
	case e.Status == "completed" && e.Step == "send_notification_failure":
		return "failed", true
	case e.Status == "failed" && e.Step == "validate":
		// Nothing was withdrawn yet, so there's nothing to compensate.
		return "failed", true
	case e.Status == "failed" && e.Step == "approval_wait":
		// Denied, or nobody approved in time: the Workflow fails with
		// ApprovalDenied or ApprovalTimeout before any money moved.
		return "failed", true
	case e.Status == TimedOut && e.Step == WorkflowStep:
		return TimedOut, true
	}
	return "", false
}

// Entry is an Event with its position in the log. IDs start at 1 and have no
// gaps, so 0 means "from the start".
type Entry struct {
	ID    int
	Event Event
}

// Log is an append-only, in-memory list of one transfer's events. It is safe
// for concurrent use.
type Log struct {
	mu      sync.Mutex
	entries []Entry
	// changed is closed, and replaced, on every Append.
	changed chan struct{}
	// done is closed by Close.
	done      chan struct{}
	closeOnce sync.Once
}

// New returns an empty Log.
func New() *Log {
	return &Log{changed: make(chan struct{}), done: make(chan struct{})}
}

// Close tells every reader the log is going away, as when its transfer is
// forgotten: a reader stops when Done is closed. Close may be called more than
// once, and Append still works afterwards, so a late update is harmless.
func (l *Log) Close() {
	l.closeOnce.Do(func() { close(l.done) })
}

// Done is closed when the log is closed.
func (l *Log) Done() <-chan struct{} {
	return l.done
}

// Append adds an event and wakes every reader waiting on Since. It returns the
// event's ID.
func (l *Log) Append(e Event) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.appendLocked(e)
}

func (l *Log) appendLocked(e Event) int {
	id := len(l.entries) + 1
	l.entries = append(l.entries, Entry{ID: id, Event: e})
	close(l.changed)
	l.changed = make(chan struct{})
	return id
}

// AppendUnlessEnded adds the event, as Append does, unless the log's last
// event already ends the transfer. It reports whether it added the event.
func (l *Log) AppendUnlessEnded(e Event) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.endedLocked() {
		return false
	}
	l.appendLocked(e)
	return true
}

// Since returns the entries after the given ID, and a channel that is closed
// when the next event is appended. A reader with nothing new waits on the
// channel, then calls Since again with the last ID it has.
func (l *Log) Since(after int) ([]Entry, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if after < 0 {
		after = 0
	}
	if after >= len(l.entries) {
		return nil, l.changed
	}
	out := make([]Entry, len(l.entries)-after)
	copy(out, l.entries[after:])
	return out, l.changed
}

// Ended reports whether the log's last event ends the transfer.
func (l *Log) Ended() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.endedLocked()
}

func (l *Log) endedLocked() bool {
	if len(l.entries) == 0 {
		return false
	}
	_, ended := l.entries[len(l.entries)-1].Event.FinalStatus()
	return ended
}

// Len reports how many events the log holds.
func (l *Log) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}
