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
