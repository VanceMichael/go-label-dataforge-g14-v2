package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
)

func (s *Store) CreateReceipt(ctx context.Context, value repository.Tx, receipt domain.DeliveryReceipt, requestID string) (domain.DeliveryReceipt, domain.ReceiptReconciliationJob, error) {
	created, err := s.CreateReceiptOnly(ctx, value, receipt, requestID)
	if err != nil {
		return domain.DeliveryReceipt{}, domain.ReceiptReconciliationJob{}, err
	}
	tx, err := sqlTx(value)
	if err != nil {
		return domain.DeliveryReceipt{}, domain.ReceiptReconciliationJob{}, err
	}
	job, err := insertReceiptJob(ctx, tx, created)
	if err != nil {
		return domain.DeliveryReceipt{}, domain.ReceiptReconciliationJob{}, err
	}
	return created, job, nil
}

func (s *Store) CreateReceiptOnly(ctx context.Context, value repository.Tx, receipt domain.DeliveryReceipt, _ string) (domain.DeliveryReceipt, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.DeliveryReceipt{}, err
	}
	var grantID, organizationID int64
	var deliveryStatus domain.DeliveryStatus
	err = tx.QueryRowContext(ctx, `SELECT dj.grant_id, g.consumer_organization_id, dj.status
		FROM delivery_jobs dj JOIN grants g ON g.id = dj.grant_id WHERE dj.id = ?`, receipt.DeliveryJobID).Scan(&grantID, &organizationID, &deliveryStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DeliveryReceipt{}, apperror.New(apperror.ErrNotFound, "delivery job not found")
	}
	if err != nil {
		return domain.DeliveryReceipt{}, fmt.Errorf("load delivered grant: %w", err)
	}
	if deliveryStatus != domain.DeliverySucceeded || grantID != receipt.GrantID || organizationID != receipt.ConsumerOrgID {
		return domain.DeliveryReceipt{}, apperror.New(apperror.ErrConflict, "receipt does not match a completed delivery owned by the organization")
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO delivery_receipts(delivery_job_id, grant_id, consumer_organization_id, received_by, claimed_amount, checksum, status, version, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, receipt.DeliveryJobID, receipt.GrantID, receipt.ConsumerOrgID, receipt.ReceivedBy,
		receipt.ClaimedAmount, receipt.Checksum, receipt.Status, receipt.Version, receipt.CreatedAt, receipt.UpdatedAt)
	if err != nil {
		return domain.DeliveryReceipt{}, apperror.Wrap(apperror.ErrConflict, "delivery receipt already exists or conflicts", err)
	}
	receipt.ID, err = result.LastInsertId()
	if err != nil {
		return domain.DeliveryReceipt{}, fmt.Errorf("receipt id: %w", err)
	}
	return receipt, nil
}

func (s *Store) CreateReceiptJob(ctx context.Context, receipt domain.DeliveryReceipt) (domain.ReceiptReconciliationJob, error) {
	return insertReceiptJob(ctx, s.db, receipt)
}

type receiptJobExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func insertReceiptJob(ctx context.Context, executor receiptJobExecutor, receipt domain.DeliveryReceipt) (domain.ReceiptReconciliationJob, error) {
	job := domain.ReceiptReconciliationJob{ReceiptID: receipt.ID, Status: domain.ReceiptJobQueued, AvailableAt: receipt.CreatedAt, CreatedAt: receipt.CreatedAt, UpdatedAt: receipt.CreatedAt}
	result, err := executor.ExecContext(ctx, `INSERT INTO receipt_reconciliation_jobs(receipt_id, status, attempts, available_at, created_at, updated_at) VALUES (?, ?, 0, ?, ?, ?)`, job.ReceiptID, job.Status, job.AvailableAt, job.CreatedAt, job.UpdatedAt)
	if err != nil {
		return domain.ReceiptReconciliationJob{}, fmt.Errorf("create receipt reconciliation job: %w", err)
	}
	job.ID, err = result.LastInsertId()
	if err != nil {
		return domain.ReceiptReconciliationJob{}, fmt.Errorf("receipt reconciliation job id: %w", err)
	}
	return job, nil
}

