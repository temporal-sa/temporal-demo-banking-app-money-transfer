// Package config reads every setting the server takes from the environment,
// in one place.
package config

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/contrib/envconfig"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
)

// DefaultTaskQueue is the Task Queue every SDK's Worker polls unless
// TEMPORAL_TASK_QUEUE says otherwise.
const DefaultTaskQueue = "MoneyTransfer"

// Config is the server's settings.
type Config struct {
	// PublicAddr serves the SPA and the browser API (BANKING_PUBLIC_ADDR, default :8000).
	PublicAddr string
	// InternalAddr serves the Worker callbacks under /api/internal/
	// (BANKING_INTERNAL_ADDR, default :8001). Don't expose it publicly.
	InternalAddr string

	// TaskQueue is where transfers start (TEMPORAL_TASK_QUEUE, default MoneyTransfer).
	TaskQueue string
	// WorkflowExecutionTimeout closes a transfer's Workflow that runs this long,
	// so a stuck Bug in Workflow transfer doesn't stay Running forever
	// (BANKING_WORKFLOW_EXECUTION_TIMEOUT, a Go duration, default 5m).
	WorkflowExecutionTimeout time.Duration
	// WorkflowTaskTimeout is how long a Worker may take on one Workflow Task
	// before Temporal hands it out again (BANKING_WORKFLOW_TASK_TIMEOUT, a Go
	// duration, at most 2m; default 0, which keeps Temporal's 10s). make ide sets
	// 2m, so you can pause at a breakpoint in Workflow code.
	WorkflowTaskTimeout time.Duration

	// TemporalUIURL is the Temporal UI the app links to (TEMPORAL_UI_URL; else
	// Temporal Cloud's UI for a tmprl.cloud address, else the local dev server's).
	TemporalUIURL string
	// TemporalUINamespace is the Namespace as the UI names it
	// (TEMPORAL_UI_NAMESPACE, else TEMPORAL_NAMESPACE, else default).
	TemporalUINamespace string

	// StreamIdleTimeout ends an event stream that has had no event for this
	// long (BANKING_STREAM_IDLE_TIMEOUT, default 5m).
	StreamIdleTimeout time.Duration
	// StreamKeepAlive is how often an idle stream sends a comment, so proxies
	// don't close it (default 15s).
	StreamKeepAlive time.Duration

	// BankDelay is how long the fake bank waits before it answers a withdraw
	// or deposit, so each step is visible in the demo (default 1s).
	BankDelay time.Duration

	// Sessions bound the memory browser sessions use: SessionTTL evicts a
	// session, with its transfers and streams, once it has had no request for
	// that long (BANKING_SESSION_TTL, default 30m); past MaxSessions a new
	// session evicts the most idle (BANKING_MAX_SESSIONS, default 5000); past
	// MaxTransfersPerSession the oldest finished transfer is evicted
	// (BANKING_MAX_TRANSFERS_PER_SESSION, default 20). TransferLifetime is
	// WorkflowExecutionTimeout.
	Sessions session.Bounds

	// Temporal is the client's connection settings, from the TEMPORAL_* variables
	// envconfig reads (TEMPORAL_ADDRESS, TEMPORAL_NAMESPACE, TEMPORAL_API_KEY,
	// TEMPORAL_TLS*, ...). The CLI's config file is never read: a developer's
	// default profile may point at a real Cloud namespace.
	Temporal client.Options

	// Limits protect a public deployment from abuse and runaway Temporal
	// usage.
	Limits Limits
}

