package config_test

import (
	"testing"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/config"
)

func TestSessionLimitsDefaultToTheIssuesValues(t *testing.T) {
	cfg := load(t, nil)

	if cfg.SessionTTL != 30*time.Minute || cfg.MaxSessions != 5000 || cfg.MaxTransfersPerSession != 20 {
		t.Errorf("TTL %s, max sessions %d, max transfers %d", cfg.SessionTTL, cfg.MaxSessions, cfg.MaxTransfersPerSession)
	}
}

func TestSessionLimitsAreConfigurable(t *testing.T) {
	cfg := load(t, map[string]string{
		"BANKING_SESSION_TTL":               "10s",
		"BANKING_MAX_SESSIONS":              "50",
		"BANKING_MAX_TRANSFERS_PER_SESSION": "5",
	})

	if cfg.SessionTTL != 10*time.Second || cfg.MaxSessions != 50 || cfg.MaxTransfersPerSession != 5 {
		t.Errorf("TTL %s, max sessions %d, max transfers %d", cfg.SessionTTL, cfg.MaxSessions, cfg.MaxTransfersPerSession)
	}
}

func TestMalformedSessionLimitsAreRefused(t *testing.T) {
	for name, value := range map[string]string{
		"BANKING_SESSION_TTL":               "forever",
		"BANKING_MAX_SESSIONS":              "0",
		"BANKING_MAX_TRANSFERS_PER_SESSION": "lots",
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
}
