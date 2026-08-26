package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/clock"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
)

type Executor func(context.Context, domain.DeliveryJob) error

type Worker struct {
	store       repository.Store
	clock       clock.Clock
	poll        time.Duration
	lease       time.Duration
	maxAttempts int
	owner       string
	execute     Executor
	stopOnce    sync.Once
}

type Config struct {
	Poll        time.Duration
	Lease       time.Duration
	MaxAttempts int
	Owner       string
	Execute     Executor
}

func New(store repository.Store, source clock.Clock, cfg Config) *Worker {
	if cfg.Poll <= 0 {
		cfg.Poll = time.Second
	}
	if cfg.Lease <= 0 {
		cfg.Lease = 30 * time.Second
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 5
	}
	if cfg.Owner == "" {
		cfg.Owner = "dataforge-worker"
	}
	if cfg.Execute == nil {
		cfg.Execute = func(ctx context.Context, job domain.DeliveryJob) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
				return nil
			}
		}
	}
	return &Worker{store: store, clock: source, poll: cfg.Poll, lease: cfg.Lease, maxAttempts: cfg.MaxAttempts, owner: cfg.Owner, execute: cfg.Execute}
}

func (w *Worker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.poll)
	defer ticker.Stop()
	for {
		if err := w.ProcessOnce(ctx); err != nil && !errors.Is(err, apperror.ErrNotFound) && !errors.Is(err, context.Canceled) {
			slog.ErrorContext(ctx, "delivery worker iteration failed", "error", err, "owner", w.owner)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (w *Worker) ProcessOnce(ctx context.Context) error {
	now := w.clock.Now()
	job, err := w.store.ClaimDelivery(ctx, w.owner, now, now.Add(w.lease))
	if err != nil {
		return err
	}
	execErr := w.execute(ctx, job)
	if execErr != nil {
		message := execErr.Error()
		transitionCtx := ctx
		cancelTransition := func() {}
		if errors.Is(execErr, context.Canceled) || errors.Is(execErr, context.DeadlineExceeded) {
			message = "delivery execution cancelled: " + message
			// The executor must observe the worker cancellation, but the claimed job
			// still needs a bounded cleanup window to leave the running state.
			transitionCtx, cancelTransition = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		}
		defer cancelTransition()
		if job.Attempts >= w.maxAttempts {
			if err := w.store.FailDelivery(transitionCtx, job.ID, w.owner, message, w.clock.Now()); err != nil {
				return fmt.Errorf("mark delivery dead after %d attempts: %w", job.Attempts, err)
			}
			return fmt.Errorf("delivery permanently failed after %d attempts: %w", job.Attempts, execErr)
		}
		next := w.clock.Now().Add(job.RetryDelay())
		if err := w.store.RetryDelivery(transitionCtx, job.ID, w.owner, message, next, w.clock.Now()); err != nil {
			return fmt.Errorf("schedule delivery retry: %w", err)
		}
		return execErr
	}

	tx, err := w.store.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delivery completion: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	event, err := w.store.CompleteDeliveryBusiness(ctx, tx, job.ID, w.owner, w.clock.Now())
	if err != nil {
		return fmt.Errorf("complete delivery %d: %w", job.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delivery %d: %w", job.ID, err)
	}
	committed = true
	if err := w.store.RecordDeliveryCompletionAudit(ctx, event); err != nil {
		return fmt.Errorf("audit delivery completion %d: %w", job.ID, err)
	}
	return nil
}

func (w *Worker) Owner() string { return w.owner }
func (w *Worker) Stop()         { w.stopOnce.Do(func() {}) }