func (s *Store) GetReceipt(ctx context.Context, id int64) (domain.DeliveryReceipt, error) {
	return getReceipt(ctx, s.db, id)
}

func getReceipt(ctx context.Context, q queryer, id int64) (domain.DeliveryReceipt, error) {
	var receipt domain.DeliveryReceipt
	err := q.QueryRowContext(ctx, `SELECT id, delivery_job_id, grant_id, consumer_organization_id, received_by, claimed_amount, checksum, status, version, created_at, updated_at
		FROM delivery_receipts WHERE id = ?`, id).Scan(&receipt.ID, &receipt.DeliveryJobID, &receipt.GrantID, &receipt.ConsumerOrgID, &receipt.ReceivedBy,
		&receipt.ClaimedAmount, &receipt.Checksum, &receipt.Status, &receipt.Version, &receipt.CreatedAt, &receipt.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DeliveryReceipt{}, apperror.New(apperror.ErrNotFound, "delivery receipt not found")
	}
	if err != nil {
		return domain.DeliveryReceipt{}, fmt.Errorf("get delivery receipt: %w", err)
	}
	return receipt, nil
}

func (s *Store) GetDispute(ctx context.Context, id int64) (domain.ReconciliationDispute, error) {
	return getDispute(ctx, s.db, id)
}

func getDispute(ctx context.Context, q queryer, id int64) (domain.ReconciliationDispute, error) {
	var dispute domain.ReconciliationDispute
	err := q.QueryRowContext(ctx, `SELECT id, receipt_id, expected_amount, claimed_amount, status, resolution, version, opened_at, resolved_at
		FROM reconciliation_disputes WHERE id = ?`, id).Scan(&dispute.ID, &dispute.ReceiptID, &dispute.ExpectedAmount, &dispute.ClaimedAmount,
		&dispute.Status, &dispute.Resolution, &dispute.Version, &dispute.OpenedAt, &dispute.ResolvedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ReconciliationDispute{}, apperror.New(apperror.ErrNotFound, "reconciliation dispute not found")
	}
	if err != nil {
		return domain.ReconciliationDispute{}, fmt.Errorf("get reconciliation dispute: %w", err)
	}
	return dispute, nil
}

