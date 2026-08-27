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

func (s *Store) CreateUsage(ctx context.Context, usage domain.UsageRecord) (domain.UsageRecord, error) {
	return createUsage(ctx, s.db, usage)
}

func (s *Store) CreateUsageTx(ctx context.Context, value repository.Tx, usage domain.UsageRecord) (domain.UsageRecord, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.UsageRecord{}, err
	}
	return createUsage(ctx, tx, usage)
}

func createUsage(ctx context.Context, q queryer, usage domain.UsageRecord) (domain.UsageRecord, error) {
	result, err := q.ExecContext(ctx, `INSERT INTO usage_records(grant_id, dataset_id, consumer_organization_id, submitted_by, amount, period, purpose, status, created_at) SELECT id, dataset_id, consumer_organization_id, ?, ?, ?, ?, 'pending', ? FROM grants WHERE id = ? AND valid_until > ?`, usage.SubmittedBy, usage.Amount, usage.Period, usage.Purpose, usage.CreatedAt, usage.GrantID, usage.CreatedAt)
	if err != nil {
		return domain.UsageRecord{}, fmt.Errorf("create usage: %w", err)
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return domain.UsageRecord{}, apperror.New(apperror.ErrConflict, "grant is unavailable for usage")
	}
	usage.ID, err = result.LastInsertId()
	if err != nil {
		return domain.UsageRecord{}, fmt.Errorf("usage id: %w", err)
	}
	return usage, nil
}

func (s *Store) GetUsage(ctx context.Context, id int64) (domain.UsageRecord, error) {
	return getUsage(ctx, s.db, id)
}

func getUsage(ctx context.Context, q queryer, id int64) (domain.UsageRecord, error) {
	var u domain.UsageRecord
	err := q.QueryRowContext(ctx, `SELECT id, grant_id, dataset_id, consumer_organization_id, submitted_by, amount, period, purpose, status, review_note, reviewed_by, created_at, reviewed_at FROM usage_records WHERE id = ?`, id).Scan(&u.ID, &u.GrantID, &u.DatasetID, &u.ConsumerOrg, &u.SubmittedBy, &u.Amount, &u.Period, &u.Purpose, &u.Status, &u.ReviewNote, &u.ReviewedBy, &u.CreatedAt, &u.ReviewedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.UsageRecord{}, apperror.New(apperror.ErrNotFound, "usage record not found")
	}
	if err != nil {
		return domain.UsageRecord{}, fmt.Errorf("get usage: %w", err)
	}
	return u, nil
}

func (s *Store) ReviewUsage(ctx context.Context, value repository.Tx, id int64, reviewerID int64, accept bool, note string, now time.Time) (domain.UsageRecord, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.UsageRecord{}, err
	}
	u, err := getUsage(ctx, tx, id)
	if err != nil {
		return domain.UsageRecord{}, err
	}
	if u.Status != domain.UsagePending {
		return domain.UsageRecord{}, apperror.New(apperror.ErrConflict, "usage record is already reviewed")
	}
	status := domain.UsageRejected
	if accept {
		status = domain.UsageAccepted
	}
	if accept {
		result, err := tx.ExecContext(ctx, `UPDATE grants SET consumed_quota = consumed_quota + ? WHERE id = ? AND consumed_quota + ? <= granted_quota AND valid_until > ?`, u.Amount, u.GrantID, u.Amount, now.UTC())
		if err != nil {
			return domain.UsageRecord{}, fmt.Errorf("consume grant quota: %w", err)
		}
		changed, _ := result.RowsAffected()
		if changed != 1 {
			return domain.UsageRecord{}, apperror.New(apperror.ErrConflict, "grant quota is exhausted or expired")
		}
	}
	result, err := tx.ExecContext(ctx, `UPDATE usage_records SET status = ?, review_note = ?, reviewed_by = ?, reviewed_at = ? WHERE id = ? AND status = 'pending'`, status, note, reviewerID, now.UTC(), id)
	if err != nil {
		return domain.UsageRecord{}, fmt.Errorf("review usage: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return domain.UsageRecord{}, fmt.Errorf("review usage result: %w", err)
	}
	if changed != 1 {
		return domain.UsageRecord{}, apperror.New(apperror.ErrConflict, "usage record was concurrently reviewed")
	}
	return getUsage(ctx, tx, id)
}

func (s *Store) ListUsage(ctx context.Context, grantID int64, limit, offset int) (domain.Page[domain.UsageRecord], error) {
	limit, offset = domain.NormalizePage(limit, offset)
	var page domain.Page[domain.UsageRecord]
	page.Limit, page.Offset = limit, offset
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM usage_records WHERE grant_id = ?`, grantID).Scan(&page.Total); err != nil {
		return page, fmt.Errorf("count usage: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, grant_id, dataset_id, consumer_organization_id, submitted_by, amount, period, purpose, status, review_note, reviewed_by, created_at, reviewed_at FROM usage_records WHERE grant_id = ? ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, grantID, limit, offset)
	if err != nil {
		return page, fmt.Errorf("list usage: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var u domain.UsageRecord
		if err := rows.Scan(&u.ID, &u.GrantID, &u.DatasetID, &u.ConsumerOrg, &u.SubmittedBy, &u.Amount, &u.Period, &u.Purpose, &u.Status, &u.ReviewNote, &u.ReviewedBy, &u.CreatedAt, &u.ReviewedAt); err != nil {
			return page, err
		}
		page.Items = append(page.Items, u)
	}
	return page, rows.Err()
}
