package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestUnknownPathsGetTheSPA(t *testing.T) {
	b := newApp(t).browser()

	for _, path := range []string{"/", "/transfers/abc", "/bank-operations"} {
		r := b.get(path)
		if r.status != 200 || !strings.Contains(string(r.body), "<title>Banking demo</title>") {
			t.Errorf("GET %s: %d %q, want the SPA's index.html", path, r.status, r.body)
		}
	}
	if r := b.get("/assets/app.js"); r.status != 200 || string(r.body) != "console.log('app')" {
		t.Errorf("GET /assets/app.js: %d %q, want the asset", r.status, r.body)
	}
	if r := b.get("/static/temporal-logo.svg"); r.status != 200 || string(r.body) != "<svg/>" {
		t.Errorf("GET /static/temporal-logo.svg: %d %q", r.status, r.body)
	}
}

func TestUnknownAPIPathsGetAJSON404(t *testing.T) {
	b := newApp(t).browser()

	for _, path := range []string{"/api/nope", "/api/transfers/abc/nope"} {
		r := b.get(path)
		if r.status != 404 || !strings.HasPrefix(r.header.Get("Content-Type"), "application/json") {
			t.Errorf("GET %s: %d %s %q, want a JSON 404", path, r.status, r.header.Get("Content-Type"), r.body)
			continue
		}
		var body map[string]string
		r.json(t, &body)
		if body["detail"] != "Not Found" {
			t.Errorf("GET %s: body %q", path, r.body)
		}
	}
}

func TestThePublicPortHasNoInternalRoutes(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	transfer := b.startTransfer()

	for _, path := range []string{"/api/internal/events", "/api/internal/pending-approvals/" + transfer.WorkflowID, "/api/internal/anything"} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			r := do(t, http.DefaultClient, method, a.public.URL+path,
				map[string]any{"workflow_id": transfer.WorkflowID, "step": "validate", "status": "running"}, nil)
			if r.status != 404 {
				t.Errorf("%s %s on the public port: %d, want 404", method, path, r.status)
			}
		}
	}
	// The event the attempts above carried never reached the transfer.
	s := b.stream(transfer.TransferID, "")
	a.workerEvent(transfer.WorkflowID, "validate", "completed")
	if got := step(t, s.next()); got != "validate/completed" {
		t.Errorf("first event on the stream is %s, want only the internal port's validate/completed", got)
	}
}

func TestTheInternalPortServesOnlyInternalRoutes(t *testing.T) {
	a := newApp(t)

	for _, path := range []string{"/", "/api/health", "/api/settings", "/api/accounts", "/index.html"} {
		r := do(t, http.DefaultClient, http.MethodGet, a.internal.URL+path, nil, nil)
		if r.status != 404 {
			t.Errorf("GET %s on the internal port: %d, want 404", path, r.status)
		}
	}
	r := a.workerEvent("transfer-unknown", "validate", "running")
	if r.status != 200 {
		t.Fatalf("POST /api/internal/events: %d %s", r.status, r.body)
	}
	var body map[string]string
	r.json(t, &body)
	if body["status"] != "ignored" {
		t.Errorf("an event for an unknown Workflow: %q, want ignored", r.body)
	}
}