// Limits are the public port's protections. Every one is an environment
// setting; the defaults suit a public demo, and a presenter clicking quickly
// through transfers stays well inside them.
type Limits struct {
	// RequestsPerSecond and RequestBurst limit every request on the public
	// port, per client IP (BANKING_RATE_LIMIT_RPS, default 20;
	// BANKING_RATE_LIMIT_BURST, default 40).
	RequestsPerSecond float64
	RequestBurst      int
	// TransfersPerSecond and TransferBurst limit transfer starts, per client
	// IP (BANKING_TRANSFER_RATE_LIMIT_RPS, default 1;
	// BANKING_TRANSFER_RATE_LIMIT_BURST, default 5).
	TransfersPerSecond float64
	TransferBurst      int

	// MaxBodyBytes caps a request body on the public port
	// (BANKING_MAX_BODY_BYTES, default 4096).
	MaxBodyBytes int64

	// MinAmount and MaxAmount bound a transfer's amount, inclusive
	// (BANKING_MIN_TRANSFER_AMOUNT, default 0.01;
	// BANKING_MAX_TRANSFER_AMOUNT, default 1000000).
	MinAmount float64
	MaxAmount float64

	// MaxOpenTransfersPerSession and MaxOpenTransfers cap the transfers whose
	// Workflows haven't finished, per browser session and across the server
	// (BANKING_MAX_OPEN_TRANSFERS_PER_SESSION, default 3;
	// BANKING_MAX_OPEN_TRANSFERS, default 300).
	MaxOpenTransfersPerSession int
	MaxOpenTransfers           int

	// MaxBugWorkers caps the browsers running Bug in Workflow at once
	// (BANKING_MAX_BUG_WORKERS, default 10). Each one is a Worker, with its
	// own threads, in every Worker process.
	MaxBugWorkers int

	// TrustedProxies are the TCP peers whose X-Forwarded-For is believed
	// (BANKING_TRUSTED_PROXIES, comma-separated IPs or CIDRs, default none).
	// Behind a trusted peer the client IP is the rightmost X-Forwarded-For
	// entry, the address that connected to the proxy; otherwise it is the TCP
	// peer itself.
	TrustedProxies []netip.Prefix
}

// Load reads the configuration through getenv (os.Getenv in production).
// An unset variable and an empty one are treated alike.
func Load(getenv func(string) string) (Config, error) {
	env := func(name, fallback string) string {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
		return fallback
	}
	duration := func(name string, fallback time.Duration) (time.Duration, error) {
		v := env(name, "")
		if v == "" {
			return fallback, nil
		}
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return 0, fmt.Errorf("%s=%q isn't a positive duration such as 5m or 30s", name, v)
		}
		return d, nil
	}
	positive := func(name string, fallback int) (int, error) {
		v := env(name, "")
		if v == "" {
			return fallback, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("%s=%q isn't a positive whole number", name, v)
		}
		return n, nil
	}

	cfg := Config{
		PublicAddr:      env("BANKING_PUBLIC_ADDR", ":8000"),
		InternalAddr:    env("BANKING_INTERNAL_ADDR", ":8001"),
		TaskQueue:       env("TEMPORAL_TASK_QUEUE", DefaultTaskQueue),
		StreamKeepAlive: 15 * time.Second,
		BankDelay:       time.Second,
	}
	var err error
	if cfg.WorkflowExecutionTimeout, err = duration("BANKING_WORKFLOW_EXECUTION_TIMEOUT", 5*time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.WorkflowTaskTimeout, err = duration("BANKING_WORKFLOW_TASK_TIMEOUT", 0); err != nil {
		return Config{}, err
	}
	if cfg.StreamIdleTimeout, err = duration("BANKING_STREAM_IDLE_TIMEOUT", 5*time.Minute); err != nil {
		return Config{}, err
	}
	cfg.Sessions.TransferLifetime = cfg.WorkflowExecutionTimeout
	if cfg.Sessions.SessionTTL, err = duration("BANKING_SESSION_TTL", 30*time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.Sessions.MaxSessions, err = positive("BANKING_MAX_SESSIONS", 5000); err != nil {
		return Config{}, err
	}
	if cfg.Sessions.MaxTransfersPerSession, err = positive("BANKING_MAX_TRANSFERS_PER_SESSION", 20); err != nil {
		return Config{}, err
	}
	if cfg.Limits, err = loadLimits(env); err != nil {
		return Config{}, err
	}

	cfg.Temporal, err = envconfig.LoadClientOptions(envconfig.LoadClientOptionsRequest{
		DisableFile: true,
		EnvLookup:   envLookup(getenv),
	})
	if err != nil {
		return Config{}, fmt.Errorf("reading the Temporal client settings: %w", err)
	}
	if cfg.Temporal.HostPort == "" {
		cfg.Temporal.HostPort = "localhost:7233"
	}
	if cfg.Temporal.Namespace == "" {
		cfg.Temporal.Namespace = "default"
	}

	cfg.TemporalUIURL = strings.TrimRight(env("TEMPORAL_UI_URL", defaultUIURL(cfg.Temporal.HostPort)), "/")
	cfg.TemporalUINamespace = env("TEMPORAL_UI_NAMESPACE", cfg.Temporal.Namespace)
	return cfg, nil
}

func loadLimits(env func(name, fallback string) string) (Limits, error) {
	var errs []error
	number := func(name string, fallback float64) float64 {
		v := env(name, "")
		if v == "" {
			return fallback
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
			errs = append(errs, fmt.Errorf("%s=%q isn't a positive number", name, v))
		}
		return f
	}
	count := func(name string, fallback int) int {
		v := env(name, "")
		if v == "" {
			return fallback
		}
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("%s=%q isn't a positive whole number", name, v))
		}
		return n
	}

	l := Limits{
		RequestsPerSecond:          number("BANKING_RATE_LIMIT_RPS", 20),
		RequestBurst:               count("BANKING_RATE_LIMIT_BURST", 40),
		TransfersPerSecond:         number("BANKING_TRANSFER_RATE_LIMIT_RPS", 1),
		TransferBurst:              count("BANKING_TRANSFER_RATE_LIMIT_BURST", 5),
		MaxBodyBytes:               int64(count("BANKING_MAX_BODY_BYTES", 4096)),
		MinAmount:                  number("BANKING_MIN_TRANSFER_AMOUNT", 0.01),
		MaxAmount:                  number("BANKING_MAX_TRANSFER_AMOUNT", 1_000_000),
		MaxOpenTransfersPerSession: count("BANKING_MAX_OPEN_TRANSFERS_PER_SESSION", 3),
		MaxOpenTransfers:           count("BANKING_MAX_OPEN_TRANSFERS", 300),
		MaxBugWorkers:              count("BANKING_MAX_BUG_WORKERS", 10),
	}
	if len(errs) == 0 && l.MinAmount > l.MaxAmount {
		errs = append(errs, fmt.Errorf("BANKING_MIN_TRANSFER_AMOUNT (%v) is above BANKING_MAX_TRANSFER_AMOUNT (%v)", l.MinAmount, l.MaxAmount))
	}
	for _, v := range strings.Split(env("BANKING_TRUSTED_PROXIES", ""), ",") {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		p, err := netip.ParsePrefix(v)
		if err != nil {
			addr, aerr := netip.ParseAddr(v)
			if aerr != nil {
				errs = append(errs, fmt.Errorf("BANKING_TRUSTED_PROXIES: %q isn't an IP address or CIDR", v))
				continue
			}
			p = netip.PrefixFrom(addr, addr.BitLen())
		}
		l.TrustedProxies = append(l.TrustedProxies, p.Masked())
	}
	return l, errors.Join(errs...)
}

