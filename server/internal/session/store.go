// Package session holds each browser's demo: its settings and its transfers.
//
// People using one deployment at once each get their own scenario, transfers
// and events, so they don't see or change each other's demo. The state lives in
// this process's memory, so the server runs as a single replica.
package session

import (
	"container/list"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"sync"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/eventlog"
)

// Settings is a browser's choice of scenario and presentation.
type Settings struct {
	Scenario         string `json:"scenario"`
	PresentationMode string `json:"presentation_mode"`
}

// DefaultSettings is what a new browser starts with.
var DefaultSettings = Settings{Scenario: "happy_path", PresentationMode: "detailed"}

// Transfer is one money transfer a browser started, and the step updates its
// Workflow has reported.
type Transfer struct {
	ID           string
	WorkflowID   string
	FromAccount  string
	ToAccount    string
	Amount       float64
	Scenario     string
	WorkflowType string
	CreatedAt    time.Time
	Events       *eventlog.Log

	// pendingApproval is what the Worker registered while the transfer waits
	// for a bank employee, or nil. Guarded by the Store's mutex.
	pendingApproval map[string]any
}

// Session is one browser's demo. Read and change it through the Store.
type Session struct {
	// ID is the cookie value. Never log it or put it in a Workflow ID; use Tag.
	ID string
	// Tag labels the session without revealing its ID, for Workflow IDs.
	Tag string

	settings  Settings
	transfers map[string]*Transfer
	lastSeen  time.Time
	evicted   bool
	// byIdle is the session's place in Store.byIdle.
	byIdle *list.Element
}

// Limits bound the memory sessions use.
type Limits struct {
	// SessionTTL is how long a session lasts without a request before Sweep
	// evicts it.
	SessionTTL time.Duration
	// MaxSessions is the most sessions held at once.
	MaxSessions int
	// MaxTransfersPerSession is the most transfers a session keeps.
	MaxTransfersPerSession int
	// TransferLifetime is how long a transfer's Workflow can run; a transfer
	// this old has finished whatever its events say.
	TransferLifetime time.Duration
}

// DefaultLimits are the limits a new Store starts with.
var DefaultLimits = Limits{
	SessionTTL:             30 * time.Minute,
	MaxSessions:            5000,
	MaxTransfersPerSession: 20,
	TransferLifetime:       5 * time.Minute,
}

// Store is every live session, and an index of their transfers by Workflow ID
// for the Worker's callbacks. It is safe for concurrent use.
type Store struct {
	// Now is the clock; tests may replace it before first use.
	Now func() time.Time
	// Limits bound the store; set them before first use.
	Limits Limits

	mu         sync.Mutex
	sessions   map[string]*Session
	byWorkflow map[string]*Transfer
	// byIdle orders the sessions from the most recently seen (front) to the
	// most idle (back).
	byIdle *list.List
}

// NewStore returns an empty Store.
func NewStore() *Store {
	return &Store{
		Now:        time.Now,
		Limits:     DefaultLimits,
		sessions:   map[string]*Session{},
		byWorkflow: map[string]*Transfer{},
		byIdle:     list.New(),
	}
}

// Resume returns the session with the given ID, or starts a new one when the
// ID is empty or wasn't minted by this Store: a browser can't choose its own
// session ID or carry one over from before a restart. started reports whether
// the session is new, so the caller knows to set the cookie. At
// Limits.MaxSessions a new session evicts the most idle one, so a flood of new
// visitors can't grow memory and doesn't lock out the next real one.
func (s *Store) Resume(id string) (sess *Session, started bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	if sess, ok := s.sessions[id]; ok && id != "" {
		sess.lastSeen = now
		s.byIdle.MoveToFront(sess.byIdle)
		return sess, false
	}
	for len(s.sessions) >= max(s.Limits.MaxSessions, 1) {
		s.evictLocked(s.byIdle.Back().Value.(*Session))
	}
	newID := mintID()
	sum := sha256.Sum256([]byte(newID))
	sess = &Session{
		ID:        newID,
		Tag:       hex.EncodeToString(sum[:])[:8],
		settings:  DefaultSettings,
		transfers: map[string]*Transfer{},
		lastSeen:  now,
	}
	s.sessions[newID] = sess
	sess.byIdle = s.byIdle.PushFront(sess)
	return sess, true
}

