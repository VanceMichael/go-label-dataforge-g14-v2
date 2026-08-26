package governance

import (
	"context"
	"fmt"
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

type ClosureResult struct {
	Lifecycle domain.AuthorizationLifecycle  `json:"lifecycle"`
	Job       domain.AuthorizationArchiveJob `json:"archive_job"`
}

func New(store repository.Store, source clock.Clock) *Service {
	return &Service{store: store, clock: source}
}

func (s *Service) RequestClosure(ctx context.Context, actor domain.Principal, grantID int64, reason, requestID string) (ClosureResult, error) {
	grant, err := s.store.GetGrant(ctx, grantID)
	if err != nil {
		return ClosureResult{}, err
	}
	if !actor.Is(domain.RoleSteward) && (!actor.Is(domain.RoleConsumer) || actor.Organization != grant.ConsumerOrgID) {
		return ClosureResult{}, apperror.New(apperror.ErrForbidden, "only the owning consumer or a steward can request authorization closure")
	}
	lifecycle, err := domain.NewClosureRequest(grantID, actor.UserID, reason, s.clock.Now())
	if err != nil {
		return ClosureResult{}, apperror.Wrap(apperror.ErrInvalid, "authorization closure request is invalid", err)
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return ClosureResult{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	created, job, err := s.store.RequestAuthorizationClosure(ctx, tx, lifecycle, requestID)
	if err != nil {
		return ClosureResult{}, err
	}
	if err := s.store.AppendAudit(ctx, tx, domain.AuditEvent{ActorID: actor.UserID, Organization: grant.ConsumerOrgID, Action: "authorization.closure.request",
		ObjectType: "grant", ObjectID: grantID, Result: string(created.Status), RequestID: requestID, Detail: created.ClosureReason,
		CorrelationID: requestID, CreatedAt: s.clock.Now()}); err != nil {
		return ClosureResult{}, fmt.Errorf("audit authorization closure request: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return ClosureResult{}, fmt.Errorf("commit authorization closure request: %w", err)
	}
	committed = true
	return ClosureResult{Lifecycle: created, Job: job}, nil
}

func (s *Service) Get(ctx context.Context, actor domain.Principal, grantID int64) (domain.AuthorizationLifecycle, error) {
	grant, err := s.store.GetGrant(ctx, grantID)
	if err != nil {
		return domain.AuthorizationLifecycle{}, err
	}
	if !actor.Is(domain.RoleSteward) && actor.Organization != grant.ConsumerOrgID {
		return domain.AuthorizationLifecycle{}, apperror.New(apperror.ErrForbidden, "authorization belongs to another organization")
	}
	return s.store.GetAuthorizationLifecycle(ctx, grantID)
}

func (s *Service) Archive(ctx context.Context, actor domain.Principal, grantID, expectedVersion int64, requestID string) (domain.AuthorizationLifecycle, error) {
	if !actor.Is(domain.RoleSteward) {
		return domain.AuthorizationLifecycle{}, apperror.New(apperror.ErrForbidden, "only a steward can archive a closed authorization")
	}
	grant, err := s.store.GetGrant(ctx, grantID)
	if err != nil {
		return domain.AuthorizationLifecycle{}, err
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return domain.AuthorizationLifecycle{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	archived, err := s.store.ArchiveAuthorization(ctx, tx, grantID, expectedVersion, actor.UserID, requestID, s.clock.Now())
	if err != nil {
		return domain.AuthorizationLifecycle{}, err
	}
	if err := s.store.AppendAudit(ctx, tx, domain.AuditEvent{ActorID: actor.UserID, Organization: grant.ConsumerOrgID, Action: "authorization.archive",
		ObjectType: "grant", ObjectID: grantID, Result: string(archived.Status), RequestID: requestID,
		Detail: fmt.Sprintf("closed_at=%s retention_until=%s", formatOptionalTime(archived.ClosedAt), formatOptionalTime(archived.RetentionUntil)), CorrelationID: requestID, CreatedAt: s.clock.Now()}); err != nil {
		return domain.AuthorizationLifecycle{}, fmt.Errorf("audit authorization archive: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return domain.AuthorizationLifecycle{}, fmt.Errorf("commit authorization archive: %w", err)
	}
	committed = true
	return archived, nil
}

func formatOptionalTime(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}
