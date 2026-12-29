package httpapi_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// bankCall posts a withdraw or deposit to the fake bank on the internal port,
// as the Withdraw and Deposit Activities do.
func (a *app) bankCall(op, workflowID string, attempt int) response {
	a.t.Helper()
	return do(a.t, http.DefaultClient, http.MethodPost, a.internal.URL+"/api/internal/bank/"+op+"/"+workflowID,
		map[string]any{"amount": 10, "attempt": attempt, "idempotency_key": workflowID + "-" + op}, nil)
}

// bankReply is what the fake bank answers.
type bankReply struct {
	Status         string `json:"status"`
	ConfirmationID string `json:"confirmation_id"`
	Detail         string `json:"detail"`
}

func TestTheBankAnswersPerScenario(t *testing.T) {
	type call struct {
		op      string
		attempt int
		status  int
		detail  string // the message the Activity reports when the call fails
	}
	// The UI and the RUNBOOK show these messages.
	const down, invalid = "Withdraw API unavailable", "Account is invalid"
	cases := []struct {
		scenario string
		calls    []call
	}{
		{"happy_path", []call{{"withdraw", 1, 200, ""}, {"deposit", 1, 200, ""}}},
		{"advanced_visibility", []call{{"withdraw", 1, 200, ""}, {"deposit", 1, 200, ""}}},
		{"human_in_the_loop", []call{{"withdraw", 1, 200, ""}, {"deposit", 1, 200, ""}}},
		{"bug_in_workflow", []call{{"withdraw", 1, 200, ""}, {"deposit", 1, 200, ""}}},
		{"api_downtime", []call{
			{"withdraw", 1, 503, down}, {"withdraw", 2, 503, down}, {"withdraw", 3, 503, down},
			{"withdraw", 4, 503, down}, {"withdraw", 5, 200, ""}, {"withdraw", 6, 200, ""}, {"deposit", 1, 200, ""},
		}},
		{"invalid_account", []call{
			{"withdraw", 1, 200, ""}, {"deposit", 1, 422, invalid}, {"deposit", 2, 422, invalid}, {"undo-withdraw", 1, 200, ""},
		}},
	}
	for _, c := range cases {
		t.Run(c.scenario, func(t *testing.T) {
			a := newApp(t)
			b := a.browser()
			b.useScenario(c.scenario)
			wf := b.startTransfer().WorkflowID
			for _, k := range c.calls {
				r := a.bankCall(k.op, wf, k.attempt)
				if r.status != k.status {
					t.Fatalf("%s attempt %d: %d %s, want %d", k.op, k.attempt, r.status, r.body, k.status)
				}
				var reply bankReply
				r.json(t, &reply)
				if k.status == 200 && reply.ConfirmationID == "" {
					t.Errorf("%s attempt %d: no confirmation ID in %s", k.op, k.attempt, r.body)
				}
				if reply.Detail != k.detail {
					t.Errorf("%s attempt %d: detail %q, want %q", k.op, k.attempt, reply.Detail, k.detail)
				}
			}
		})
	}
}

func TestARetryWithTheSameKeyGetsTheSameConfirmation(t *testing.T) {
	a := newApp(t)
	wf := a.browser().startTransfer().WorkflowID
	confirmation := func(op string, attempt int) string {
		var reply bankReply
		a.bankCall(op, wf, attempt).json(t, &reply)
		return reply.ConfirmationID
	}
	if first, retry := confirmation("withdraw", 1), confirmation("withdraw", 2); first != retry {
		t.Errorf("withdraw gave %s, then %s on retry", first, retry)
	}
	if withdraw, deposit := confirmation("withdraw", 1), confirmation("deposit", 1); withdraw == deposit {
		t.Errorf("withdraw and deposit both gave %s", withdraw)
	}
}

