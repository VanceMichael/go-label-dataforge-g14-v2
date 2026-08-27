package usage

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/clock"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
)

type Service struct {
	store repository.Store
	clock clock.Clock
}

func New(store repository.Store, source clock.Clock) *Service {
	return &Service{store: store, clock: source}
}

func (s *Service) Submit(ctx context.Context, actor domain.Principal, grantID, amount int64, period, purpose, requestID string) (domain.UsageRecord, error) {
	if !actor.Is(domain.RoleConsumer) {
		return domain.UsageRecord{}, apperror.New(apperror.ErrForbidden, "only a consumer can submit usage")
	}
	if strings.TrimSpace(period) == "" || strings.TrimSpace(purpose) == "" {
		return domain.UsageRecord{}, apperror.New(apperror.ErrInvalid, "period and purpose are required")
	}
	grant, err := s.store.GetGrant(ctx, grantID)
	if err != nil {
		return domain.UsageRecord{}, err
	}
	if grant.ConsumerOrgID != actor.Organization {
		return domain.UsageRecord{}, apperror.New(apperror.ErrForbidden, "grant belongs to another organization")
	}
	record, err := domain.NewUsageRecord(grant.ID, grant.DatasetID, actor.Organization, actor.UserID, amount, period, purpose, s.clock.Now())
	if err != nil {
		return domain.UsageRecord{}, apperror.Wrap(apperror.ErrInvalid, "usage is invalid", err)
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return domain.UsageRecord{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	created, err := s.store.CreateUsageTx(ctx, tx, record)
	if err != nil {
		return domain.UsageRecord{}, err
	}
	if err := s.store.AppendAudit(ctx, tx, domain.AuditEvent{ActorID: actor.UserID, Organization: actor.Organization, Action: "usage.submit", ObjectType: "usage_record", ObjectID: created.ID, Result: "pending", RequestID: requestID, Detail: fmt.Sprintf("grant=%d amount=%d period=%s", grant.ID, amount, period), CorrelationID: requestID, CreatedAt: s.clock.Now()}); err != nil {
		return domain.UsageRecord{}, fmt.Errorf("audit usage submission: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return domain.UsageRecord{}, fmt.Errorf("commit usage submission: %w", err)
	}
	committed = true
	return created, nil
}

func (s *Service) Review(ctx context.Context, actor domain.Principal, id int64, accept bool, note, requestID string) (domain.UsageRecord, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		reviewed, err := s.reviewOnce(ctx, actor, id, accept, note, requestID)
		if err == nil {
			return reviewed, nil
		}
		lastErr = err
		if !strings.Contains(err.Error(), "database is locked") {
			return domain.UsageRecord{}, err
		}
		select {
		case <-ctx.Done():
			return domain.UsageRecord{}, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 15 * time.Millisecond):
		}
	}
	return domain.UsageRecord{}, apperror.Wrap(apperror.ErrConflict, "usage review could not acquire the database write lock", lastErr)
}

func (s *Service) reviewOnce(ctx context.Context, actor domain.Principal, id int64, accept bool, note, requestID string) (domain.UsageRecord, error) {
	if !actor.Is(domain.RoleSteward) {
		return domain.UsageRecord{}, apperror.New(apperror.ErrForbidden, "only a steward can review usage")
	}
	u, err := s.store.GetUsage(ctx, id)
	if err != nil {
		return domain.UsageRecord{}, err
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return domain.UsageRecord{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	reviewed, err := s.store.ReviewUsage(ctx, tx, id, actor.UserID, accept, strings.TrimSpace(note), s.clock.Now())
	if err != nil {
		return domain.UsageRecord{}, err
	}
	if err := s.store.AppendAudit(ctx, tx, domain.AuditEvent{ActorID: actor.UserID, Organization: u.ConsumerOrg, Action: "usage.review", ObjectType: "usage_record", ObjectID: id, Result: string(reviewed.Status), RequestID: requestID, Detail: fmt.Sprintf("grant=%d amount=%d", u.GrantID, u.Amount), CorrelationID: requestID, CreatedAt: s.clock.Now()}); err != nil {
		return domain.UsageRecord{}, fmt.Errorf("audit usage review: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return domain.UsageRecord{}, fmt.Errorf("commit usage review: %w", err)
	}
	committed = true
	return reviewed, nil
}

func (s *Service) Get(ctx context.Context, actor domain.Principal, id int64) (domain.UsageRecord, error) {
	u, err := s.store.GetUsage(ctx, id)
	if err != nil {
		return domain.UsageRecord{}, err
	}
	if !actor.Is(domain.RoleSteward) && actor.Organization != u.ConsumerOrg {
		return domain.UsageRecord{}, apperror.New(apperror.ErrForbidden, "usage belongs to another organization")
	}
	return u, nil
}

func (s *Service) List(ctx context.Context, actor domain.Principal, grantID int64, limit, offset int) (domain.Page[domain.UsageRecord], error) {
	grant, err := s.store.GetGrant(ctx, grantID)
	if err != nil {
		return domain.Page[domain.UsageRecord]{}, err
	}
	if !actor.Is(domain.RoleSteward) && actor.Organization != grant.ConsumerOrgID {
		return domain.Page[domain.UsageRecord]{}, apperror.New(apperror.ErrForbidden, "grant belongs to another organization")
	}
	return s.store.ListUsage(ctx, grantID, limit, offset)
}
