// Package session holds each browser's demo: its settings and its transfers.
//
// People using one deployment at once each get their own scenario, transfers
// and events, so they don't see or change each other's demo. The state lives in
// this process's memory, so the server runs as a single replica.
package session

import (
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
}

// Store is every live session, and an index of their transfers by Workflow ID
// for the Worker's callbacks. It is safe for concurrent use.
type Store struct {
	// Now is the clock; tests may replace it before first use.
	Now func() time.Time

	mu         sync.Mutex
	sessions   map[string]*Session
	byWorkflow map[string]*Transfer
}

// NewStore returns an empty Store.
func NewStore() *Store {
	return &Store{
		Now:        time.Now,
		sessions:   map[string]*Session{},
		byWorkflow: map[string]*Transfer{},
	}
}

// Resume returns the session with the given ID, or starts a new one when the
// ID is empty or wasn't minted by this Store: a browser can't choose its own
// session ID or carry one over from before a restart. started reports whether
// the session is new, so the caller knows to set the cookie.
func (s *Store) Resume(id string) (sess *Session, started bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	if sess, ok := s.sessions[id]; ok && id != "" {
		sess.lastSeen = now
		return sess, false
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

func (s *Store) clearLocked(sess *Session) {
	for id, t := range sess.transfers {
		delete(s.byWorkflow, t.WorkflowID)
		delete(sess.transfers, id)
	}
}

// AddTransfer records a transfer for the session and indexes it by Workflow ID.
func (s *Store) AddTransfer(sess *Session, t *Transfer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess.transfers[t.ID] = t
	s.byWorkflow[t.WorkflowID] = t
}

// RemoveTransfer forgets one of the session's transfers.
func (s *Store) RemoveTransfer(sess *Session, transferID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := sess.transfers[transferID]; ok {
		delete(s.byWorkflow, t.WorkflowID)
		delete(sess.transfers, transferID)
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