func TestTheBankWaitsBeforeItAnswers(t *testing.T) {
	cfg := testConfig()
	cfg.BankDelay = 50 * time.Millisecond
	a := newAppWith(t, cfg)
	wf := a.browser().startTransfer().WorkflowID
	start := time.Now()
	a.bankCall("withdraw", wf, 1)
	if took := time.Since(start); took < cfg.BankDelay {
		t.Errorf("answered after %v, want at least %v", took, cfg.BankDelay)
	}
}

func TestTwoBrowsersDontAffectEachOther(t *testing.T) {
	a := newApp(t)
	alice, bob := a.browser(), a.browser()
	alice.useScenario("api_downtime")
	aliceWF := alice.startTransfer().WorkflowID
	bobWF := bob.startTransfer().WorkflowID

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if r := a.bankCall("withdraw", aliceWF, 1); r.status != 503 {
				t.Errorf("alice's withdraw: %d, want 503", r.status)
			}
		}()
		go func() {
			defer wg.Done()
			if r := a.bankCall("withdraw", bobWF, 1); r.status != 200 {
				t.Errorf("bob's withdraw: %d, want 200", r.status)
			}
		}()
	}
	wg.Wait()
}

func TestAForgottenTransferSucceeds(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	b.useScenario("api_downtime")
	wf := b.startTransfer().WorkflowID
	// Switching scenario forgets the session's transfers; their Workflows keep running.
	b.useScenario("happy_path")

	for _, id := range []string{wf, "transfer-unknown"} {
		if r := a.bankCall("withdraw", id, 1); r.status != 200 {
			t.Errorf("withdraw for %s: %d %s, want 200", id, r.status, r.body)
		}
		if r := a.bankCall("deposit", id, 1); r.status != 200 {
			t.Errorf("deposit for %s: %d %s, want 200", id, r.status, r.body)
		}
	}
}

func TestABadBankRequestIsA422(t *testing.T) {
	a := newApp(t)
	wf := a.browser().startTransfer().WorkflowID
	url := a.internal.URL + "/api/internal/bank/withdraw/" + wf
	for name, body := range map[string]any{
		"not an object":   "withdraw",
		"no attempt":      map[string]any{"amount": 10},
		"attempt of zero": map[string]any{"amount": 10, "attempt": 0},
	} {
		if r := do(t, http.DefaultClient, http.MethodPost, url, body, nil); r.status != 422 {
			t.Errorf("%s: %d %s, want 422", name, r.status, r.body)
		}
	}
	res, err := http.Post(url, "application/json", strings.NewReader("{"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 422 {
		t.Errorf("invalid JSON: %d, want 422", res.StatusCode)
	}
}

func TestTheBankIsntOnThePublicPort(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	wf := b.startTransfer().WorkflowID
	for _, op := range []string{"withdraw", "deposit", "undo-withdraw"} {
		r := b.post("/api/internal/bank/"+op+"/"+wf, map[string]any{"amount": 10, "attempt": 1})
		if r.status != 404 {
			t.Errorf("public %s: %d, want 404", op, r.status)
		}
	}
}

func TestEachScenarioStartsItsWorkflowType(t *testing.T) {
	want := map[string]string{
		"happy_path":          "AccountTransferWorkflow",
		"advanced_visibility": "AccountTransferWorkflow",
		"human_in_the_loop":   "AccountTransferWorkflow",
		"api_downtime":        "AccountTransferWorkflow",
		"invalid_account":     "AccountTransferWorkflow",
		"bug_in_workflow":     "AccountTransferWorkflowRecoverableFailure",
	}
	for scenario, workflowType := range want {
		t.Run(scenario, func(t *testing.T) {
			a := newApp(t)
			b := a.browser()
			b.useScenario(scenario)
			b.startTransfer()
			if starts := a.temporal.starts(); len(starts) != 1 || starts[0].WorkflowType != workflowType {
				t.Fatalf("started %+v, want %s", starts, workflowType)
			}
		})
	}
}