func defaultUIURL(hostPort string) string {
	if strings.Contains(hostPort, "tmprl.cloud") {
		return "https://cloud.temporal.io"
	}
	return "http://localhost:8233"
}

// NamespaceURL links to the Namespace's Workflow list in the Temporal UI.
func (c Config) NamespaceURL() string {
	return c.TemporalUIURL + "/namespaces/" + url.PathEscape(c.TemporalUINamespace) + "/workflows"
}

// WorkflowListURL links to the Namespace's Workflow list in the Temporal UI,
// filtered by a List Filter query.
func (c Config) WorkflowListURL(query string) string {
	return c.NamespaceURL() + "?query=" + url.QueryEscape(query)
}

// WorkflowURL links to one Workflow run's timeline in the Temporal UI, or to the
// Workflow when the run isn't known.
func (c Config) WorkflowURL(workflowID, runID string) string {
	u := c.NamespaceURL() + "/" + url.PathEscape(workflowID)
	if runID != "" {
		u += "/" + url.PathEscape(runID) + "/timeline"
	}
	return u
}

// envLookup adapts getenv to envconfig, which tells an unset variable from an
// empty one. Compose may pass empty values for settings that aren't in use, so
// an empty value counts as unset here.
type envLookup func(string) string

func (f envLookup) LookupEnv(name string) (string, bool) {
	v := f(name)
	return v, v != ""
}

func (f envLookup) Environ() []string {
	// Only TEMPORAL_GRPC_META_* headers are found by listing the environment;
	// the server doesn't use them.
	return nil
}