func (s *Store) ClaimReceiptJob(ctx context.Context, owner string, now, leaseUntil time.Time) (domain.ReceiptReconciliationJob, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ReceiptReconciliationJob{}, fmt.Errorf("begin receipt job claim: %w", err)
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM receipt_reconciliation_jobs WHERE available_at <= ?
		AND ((status IN ('queued','retry_wait')) OR (status = 'running' AND lease_until <= ?)) ORDER BY available_at, id LIMIT 1`, now.UTC(), now.UTC()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ReceiptReconciliationJob{}, apperror.New(apperror.ErrNotFound, "no receipt reconciliation job available")
	}
	if err != nil {
		return domain.ReceiptReconciliationJob{}, fmt.Errorf("select receipt reconciliation job: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE receipt_reconciliation_jobs SET status = 'running', attempts = attempts + 1, lease_owner = ?, lease_until = ?, updated_at = ?
		WHERE id = ? AND ((status IN ('queued','retry_wait')) OR (status = 'running' AND lease_until <= ?))`, owner, leaseUntil.UTC(), now.UTC(), id, now.UTC())
	if err != nil {
		return domain.ReceiptReconciliationJob{}, fmt.Errorf("claim receipt reconciliation job: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return domain.ReceiptReconciliationJob{}, apperror.New(apperror.ErrConflict, "receipt reconciliation job was claimed concurrently")
	}
	job, err := getReceiptJob(ctx, tx, id)
	if err != nil {
		return domain.ReceiptReconciliationJob{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ReceiptReconciliationJob{}, fmt.Errorf("commit receipt job claim: %w", err)
	}
	return job, nil
}

func getReceiptJob(ctx context.Context, q queryer, id int64) (domain.ReceiptReconciliationJob, error) {
	var job domain.ReceiptReconciliationJob
	err := q.QueryRowContext(ctx, `SELECT id, receipt_id, status, attempts, available_at, lease_owner, lease_until, last_error, created_at, updated_at
		FROM receipt_reconciliation_jobs WHERE id = ?`, id).Scan(&job.ID, &job.ReceiptID, &job.Status, &job.Attempts, &job.AvailableAt,
		&job.LeaseOwner, &job.LeaseUntil, &job.LastError, &job.CreatedAt, &job.UpdatedAt)
	if err != nil {
		return domain.ReceiptReconciliationJob{}, fmt.Errorf("get receipt reconciliation job: %w", err)
	}
	return job, nil
}

func (s *Store) CompleteReceiptReconciliation(ctx context.Context, value repository.Tx, jobID int64, owner string, now time.Time) (domain.DeliveryReceipt, *domain.ReconciliationDispute, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.DeliveryReceipt{}, nil, err
	}
	job, err := getReceiptJob(ctx, tx, jobID)
	if err != nil {
		return domain.DeliveryReceipt{}, nil, err
	}
	if job.Status != domain.ReceiptJobRunning || job.LeaseOwner != owner {
		return domain.DeliveryReceipt{}, nil, apperror.New(apperror.ErrConflict, "receipt reconciliation lease is not owned by worker")
	}
	receipt, err := getReceipt(ctx, tx, job.ReceiptID)
	if err != nil {
		return domain.DeliveryReceipt{}, nil, err
	}
	var expectedAmount int64
	if err := tx.QueryRowContext(ctx, `SELECT amount FROM delivery_jobs WHERE id = ? AND status = 'succeeded'`, receipt.DeliveryJobID).Scan(&expectedAmount); err != nil {
		return domain.DeliveryReceipt{}, nil, fmt.Errorf("load completed delivery amount: %w", err)
	}
	var dispute *domain.ReconciliationDispute
	if expectedAmount == receipt.ClaimedAmount {
		result, err := tx.ExecContext(ctx, `UPDATE delivery_receipts SET status = 'verified', version = version + 1, updated_at = ? WHERE id = ? AND status = 'pending' AND version = ?`, now.UTC(), receipt.ID, receipt.Version)
		if err != nil {
			return domain.DeliveryReceipt{}, nil, fmt.Errorf("verify receipt: %w", err)
		}
		changed, _ := result.RowsAffected()
		if changed != 1 {
			return domain.DeliveryReceipt{}, nil, apperror.New(apperror.ErrConflict, "receipt changed during reconciliation")
		}
	} else {
		item := domain.ReconciliationDispute{ReceiptID: receipt.ID, ExpectedAmount: expectedAmount, ClaimedAmount: receipt.ClaimedAmount, Status: domain.DisputeOpen, Version: 1, OpenedAt: now.UTC()}
		result, err := tx.ExecContext(ctx, `INSERT INTO reconciliation_disputes(receipt_id, expected_amount, claimed_amount, status, resolution, version, opened_at) VALUES (?, ?, ?, ?, '', 1, ?)`, item.ReceiptID, item.ExpectedAmount, item.ClaimedAmount, item.Status, item.OpenedAt)
		if err != nil {
			return domain.DeliveryReceipt{}, nil, fmt.Errorf("open reconciliation dispute: %w", err)
		}
		item.ID, err = result.LastInsertId()
		if err != nil {
			return domain.DeliveryReceipt{}, nil, fmt.Errorf("reconciliation dispute id: %w", err)
		}
		result, err = tx.ExecContext(ctx, `UPDATE delivery_receipts SET status = 'disputed', version = version + 1, updated_at = ? WHERE id = ? AND status = 'pending' AND version = ?`, now.UTC(), receipt.ID, receipt.Version)
		if err != nil {
			return domain.DeliveryReceipt{}, nil, fmt.Errorf("mark receipt disputed: %w", err)
		}
		changed, _ := result.RowsAffected()
		if changed != 1 {
			return domain.DeliveryReceipt{}, nil, apperror.New(apperror.ErrConflict, "receipt changed during dispute creation")
		}
		dispute = &item
	}
	result, err := tx.ExecContext(ctx, `UPDATE receipt_reconciliation_jobs SET status = 'succeeded', lease_owner = '', lease_until = NULL, last_error = '', updated_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?`, now.UTC(), job.ID, owner)
	if err != nil {
		return domain.DeliveryReceipt{}, nil, fmt.Errorf("complete receipt reconciliation job: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return domain.DeliveryReceipt{}, nil, apperror.New(apperror.ErrConflict, "receipt reconciliation lease changed before completion")
	}
	updated, err := getReceipt(ctx, tx, receipt.ID)
	return updated, dispute, err
}

func (s *Store) RetryReceiptJob(ctx context.Context, jobID int64, owner, message string, availableAt, now time.Time) error {
	return s.transitionReceiptJob(ctx, jobID, owner, domain.ReceiptJobRetryWait, message, availableAt, now)
}

func (s *Store) FailReceiptJob(ctx context.Context, jobID int64, owner, message string, now time.Time) error {
	return s.transitionReceiptJob(ctx, jobID, owner, domain.ReceiptJobDead, message, now, now)
}

func (s *Store) transitionReceiptJob(ctx context.Context, jobID int64, owner string, status domain.ReceiptJobStatus, message string, availableAt, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE receipt_reconciliation_jobs SET status = ?, available_at = ?, lease_owner = '', lease_until = NULL, last_error = ?, updated_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?`, status, availableAt.UTC(), message, now.UTC(), jobID, owner)
	if err != nil {
		return fmt.Errorf("transition receipt reconciliation job: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return apperror.New(apperror.ErrConflict, "receipt reconciliation lease changed before transition")
	}
	return nil
}

func (s *Store) ResolveDispute(ctx context.Context, value repository.Tx, disputeID, expectedVersion, actorID int64, acceptReceipt bool, resolution, _ string, now time.Time) (domain.ReconciliationDispute, domain.DeliveryReceipt, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.ReconciliationDispute{}, domain.DeliveryReceipt{}, err
	}
	dispute, err := getDispute(ctx, tx, disputeID)
	if err != nil {
		return domain.ReconciliationDispute{}, domain.DeliveryReceipt{}, err
	}
	if dispute.Status != domain.DisputeOpen || dispute.Version != expectedVersion {
		return domain.ReconciliationDispute{}, domain.DeliveryReceipt{}, apperror.New(apperror.ErrConflict, "dispute is no longer open at the expected version")
	}
	status := domain.DisputeDismissed
	if acceptReceipt {
		status = domain.DisputeResolved
	}
	result, err := tx.ExecContext(ctx, `UPDATE reconciliation_disputes SET status = ?, resolution = ?, version = version + 1, resolved_at = ? WHERE id = ? AND status = 'open' AND version = ?`, status, resolution, now.UTC(), dispute.ID, expectedVersion)
	if err != nil {
		return domain.ReconciliationDispute{}, domain.DeliveryReceipt{}, fmt.Errorf("resolve reconciliation dispute: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return domain.ReconciliationDispute{}, domain.DeliveryReceipt{}, apperror.New(apperror.ErrConflict, "dispute was resolved concurrently")
	}
	receiptStatus := domain.ReceiptResolved
	if !acceptReceipt {
		receiptStatus = domain.ReceiptVerified
	}
	result, err = tx.ExecContext(ctx, `UPDATE delivery_receipts SET status = ?, version = version + 1, updated_at = ? WHERE id = ? AND status = 'disputed'`, receiptStatus, now.UTC(), dispute.ReceiptID)
	if err != nil {
		return domain.ReconciliationDispute{}, domain.DeliveryReceipt{}, fmt.Errorf("resolve disputed receipt: %w", err)
	}
	changed, _ = result.RowsAffected()
	if changed != 1 {
		return domain.ReconciliationDispute{}, domain.DeliveryReceipt{}, apperror.New(apperror.ErrConflict, "receipt is no longer disputed")
	}
	updatedDispute, err := getDispute(ctx, tx, dispute.ID)
	if err != nil {
		return domain.ReconciliationDispute{}, domain.DeliveryReceipt{}, err
	}
	updatedReceipt, err := getReceipt(ctx, tx, dispute.ReceiptID)
	return updatedDispute, updatedReceipt, err
}
