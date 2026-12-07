// Package config reads every setting the server takes from the environment,
// in one place.
package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/contrib/envconfig"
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

	// SessionTTL evicts a session, with its transfers and streams, once it has
	// had no request for this long (BANKING_SESSION_TTL, default 30m).
	SessionTTL time.Duration
	// MaxSessions is the most sessions held at once; a new one past it evicts
	// the most idle (BANKING_MAX_SESSIONS, default 5000).
	MaxSessions int
	// MaxTransfersPerSession is the most transfers a session keeps; past it the
	// oldest finished one is evicted (BANKING_MAX_TRANSFERS_PER_SESSION,
	// default 20).
	MaxTransfersPerSession int

	// Temporal is the client's connection settings, from the TEMPORAL_* variables
	// envconfig reads (TEMPORAL_ADDRESS, TEMPORAL_NAMESPACE, TEMPORAL_API_KEY,
	// TEMPORAL_TLS*, ...). The CLI's config file is never read: a developer's
	// default profile may point at a real Cloud namespace.
	Temporal client.Options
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
	}
	var err error
	if cfg.WorkflowExecutionTimeout, err = duration("BANKING_WORKFLOW_EXECUTION_TIMEOUT", 5*time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.StreamIdleTimeout, err = duration("BANKING_STREAM_IDLE_TIMEOUT", 5*time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.SessionTTL, err = duration("BANKING_SESSION_TTL", 30*time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.MaxSessions, err = positive("BANKING_MAX_SESSIONS", 5000); err != nil {
		return Config{}, err
	}
	if cfg.MaxTransfersPerSession, err = positive("BANKING_MAX_TRANSFERS_PER_SESSION", 20); err != nil {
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
