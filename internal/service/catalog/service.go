package catalog

import (
	"context"
	"fmt"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/clock"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
)

type Service struct {
	store repository.Store
	clock clock.Clock
}

type CreateInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Industry    string `json:"industry"`
	DailyQuota  int64  `json:"daily_quota"`
}

func New(store repository.Store, source clock.Clock) *Service {
	return &Service{store: store, clock: source}
}

func (s *Service) Create(ctx context.Context, actor domain.Principal, input CreateInput, requestID string) (domain.Dataset, error) {
	if !actor.Is(domain.RolePublisher) {
		return domain.Dataset{}, apperror.New(apperror.ErrForbidden, "only a publisher can create a dataset")
	}
	dataset, err := domain.NewDataset(actor.Organization, actor.UserID, input.Name, input.Description, input.Industry, input.DailyQuota, s.clock.Now())
	if err != nil {
		return domain.Dataset{}, apperror.Wrap(apperror.ErrInvalid, "dataset is invalid", err)
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return domain.Dataset{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	created, err := s.store.CreateDatasetTx(ctx, tx, dataset)
	if err != nil {
		return domain.Dataset{}, err
	}
	if err := s.store.AppendAudit(ctx, tx, domain.AuditEvent{
		ActorID:       actor.UserID,
		Organization:  actor.Organization,
		Action:        "dataset.create",
		ObjectType:    "dataset",
		ObjectID:      created.ID,
		Result:        "success",
		RequestID:     requestID,
		Detail:        fmt.Sprintf("industry=%s quota=%d", created.Industry, created.DailyQuota),
		CorrelationID: requestID,
		CreatedAt:     s.clock.Now(),
	}); err != nil {
		return domain.Dataset{}, fmt.Errorf("audit dataset creation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return domain.Dataset{}, fmt.Errorf("commit dataset creation: %w", err)
	}
	committed = true
	return created, nil
}

func (s *Service) Transition(ctx context.Context, actor domain.Principal, id, version int64, next domain.DatasetStatus, requestID string) (domain.Dataset, error) {
	current, err := s.store.GetDataset(ctx, id)
	if err != nil {
		return domain.Dataset{}, err
	}
	if next == domain.DatasetReview {
		if !actor.Is(domain.RolePublisher) || actor.Organization != current.OrganizationID {
			return domain.Dataset{}, apperror.New(apperror.ErrForbidden, "publisher does not own this dataset")
		}
	} else if !actor.Is(domain.RoleSteward) {
		return domain.Dataset{}, apperror.New(apperror.ErrForbidden, "only a steward can publish, suspend, or retire a dataset")
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return domain.Dataset{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	updated, err := s.store.UpdateDatasetStatusTx(ctx, tx, id, version, next, s.clock.Now())
	if err != nil {
		return domain.Dataset{}, err
	}
	if err := s.store.AppendAudit(ctx, tx, domain.AuditEvent{
		ActorID:       actor.UserID,
		Organization:  current.OrganizationID,
		Action:        "dataset.transition",
		ObjectType:    "dataset",
		ObjectID:      id,
		Result:        "success",
		RequestID:     requestID,
		Detail:        fmt.Sprintf("from=%s to=%s version=%d", current.Status, updated.Status, updated.Version),
		CorrelationID: requestID,
		CreatedAt:     s.clock.Now(),
	}); err != nil {
		return domain.Dataset{}, fmt.Errorf("audit dataset transition: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return domain.Dataset{}, fmt.Errorf("commit dataset transition: %w", err)
	}
	committed = true
	return updated, nil
}

func (s *Service) Get(ctx context.Context, actor domain.Principal, id int64) (domain.Dataset, error) {
	dataset, err := s.store.GetDataset(ctx, id)
	if err != nil {
		return domain.Dataset{}, err
	}
	if dataset.Status != domain.DatasetPublished && !actor.Is(domain.RoleSteward) && actor.Organization != dataset.OrganizationID {
		return domain.Dataset{}, apperror.New(apperror.ErrForbidden, "dataset is not visible to this organization")
	}
	return dataset, nil
}

func (s *Service) List(ctx context.Context, actor domain.Principal, filter domain.DatasetFilter) (domain.Page[domain.Dataset], error) {
	if actor.Is(domain.RoleConsumer) {
		filter.Status = domain.DatasetPublished
	} else if actor.Is(domain.RolePublisher) {
		filter.VisibleToOrganization = actor.Organization
	}
	return s.store.ListDatasets(ctx, filter)
}
