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

func (s *Store) RequestAuthorizationClosure(ctx context.Context, value repository.Tx, lifecycle domain.AuthorizationLifecycle, _ string) (domain.AuthorizationLifecycle, domain.AuthorizationArchiveJob, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.AuthorizationLifecycle{}, domain.AuthorizationArchiveJob{}, err
	}
	var pendingUsage, openDisputes, activeDeliveries int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_records WHERE grant_id = ? AND status = 'pending'`, lifecycle.GrantID).Scan(&pendingUsage); err != nil {
		return domain.AuthorizationLifecycle{}, domain.AuthorizationArchiveJob{}, fmt.Errorf("count pending usage before closure: %w", err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM reconciliation_disputes rd JOIN delivery_receipts dr ON dr.id = rd.receipt_id WHERE dr.grant_id = ? AND rd.status IN ('open','investigating')`, lifecycle.GrantID).Scan(&openDisputes); err != nil {
		return domain.AuthorizationLifecycle{}, domain.AuthorizationArchiveJob{}, fmt.Errorf("count open disputes before closure: %w", err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM delivery_jobs WHERE grant_id = ? AND status NOT IN ('succeeded','dead')`, lifecycle.GrantID).Scan(&activeDeliveries); err != nil {
		return domain.AuthorizationLifecycle{}, domain.AuthorizationArchiveJob{}, fmt.Errorf("count active deliveries before closure: %w", err)
	}
	if pendingUsage > 0 || openDisputes > 0 || activeDeliveries > 0 {
		return domain.AuthorizationLifecycle{}, domain.AuthorizationArchiveJob{}, apperror.New(apperror.ErrConflict, "authorization has active deliveries, pending usage, or reconciliation disputes")
	}
	result, err := tx.ExecContext(ctx, `UPDATE authorization_lifecycles SET status = 'closure_requested', version = version + 1, closure_reason = ?, requested_by = ?, requested_at = ?, updated_at = ? WHERE grant_id = ? AND status = 'active'`, lifecycle.ClosureReason, lifecycle.RequestedBy, lifecycle.RequestedAt, lifecycle.UpdatedAt, lifecycle.GrantID)
	if err != nil {
		return domain.AuthorizationLifecycle{}, domain.AuthorizationArchiveJob{}, fmt.Errorf("request authorization closure: %w", err)
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		return domain.AuthorizationLifecycle{}, domain.AuthorizationArchiveJob{}, apperror.New(apperror.ErrConflict, "authorization is not active or closure is already in progress")
	}
	created, err := getAuthorizationLifecycle(ctx, tx, lifecycle.GrantID)
	if err != nil {
		return domain.AuthorizationLifecycle{}, domain.AuthorizationArchiveJob{}, err
	}
	job := domain.AuthorizationArchiveJob{GrantID: created.GrantID, Status: domain.ArchiveJobQueued, AvailableAt: created.UpdatedAt, CreatedAt: created.UpdatedAt, UpdatedAt: created.UpdatedAt}
	result, err = tx.ExecContext(ctx, `INSERT INTO authorization_archive_jobs(grant_id, status, attempts, available_at, created_at, updated_at) VALUES (?, ?, 0, ?, ?, ?)`, job.GrantID, job.Status, job.AvailableAt, job.CreatedAt, job.UpdatedAt)
	if err != nil {
		return domain.AuthorizationLifecycle{}, domain.AuthorizationArchiveJob{}, fmt.Errorf("create authorization archive job: %w", err)
	}
	job.ID, err = result.LastInsertId()
	if err != nil {
		return domain.AuthorizationLifecycle{}, domain.AuthorizationArchiveJob{}, fmt.Errorf("authorization archive job id: %w", err)
	}
	return created, job, nil
}

func (s *Store) GetAuthorizationLifecycle(ctx context.Context, grantID int64) (domain.AuthorizationLifecycle, error) {
	return getAuthorizationLifecycle(ctx, s.db, grantID)
}

func getAuthorizationLifecycle(ctx context.Context, q queryer, grantID int64) (domain.AuthorizationLifecycle, error) {
	var lifecycle domain.AuthorizationLifecycle
	var requestedBy sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT grant_id, status, version, closure_reason, requested_by, requested_at, closed_at, archived_at, retention_until, updated_at
		FROM authorization_lifecycles WHERE grant_id = ?`, grantID).Scan(&lifecycle.GrantID, &lifecycle.Status, &lifecycle.Version, &lifecycle.ClosureReason,
		&requestedBy, &lifecycle.RequestedAt, &lifecycle.ClosedAt, &lifecycle.ArchivedAt, &lifecycle.RetentionUntil, &lifecycle.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AuthorizationLifecycle{}, apperror.New(apperror.ErrNotFound, "authorization lifecycle not found")
	}
	if err != nil {
		return domain.AuthorizationLifecycle{}, fmt.Errorf("get authorization lifecycle: %w", err)
	}
	if requestedBy.Valid {
		lifecycle.RequestedBy = requestedBy.Int64
	}
	return lifecycle, nil
}

