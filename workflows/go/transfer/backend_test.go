package transfer

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// newCountingServer starts an API stand-in that answers every request with
// handler and counts the TCP connections the client opens to it.
func newCountingServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var connections atomic.Int32
	server := httptest.NewUnstartedServer(handler)
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	t.Cleanup(server.Close)
	return server, &connections
}

func TestConsecutiveCallbacksReuseOneConnection(t *testing.T) {
	// The API answers with a body. Closing one the client hasn't read to the
	// end makes it drop the connection instead of reusing it.
	body := `{"ok":true,"detail":"` + strings.Repeat("x", 64<<10) + `"}`
	server, connections := newCountingServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	backend := NewBackendClient(server.URL, nil)

	backend.Emit("transfer-1", Event{Step: "validate", Status: "running"})
	backend.RegisterApproval("transfer-1", Input{Amount: 10, FromAccount: "a", ToAccount: "b"})
	backend.RemoveApproval("transfer-1")
	backend.Emit("transfer-1", Event{Step: "validate", Status: "completed"})

	if got := connections.Load(); got != 1 {
		t.Fatalf("four consecutive callbacks opened %d connections, want 1", got)
	}
}

func TestConcurrentCallbacksKeepTheirConnectionsIdle(t *testing.T) {
	// Many Activities call back at once under load. Go's default keeps only two
	// idle connections per host, so a second burst would open new ones.
	const burst = 8
	var arrived sync.WaitGroup
	release := make(chan struct{})
	holding := atomic.Bool{}
	holding.Store(true)
	server, connections := newCountingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if holding.Load() {
			arrived.Done()
			<-release
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	backend := NewBackendClient(server.URL, nil)

	fire := func() {
		var done sync.WaitGroup
		for range burst {
			done.Add(1)
			go func() {
				defer done.Done()
				backend.Emit("transfer-1", Event{Step: "withdraw", Status: "running"})
			}()
		}
		done.Wait()
	}

	// Hold the first burst on the server so it needs eight connections at once.
	arrived.Add(burst)
	go func() {
		arrived.Wait()
		holding.Store(false)
		close(release)
	}()
	fire()
	fire()

	if got := connections.Load(); got != burst {
		t.Fatalf("two bursts of %d callbacks opened %d connections, want %d", burst, got, burst)
	}
}
