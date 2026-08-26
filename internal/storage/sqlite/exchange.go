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

func (s *Store) CreateAccessRequest(ctx context.Context, request domain.AccessRequest, scope, key string) (domain.AccessRequest, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.AccessRequest{}, false, fmt.Errorf("begin access request: %w", err)
	}
	defer tx.Rollback()
	created, replayed, err := createAccessRequest(ctx, tx, request, scope, key)
	if err != nil {
		return domain.AccessRequest{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return domain.AccessRequest{}, false, fmt.Errorf("commit access request: %w", err)
	}
	return created, replayed, nil
}

func (s *Store) CreateAccessRequestTx(ctx context.Context, value repository.Tx, request domain.AccessRequest, scope, key string) (domain.AccessRequest, bool, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.AccessRequest{}, false, err
	}
	return createAccessRequest(ctx, tx, request, scope, key)
}

func createAccessRequest(ctx context.Context, tx *sql.Tx, request domain.AccessRequest, scope, key string) (domain.AccessRequest, bool, error) {
	var err error
	if key != "" {
		var existingID int64
		err = tx.QueryRowContext(ctx, `SELECT resource_id FROM idempotency_keys WHERE scope = ? AND key = ? AND resource_type = 'access_request'`, scope, key).Scan(&existingID)
		if err == nil {
			existing, getErr := getAccessRequest(ctx, tx, existingID)
			if getErr != nil {
				return domain.AccessRequest{}, false, getErr
			}
			return existing, true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return domain.AccessRequest{}, false, fmt.Errorf("read idempotency key: %w", err)
		}
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO access_requests(dataset_id, consumer_organization_id, requested_by, purpose, requested_quota, valid_from, valid_until, status, version, created_at, updated_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM datasets WHERE id = ? AND status = 'published'`,
		request.DatasetID, request.ConsumerOrgID, request.RequestedBy, request.Purpose, request.RequestedQuota,
		request.ValidFrom, request.ValidUntil, request.Status, request.Version, request.CreatedAt, request.UpdatedAt, request.DatasetID)
	if err != nil {
		return domain.AccessRequest{}, false, fmt.Errorf("create access request: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return domain.AccessRequest{}, false, fmt.Errorf("access request result: %w", err)
	}
	if changed != 1 {
		return domain.AccessRequest{}, false, apperror.New(apperror.ErrConflict, "dataset is not published")
	}
	request.ID, err = result.LastInsertId()
	if err != nil {
		return domain.AccessRequest{}, false, fmt.Errorf("access request id: %w", err)
	}
	if key != "" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO idempotency_keys(scope, key, resource_type, resource_id, created_at) VALUES (?, ?, 'access_request', ?, ?)`, scope, key, request.ID, request.CreatedAt); err != nil {
			return domain.AccessRequest{}, false, apperror.Wrap(apperror.ErrConflict, "idempotency key was concurrently used", err)
		}
	}
	return request, false, nil
}

func (s *Store) GetAccessRequest(ctx context.Context, id int64) (domain.AccessRequest, error) {
	return getAccessRequest(ctx, s.db, id)
}

func getAccessRequest(ctx context.Context, q queryer, id int64) (domain.AccessRequest, error) {
	var request domain.AccessRequest
	err := q.QueryRowContext(ctx, `SELECT id, dataset_id, consumer_organization_id, requested_by, purpose, requested_quota, valid_from, valid_until, status, decision_reason, version, created_at, updated_at
		FROM access_requests WHERE id = ?`, id).Scan(&request.ID, &request.DatasetID, &request.ConsumerOrgID, &request.RequestedBy,
		&request.Purpose, &request.RequestedQuota, &request.ValidFrom, &request.ValidUntil, &request.Status, &request.DecisionReason,
		&request.Version, &request.CreatedAt, &request.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AccessRequest{}, apperror.New(apperror.ErrNotFound, "access request not found")
	}
	if err != nil {
		return domain.AccessRequest{}, fmt.Errorf("get access request: %w", err)
	}
	return request, nil
}

