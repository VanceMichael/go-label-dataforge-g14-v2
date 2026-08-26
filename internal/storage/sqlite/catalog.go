package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
)

func (s *Store) CreateDataset(ctx context.Context, dataset domain.Dataset) (domain.Dataset, error) {
	return createDataset(ctx, s.db, dataset)
}

func (s *Store) CreateDatasetTx(ctx context.Context, value repository.Tx, dataset domain.Dataset) (domain.Dataset, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.Dataset{}, err
	}
	return createDataset(ctx, tx, dataset)
}

func createDataset(ctx context.Context, q queryer, dataset domain.Dataset) (domain.Dataset, error) {
	result, err := q.ExecContext(ctx, `INSERT INTO datasets(organization_id, name, description, industry, status, daily_quota, reserved_quota, version, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, dataset.OrganizationID, dataset.Name, dataset.Description, dataset.Industry, dataset.Status,
		dataset.DailyQuota, dataset.ReservedQuota, dataset.Version, dataset.CreatedBy, dataset.CreatedAt.UTC(), dataset.UpdatedAt.UTC())
	if err != nil {
		return domain.Dataset{}, apperror.Wrap(apperror.ErrConflict, "dataset name already exists for organization", err)
	}
	dataset.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Dataset{}, fmt.Errorf("dataset id: %w", err)
	}
	return dataset, nil
}

func (s *Store) GetDataset(ctx context.Context, id int64) (domain.Dataset, error) {
	return getDataset(ctx, s.db, id)
}

func getDataset(ctx context.Context, q queryer, id int64) (domain.Dataset, error) {
	return scanDataset(q.QueryRowContext(ctx, `SELECT id, organization_id, name, description, industry, status, daily_quota, reserved_quota, version, created_by, created_at, updated_at FROM datasets WHERE id = ?`, id))
}

func scanDataset(row *sql.Row) (domain.Dataset, error) {
	var dataset domain.Dataset
	err := row.Scan(&dataset.ID, &dataset.OrganizationID, &dataset.Name, &dataset.Description, &dataset.Industry, &dataset.Status,
		&dataset.DailyQuota, &dataset.ReservedQuota, &dataset.Version, &dataset.CreatedBy, &dataset.CreatedAt, &dataset.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Dataset{}, apperror.New(apperror.ErrNotFound, "dataset not found")
	}
	if err != nil {
		return domain.Dataset{}, fmt.Errorf("scan dataset: %w", err)
	}
	return dataset, nil
}

func (s *Store) UpdateDatasetStatus(ctx context.Context, id, expectedVersion int64, next domain.DatasetStatus, now time.Time) (domain.Dataset, error) {
	return updateDatasetStatus(ctx, s.db, id, expectedVersion, next, now)
}

func (s *Store) UpdateDatasetStatusTx(ctx context.Context, value repository.Tx, id, expectedVersion int64, next domain.DatasetStatus, now time.Time) (domain.Dataset, error) {
	tx, err := sqlTx(value)
	if err != nil {
		return domain.Dataset{}, err
	}
	return updateDatasetStatus(ctx, tx, id, expectedVersion, next, now)
}

func updateDatasetStatus(ctx context.Context, q queryer, id, expectedVersion int64, next domain.DatasetStatus, now time.Time) (domain.Dataset, error) {
	current, err := getDataset(ctx, q, id)
	if err != nil {
		return domain.Dataset{}, err
	}
	if current.Version != expectedVersion {
		return domain.Dataset{}, apperror.New(apperror.ErrConflict, "dataset version changed")
	}
	if err := current.Transition(next, now); err != nil {
		return domain.Dataset{}, apperror.Wrap(apperror.ErrConflict, "dataset state transition rejected", err)
	}
	result, err := q.ExecContext(ctx, `UPDATE datasets SET status = ?, version = ?, updated_at = ? WHERE id = ? AND version = ?`,
		current.Status, current.Version, current.UpdatedAt, id, expectedVersion)
	if err != nil {
		return domain.Dataset{}, fmt.Errorf("update dataset status: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return domain.Dataset{}, fmt.Errorf("dataset update result: %w", err)
	}
	if changed != 1 {
		return domain.Dataset{}, apperror.New(apperror.ErrConflict, "dataset was concurrently updated")
	}
	return current, nil
}

func (s *Store) ListDatasets(ctx context.Context, filter domain.DatasetFilter) (domain.Page[domain.Dataset], error) {
	filter.Limit, filter.Offset = domain.NormalizePage(filter.Limit, filter.Offset)
	where := []string{"1 = 1"}
	args := make([]any, 0, 6)
	if filter.Industry != "" {
		where = append(where, "industry = ?")
		args = append(args, filter.Industry)
	}
	if filter.Status != "" {
		where = append(where, "status = ?")
		args = append(args, filter.Status)
	}
	if filter.VisibleToOrganization > 0 {
		where = append(where, "(status = 'published' OR organization_id = ?)")
		args = append(args, filter.VisibleToOrganization)
	}
	if filter.Query != "" {
		where = append(where, "(name LIKE ? OR description LIKE ?)")
		query := "%" + filter.Query + "%"
		args = append(args, query, query)
	}
	clause := strings.Join(where, " AND ")
	var total int64
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM datasets WHERE "+clause, args...).Scan(&total); err != nil {
		return domain.Page[domain.Dataset]{}, fmt.Errorf("count datasets: %w", err)
	}
	order := "updated_at DESC, id DESC"
	if filter.Sort == "name" {
		order = "name ASC, id ASC"
	}
	queryArgs := append(append([]any{}, args...), filter.Limit, filter.Offset)
	rows, err := s.db.QueryContext(ctx, `SELECT id, organization_id, name, description, industry, status, daily_quota, reserved_quota, version, created_by, created_at, updated_at
		FROM datasets WHERE `+clause+` ORDER BY `+order+` LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return domain.Page[domain.Dataset]{}, fmt.Errorf("list datasets: %w", err)
	}
	defer rows.Close()
	items := make([]domain.Dataset, 0, filter.Limit)
	for rows.Next() {
		var item domain.Dataset
		if err := rows.Scan(&item.ID, &item.OrganizationID, &item.Name, &item.Description, &item.Industry, &item.Status,
			&item.DailyQuota, &item.ReservedQuota, &item.Version, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return domain.Page[domain.Dataset]{}, fmt.Errorf("scan dataset list: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return domain.Page[domain.Dataset]{}, fmt.Errorf("iterate datasets: %w", err)
	}
	return domain.Page[domain.Dataset]{Items: items, Total: total, Limit: filter.Limit, Offset: filter.Offset}, nil
}
