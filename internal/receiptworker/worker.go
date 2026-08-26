package receiptworker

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
	MaxAttempts int
	Owner       string
}

type Worker struct {
	store       repository.Store
	clock       clock.Clock
	poll        time.Duration
	lease       time.Duration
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
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 5
	}
	if cfg.Owner == "" {
		cfg.Owner = "receipt-reconciliation-worker"
	}
	return &Worker{store: store, clock: source, poll: cfg.Poll, lease: cfg.Lease, maxAttempts: cfg.MaxAttempts, owner: cfg.Owner}
}

func (w *Worker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.poll)
	defer ticker.Stop()
	for {
		if err := w.ProcessOnce(ctx); err != nil && !errors.Is(err, apperror.ErrNotFound) && !errors.Is(err, context.Canceled) {
			slog.ErrorContext(ctx, "receipt reconciliation iteration failed", "error", err, "owner", w.owner)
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
	job, err := w.store.ClaimReceiptJob(ctx, w.owner, now, now.Add(w.lease))
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return w.persistFailure(ctx, job, err)
	}
	tx, err := w.store.Begin(ctx)
	if err != nil {
		return w.persistFailure(ctx, job, fmt.Errorf("begin reconciliation completion: %w", err))
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	receipt, dispute, err := w.store.CompleteReceiptReconciliation(ctx, tx, job.ID, w.owner, w.clock.Now())
	if err != nil {
		_ = tx.Rollback()
		committed = true
		return w.persistFailure(ctx, job, err)
	}
	result := string(receipt.Status)
	detail := fmt.Sprintf("receipt=%d delivery=%d claimed=%d", receipt.ID, receipt.DeliveryJobID, receipt.ClaimedAmount)
	if dispute != nil {
		detail = fmt.Sprintf("%s dispute=%d expected=%d", detail, dispute.ID, dispute.ExpectedAmount)
	}
	requestID := fmt.Sprintf("worker:%s:receipt:%d", w.owner, receipt.ID)
	if err := w.store.AppendAudit(ctx, tx, domain.AuditEvent{ActorID: receipt.ReceivedBy, Organization: receipt.ConsumerOrgID, Action: "delivery.receipt.reconcile",
		ObjectType: "delivery_receipt", ObjectID: receipt.ID, Result: result, RequestID: requestID, Detail: detail, CorrelationID: requestID, CreatedAt: w.clock.Now()}); err != nil {
		_ = tx.Rollback()
		committed = true
		return w.persistFailure(ctx, job, fmt.Errorf("audit receipt reconciliation: %w", err))
	}
	if err := tx.Commit(); err != nil {
		committed = true
		return w.persistFailure(ctx, job, fmt.Errorf("commit receipt reconciliation: %w", err))
	}
	committed = true
	return nil
}

func (w *Worker) persistFailure(parent context.Context, job domain.ReceiptReconciliationJob, cause error) error {
	transitionCtx := parent
	cancel := func() {}
	if parent.Err() != nil {
		transitionCtx, cancel = context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	}
	defer cancel()
	now := w.clock.Now()
	if job.Attempts >= w.maxAttempts {
		if err := w.store.FailReceiptJob(transitionCtx, job.ID, w.owner, cause.Error(), now); err != nil {
			return fmt.Errorf("mark receipt reconciliation dead: %w", err)
		}
		return fmt.Errorf("receipt reconciliation permanently failed: %w", cause)
	}
	delay := time.Duration(1<<uint(min(job.Attempts-1, 6))) * time.Second
	if err := w.store.RetryReceiptJob(transitionCtx, job.ID, w.owner, cause.Error(), now.Add(delay), now); err != nil {
		return fmt.Errorf("schedule receipt reconciliation retry: %w", err)
	}
	return cause
}
