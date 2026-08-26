package sqlite

import (
	"context"
	"fmt"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
)

func (s *Store) AppendAudit(ctx context.Context, value repository.Tx, event domain.AuditEvent) error {
	var q queryer = s.db
	if value != nil {
		tx, err := sqlTx(value)
		if err != nil {
			return err
		}
		q = tx
	}
	result, err := q.ExecContext(ctx, `INSERT INTO audit_events(actor_id, organization_id, action, object_type, object_id, result, request_id, detail, correlation_id, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.ActorID, event.Organization, event.Action, event.ObjectType, event.ObjectID, event.Result,
		event.RequestID, event.Detail, event.CorrelationID, event.CreatedAt.UTC())
	if err != nil {
		return fmt.Errorf("append audit event: %w", err)
	}
	event.ID, err = result.LastInsertId()
	if err != nil {
		return fmt.Errorf("audit event id: %w", err)
	}
	return nil
}

func (s *Store) ListAudit(ctx context.Context, organization int64, limit, offset int) (domain.Page[domain.AuditEvent], error) {
	limit, offset = domain.NormalizePage(limit, offset)
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE organization_id = ?`, organization).Scan(&total); err != nil {
		return domain.Page[domain.AuditEvent]{}, fmt.Errorf("count audit events: %w", err)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, actor_id, organization_id, action, object_type, object_id, result, request_id, detail, correlation_id, created_at
		FROM audit_events WHERE organization_id = ? ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, organization, limit, offset)
	if err != nil {
		return domain.Page[domain.AuditEvent]{}, fmt.Errorf("list audit events: %w", err)
	}
	defer rows.Close()
	items := make([]domain.AuditEvent, 0, limit)
	for rows.Next() {
		var item domain.AuditEvent
		if err := rows.Scan(&item.ID, &item.ActorID, &item.Organization, &item.Action, &item.ObjectType, &item.ObjectID,
			&item.Result, &item.RequestID, &item.Detail, &item.CorrelationID, &item.CreatedAt); err != nil {
			return domain.Page[domain.AuditEvent]{}, fmt.Errorf("scan audit event: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return domain.Page[domain.AuditEvent]{}, fmt.Errorf("iterate audit events: %w", err)
	}
	return domain.Page[domain.AuditEvent]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}
