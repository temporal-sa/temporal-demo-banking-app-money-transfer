package httpapi_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/config"
)

// postRaw sends a body exactly as given, for inputs json.Marshal can't make.
func (b *browser) postRaw(path, body string, header http.Header) response {
	b.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, b.base+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header[k] = v
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("POST %s: %v", path, err)
	}
	return readResponse(res)
}

// unthrottled lifts the transfer rate, for tests of what comes after it.
func unthrottled() config.Config {
	cfg := testConfig()
	cfg.Limits.TransferBurst = 100
	return cfg
}

func TestAnInvalidTransferIsA422AndStartsNoWorkflow(t *testing.T) {
	a := newAppWith(t, unthrottled())
	b := a.browser()

	for name, body := range map[string]string{
		"unknown from account":  `{"from_account":"ACC-123","to_account":"ACC-002","amount":10}`,
		"unknown to account":    `{"from_account":"ACC-001","to_account":"<script>","amount":10}`,
		"the same account":      `{"from_account":"ACC-001","to_account":"ACC-001","amount":10}`,
		"zero":                  `{"from_account":"ACC-001","to_account":"ACC-002","amount":0}`,
		"negative":              `{"from_account":"ACC-001","to_account":"ACC-002","amount":-5}`,
		"under a cent":          `{"from_account":"ACC-001","to_account":"ACC-002","amount":0.001}`,
		"huge":                  `{"from_account":"ACC-001","to_account":"ACC-002","amount":1000000.01}`,
		"beyond float64":        `{"from_account":"ACC-001","to_account":"ACC-002","amount":1e400}`,
		"NaN":                   `{"from_account":"ACC-001","to_account":"ACC-002","amount":NaN}`,
		"Infinity as a string":  `{"from_account":"ACC-001","to_account":"ACC-002","amount":"Infinity"}`,
		"amount missing":        `{"from_account":"ACC-001","to_account":"ACC-002"}`,
		"not an object":         `[1,2,3]`,
		"trailing second value": `{"from_account":"ACC-001","to_account":"ACC-002","amount":10} {"x":1}`,
	} {
		r := b.postRaw("/api/transfers", body, nil)
		if r.status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s, want 422", name, r.status, r.body)
			continue
		}
		var detail map[string]string
		r.json(t, &detail)
		if detail["detail"] == "" {
			t.Errorf("%s: body %s has no detail", name, r.body)
		}
	}
	if n := len(a.temporal.starts()); n != 0 {
		t.Errorf("%d Workflows started for invalid transfers", n)
	}
}

func TestAnOversizedBodyIsA413(t *testing.T) {
	a := newApp(t)
	b := a.browser()
	// Valid JSON, padded past the 4 KiB default with whitespace.
	big := `{"from_account":"ACC-001","to_account":"ACC-002","amount":10` + strings.Repeat(" ", 4096) + `}`

	for _, path := range []string{"/api/transfers", "/api/settings"} {
		if r := b.postRaw(path, big, nil); r.status != http.StatusRequestEntityTooLarge {
			t.Errorf("POST %s with %d bytes: %d %s, want 413", path, len(big), r.status, r.body)
		}
	}
	// Without a Content-Length, the cap applies as the body is read.
	req, _ := http.NewRequest(http.MethodPost, a.public.URL+"/api/transfers", io.MultiReader(strings.NewReader(big)))
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = -1
	res, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if r := readResponse(res); r.status != http.StatusRequestEntityTooLarge {
		t.Errorf("chunked POST /api/transfers: %d %s, want 413", r.status, r.body)
	}
	if n := len(a.temporal.starts()); n != 0 {
		t.Errorf("%d Workflows started for oversized bodies", n)
	}
}

// behindIngress configures the app as it runs on the platform: the TCP peer
// (here every test client, on loopback) is the trusted ingress, and the client
// IP is the rightmost X-Forwarded-For entry it sets.
func behindIngress(cfg config.Config) config.Config {
	cfg.Limits.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	return cfg
}

func from(ip string) http.Header {
	return http.Header{"X-Forwarded-For": {ip}}
}

func retryAfter(t *testing.T, r response) int {
	t.Helper()
	secs, err := strconv.Atoi(r.header.Get("Retry-After"))
	if err != nil || secs < 1 {
		t.Fatalf("Retry-After %q, want a whole number of seconds", r.header.Get("Retry-After"))
	}
	return secs
}