func (s *Store) ApproveAccessRequest(ctx context.Context, value repository.Tx, requestID, expectedVersion, actorID int64, requestIDHeader string, now time.Time) (domain.Grant, domain.DeliveryJob, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, err
	}
	request, err := getAccessRequest(ctx, tx, requestID)
	if err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, err
	}
	if request.Status != domain.AccessPending || request.Version != expectedVersion {
		return domain.Grant{}, domain.DeliveryJob{}, apperror.New(apperror.ErrConflict, "access request is no longer pending at the expected version")
	}
	result, err := tx.ExecContext(ctx, `UPDATE datasets SET reserved_quota = reserved_quota + ?, version = version + 1, updated_at = ?
		WHERE id = ? AND status = 'published' AND reserved_quota + ? <= daily_quota`, request.RequestedQuota, now.UTC(), request.DatasetID, request.RequestedQuota)
	if err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, fmt.Errorf("reserve dataset quota: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, fmt.Errorf("reserve quota result: %w", err)
	}
	if changed != 1 {
		return domain.Grant{}, domain.DeliveryJob{}, apperror.New(apperror.ErrConflict, "dataset quota is unavailable")
	}
	result, err = tx.ExecContext(ctx, `UPDATE access_requests SET status = 'approved', decision_reason = '', version = version + 1, updated_at = ? WHERE id = ? AND status = 'pending' AND version = ?`, now.UTC(), requestID, expectedVersion)
	if err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, fmt.Errorf("approve request: %w", err)
	}
	changed, _ = result.RowsAffected()
	if changed != 1 {
		return domain.Grant{}, domain.DeliveryJob{}, apperror.New(apperror.ErrConflict, "access request was concurrently decided")
	}
	grant := domain.Grant{RequestID: request.ID, DatasetID: request.DatasetID, ConsumerOrgID: request.ConsumerOrgID,
		GrantedQuota: request.RequestedQuota, ValidFrom: request.ValidFrom, ValidUntil: request.ValidUntil, CreatedAt: now.UTC()}
	result, err = tx.ExecContext(ctx, `INSERT INTO grants(request_id, dataset_id, consumer_organization_id, granted_quota, consumed_quota, valid_from, valid_until, created_at) VALUES (?, ?, ?, ?, 0, ?, ?, ?)`,
		grant.RequestID, grant.DatasetID, grant.ConsumerOrgID, grant.GrantedQuota, grant.ValidFrom, grant.ValidUntil, grant.CreatedAt)
	if err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, fmt.Errorf("create grant: %w", err)
	}
	grant.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, fmt.Errorf("grant id: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO authorization_lifecycles(grant_id, status, version, updated_at) VALUES (?, 'active', 1, ?)`, grant.ID, now.UTC()); err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, fmt.Errorf("create authorization lifecycle: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO quota_reservations(dataset_id, grant_id, amount, status, created_at, updated_at) VALUES (?, ?, ?, 'reserved', ?, ?)`,
		grant.DatasetID, grant.ID, grant.GrantedQuota, now.UTC(), now.UTC()); err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, fmt.Errorf("create quota reservation: %w", err)
	}
	job := domain.DeliveryJob{GrantID: grant.ID, Amount: grant.GrantedQuota, Status: domain.DeliveryQueued, AvailableAt: now.UTC(), CreatedAt: now.UTC(), UpdatedAt: now.UTC()}
	result, err = tx.ExecContext(ctx, `INSERT INTO delivery_jobs(grant_id, amount, status, attempts, available_at, created_at, updated_at) VALUES (?, ?, ?, 0, ?, ?, ?)`,
		job.GrantID, job.Amount, job.Status, job.AvailableAt, job.CreatedAt, job.UpdatedAt)
	if err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, fmt.Errorf("create delivery job: %w", err)
	}
	job.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Grant{}, domain.DeliveryJob{}, fmt.Errorf("delivery job id: %w", err)
	}
	return grant, job, nil
}

func (s *Store) RejectAccessRequest(ctx context.Context, id, version, actorID int64, reason, requestIDHeader string, now time.Time) (domain.AccessRequest, error) {
	return rejectAccessRequest(ctx, s.db, id, version, reason, now)
}

func (s *Store) RejectAccessRequestTx(ctx context.Context, value repository.Tx, id, version, actorID int64, reason, requestIDHeader string, now time.Time) (domain.AccessRequest, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.AccessRequest{}, err
	}
	return rejectAccessRequest(ctx, tx, id, version, reason, now)
}

func rejectAccessRequest(ctx context.Context, q queryer, id, version int64, reason string, now time.Time) (domain.AccessRequest, error) {
	result, err := q.ExecContext(ctx, `UPDATE access_requests SET status = 'rejected', decision_reason = ?, version = version + 1, updated_at = ? WHERE id = ? AND status = 'pending' AND version = ?`, reason, now.UTC(), id, version)
	if err != nil {
		return domain.AccessRequest{}, fmt.Errorf("reject request: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return domain.AccessRequest{}, apperror.New(apperror.ErrConflict, "access request was concurrently decided")
	}
	return getAccessRequest(ctx, q, id)
}

func (s *Store) ClaimDelivery(ctx context.Context, owner string, now, leaseUntil time.Time) (domain.DeliveryJob, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.DeliveryJob{}, fmt.Errorf("begin claim: %w", err)
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM delivery_jobs WHERE available_at <= ? AND ((status IN ('queued','retry_wait')) OR (status = 'running' AND lease_until <= ?)) ORDER BY available_at, id LIMIT 1`, now.UTC(), now.UTC()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DeliveryJob{}, apperror.New(apperror.ErrNotFound, "no delivery job available")
	}
	if err != nil {
		return domain.DeliveryJob{}, fmt.Errorf("select delivery job: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE delivery_jobs SET status = 'running', attempts = attempts + 1, lease_owner = ?, lease_until = ?, updated_at = ? WHERE id = ? AND ((status IN ('queued','retry_wait')) OR (status = 'running' AND lease_until <= ?))`, owner, leaseUntil.UTC(), now.UTC(), id, now.UTC())
	if err != nil {
		return domain.DeliveryJob{}, fmt.Errorf("claim delivery job: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return domain.DeliveryJob{}, apperror.New(apperror.ErrConflict, "delivery job was claimed concurrently")
	}
	job, err := getDelivery(ctx, tx, id)
	if err != nil {
		return domain.DeliveryJob{}, err
	}
	if err = tx.Commit(); err != nil {
		return domain.DeliveryJob{}, fmt.Errorf("commit claim: %w", err)
	}
	return job, nil
}

func getDelivery(ctx context.Context, q queryer, id int64) (domain.DeliveryJob, error) {
	var job domain.DeliveryJob
	err := q.QueryRowContext(ctx, `SELECT id, grant_id, amount, status, attempts, available_at, lease_owner, lease_until, last_error, created_at, updated_at FROM delivery_jobs WHERE id = ?`, id).Scan(
		&job.ID, &job.GrantID, &job.Amount, &job.Status, &job.Attempts, &job.AvailableAt, &job.LeaseOwner, &job.LeaseUntil, &job.LastError, &job.CreatedAt, &job.UpdatedAt)
	if err != nil {
		return domain.DeliveryJob{}, fmt.Errorf("get delivery job: %w", err)
	}
	return job, nil
}

func (s *Store) CompleteDelivery(ctx context.Context, value repository.Tx, jobID int64, owner string, now time.Time) error {
	tx, err := sqlTx(value)
	if err != nil {
		return err
	}
	job, err := getDelivery(ctx, tx, jobID)
	if err != nil {
		return err
	}
	if job.Status != domain.DeliveryRunning || job.LeaseOwner != owner {
		return apperror.New(apperror.ErrConflict, "delivery lease is not owned by worker")
	}
	var actorID, organizationID int64
	if err := tx.QueryRowContext(ctx, `SELECT ar.requested_by, ar.consumer_organization_id
		FROM grants g JOIN access_requests ar ON ar.id = g.request_id WHERE g.id = ?`, job.GrantID).Scan(&actorID, &organizationID); err != nil {
		return fmt.Errorf("load delivery audit identity: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE grants SET consumed_quota = consumed_quota + ? WHERE id = ? AND consumed_quota + ? <= granted_quota`, job.Amount, job.GrantID, job.Amount)
	if err != nil {
		return fmt.Errorf("consume grant quota: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return apperror.New(apperror.ErrConflict, "grant quota is no longer available")
	}
	if _, err = tx.ExecContext(ctx, `UPDATE quota_reservations SET status = 'consumed', updated_at = ? WHERE grant_id = ? AND status = 'reserved'`, now.UTC(), job.GrantID); err != nil {
		return fmt.Errorf("consume reservation: %w", err)
	}
	result, err = tx.ExecContext(ctx, `UPDATE delivery_jobs SET status = 'succeeded', lease_owner = '', lease_until = NULL, last_error = '', updated_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?`, now.UTC(), jobID, owner)
	if err != nil {
		return fmt.Errorf("complete delivery: %w", err)
	}
	changed, _ = result.RowsAffected()
	if changed != 1 {
		return apperror.New(apperror.ErrConflict, "delivery lease changed before completion")
	}
	requestID := fmt.Sprintf("worker:%s:delivery:%d", owner, jobID)
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_events(actor_id, organization_id, action, object_type, object_id, result, request_id, detail, correlation_id, created_at)
		VALUES (?, ?, 'delivery.complete', 'delivery_job', ?, 'success', ?, ?, ?, ?)`,
		actorID, organizationID, jobID, requestID, fmt.Sprintf("grant=%d amount=%d owner=%s", job.GrantID, job.Amount, owner), requestID, now.UTC()); err != nil {
		return fmt.Errorf("audit delivery completion: %w", err)
	}
	return nil
}

func (s *Store) CompleteDeliveryBusiness(ctx context.Context, value repository.Tx, jobID int64, owner string, now time.Time) (domain.AuditEvent, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.AuditEvent{}, err
	}
	job, err := getDelivery(ctx, tx, jobID)
	if err != nil {
		return domain.AuditEvent{}, err
	}
	if job.Status != domain.DeliveryRunning || job.LeaseOwner != owner {
		return domain.AuditEvent{}, apperror.New(apperror.ErrConflict, "delivery lease is not owned by worker")
	}
	var actorID, organizationID int64
	if err := tx.QueryRowContext(ctx, `SELECT ar.requested_by, ar.consumer_organization_id
		FROM grants g JOIN access_requests ar ON ar.id = g.request_id WHERE g.id = ?`, job.GrantID).Scan(&actorID, &organizationID); err != nil {
		return domain.AuditEvent{}, fmt.Errorf("load delivery audit identity: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE grants SET consumed_quota = consumed_quota + ? WHERE id = ? AND consumed_quota + ? <= granted_quota`, job.Amount, job.GrantID, job.Amount)
	if err != nil {
		return domain.AuditEvent{}, fmt.Errorf("consume grant quota: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return domain.AuditEvent{}, apperror.New(apperror.ErrConflict, "grant quota is no longer available")
	}
	if _, err = tx.ExecContext(ctx, `UPDATE quota_reservations SET status = 'consumed', updated_at = ? WHERE grant_id = ? AND status = 'reserved'`, now.UTC(), job.GrantID); err != nil {
		return domain.AuditEvent{}, fmt.Errorf("consume reservation: %w", err)
	}
	result, err = tx.ExecContext(ctx, `UPDATE delivery_jobs SET status = 'succeeded', lease_owner = '', lease_until = NULL, last_error = '', updated_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?`, now.UTC(), jobID, owner)
	if err != nil {
		return domain.AuditEvent{}, fmt.Errorf("complete delivery: %w", err)
	}
	changed, _ = result.RowsAffected()
	if changed != 1 {
		return domain.AuditEvent{}, apperror.New(apperror.ErrConflict, "delivery lease changed before completion")
	}
	requestID := fmt.Sprintf("worker:%s:delivery:%d", owner, jobID)
	return domain.AuditEvent{
		ActorID: actorID, Organization: organizationID, Action: "delivery.complete",
		ObjectType: "delivery_job", ObjectID: jobID, Result: "success", RequestID: requestID,
		Detail:        fmt.Sprintf("grant=%d amount=%d owner=%s", job.GrantID, job.Amount, owner),
		CorrelationID: requestID, CreatedAt: now.UTC(),
	}, nil
}

func (s *Store) RecordDeliveryCompletionAudit(ctx context.Context, event domain.AuditEvent) error {
	return s.AppendAudit(ctx, nil, event)
}

func (s *Store) RetryDelivery(ctx context.Context, jobID int64, owner, message string, availableAt, now time.Time) error {
	return s.transitionDelivery(ctx, jobID, owner, domain.DeliveryRetryWait, message, availableAt, now)
}

func (s *Store) FailDelivery(ctx context.Context, jobID int64, owner, message string, now time.Time) error {
	return s.transitionDelivery(ctx, jobID, owner, domain.DeliveryDead, message, now, now)
}

func (s *Store) transitionDelivery(ctx context.Context, id int64, owner string, status domain.DeliveryStatus, message string, availableAt, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE delivery_jobs SET status = ?, available_at = ?, lease_owner = '', lease_until = NULL, last_error = ?, updated_at = ? WHERE id = ? AND status = 'running' AND lease_owner = ?`, status, availableAt.UTC(), message, now.UTC(), id, owner)
	if err != nil {
		return fmt.Errorf("transition delivery job: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return apperror.New(apperror.ErrConflict, "delivery lease changed before transition")
	}
	return nil
}

func (s *Store) GetGrant(ctx context.Context, id int64) (domain.Grant, error) {
	var grant domain.Grant
	err := s.db.QueryRowContext(ctx, `SELECT id, request_id, dataset_id, consumer_organization_id, granted_quota, consumed_quota, valid_from, valid_until, created_at FROM grants WHERE id = ?`, id).Scan(
		&grant.ID, &grant.RequestID, &grant.DatasetID, &grant.ConsumerOrgID, &grant.GrantedQuota, &grant.ConsumedQuota, &grant.ValidFrom, &grant.ValidUntil, &grant.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Grant{}, apperror.New(apperror.ErrNotFound, "grant not found")
	}
	if err != nil {
		return domain.Grant{}, fmt.Errorf("get grant: %w", err)
	}
	return grant, nil
}
