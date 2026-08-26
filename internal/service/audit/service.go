package audit

import (
	"context"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
)

type Service struct {
	store repository.Store
}

func New(store repository.Store) *Service {
	return &Service{store: store}
}

func (s *Service) List(ctx context.Context, actor domain.Principal, organization int64, limit, offset int) (domain.Page[domain.AuditEvent], error) {
	if organization <= 0 {
		organization = actor.Organization
	}
	if !actor.Is(domain.RoleSteward) && actor.Organization != organization {
		return domain.Page[domain.AuditEvent]{}, apperror.New(apperror.ErrForbidden, "audit events belong to another organization")
	}
	return s.store.ListAudit(ctx, organization, limit, offset)
}
