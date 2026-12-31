package httpapi_test

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/httpapi"
)

func TestANewBrowserStartsOnHappyPathWhateverOthersChose(t *testing.T) {
	a := newApp(t)
	alice, bob := a.browser(), a.browser()
	alice.useScenario("api_downtime")

	var settings map[string]string
	alice.get("/api/settings").json(t, &settings)
	if settings["scenario"] != "api_downtime" {
		t.Errorf("alice's scenario is %q", settings["scenario"])
	}
	bob.get("/api/settings").json(t, &settings)
	if settings["scenario"] != "happy_path" || settings["presentation_mode"] != "detailed" {
		t.Errorf("bob's settings are %v, want the defaults", settings)
	}
}

func TestEachBrowserStartsItsOwnScenario(t *testing.T) {
	a := newApp(t)
	alice, bob := a.browser(), a.browser()
	alice.useScenario("bug_in_workflow")
	alice.startTransfer()
	bob.startTransfer()

	starts := a.temporal.starts()
	if len(starts) != 2 || starts[0].WorkflowType != "AccountTransferWorkflowRecoverableFailure" || starts[1].WorkflowType != "AccountTransferWorkflow" {
		t.Fatalf("started %+v", starts)
	}
}

func TestTwoBrowsersCantReadOrStreamEachOthersTransfers(t *testing.T) {
	a := newApp(t)
	alice, bob := a.browser(), a.browser()
	transfer := alice.startTransfer()

	if r := alice.get("/api/transfers/" + transfer.TransferID); r.status != 200 {
		t.Fatalf("alice can't read her own transfer: %d", r.status)
	}
	if r := bob.get("/api/transfers/" + transfer.TransferID); r.status != 404 {
		t.Errorf("bob read alice's transfer: %d %s", r.status, r.body)
	}
	if s := bob.stream(transfer.TransferID, ""); s.status != 404 {
		t.Errorf("bob streamed alice's transfer: %d", s.status)
	}
}

func TestASessionIDTheServerDidntMintGetsAFreshSession(t *testing.T) {
	a := newApp(t)
	header := http.Header{"Cookie": {httpapi.SessionCookie + "=chosen-by-the-browser"}}

	r := do(t, http.DefaultClient, http.MethodGet, a.public.URL+"/api/settings", nil, header)

	cookie := sessionCookie(t, r)
	if cookie.Value == "chosen-by-the-browser" || len(cookie.Value) != 43 {
		t.Errorf("the server kept or minted a weak session ID: %q", cookie.Value)
	}
	var settings map[string]string
	r.json(t, &settings)
	if settings["scenario"] != "happy_path" {
		t.Errorf("a fresh session has scenario %q", settings["scenario"])
	}
}

func TestAResumedSessionIsntSetAgain(t *testing.T) {
	b := newApp(t).browser()
	b.get("/api/settings")

	if r := b.get("/api/settings"); r.header.Get("Set-Cookie") != "" {
		t.Errorf("the cookie was set again: %s", r.header.Get("Set-Cookie"))
	}
}

func TestTheSessionCookieLastsForTheBrowserSessionAndHidesFromScripts(t *testing.T) {
	a := newApp(t)
	r := do(t, http.DefaultClient, http.MethodGet, a.public.URL+"/api/settings", nil, nil)

	c := sessionCookie(t, r)
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Errorf("cookie flags: %s", r.header.Get("Set-Cookie"))
	}
	if c.MaxAge != 0 || !c.Expires.IsZero() || c.Secure {
		t.Errorf("cookie should be a non-Secure browser-session cookie over HTTP: %s", r.header.Get("Set-Cookie"))
	}
}

func TestTheCookieIsSecureBehindAnHTTPSIngress(t *testing.T) {
	a := newApp(t)
	r := do(t, http.DefaultClient, http.MethodGet, a.public.URL+"/api/settings", nil,
		http.Header{"X-Forwarded-Proto": {"https"}})

	if !sessionCookie(t, r).Secure {
		t.Errorf("cookie isn't Secure: %s", r.header.Get("Set-Cookie"))
	}
}

