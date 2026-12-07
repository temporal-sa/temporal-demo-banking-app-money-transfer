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
}

// New returns an empty Log.
func New() *Log {
	return &Log{changed: make(chan struct{})}
}

// Append adds an event and wakes every reader waiting on Since. It returns the
// event's ID.
func (l *Log) Append(e Event) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	id := len(l.entries) + 1
	l.entries = append(l.entries, Entry{ID: id, Event: e})
	close(l.changed)
	l.changed = make(chan struct{})
	return id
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

// Len reports how many events the log holds.
func (l *Log) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}
