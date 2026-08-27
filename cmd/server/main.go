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

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/archiveworker"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/clock"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/config"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/httpapi"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/receiptworker"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/audit"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/auth"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/catalog"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/exchange"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/governance"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/receipt"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/usage"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/storage/sqlite"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/worker"
)

func main() {
	if err := run(); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	store, err := sqlite.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer store.Close()
	source := clock.System{}
	authService := auth.New(store, source, cfg.SessionTTL)
	if cfg.BootstrapEmail != "" {
		if err := authService.BootstrapSteward(ctx, cfg.BootstrapEmail, cfg.BootstrapPassword); err != nil {
			return err
		}
	}
	api := httpapi.New(httpapi.Dependencies{Store: store, Auth: authService, Catalog: catalog.New(store, source), Exchange: exchange.New(store, source), Usage: usage.New(store, source), Receipt: receipt.New(store, source), Governance: governance.New(store, source), Audit: audit.New(store), Now: source.Now})
	workerCtx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	deliveryWorker := worker.New(store, source, worker.Config{Poll: cfg.WorkerPoll, Lease: cfg.WorkerLease, MaxAttempts: cfg.WorkerMaxAttempts})
	receiptWorker := receiptworker.New(store, source, receiptworker.Config{Poll: cfg.WorkerPoll, Lease: cfg.WorkerLease, MaxAttempts: cfg.WorkerMaxAttempts})
	archiveWorker := archiveworker.New(store, source, archiveworker.Config{Poll: cfg.WorkerPoll, Lease: cfg.WorkerLease, MaxAttempts: cfg.WorkerMaxAttempts, Retention: 30 * 24 * time.Hour})
	go func() {
		if err := deliveryWorker.Run(workerCtx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("delivery worker stopped", "error", err)
		}
	}()
	go func() {
		if err := receiptWorker.Run(workerCtx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("receipt reconciliation worker stopped", "error", err)
		}
	}()
	go func() {
		if err := archiveWorker.Run(workerCtx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("authorization closure worker stopped", "error", err)
		}
	}()
	go func() {
		<-workerCtx.Done()
		shutdownCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_ = api.Shutdown(shutdownCtx)
	}()
	slog.Info("dataforge server listening", "address", cfg.Address)
	err = api.ListenAndServe(cfg.Address)
	if errors.Is(err, context.Canceled) || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	if err == nil {
		return nil
	}
	return err
}
