package eventlog_test

import (
	"testing"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/eventlog"
)

func steps(entries []eventlog.Entry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Event.Step)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestEveryReaderSeesEveryEvent(t *testing.T) {
	log := eventlog.New()
	log.Append(eventlog.Event{Step: "validate"})
	log.Append(eventlog.Event{Step: "withdraw"})

	first, _ := log.Since(0)
	second, _ := log.Since(0)

	want := []string{"validate", "withdraw"}
	if !equal(steps(first), want) || !equal(steps(second), want) {
		t.Fatalf("readers got %v and %v, want %v each", steps(first), steps(second), want)
	}
}

func TestReadingFromAnIDReturnsOnlyLaterEvents(t *testing.T) {
	log := eventlog.New()
	firstID := log.Append(eventlog.Event{Step: "validate"})
	log.Append(eventlog.Event{Step: "withdraw"})
	log.Append(eventlog.Event{Step: "deposit"})

	missed, _ := log.Since(firstID)

	if want := []string{"withdraw", "deposit"}; !equal(steps(missed), want) {
		t.Fatalf("got %v, want %v", steps(missed), want)
	}
	if missed[0].ID != firstID+1 {
		t.Fatalf("IDs aren't consecutive: %d after %d", missed[0].ID, firstID)
	}
}

func TestAWaitingReaderIsWokenByTheNextEvent(t *testing.T) {
	log := eventlog.New()
	pending, wake := log.Since(0)
	if len(pending) != 0 {
		t.Fatalf("an empty log returned %v", steps(pending))
	}

	go log.Append(eventlog.Event{Step: "validate"})

	select {
	case <-wake:
	case <-time.After(time.Second):
		t.Fatal("the reader wasn't woken")
	}
	if got, _ := log.Since(0); !equal(steps(got), []string{"validate"}) {
		t.Fatalf("got %v after waking", steps(got))
	}
}