func TestTransferStartsOverTheRateAre429sPerClientIP(t *testing.T) {
	cfg := behindIngress(testConfig())
	cfg.Limits.MaxOpenTransfersPerSession = 100 // only the rate is under test
	a := newAppWith(t, cfg)
	b := a.browser()
	body := `{"from_account":"ACC-001","to_account":"ACC-002","amount":10}`

	// The default burst of 5 goes through at once...
	for i := range 5 {
		if r := b.postRaw("/api/transfers", body, from("203.0.113.7")); r.status != 200 {
			t.Fatalf("transfer %d within the burst: %d %s", i+1, r.status, r.body)
		}
	}
	// ...the sixth is refused, with when to try again at 1 a second.
	r := b.postRaw("/api/transfers", body, from("203.0.113.7"))
	if r.status != http.StatusTooManyRequests {
		t.Fatalf("transfer 6: %d %s, want 429", r.status, r.body)
	}
	if secs := retryAfter(t, r); secs > 1 {
		t.Errorf("Retry-After %d, want 1 at one transfer a second", secs)
	}
	var detail map[string]string
	r.json(t, &detail)
	if detail["detail"] == "" {
		t.Errorf("429 body %s has no detail", r.body)
	}
	if n := len(a.temporal.starts()); n != 5 {
		t.Errorf("%d Workflows started, want 5", n)
	}

	// Another client IP has its own allowance.
	if r := b.postRaw("/api/transfers", body, from("198.51.100.20")); r.status != 200 {
		t.Errorf("another IP's transfer: %d %s", r.status, r.body)
	}
	// Other requests from the throttled IP still work.
	if r := do(t, b.client, http.MethodGet, b.base+"/api/settings", nil, from("203.0.113.7")); r.status != 200 {
		t.Errorf("GET /api/settings from the throttled IP: %d", r.status)
	}
}

func TestRequestsOverTheOverallRateAre429sPerClientIP(t *testing.T) {
	cfg := behindIngress(testConfig())
	cfg.Limits.RequestsPerSecond = 0.5
	cfg.Limits.RequestBurst = 3
	a := newAppWith(t, cfg)

	get := func(path, ip string) response {
		return do(t, http.DefaultClient, http.MethodGet, a.public.URL+path, nil, from(ip))
	}
	for i := range 3 {
		if r := get("/api/accounts", "203.0.113.7"); r.status != 200 {
			t.Fatalf("request %d within the burst: %d", i+1, r.status)
		}
	}
	// Any path counts, the SPA's included.
	r := get("/", "203.0.113.7")
	if r.status != http.StatusTooManyRequests {
		t.Fatalf("request 4: %d, want 429", r.status)
	}
	if secs := retryAfter(t, r); secs != 2 {
		t.Errorf("Retry-After %d, want 2 at one request every 2 s", secs)
	}
	if r := get("/api/accounts", "198.51.100.20"); r.status != 200 {
		t.Errorf("another IP: %d", r.status)
	}
}

func TestAClientSentXForwardedForDoesntGetAroundTheLimit(t *testing.T) {
	t.Run("with no trusted proxy, the TCP peer is the client", func(t *testing.T) {
		cfg := testConfig()
		cfg.Limits.RequestsPerSecond = 0.5
		cfg.Limits.RequestBurst = 3
		a := newAppWith(t, cfg)

		statuses := []int{}
		for i := range 4 {
			r := do(t, http.DefaultClient, http.MethodGet, a.public.URL+"/api/accounts", nil,
				http.Header{"X-Forwarded-For": {fmt.Sprintf("192.0.2.%d", i)}, "X-Real-Ip": {fmt.Sprintf("192.0.2.%d", i)}})
			statuses = append(statuses, r.status)
		}
		if statuses[3] != http.StatusTooManyRequests {
			t.Errorf("statuses %v: a new X-Forwarded-For each time escaped the limit", statuses)
		}
	})

	t.Run("behind the ingress, a forged leftmost entry is ignored", func(t *testing.T) {
		cfg := behindIngress(testConfig())
		cfg.Limits.RequestsPerSecond = 0.5
		cfg.Limits.RequestBurst = 3
		a := newAppWith(t, cfg)

		statuses := []int{}
		for i := range 4 {
			// What the app would see if a proxy appended the real client IP
			// to a header the client forged.
			r := do(t, http.DefaultClient, http.MethodGet, a.public.URL+"/api/accounts", nil,
				http.Header{"X-Forwarded-For": {fmt.Sprintf("192.0.2.%d, 203.0.113.7", i)}})
			statuses = append(statuses, r.status)
		}
		if statuses[3] != http.StatusTooManyRequests {
			t.Errorf("statuses %v: a forged leftmost entry escaped the limit", statuses)
		}
	})
}

