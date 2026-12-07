package session_test

import (
	"testing"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
)

// A transfer the store forgets, however it forgets it, must leave its
// browser's pending approvals and be out of reach of the Worker's approval
// callbacks.
func TestAForgottenTransfersApprovalIsGone(t *testing.T) {
	cases := []struct {
		name   string
		forget func(s *session.Store, sess *session.Session, c *clock)
	}{
		{"idle sweep", func(s *session.Store, _ *session.Session, c *clock) {
			c.Advance(31 * time.Minute)
			s.Sweep()
		}},
		{"reset", func(s *session.Store, sess *session.Session, _ *clock) {
			s.Clear(sess)
		}},
		{"scenario change", func(s *session.Store, sess *session.Session, _ *clock) {
			s.SetSettings(sess, session.Settings{Scenario: "human_in_loop", PresentationMode: "detailed"})
		}},
		{"transfer cap", func(s *session.Store, sess *session.Session, c *clock) {
			// Past its Workflow's lifetime the waiting transfer counts as
			// finished, so the next transfer over the cap evicts it.
			c.Advance(6 * time.Minute)
			addTransfer(s, sess, c)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			limits := testLimits
			limits.MaxTransfersPerSession = 1
			s, c := newStore(limits)
			sess, _ := s.Resume("")
			tr := addTransfer(s, sess, c)
			if !s.RegisterApproval(tr.WorkflowID, map[string]any{"amount": 10.0}) {
				t.Fatal("the approval wasn't registered")
			}

			tc.forget(s, sess, c)

			if got := s.PendingApprovals(sess); len(got) != 0 {
				t.Errorf("%d pending approvals after the transfer was forgotten, want 0", len(got))
			}
			if _, ok := s.PendingTransfer(sess, tr.ID); ok {
				t.Error("the forgotten transfer can still be approved or denied")
			}
			if s.RegisterApproval(tr.WorkflowID, map[string]any{}) {
				t.Error("the Worker can still register an approval for the forgotten transfer")
			}
			s.RemoveApproval(tr.WorkflowID) // must not panic or revive it
			if got := s.PendingApprovals(sess); len(got) != 0 {
				t.Errorf("%d pending approvals after the Worker's removal, want 0", len(got))
			}
		})
	}
}