// mintID returns 32 random bytes as unpadded URL-safe base64 (43 characters).
func mintID() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// Settings returns the session's settings.
func (s *Store) Settings(sess *Session) Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sess.settings
}

// SetSettings changes the session's settings and forgets its transfers, as a
// new scenario starts a fresh demo.
func (s *Store) SetSettings(sess *Session, settings Settings) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess.settings = settings
	s.clearLocked(sess)
}

// Clear forgets the session's transfers. Their Workflows keep running in
// Temporal; the Worker's further updates for them are ignored.
func (s *Store) Clear(sess *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearLocked(sess)
}

// clearLocked forgets the session's transfers and closes their event streams.
func (s *Store) clearLocked(sess *Session) {
	for id, t := range sess.transfers {
		s.forgetLocked(sess, id, t)
	}
}

func (s *Store) forgetLocked(sess *Session, id string, t *Transfer) {
	if s.byWorkflow[t.WorkflowID] == t {
		delete(s.byWorkflow, t.WorkflowID)
	}
	delete(sess.transfers, id)
	t.Events.Close()
}

// evictLocked forgets the session and everything it owns.
func (s *Store) evictLocked(sess *Session) {
	s.clearLocked(sess)
	delete(s.sessions, sess.ID)
	s.byIdle.Remove(sess.byIdle)
	sess.evicted = true
}

// Sweep evicts every session that has had no request for Limits.SessionTTL.
// It returns how many it evicted and how many are left.
func (s *Store) Sweep() (evicted, left int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := s.Now().Add(-s.Limits.SessionTTL)
	for e := s.byIdle.Back(); e != nil; e = s.byIdle.Back() {
		sess := e.Value.(*Session)
		if sess.lastSeen.After(cutoff) {
			break
		}
		s.evictLocked(sess)
		evicted++
	}
	return evicted, len(s.sessions)
}

// RunSweeper calls Sweep on every tick, and report with what it did, until
// ctx is done. Run it in its own goroutine; it returns once ctx is done.
func (s *Store) RunSweeper(ctx context.Context, ticks <-chan time.Time, report func(evicted, left int)) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			evicted, left := s.Sweep()
			if report != nil {
				report(evicted, left)
			}
		}
	}
}

// IndexedTransfers reports how many transfers the Workflow ID index holds,
// across every session.
func (s *Store) IndexedTransfers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.byWorkflow)
}

// Len reports how many sessions the store holds.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// AddTransfer records a transfer for the session and indexes it by Workflow ID.
// Past Limits.MaxTransfersPerSession it evicts the session's oldest finished
// transfer. A running transfer is never evicted, so a session whose transfers
// are all running goes over the cap until one finishes; a transfer counts as
// finished once its events say so or it is Limits.TransferLifetime old.
//
// A session that was evicted after the caller resumed it keeps the transfer
// only for the rest of that request: it isn't indexed, so it can't outlive the
// session.
func (s *Store) AddTransfer(sess *Session, t *Transfer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess.transfers[t.ID] = t
	if sess.evicted {
		return
	}
	s.byWorkflow[t.WorkflowID] = t
	for len(sess.transfers) > max(s.Limits.MaxTransfersPerSession, 1) {
		oldest := s.oldestFinishedLocked(sess)
		if oldest == nil {
			return
		}
		s.forgetLocked(sess, oldest.ID, oldest)
	}
}

func (s *Store) oldestFinishedLocked(sess *Session) *Transfer {
	expired := s.Now().Add(-s.Limits.TransferLifetime)
	var oldest *Transfer
	for _, t := range sess.transfers {
		if !t.Events.Ended() && t.CreatedAt.After(expired) {
			continue // still running
		}
		if oldest == nil || t.CreatedAt.Before(oldest.CreatedAt) {
			oldest = t
		}
	}
	return oldest
}

// RemoveTransfer forgets one of the session's transfers.
func (s *Store) RemoveTransfer(sess *Session, transferID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := sess.transfers[transferID]; ok {
		s.forgetLocked(sess, transferID, t)
	}
}

// Transfer returns one of the session's own transfers. Another session's
// transfer isn't found.
func (s *Store) Transfer(sess *Session, transferID string) (*Transfer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := sess.transfers[transferID]
	return t, ok
}

// TransferForWorkflow returns the transfer a Worker is reporting on, whichever
// session owns it.
func (s *Store) TransferForWorkflow(workflowID string) (*Transfer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.byWorkflow[workflowID]
	return t, ok
}