func TestADemoAtAPresentersPaceIsNeverThrottled(t *testing.T) {
	a := newApp(t) // the defaults, as deployed
	b := a.browser()

	// A page load, then three transfers clicked through as fast as the UI
	// allows, each streamed, with Bank operations polling alongside.
	for _, path := range []string{"/", "/assets/app.js", "/static/temporal-logo.svg", "/api/settings", "/api/accounts", "/api/temporal-ui"} {
		if r := b.get(path); r.status != 200 {
			t.Fatalf("GET %s: %d", path, r.status)
		}
	}
	for i := range 3 {
		transfer := b.startTransfer()
		s := b.stream(transfer.TransferID, "")
		if s.status != 200 {
			t.Fatalf("stream %d: %d", i+1, s.status)
		}
		if r := b.get("/api/transfers/" + transfer.TransferID); r.status != 200 {
			t.Fatalf("GET transfer %d: %d", i+1, r.status)
		}
		a.workerEvent(transfer.WorkflowID, "send_notification_success", "completed")
		s.cancel()
	}
}

func TestABrowserPastItsOpenTransferCapIsRefusedUntilOneFinishes(t *testing.T) {
	a := newAppWith(t, unthrottled())
	b, other := a.browser(), a.browser()

	open := []started{b.startTransfer(), b.startTransfer(), b.startTransfer()}
	r := b.post("/api/transfers", transferBody)
	if r.status != http.StatusTooManyRequests {
		t.Fatalf("a 4th open transfer: %d %s, want 429", r.status, r.body)
	}
	retryAfter(t, r)
	var detail map[string]string
	r.json(t, &detail)
	if !strings.Contains(detail["detail"], "3") {
		t.Errorf("detail %q doesn't say what the cap is", detail["detail"])
	}
	// Forgetting the transfers doesn't free their places: their Workflows
	// are still running.
	b.post("/api/reset", nil)
	if r := b.post("/api/transfers", transferBody); r.status != http.StatusTooManyRequests {
		t.Errorf("after a reset: %d, want 429", r.status)
	}
	// The cap is per browser.
	other.startTransfer()

	// A Workflow that finishes, here by compensating, frees a place.
	a.workerEvent(open[1].WorkflowID, "undo_withdraw", "completed")
	b.startTransfer()
	if r := b.post("/api/transfers", transferBody); r.status != http.StatusTooManyRequests {
		t.Errorf("back at the cap: %d, want 429", r.status)
	}
	if n := len(a.temporal.starts()); n != 5 {
		t.Errorf("%d Workflows started, want 5", n)
	}
}

func TestATimedOutApprovalFreesItsPlace(t *testing.T) {
	cfg := unthrottled()
	cfg.Limits.MaxOpenTransfersPerSession = 1
	a := newAppWith(t, cfg)
	b := a.browser()
	b.useScenario("human_in_the_loop")
	transfer := b.startTransfer()

	a.workerEvent(transfer.WorkflowID, "approval_wait", "failed")

	b.startTransfer()
}

func TestPastTheOverallOpenTransferCapStartsAreRefusedUntilOneFinishes(t *testing.T) {
	cfg := unthrottled()
	cfg.Limits.MaxOpenTransfers = 2
	a := newAppWith(t, cfg)
	first := a.browser().startTransfer()
	a.browser().startTransfer()

	late := a.browser()
	r := late.post("/api/transfers", transferBody)
	if r.status != http.StatusServiceUnavailable {
		t.Fatalf("past the overall cap: %d %s, want 503", r.status, r.body)
	}
	retryAfter(t, r)

	a.workerEvent(first.WorkflowID, "send_notification_success", "completed")
	late.startTransfer()
}

