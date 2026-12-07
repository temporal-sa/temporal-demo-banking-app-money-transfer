// Command server is the banking demo's web server: the SPA and the browser API
// on the public port, and the Worker's callbacks on the internal port.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/config"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/httpapi"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/session"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/temporal"
	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	tc, err := temporal.Dial(cfg.Temporal)
	if err != nil {
		return errors.Join(errors.New("connecting to Temporal at "+cfg.Temporal.HostPort), err)
	}
	defer tc.Close()
	log.Info("connected to Temporal", "address", cfg.Temporal.HostPort, "namespace", cfg.Temporal.Namespace,
		"task_queue", cfg.TaskQueue, "workflow_execution_timeout", cfg.WorkflowExecutionTimeout)
	l := cfg.Limits
	log.Info("public port limits",
		"requests_per_second", l.RequestsPerSecond, "request_burst", l.RequestBurst,
		"transfers_per_second", l.TransfersPerSecond, "transfer_burst", l.TransferBurst,
		"max_body_bytes", l.MaxBodyBytes, "amount_min", l.MinAmount, "amount_max", l.MaxAmount,
		"max_open_transfers_per_session", l.MaxOpenTransfersPerSession, "max_open_transfers", l.MaxOpenTransfers,
		"trusted_proxies", l.TrustedProxies)

	sessions := session.NewStore()
	sessions.Limits = session.Limits{
		SessionTTL:             cfg.SessionTTL,
		MaxSessions:            cfg.MaxSessions,
		MaxTransfersPerSession: cfg.MaxTransfersPerSession,
		TransferLifetime:       cfg.WorkflowExecutionTimeout,
	}
	srv := &httpapi.Server{
		Config:   cfg,
		Sessions: sessions,
		Temporal: tc,
		SPA:      web.SPA(),
		Log:      log,
	}
	// No write timeout: event streams stay open for minutes.
	public := &http.Server{Addr: cfg.PublicAddr, Handler: srv.Public(), ReadHeaderTimeout: 10 * time.Second}
	internal := &http.Server{Addr: cfg.InternalAddr, Handler: srv.Internal(), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Sweep a few times per TTL, so a session goes soon after it expires, but
	// at most once a minute.
	sweepEvery := min(max(cfg.SessionTTL/4, time.Second), time.Minute)
	sweepCtx, stopSweeping := context.WithCancel(ctx)
	sweeperDone := make(chan struct{})
	go func() {
		defer close(sweeperDone)
		ticker := time.NewTicker(sweepEvery)
		defer ticker.Stop()
		sessions.RunSweeper(sweepCtx, ticker.C, func(evicted, left int) {
			log.Info("swept idle sessions", "evicted", evicted, "sessions", left,
				"transfers", sessions.IndexedTransfers())
		})
	}()
	log.Info("evicting idle sessions", "ttl", cfg.SessionTTL, "every", sweepEvery,
		"max_sessions", cfg.MaxSessions, "max_transfers_per_session", cfg.MaxTransfersPerSession)

	errs := make(chan error, 2)
	for name, s := range map[string]*http.Server{"public": public, "internal": internal} {
		go func() {
			log.Info("listening", "port", name, "addr", s.Addr)
			if err := s.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				errs <- err
			}
		}()
	}

	select {
	case err = <-errs:
	case <-ctx.Done():
		log.Info("shutting down")
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Open event streams don't end on their own, so don't wait long for them.
	_ = public.Shutdown(shutdown)
	_ = internal.Shutdown(shutdown)
	stopSweeping()
	<-sweeperDone
	return err
}
