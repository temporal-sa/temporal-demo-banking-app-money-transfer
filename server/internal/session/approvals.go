package session

import "sort"

// The Human in the Loop scenario: a transfer's Workflow waits for a bank
// employee, and the Worker registers the wait here so the browser that started
// the transfer can see it and decide. Only that browser can.

// Approval is a transfer waiting for a bank employee, with what the Worker
// registered for it.
type Approval struct {
	Transfer *Transfer
	// Payload is the Worker's JSON object, kept as it was sent.
	Payload map[string]any
}

// RegisterApproval marks the transfer a Worker is reporting on as waiting for
// approval. It reports false when no session owns the Workflow.
func (s *Store) RegisterApproval(workflowID string, payload map[string]any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.byWorkflow[workflowID]
	if !ok {
		return false
	}
	if payload == nil {
		payload = map[string]any{}
	}
	t.pendingApproval = payload
	return true
}

// RemoveApproval clears a transfer's pending approval, by Workflow ID. A
// Workflow no session owns, or one not waiting, is left as it is.
func (s *Store) RemoveApproval(workflowID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.byWorkflow[workflowID]; ok {
		t.pendingApproval = nil
	}
}

// PendingApprovals returns the session's own transfers that are waiting for
// approval, oldest first.
func (s *Store) PendingApprovals(sess *Session) []Approval {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Approval
	for _, t := range sess.transfers {
		if t.pendingApproval != nil {
			out = append(out, Approval{Transfer: t, Payload: t.pendingApproval})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Transfer.CreatedAt.Before(out[j].Transfer.CreatedAt) })
	return out
}

// PendingTransfer returns one of the session's own transfers if it is waiting
// for approval. Another session's transfer isn't found.
func (s *Store) PendingTransfer(sess *Session, transferID string) (*Transfer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := sess.transfers[transferID]
	if !ok || t.pendingApproval == nil {
		return nil, false
	}
	return t, true
}

// ClearApproval takes the transfer off its browser's pending approvals, once a
// decision is made.
func (s *Store) ClearApproval(t *Transfer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.pendingApproval = nil
}