func TestAFailedStartOrATimedOutWorkflowHoldsNoPlace(t *testing.T) {
	cfg := unthrottled()
	cfg.Limits.MaxOpenTransfersPerSession = 1
	cfg.WorkflowExecutionTimeout = 300 * time.Millisecond
	a := newAppWith(t, cfg)
	b := a.browser()

	a.temporal.startErr = errors.New("Temporal is unreachable")
	if r := b.post("/api/transfers", transferBody); r.status != http.StatusInternalServerError {
		t.Fatalf("failed start: %d", r.status)
	}
	a.temporal.startErr = nil
	b.startTransfer()
	if r := b.post("/api/transfers", transferBody); r.status != http.StatusTooManyRequests {
		t.Fatalf("at the cap: %d, want 429", r.status)
	}
	// No update ever ends this transfer (Bug in Workflow, say), but its
	// Workflow's execution timeout closes it.
	time.Sleep(400 * time.Millisecond)
	b.startTransfer()
}

func TestACrossOriginPreflightGetsNoCORSAllowance(t *testing.T) {
	a := newApp(t)

	for _, path := range []string{"/api/transfers", "/api/settings", "/api/accounts"} {
		r := do(t, http.DefaultClient, http.MethodOptions, a.public.URL+path, nil, http.Header{
			"Origin":                         {"https://evil.example"},
			"Access-Control-Request-Method":  {"POST"},
			"Access-Control-Request-Headers": {"content-type"},
		})
		if r.status >= 200 && r.status < 300 {
			t.Errorf("OPTIONS %s: %d, want a refusal", path, r.status)
		}
		for name := range r.header {
			if strings.HasPrefix(strings.ToLower(name), "access-control-") {
				t.Errorf("OPTIONS %s sent %s: %v", path, name, r.header[name])
			}
		}
	}
	r := do(t, http.DefaultClient, http.MethodGet, a.public.URL+"/api/accounts", nil, http.Header{"Origin": {"https://evil.example"}})
	if got := r.header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("GET /api/accounts with an Origin allowed %q", got)
	}
}

func TestAnotherSiteCantStartATransferThroughAVisitorsBrowser(t *testing.T) {
	a := newApp(t)
	b := a.browser()

	// A form or no-cors fetch on another site needs no preflight; the browser
	// still says where it came from.
	for name, header := range map[string]http.Header{
		"Sec-Fetch-Site": {"Sec-Fetch-Site": {"cross-site"}, "Content-Type": {"text/plain"}},
		"Origin only":    {"Origin": {"https://evil.example"}, "Content-Type": {"text/plain"}},
	} {
		r := b.postRaw("/api/transfers", `{"from_account":"ACC-001","to_account":"ACC-002","amount":10}`, header)
		if r.status != http.StatusForbidden {
			t.Errorf("%s: %d %s, want 403", name, r.status, r.body)
		}
	}
	if n := len(a.temporal.starts()); n != 0 {
		t.Errorf("%d Workflows started from another site", n)
	}
	// The app's own page is same-origin.
	r := b.postRaw("/api/transfers", `{"from_account":"ACC-001","to_account":"ACC-002","amount":10}`,
		http.Header{"Sec-Fetch-Site": {"same-origin"}, "Origin": {a.public.URL}})
	if r.status != 200 {
		t.Errorf("same-origin POST: %d %s", r.status, r.body)
	}
}

func TestEveryListedAccountIsAValidTransferEnd(t *testing.T) {
	cfg := unthrottled()
	cfg.Limits.MaxOpenTransfersPerSession = 100
	a := newAppWith(t, cfg)
	b := a.browser()

	var accounts []struct {
		ID string `json:"id"`
	}
	b.get("/api/accounts").json(t, &accounts)
	if len(accounts) < 5 {
		t.Fatalf("accounts %+v", accounts)
	}
	for _, to := range accounts {
		from := "ACC-001"
		if to.ID == from {
			from = "ACC-002"
		}
		// The bounds themselves are allowed; ACC-999 is the Invalid Account
		// scenario's destination.
		for _, amount := range []float64{0.01, 1_000_000} {
			r := b.post("/api/transfers", map[string]any{"from_account": from, "to_account": to.ID, "amount": amount})
			if r.status != 200 {
				t.Errorf("%s -> %s %v: %d %s", from, to.ID, amount, r.status, r.body)
			}
		}
	}
}
