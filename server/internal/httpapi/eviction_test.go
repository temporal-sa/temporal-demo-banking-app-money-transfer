package httpapi_test

import "testing"

// Forgetting a transfer, whether by reset, a scenario change or the session
// being evicted, ends every stream open on it.
func TestForgettingATransferEndsItsOpenStreams(t *testing.T) {
	for name, forget := range map[string]func(*browser){
		"reset":           func(b *browser) { b.post("/api/reset", nil) },
		"scenario change": func(b *browser) { b.useScenario("api_downtime") },
	} {
		t.Run(name, func(t *testing.T) {
			a := newApp(t)
			b := a.browser()
			transfer := b.startTransfer()
			s := b.stream(transfer.TransferID, "")
			a.workerEvent(transfer.WorkflowID, "validate", "running")
			s.next()

			forget(b)

			if !s.closed() {
				t.Error("the stream stayed open after its transfer was forgotten")
			}
		})
	}
}
