package httpapi_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// approvalBody is what every SDK's Worker posts when a transfer starts waiting.
var approvalBody = map[string]any{
	"from_account": "ACC-001",
	"to_account":   "ACC-002",
	"amount":       10,
	"created_at":   "2026-12-07T10:00:00+00:00",
}

// registerApproval posts a pending approval to the internal port, as the
// RegisterApproval Activity does.
func (a *app) registerApproval(workflowID string) response {
	a.t.Helper()
	return do(a.t, http.DefaultClient, http.MethodPost, a.internal.URL+"/api/internal/pending-approvals/"+workflowID, approvalBody, nil)
}

type pendingApproval struct {
	TransferID  string  `json:"transfer_id"`
	FromAccount string  `json:"from_account"`
	ToAccount   string  `json:"to_account"`
	Amount      float64 `json:"amount"`
	CreatedAt   string  `json:"created_at"`
}

func (b *browser) pendingApprovals() []pendingApproval {
	b.t.Helper()
	r := b.get("/api/bank/pending-approvals")
	if r.status != 200 {
		b.t.Fatalf("GET /api/bank/pending-approvals: %d %s", r.status, r.body)
	}
	var list []pendingApproval
	r.json(b.t, &list)
	return list
}

func TestARegisteredApprovalIsPendingForItsOwnBrowserOnly(t *testing.T) {
	a := newApp(t)
	owner, other := a.browser(), a.browser()
	owner.useScenario("human_in_the_loop")
	other.useScenario("human_in_the_loop")
	transfer := owner.startTransfer()

	if r := a.registerApproval(transfer.WorkflowID); r.status != 200 {
		t.Fatalf("register: %d %s", r.status, r.body)
	}

	want := pendingApproval{TransferID: transfer.TransferID, FromAccount: "ACC-001", ToAccount: "ACC-002", Amount: 10, CreatedAt: "2026-12-07T10:00:00+00:00"}
	if got := owner.pendingApprovals(); len(got) != 1 || got[0] != want {
		t.Errorf("owner's pending approvals = %+v, want [%+v]", got, want)
	}
	if got := other.pendingApprovals(); len(got) != 0 {
		t.Errorf("another browser's pending approvals = %+v, want none", got)
	}
}

