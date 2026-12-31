package config_test

import (
	"testing"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/config"
)

func load(t *testing.T, env map[string]string) config.Config {
	t.Helper()
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestDefaultsSuitTheLocalDevServer(t *testing.T) {
	cfg := load(t, nil)

	if cfg.PublicAddr != ":8000" || cfg.InternalAddr != ":8001" {
		t.Errorf("ports %s %s", cfg.PublicAddr, cfg.InternalAddr)
	}
	if cfg.TaskQueue != "MoneyTransfer" || cfg.WorkflowExecutionTimeout != 5*time.Minute {
		t.Errorf("task queue %s, timeout %s", cfg.TaskQueue, cfg.WorkflowExecutionTimeout)
	}
	if cfg.Temporal.HostPort != "localhost:7233" || cfg.Temporal.Namespace != "default" {
		t.Errorf("Temporal %s %s", cfg.Temporal.HostPort, cfg.Temporal.Namespace)
	}
	if got := cfg.NamespaceURL(); got != "http://localhost:8233/namespaces/default/workflows" {
		t.Errorf("namespace URL %s", got)
	}
}

func TestUILinksUseTheUIURLAndUINamespace(t *testing.T) {
	cfg := load(t, map[string]string{
		"TEMPORAL_ADDRESS":      "demo.a1b2c.tmprl.cloud:7233",
		"TEMPORAL_NAMESPACE":    "demo",
		"TEMPORAL_API_KEY":      "key",
		"TEMPORAL_UI_URL":       "https://banking.tmprl-demo.cloud/_temporal/primary/",
		"TEMPORAL_UI_NAMESPACE": "demo.a1b2c",
	})

	if got := cfg.WorkflowURL("transfer-1", "run-1"); got != "https://banking.tmprl-demo.cloud/_temporal/primary/namespaces/demo.a1b2c/workflows/transfer-1/run-1/timeline" {
		t.Errorf("Workflow URL %s", got)
	}
	if got := cfg.WorkflowURL("transfer-1", ""); got != "https://banking.tmprl-demo.cloud/_temporal/primary/namespaces/demo.a1b2c/workflows/transfer-1" {
		t.Errorf("Workflow URL without a run %s", got)
	}
}

func TestACloudAddressWithoutAUIURLLinksToTheCloudUI(t *testing.T) {
	cfg := load(t, map[string]string{"TEMPORAL_ADDRESS": "demo.a1b2c.tmprl.cloud:7233", "TEMPORAL_NAMESPACE": "demo.a1b2c"})

	if got := cfg.NamespaceURL(); got != "https://cloud.temporal.io/namespaces/demo.a1b2c/workflows" {
		t.Errorf("namespace URL %s", got)
	}
}

func TestTheWorkflowTaskTimeoutDefaultsToTemporalsAndIsConfigurable(t *testing.T) {
	if cfg := load(t, nil); cfg.WorkflowTaskTimeout != 0 {
		t.Errorf("default task timeout %s", cfg.WorkflowTaskTimeout)
	}
	if cfg := load(t, map[string]string{"BANKING_WORKFLOW_TASK_TIMEOUT": "2m"}); cfg.WorkflowTaskTimeout != 2*time.Minute {
		t.Errorf("task timeout %s", cfg.WorkflowTaskTimeout)
	}
}

func TestTheExecutionTimeoutIsConfigurable(t *testing.T) {
	if cfg := load(t, map[string]string{"BANKING_WORKFLOW_EXECUTION_TIMEOUT": "45s"}); cfg.WorkflowExecutionTimeout != 45*time.Second {
		t.Errorf("timeout %s", cfg.WorkflowExecutionTimeout)
	}
	if _, err := config.Load(func(k string) string {
		if k == "BANKING_WORKFLOW_EXECUTION_TIMEOUT" {
			return "five minutes"
		}
		return ""
	}); err == nil {
		t.Error("a malformed timeout was accepted")
	}
}

func TestTheAbuseLimitsDefaultToTheApprovedValues(t *testing.T) {
	l := load(t, nil).Limits

	if l.RequestsPerSecond != 20 || l.RequestBurst != 40 {
		t.Errorf("request rate %v burst %d, want 20/s burst 40", l.RequestsPerSecond, l.RequestBurst)
	}
	if l.TransfersPerSecond != 1 || l.TransferBurst != 5 {
		t.Errorf("transfer rate %v burst %d, want 1/s burst 5", l.TransfersPerSecond, l.TransferBurst)
	}
	if l.MaxBodyBytes != 4096 {
		t.Errorf("body cap %d, want 4096", l.MaxBodyBytes)
	}
	if l.MinAmount != 0.01 || l.MaxAmount != 1_000_000 {
		t.Errorf("amounts %v..%v, want 0.01..1000000", l.MinAmount, l.MaxAmount)
	}
	if l.MaxOpenTransfersPerSession != 3 || l.MaxOpenTransfers != 300 {
		t.Errorf("open caps %d per session, %d overall, want 3 and 300", l.MaxOpenTransfersPerSession, l.MaxOpenTransfers)
	}
	if len(l.TrustedProxies) != 0 {
		t.Errorf("trusted proxies %v, want none: locally the TCP peer is the client", l.TrustedProxies)
	}
}

func TestEveryAbuseLimitIsAnEnvironmentSetting(t *testing.T) {
	l := load(t, map[string]string{
		"BANKING_RATE_LIMIT_RPS":                 "50",
		"BANKING_RATE_LIMIT_BURST":               "100",
		"BANKING_TRANSFER_RATE_LIMIT_RPS":        "0.5",
		"BANKING_TRANSFER_RATE_LIMIT_BURST":      "2",
		"BANKING_MAX_BODY_BYTES":                 "1024",
		"BANKING_MIN_TRANSFER_AMOUNT":            "1",
		"BANKING_MAX_TRANSFER_AMOUNT":            "500",
		"BANKING_MAX_OPEN_TRANSFERS_PER_SESSION": "1",
		"BANKING_MAX_OPEN_TRANSFERS":             "10",
		"BANKING_TRUSTED_PROXIES":                "10.40.0.0/16, 192.168.1.7",
	}).Limits

	if l.RequestsPerSecond != 50 || l.RequestBurst != 100 || l.TransfersPerSecond != 0.5 || l.TransferBurst != 2 {
		t.Errorf("rates %+v", l)
	}
	if l.MaxBodyBytes != 1024 || l.MinAmount != 1 || l.MaxAmount != 500 {
		t.Errorf("body and amounts %+v", l)
	}
	if l.MaxOpenTransfersPerSession != 1 || l.MaxOpenTransfers != 10 {
		t.Errorf("open caps %+v", l)
	}
	if len(l.TrustedProxies) != 2 || l.TrustedProxies[0].String() != "10.40.0.0/16" || l.TrustedProxies[1].String() != "192.168.1.7/32" {
		t.Errorf("trusted proxies %v", l.TrustedProxies)
	}
}

func TestAMalformedLimitIsRefused(t *testing.T) {
	for name, value := range map[string]string{
		"BANKING_RATE_LIMIT_RPS":            "fast",
		"BANKING_TRANSFER_RATE_LIMIT_BURST": "0",
		"BANKING_MAX_BODY_BYTES":            "-1",
		"BANKING_MAX_TRANSFER_AMOUNT":       "NaN",
		"BANKING_MAX_OPEN_TRANSFERS":        "many",
		"BANKING_TRUSTED_PROXIES":           "not-an-ip",
	} {
		if _, err := config.Load(func(k string) string {
			if k == name {
				return value
			}
			return ""
		}); err == nil {
			t.Errorf("%s=%q was accepted", name, value)
		}
	}
	if _, err := config.Load(func(k string) string {
		return map[string]string{"BANKING_MIN_TRANSFER_AMOUNT": "10", "BANKING_MAX_TRANSFER_AMOUNT": "5"}[k]
	}); err == nil {
		t.Error("a minimum above the maximum was accepted")
	}
}
