package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/config"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/httpapi"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
)

// fakeTemporal records what the server asks Temporal to do.
type fakeTemporal struct {
	mu        sync.Mutex
	started   []httpapi.StartRequest
	attempted []httpapi.StartRequest // failed starts too
	startErr  error
	signals   []signal
	signalErr error
}

// signal is one Signal the server sent.
type signal struct{ workflowID, name string }

func (f *fakeTemporal) StartWorkflow(_ context.Context, req httpapi.StartRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.attempted = append(f.attempted, req)
	if f.startErr != nil {
		return "", f.startErr
	}
	f.started = append(f.started, req)
	return "run-1", nil
}

func (f *fakeTemporal) SignalWorkflow(_ context.Context, workflowID, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.signalErr != nil {
		return f.signalErr
	}
	f.signals = append(f.signals, signal{workflowID, name})
	return nil
}

func (f *fakeTemporal) sent() []signal {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]signal(nil), f.signals...)
}

func (f *fakeTemporal) failSignals(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signalErr = err
}

func (f *fakeTemporal) starts() []httpapi.StartRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]httpapi.StartRequest(nil), f.started...)
}

// app is one running server: its public and internal ports.
type app struct {
	t        *testing.T
	temporal *fakeTemporal
	public   *httptest.Server
	internal *httptest.Server
}

var spa = fstest.MapFS{
	"index.html":               {Data: []byte("<!doctype html><title>Banking demo</title>")},
	"assets/app.js":            {Data: []byte("console.log('app')")},
	"static/temporal-logo.svg": {Data: []byte("<svg/>")},
}

func testConfig() config.Config {
	cfg, err := config.Load(func(string) string { return "" })
	if err != nil {
		panic(err)
	}
	cfg.StreamIdleTimeout = 5 * time.Second
	cfg.BankDelay = 0
	return cfg
}

func newApp(t *testing.T) *app {
	return newAppWith(t, testConfig())
}

func newAppWith(t *testing.T, cfg config.Config) *app {
	t.Helper()
	temporal := &fakeTemporal{}
	srv := &httpapi.Server{
		Config:   cfg,
		Sessions: session.NewStore(cfg.Sessions),
		Temporal: temporal,
		SPA:      spa,
	}
	a := &app{t: t, temporal: temporal, public: httptest.NewServer(srv.Public()), internal: httptest.NewServer(srv.Internal())}
	t.Cleanup(a.public.Close)
	t.Cleanup(a.internal.Close)
	return a
}

// browser is an HTTP client with its own cookie jar, like a browser profile.
type browser struct {
	t      *testing.T
	base   string
	client *http.Client
}

func (a *app) browser() *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: a.t, base: a.public.URL, client: &http.Client{Jar: jar}}
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func (r response) json(t *testing.T, into any) {
	t.Helper()
	if err := json.Unmarshal(r.body, into); err != nil {
		t.Fatalf("response %q isn't JSON: %v", r.body, err)
	}
}

func do(t *testing.T, client *http.Client, method, url string, body any, header http.Header) response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, reader)
	for k, v := range header {
		req.Header[k] = v
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return readResponse(res)
}

func readResponse(res *http.Response) response {
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return response{status: res.StatusCode, header: res.Header, body: data}
}

func (b *browser) get(path string) response {
	return do(b.t, b.client, http.MethodGet, b.base+path, nil, nil)
}

func (b *browser) post(path string, body any) response {
	return do(b.t, b.client, http.MethodPost, b.base+path, body, nil)
}

func (b *browser) useScenario(scenario string) {
	b.t.Helper()
	if r := b.post("/api/settings", map[string]string{"scenario": scenario, "presentation_mode": "detailed"}); r.status != 200 {
		b.t.Fatalf("POST /api/settings: %d %s", r.status, r.body)
	}
}

type started struct {
	TransferID    string `json:"transfer_id"`
	Status        string `json:"status"`
	WorkflowID    string `json:"workflow_id"`
	RunID         string `json:"run_id"`
	TemporalUIURL string `json:"temporal_ui_url"`
}

var transferBody = map[string]any{"from_account": "ACC-001", "to_account": "ACC-002", "amount": 10}

func (b *browser) startTransfer() started {
	b.t.Helper()
	r := b.post("/api/transfers", transferBody)
	if r.status != 200 {
		b.t.Fatalf("POST /api/transfers: %d %s", r.status, r.body)
	}
	var s started
	r.json(b.t, &s)
	return s
}

// workerEvent posts a step update to the internal port, as an Activity does.
func (a *app) workerEvent(workflowID, step, status string) response {
	a.t.Helper()
	return do(a.t, http.DefaultClient, http.MethodPost, a.internal.URL+"/api/internal/events",
		map[string]any{"workflow_id": workflowID, "step": step, "status": status}, nil)
}

// sseEvent is one event read off a stream.
type sseEvent struct {
	id   string
	name string
	data string
}

// stream is an open event stream for one transfer.
type stream struct {
	t           *testing.T
	status      int
	contentType string
	events      chan sseEvent
	cancel      context.CancelFunc
}

func (b *browser) stream(transferID, lastEventID string) *stream {
	b.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, b.base+"/api/transfers/"+transferID+"/events", nil)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	res, err := b.client.Do(req)
	if err != nil {
		cancel()
		b.t.Fatalf("open stream: %v", err)
	}
	s := &stream{t: b.t, status: res.StatusCode, events: make(chan sseEvent, 64), cancel: cancel}
	b.t.Cleanup(cancel)
	s.contentType = res.Header.Get("Content-Type")
	go func() {
		defer res.Body.Close()
		parseSSE(res.Body, s.events)
	}()
	return s
}

func parseSSE(r io.Reader, out chan<- sseEvent) {
	defer close(out)
	buf := make([]byte, 0, 4096)
	chunk := make([]byte, 1024)
	var cur sseEvent
	for {
		n, err := r.Read(chunk)
		buf = append(buf, chunk[:n]...)
		for {
			i := bytes.IndexByte(buf, '\n')
			if i < 0 {
				break
			}
			line := string(buf[:i])
			buf = buf[i+1:]
			switch {
			case line == "":
				if cur.name != "" || cur.data != "" {
					out <- cur
				}
				cur = sseEvent{}
			case strings.HasPrefix(line, "id: "):
				cur.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				cur.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				cur.data = strings.TrimPrefix(line, "data: ")
			}
		}
		if err != nil {
			return
		}
	}
}

// next waits for the stream's next event.
func (s *stream) next() sseEvent {
	s.t.Helper()
	select {
	case e, ok := <-s.events:
		if !ok {
			s.t.Fatal("the stream closed")
		}
		return e
	case <-time.After(3 * time.Second):
		s.t.Fatal("no event within 3 s")
	}
	return sseEvent{}
}

// closed reports whether the server ended the stream.
func (s *stream) closed() bool {
	s.t.Helper()
	select {
	case _, ok := <-s.events:
		return !ok
	case <-time.After(3 * time.Second):
		return false
	}
}

// step decodes a transfer_update event's step and status.
func step(t *testing.T, e sseEvent) string {
	t.Helper()
	if e.name != "transfer_update" {
		t.Fatalf("expected transfer_update, got %q %s", e.name, e.data)
	}
	var ev struct {
		Step   string `json:"step"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(e.data), &ev); err != nil {
		t.Fatalf("event data %q: %v", e.data, err)
	}
	return ev.Step + "/" + ev.Status
}
