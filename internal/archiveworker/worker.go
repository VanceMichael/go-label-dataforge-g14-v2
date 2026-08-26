package archiveworker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/clock"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
)

type Config struct {
	Poll        time.Duration
	Lease       time.Duration
	Retention   time.Duration
	MaxAttempts int
	Owner       string
}

type Worker struct {
	store       repository.Store
	clock       clock.Clock
	poll        time.Duration
	lease       time.Duration
	retention   time.Duration
	maxAttempts int
	owner       string
}

func New(store repository.Store, source clock.Clock, cfg Config) *Worker {
	if cfg.Poll <= 0 {
		cfg.Poll = time.Second
	}
	if cfg.Lease <= 0 {
		cfg.Lease = 30 * time.Second
	}
	if cfg.Retention <= 0 {
		cfg.Retention = 30 * 24 * time.Hour
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 5
	}
	if cfg.Owner == "" {
		cfg.Owner = "authorization-closure-worker"
	}
	return &Worker{store: store, clock: source, poll: cfg.Poll, lease: cfg.Lease, retention: cfg.Retention, maxAttempts: cfg.MaxAttempts, owner: cfg.Owner}
}

func (w *Worker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.poll)
	defer ticker.Stop()
	for {
		if err := w.ProcessOnce(ctx); err != nil && !errors.Is(err, apperror.ErrNotFound) && !errors.Is(err, context.Canceled) {
			slog.ErrorContext(ctx, "authorization closure iteration failed", "error", err, "owner", w.owner)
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
	job, err := w.store.ClaimArchiveJob(ctx, w.owner, now, now.Add(w.lease))
	if err != nil {
		return err
	}
	grant, err := w.store.GetGrant(ctx, job.GrantID)
	if err != nil {
		return w.persistFailure(ctx, job, err)
	}
	lifecycle, err := w.store.GetAuthorizationLifecycle(ctx, job.GrantID)
	if err != nil {
		return w.persistFailure(ctx, job, err)
	}
	if err := ctx.Err(); err != nil {
		return w.persistFailure(ctx, job, err)
	}
	tx, err := w.store.Begin(ctx)
	if err != nil {
		return w.persistFailure(ctx, job, fmt.Errorf("begin authorization closure: %w", err))
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	closed, err := w.store.CompleteAuthorizationClosure(ctx, tx, job.ID, w.owner, now.Add(w.retention), now)
	if err != nil {
		_ = tx.Rollback()
		committed = true
		return w.persistFailure(ctx, job, err)
	}
	requestID := fmt.Sprintf("worker:%s:grant:%d", w.owner, job.GrantID)
	if err := w.store.AppendAudit(ctx, tx, domain.AuditEvent{ActorID: lifecycle.RequestedBy, Organization: grant.ConsumerOrgID, Action: "authorization.close",
		ObjectType: "grant", ObjectID: job.GrantID, Result: string(closed.Status), RequestID: requestID,
		Detail: fmt.Sprintf("retention_until=%s", closed.RetentionUntil.UTC().Format(time.RFC3339)), CorrelationID: requestID, CreatedAt: now}); err != nil {
		_ = tx.Rollback()
		committed = true
		return w.persistFailure(ctx, job, fmt.Errorf("audit authorization closure: %w", err))
	}
	if err := tx.Commit(); err != nil {
		committed = true
		return w.persistFailure(ctx, job, fmt.Errorf("commit authorization closure: %w", err))
	}
	committed = true
	return nil
}

func (w *Worker) persistFailure(parent context.Context, job domain.AuthorizationArchiveJob, cause error) error {
	transitionCtx := parent
	cancel := func() {}
	if parent.Err() != nil {
		transitionCtx, cancel = context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	}
	defer cancel()
	now := w.clock.Now()
	if job.Attempts >= w.maxAttempts {
		if err := w.store.FailArchiveJob(transitionCtx, job.ID, w.owner, cause.Error(), now); err != nil {
			return fmt.Errorf("mark authorization closure dead: %w", err)
		}
		return fmt.Errorf("authorization closure permanently failed: %w", cause)
	}
	delay := time.Duration(1<<uint(min(job.Attempts-1, 6))) * time.Second
	if err := w.store.RetryArchiveJob(transitionCtx, job.ID, w.owner, cause.Error(), now.Add(delay), now); err != nil {
		return fmt.Errorf("schedule authorization closure retry: %w", err)
	}
	return cause
}