func TestPublicDataNeedsNoSession(t *testing.T) {
	a := newApp(t)
	for _, path := range []string{"/api/health", "/api/accounts", "/api/temporal-ui"} {
		r := do(t, http.DefaultClient, http.MethodGet, a.public.URL+path, nil, nil)
		if r.status != 200 || r.header.Get("Set-Cookie") != "" {
			t.Errorf("GET %s: %d, Set-Cookie %q", path, r.status, r.header.Get("Set-Cookie"))
		}
	}
}

func TestChangingScenarioForgetsOnlyThatBrowsersTransfers(t *testing.T) {
	a := newApp(t)
	alice, bob := a.browser(), a.browser()
	alices, bobs := alice.startTransfer(), bob.startTransfer()

	alice.useScenario("invalid_account")

	if r := alice.get("/api/transfers/" + alices.TransferID); r.status != 404 {
		t.Errorf("alice's old transfer is still there: %d", r.status)
	}
	if r := a.workerEvent(alices.WorkflowID, "validate", "running"); !strings.Contains(string(r.body), "ignored") {
		t.Errorf("an update for alice's forgotten transfer was %s", r.body)
	}
	if r := bob.get("/api/transfers/" + bobs.TransferID); r.status != 200 {
		t.Errorf("bob's transfer went too: %d", r.status)
	}
}

func TestResetForgetsTheBrowsersTransfersButKeepsItsScenario(t *testing.T) {
	b := newApp(t).browser()
	b.useScenario("api_downtime")
	transfer := b.startTransfer()

	if r := b.post("/api/reset", nil); r.status != 200 {
		t.Fatalf("reset: %d", r.status)
	}
	if r := b.get("/api/transfers/" + transfer.TransferID); r.status != 404 {
		t.Errorf("the transfer survived a reset: %d", r.status)
	}
	var settings map[string]string
	b.get("/api/settings").json(t, &settings)
	if settings["scenario"] != "api_downtime" {
		t.Errorf("reset changed the scenario to %q", settings["scenario"])
	}
}

func TestATransferStartsItsWorkflowWithAFullUUIDAndAnExecutionTimeout(t *testing.T) {
	cfg := testConfig()
	cfg.TaskQueue = "MoneyTransfer-ws42"
	cfg.WorkflowExecutionTimeout = 90 * time.Second
	a := newAppWith(t, cfg)
	b := a.browser()

	transfer := b.startTransfer()

	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	if !uuid.MatchString(transfer.TransferID) {
		t.Errorf("transfer ID %q isn't a full UUID", transfer.TransferID)
	}
	workflowID := regexp.MustCompile(`^transfer-MoneyTransfer-ws42-[0-9a-f]{8}-` + regexp.QuoteMeta(transfer.TransferID) + `$`)
	if !workflowID.MatchString(transfer.WorkflowID) {
		t.Errorf("Workflow ID %q doesn't carry the Task Queue, a session tag and the transfer ID", transfer.WorkflowID)
	}
	starts := a.temporal.starts()
	if len(starts) != 1 {
		t.Fatalf("started %d Workflows", len(starts))
	}
	got := starts[0]
	want := httpapi.StartRequest{
		WorkflowID:       transfer.WorkflowID,
		WorkflowType:     "AccountTransferWorkflow",
		TaskQueue:        "MoneyTransfer-ws42",
		ExecutionTimeout: 90 * time.Second,
		Input:            httpapi.TransferInput{Amount: 10, FromAccount: "ACC-001", ToAccount: "ACC-002"},
	}
	if got != want {
		t.Errorf("started %+v, want %+v", got, want)
	}
	if transfer.Status != "accepted" || transfer.RunID != "run-1" ||
		transfer.TemporalUIURL != "http://localhost:8233/namespaces/default/workflows/"+transfer.WorkflowID+"/run-1/timeline" {
		t.Errorf("response %+v", transfer)
	}
}