func (s *Store) ClaimArchiveJob(ctx context.Context, owner string, now, leaseUntil time.Time) (domain.AuthorizationArchiveJob, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.AuthorizationArchiveJob{}, fmt.Errorf("begin authorization archive claim: %w", err)
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM authorization_archive_jobs WHERE available_at <= ? AND ((status IN ('queued','retry_wait')) OR (status = 'running' AND lease_until <= ?)) ORDER BY available_at, id LIMIT 1`, now.UTC(), now.UTC()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AuthorizationArchiveJob{}, apperror.New(apperror.ErrNotFound, "no authorization archive job available")
	}
	if err != nil {
		return domain.AuthorizationArchiveJob{}, fmt.Errorf("select authorization archive job: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE authorization_archive_jobs SET status = 'running', attempts = attempts + 1, lease_owner = ?, lease_until = ?, updated_at = ? WHERE id = ? AND ((status IN ('queued','retry_wait')) OR (status = 'running' AND lease_until <= ?))`, owner, leaseUntil.UTC(), now.UTC(), id, now.UTC())
	if err != nil {
		return domain.AuthorizationArchiveJob{}, fmt.Errorf("claim authorization archive job: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return domain.AuthorizationArchiveJob{}, apperror.New(apperror.ErrConflict, "authorization archive job was claimed concurrently")
	}
	job, err := getArchiveJob(ctx, tx, id)
	if err != nil {
		return domain.AuthorizationArchiveJob{}, err
	}
	result, err = tx.ExecContext(ctx, `UPDATE authorization_lifecycles SET status = 'closing', version = version + 1, updated_at = ? WHERE grant_id = ? AND status IN ('closure_requested','closing')`, now.UTC(), job.GrantID)
	if err != nil {
		return domain.AuthorizationArchiveJob{}, fmt.Errorf("mark authorization closing: %w", err)
	}
	changed, _ = result.RowsAffected()
	if changed != 1 {
		return domain.AuthorizationArchiveJob{}, apperror.New(apperror.ErrConflict, "authorization is not ready for closure")
	}
	if err := tx.Commit(); err != nil {
		return domain.AuthorizationArchiveJob{}, fmt.Errorf("commit authorization archive claim: %w", err)
	}
	return job, nil
}

func getArchiveJob(ctx context.Context, q queryer, id int64) (domain.AuthorizationArchiveJob, error) {
	var job domain.AuthorizationArchiveJob
	err := q.QueryRowContext(ctx, `SELECT id, grant_id, status, attempts, available_at, lease_owner, lease_until, last_error, created_at, updated_at FROM authorization_archive_jobs WHERE id = ?`, id).Scan(&job.ID, &job.GrantID, &job.Status, &job.Attempts, &job.AvailableAt, &job.LeaseOwner, &job.LeaseUntil, &job.LastError, &job.CreatedAt, &job.UpdatedAt)
	if err != nil {
		return domain.AuthorizationArchiveJob{}, fmt.Errorf("get authorization archive job: %w", err)
	}
	return job, nil
}