// detail decodes a transfer_update event's detail.
func detail(t *testing.T, e sseEvent) string {
	t.Helper()
	var ev struct {
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal([]byte(e.data), &ev); err != nil {
		t.Fatalf("event data %q: %v", e.data, err)
	}
	return ev.Detail
}

func TestApproveSignalsTheWorkflowAndCompletesTheApprovalStep(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	b.useScenario("human_in_the_loop")
	transfer := b.startTransfer()
	a.registerApproval(transfer.WorkflowID)
	s := b.stream(transfer.TransferID, "")

	r := b.post("/api/bank/approve/"+transfer.TransferID, nil)
	if r.status != 200 {
		t.Fatalf("approve: %d %s", r.status, r.body)
	}
	var body map[string]string
	r.json(t, &body)
	if body["status"] != "approved" || body["transfer_id"] != transfer.TransferID {
		t.Errorf("approve response = %v", body)
	}

	if got := a.temporal.sent(); len(got) != 1 || got[0] != (signal{transfer.WorkflowID, "approveTransfer"}) {
		t.Errorf("Signals sent = %+v, want one approveTransfer to %s", got, transfer.WorkflowID)
	}
	e := s.next()
	if got := step(t, e); got != "approval_wait/completed" {
		t.Errorf("stream got %s, want approval_wait/completed", got)
	}
	if got := detail(t, e); got != "Transfer approved by bank operations" {
		t.Errorf("detail = %q", got)
	}
	if got := b.pendingApprovals(); len(got) != 0 {
		t.Errorf("pending approvals after approve = %+v, want none", got)
	}
	if r := b.post("/api/bank/approve/"+transfer.TransferID, nil); r.status != 404 {
		t.Errorf("second approve: %d, want 404", r.status)
	}
}

func TestAnotherBrowsersDecisionIsA404(t *testing.T) {
	a := newApp(t)
	owner, other := a.browser(), a.browser()
	owner.useScenario("human_in_the_loop")
	transfer := owner.startTransfer()
	a.registerApproval(transfer.WorkflowID)

	for _, decision := range []string{"approve", "deny"} {
		r := other.post("/api/bank/"+decision+"/"+transfer.TransferID, nil)
		var body map[string]string
		r.json(t, &body)
		if r.status != 404 || body["detail"] != "No pending approval for this transfer" {
			t.Errorf("another browser's %s: %d %s, want 404", decision, r.status, r.body)
		}
	}
	if got := a.temporal.sent(); len(got) != 0 {
		t.Errorf("Signals sent = %+v, want none", got)
	}
	if got := owner.pendingApprovals(); len(got) != 1 {
		t.Errorf("owner's pending approvals = %+v, want the transfer still pending", got)
	}
}

func TestDenySignalsTheWorkflowToStop(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	b.useScenario("human_in_the_loop")
	transfer := b.startTransfer()
	a.registerApproval(transfer.WorkflowID)
	s := b.stream(transfer.TransferID, "")

	r := b.post("/api/bank/deny/"+transfer.TransferID, nil)
	if r.status != 200 {
		t.Fatalf("deny: %d %s", r.status, r.body)
	}
	var body map[string]string
	r.json(t, &body)
	if body["status"] != "denied" || body["transfer_id"] != transfer.TransferID {
		t.Errorf("deny response = %v", body)
	}
	e := s.next()
	if got := step(t, e); got != "approval_wait/failed" {
		t.Errorf("stream got %s, want approval_wait/failed", got)
	}
	if got := detail(t, e); got != "Transfer denied by bank operations" {
		t.Errorf("detail = %q", got)
	}
	if done := s.next(); done.name != "transfer_complete" || !strings.Contains(done.data, `"failed"`) {
		t.Errorf("after the denial the stream got %s %s, want transfer_complete failed", done.name, done.data)
	}
	if got := a.temporal.sent(); len(got) != 1 || got[0] != (signal{transfer.WorkflowID, "denyTransfer"}) {
		t.Errorf("Signals sent = %+v, want one denyTransfer to %s", got, transfer.WorkflowID)
	}
	if got := b.pendingApprovals(); len(got) != 0 {
		t.Errorf("pending approvals after deny = %+v, want none", got)
	}
}

func TestTheWorkersRemovalClearsTheApproval(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	b.useScenario("human_in_the_loop")
	transfer := b.startTransfer()
	a.registerApproval(transfer.WorkflowID)

	// The Go Worker sends a literal JSON null; the others send no body.
	req, _ := http.NewRequest(http.MethodDelete, a.internal.URL+"/api/internal/pending-approvals/"+transfer.WorkflowID, strings.NewReader("null"))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("remove: %d", res.StatusCode)
	}
	if got := b.pendingApprovals(); len(got) != 0 {
		t.Errorf("pending approvals after the Worker's removal = %+v, want none", got)
	}
	if r := b.post("/api/bank/approve/"+transfer.TransferID, nil); r.status != 404 {
		t.Errorf("approve after removal: %d, want 404", r.status)
	}
}

func TestTheApprovalCallbacksArentOnThePublicPort(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	b.useScenario("human_in_the_loop")
	transfer := b.startTransfer()
	path := a.public.URL + "/api/internal/pending-approvals/" + transfer.WorkflowID

	if r := do(t, http.DefaultClient, http.MethodPost, path, approvalBody, nil); r.status != 404 {
		t.Errorf("register on the public port: %d, want 404", r.status)
	}
	if got := b.pendingApprovals(); len(got) != 0 {
		t.Fatalf("pending approvals after a public-port register = %+v, want none", got)
	}

	a.registerApproval(transfer.WorkflowID)
	if r := do(t, http.DefaultClient, http.MethodDelete, path, nil, nil); r.status != 404 {
		t.Errorf("remove on the public port: %d, want 404", r.status)
	}
	if got := b.pendingApprovals(); len(got) != 1 {
		t.Errorf("pending approvals after a public-port remove = %+v, want the transfer still pending", got)
	}
}

func TestARegisterForAnUnknownWorkflowIsIgnored(t *testing.T) {
	a := newApp(t)
	r := a.registerApproval("transfer-unknown")
	var body map[string]string
	r.json(t, &body)
	if r.status != 200 || body["status"] != "ignored" {
		t.Errorf("register for an unknown Workflow: %d %s, want 200 ignored", r.status, r.body)
	}
}

func TestAFailedSignalLeavesTheApprovalPending(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	b.useScenario("human_in_the_loop")
	transfer := b.startTransfer()
	a.registerApproval(transfer.WorkflowID)
	a.temporal.failSignals(errors.New("Temporal is unreachable"))

	for _, decision := range []string{"approve", "deny"} {
		if r := b.post("/api/bank/"+decision+"/"+transfer.TransferID, nil); r.status != 500 {
			t.Errorf("%s with a failing Signal: %d, want 500", decision, r.status)
		}
	}
	if got := b.pendingApprovals(); len(got) != 1 {
		t.Errorf("pending approvals = %+v, want the transfer still pending", got)
	}
}