func TestTheSessionIDStaysOutOfTheWorkflowID(t *testing.T) {
	a := newApp(t)
	r := do(t, http.DefaultClient, http.MethodPost, a.public.URL+"/api/transfers", transferBody, nil)
	var transfer started
	r.json(t, &transfer)

	if id := sessionCookie(t, r).Value; strings.Contains(transfer.WorkflowID, id) {
		t.Errorf("Workflow ID %q contains the session ID", transfer.WorkflowID)
	}
}

func TestAWorkflowStartThatFailsLeavesNoTransferBehind(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	a.temporal.startErr = errors.New("Temporal is unreachable")

	r := b.post("/api/transfers", transferBody)

	if r.status != 500 {
		t.Fatalf("a failed start returned %d %s", r.status, r.body)
	}
	failed := a.temporal.attempted[0]
	if r := a.workerEvent(failed.WorkflowID, "validate", "running"); !strings.Contains(string(r.body), "ignored") {
		t.Errorf("an update for the Workflow that never started was %s", r.body)
	}
	// The Workflow ID ends with the transfer ID, a 36-character UUID.
	transferID := failed.WorkflowID[len(failed.WorkflowID)-36:]
	if r := b.get("/api/transfers/" + transferID); r.status != 404 {
		t.Errorf("the transfer whose start failed is readable: %d %s", r.status, r.body)
	}
}

func TestAMissingOrMistypedTransferFieldIsA422(t *testing.T) {
	b := newApp(t).browser()
	for _, body := range []any{
		map[string]any{"from_account": "ACC-001", "to_account": "ACC-002"},
		map[string]any{"from_account": "ACC-001", "to_account": "ACC-002", "amount": "ten"},
		"not an object",
	} {
		if r := b.post("/api/transfers", body); r.status != 422 {
			t.Errorf("POST %v: %d, want 422", body, r.status)
		}
	}
}

func TestAnUnknownScenarioIsA422(t *testing.T) {
	b := newApp(t).browser()
	if r := b.post("/api/settings", map[string]string{"scenario": "nope"}); r.status != 422 {
		t.Errorf("unknown scenario: %d", r.status)
	}
}

func sessionCookie(t *testing.T, r response) *http.Cookie {
	t.Helper()
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == httpapi.SessionCookie {
			return c
		}
	}
	t.Fatalf("no %s cookie in %v", httpapi.SessionCookie, r.header)
	return nil
}

func TestTheTemporalUILinkShowsOnlyThatBrowsersTransfers(t *testing.T) {
	a := newApp(t)
	alice, bob := a.browser(), a.browser()
	alices, bobs := alice.startTransfer(), bob.startTransfer()

	prefixIn := func(b *browser) string {
		var body map[string]string
		b.get("/api/temporal-ui/mine").json(t, &body)
		u, err := url.Parse(body["workflows_url"])
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`^WorkflowId STARTS_WITH "([^"]+)"$`).FindStringSubmatch(u.Query().Get("query"))
		if m == nil {
			t.Fatalf("workflows_url %q has no Workflow ID filter", body["workflows_url"])
		}
		return m[1]
	}
	alicePrefix, bobPrefix := prefixIn(alice), prefixIn(bob)

	if !strings.HasPrefix(alices.WorkflowID, alicePrefix) || strings.HasPrefix(bobs.WorkflowID, alicePrefix) {
		t.Errorf("alice's filter %q: her transfer %q, bob's %q", alicePrefix, alices.WorkflowID, bobs.WorkflowID)
	}
	if !strings.HasPrefix(bobs.WorkflowID, bobPrefix) || strings.HasPrefix(alices.WorkflowID, bobPrefix) {
		t.Errorf("bob's filter %q: his transfer %q, alice's %q", bobPrefix, bobs.WorkflowID, alices.WorkflowID)
	}
}