func (s *Store) CompleteAuthorizationClosure(ctx context.Context, value repository.Tx, jobID int64, owner string, retentionUntil, now time.Time) (domain.AuthorizationLifecycle, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.AuthorizationLifecycle{}, err
	}
	job, err := getArchiveJob(ctx, tx, jobID)
	if err != nil {
		return domain.AuthorizationLifecycle{}, err
	}
	if job.Status != domain.ArchiveJobRunning || job.LeaseOwner != owner {
		return domain.AuthorizationLifecycle{}, apperror.New(apperror.ErrConflict, "authorization archive lease is not owned by worker")
	}
	var blockers int
	if err := tx.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM usage_records WHERE grant_id = ? AND status = 'pending') +
		(SELECT COUNT(*) FROM reconciliation_disputes rd JOIN delivery_receipts dr ON dr.id = rd.receipt_id WHERE dr.grant_id = ? AND rd.status IN ('open','investigating')) +
		(SELECT COUNT(*) FROM delivery_jobs WHERE grant_id = ? AND status NOT IN ('succeeded','dead'))`, job.GrantID, job.GrantID, job.GrantID).Scan(&blockers); err != nil {
		return domain.AuthorizationLifecycle{}, fmt.Errorf("recheck authorization closure blockers: %w", err)
	}
	if blockers != 0 {
		return domain.AuthorizationLifecycle{}, apperror.New(apperror.ErrConflict, "authorization gained pending obligations during closure")
	}
	result, err := tx.ExecContext(ctx, `UPDATE authorization_lifecycles SET status = 'closed', version = version + 1, closed_at = ?, retention_until = ?, updated_at = ? WHERE grant_id = ? AND status = 'closing'`, now.UTC(), retentionUntil.UTC(), now.UTC(), job.GrantID)
	if err != nil {
		return domain.AuthorizationLifecycle{}, fmt.Errorf("close authorization: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return domain.AuthorizationLifecycle{}, apperror.New(apperror.ErrConflict, "authorization closure state changed")
	}
	result, err = tx.ExecContext(ctx, `UPDATE authorization_archive_jobs SET status = 'succeeded', lease_owner = '', lease_until = NULL, last_error = '', updated_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?`, now.UTC(), job.ID, owner)
	if err != nil {
		return domain.AuthorizationLifecycle{}, fmt.Errorf("complete authorization archive job: %w", err)
	}
	changed, _ = result.RowsAffected()
	if changed != 1 {
		return domain.AuthorizationLifecycle{}, apperror.New(apperror.ErrConflict, "authorization archive lease changed before completion")
	}
	return getAuthorizationLifecycle(ctx, tx, job.GrantID)
}

func (s *Store) RetryArchiveJob(ctx context.Context, jobID int64, owner, message string, availableAt, now time.Time) error {
	return s.transitionArchiveJob(ctx, jobID, owner, domain.ArchiveJobRetryWait, message, availableAt, now)
}

func (s *Store) FailArchiveJob(ctx context.Context, jobID int64, owner, message string, now time.Time) error {
	return s.transitionArchiveJob(ctx, jobID, owner, domain.ArchiveJobDead, message, now, now)
}

func (s *Store) transitionArchiveJob(ctx context.Context, jobID int64, owner string, status domain.ArchiveJobStatus, message string, availableAt, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin authorization archive transition: %w", err)
	}
	defer tx.Rollback()
	var grantID int64
	if err := tx.QueryRowContext(ctx, `SELECT grant_id FROM authorization_archive_jobs WHERE id = ? AND status = 'running' AND lease_owner = ?`, jobID, owner).Scan(&grantID); err != nil {
		return apperror.Wrap(apperror.ErrConflict, "authorization archive lease changed before transition", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE authorization_archive_jobs SET status = ?, available_at = ?, lease_owner = '', lease_until = NULL, last_error = ?, updated_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?`, status, availableAt.UTC(), message, now.UTC(), jobID, owner)
	if err != nil {
		return fmt.Errorf("transition authorization archive job: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return apperror.New(apperror.ErrConflict, "authorization archive lease changed before transition")
	}
	if status == domain.ArchiveJobRetryWait {
		if _, err := tx.ExecContext(ctx, `UPDATE authorization_lifecycles SET status = 'closure_requested', version = version + 1, updated_at = ? WHERE grant_id = ? AND status = 'closing'`, now.UTC(), grantID); err != nil {
			return fmt.Errorf("restore authorization closure request: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) ArchiveAuthorization(ctx context.Context, value repository.Tx, grantID, expectedVersion, actorID int64, _ string, now time.Time) (domain.AuthorizationLifecycle, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.AuthorizationLifecycle{}, err
	}
	lifecycle, err := getAuthorizationLifecycle(ctx, tx, grantID)
	if err != nil {
		return domain.AuthorizationLifecycle{}, err
	}
	if lifecycle.Status != domain.AuthorizationClosed || lifecycle.Version != expectedVersion || lifecycle.RetentionUntil == nil || now.Before(*lifecycle.RetentionUntil) {
		return domain.AuthorizationLifecycle{}, apperror.New(apperror.ErrConflict, "authorization is not closed at the expected version or retention is still active")
	}
	result, err := tx.ExecContext(ctx, `UPDATE authorization_lifecycles SET status = 'archived', version = version + 1, archived_at = ?, updated_at = ? WHERE grant_id = ? AND status = 'closed' AND version = ? AND retention_until <= ?`, now.UTC(), now.UTC(), grantID, expectedVersion, now.UTC())
	if err != nil {
		return domain.AuthorizationLifecycle{}, fmt.Errorf("archive authorization: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return domain.AuthorizationLifecycle{}, apperror.New(apperror.ErrConflict, "authorization was archived concurrently")
	}
	return getAuthorizationLifecycle(ctx, tx, grantID)
}
