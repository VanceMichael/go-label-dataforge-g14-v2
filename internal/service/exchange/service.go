package exchange

import (
	"context"
	"errors"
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

type RequestInput struct {
	DatasetID  int64     `json:"dataset_id"`
	Purpose    string    `json:"purpose"`
	Quota      int64     `json:"quota"`
	ValidFrom  time.Time `json:"valid_from"`
	ValidUntil time.Time `json:"valid_until"`
}

type ApprovalResult struct {
	Grant    domain.Grant       `json:"grant"`
	Delivery domain.DeliveryJob `json:"delivery"`
}

func New(store repository.Store, source clock.Clock) *Service {
	return &Service{store: store, clock: source}
}

func (s *Service) Request(ctx context.Context, actor domain.Principal, input RequestInput, idempotencyKey, requestID string) (domain.AccessRequest, bool, error) {
	if !actor.Is(domain.RoleConsumer) {
		return domain.AccessRequest{}, false, apperror.New(apperror.ErrForbidden, "only a consumer can request dataset access")
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		return domain.AccessRequest{}, false, apperror.New(apperror.ErrInvalid, "Idempotency-Key is required")
	}
	request, err := domain.NewAccessRequest(input.DatasetID, actor.Organization, actor.UserID, input.Quota, input.Purpose, input.ValidFrom, input.ValidUntil, s.clock.Now())
	if err != nil {
		return domain.AccessRequest{}, false, apperror.Wrap(apperror.ErrInvalid, "access request is invalid", err)
	}
	scope := fmt.Sprintf("org:%d:POST:/v1/access-requests", actor.Organization)
	existing, found, err := s.store.FindAccessRequestByIdempotency(ctx, scope, idempotencyKey)
	if err != nil {
		return domain.AccessRequest{}, false, err
	}
	if found {
		return existing, true, nil
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return domain.AccessRequest{}, false, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	created, replayed, err := s.store.CreateAccessRequestTx(ctx, tx, request)
	if err != nil {
		return domain.AccessRequest{}, false, err
	}
	if !replayed {
		if err := s.store.AppendAudit(ctx, tx, domain.AuditEvent{
			ActorID:       actor.UserID,
			Organization:  actor.Organization,
			Action:        "access.request",
			ObjectType:    "access_request",
			ObjectID:      created.ID,
			Result:        "success",
			RequestID:     requestID,
			Detail:        fmt.Sprintf("dataset=%d quota=%d", created.DatasetID, created.RequestedQuota),
			CorrelationID: requestID,
			CreatedAt:     s.clock.Now(),
		}); err != nil {
			return domain.AccessRequest{}, false, fmt.Errorf("audit access request: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.AccessRequest{}, false, fmt.Errorf("commit access request and audit: %w", err)
	}
	committed = true
	if err := s.store.BindAccessRequestIdempotency(ctx, scope, idempotencyKey, created.ID, created.CreatedAt); err != nil && !errors.Is(err, apperror.ErrConflict) {
		return domain.AccessRequest{}, false, fmt.Errorf("bind access request idempotency: %w", err)
	}
	return created, replayed, nil
}

func (s *Service) Approve(ctx context.Context, actor domain.Principal, requestIDValue, version int64, requestIDHeader string) (ApprovalResult, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		result, err := s.approveOnce(ctx, actor, requestIDValue, version, requestIDHeader)
		if err == nil {
			return result, nil
		}
		lastErr = err
		if !strings.Contains(err.Error(), "database is locked") {
			return ApprovalResult{}, err
		}
		select {
		case <-ctx.Done():
			return ApprovalResult{}, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 15 * time.Millisecond):
		}
	}
	return ApprovalResult{}, apperror.Wrap(apperror.ErrConflict, "approval could not acquire the database write lock", lastErr)
}

func (s *Service) approveOnce(ctx context.Context, actor domain.Principal, requestIDValue, version int64, requestIDHeader string) (ApprovalResult, error) {
	if !actor.Is(domain.RoleSteward) {
		return ApprovalResult{}, apperror.New(apperror.ErrForbidden, "only a steward can approve access")
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return ApprovalResult{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	now := s.clock.Now()
	grant, delivery, err := s.store.ApproveAccessRequest(ctx, tx, requestIDValue, version, actor.UserID, requestIDHeader, now)
	if err != nil {
		return ApprovalResult{}, err
	}
	if err = s.store.AppendAudit(ctx, tx, domain.AuditEvent{
		ActorID:       actor.UserID,
		Organization:  grant.ConsumerOrgID,
		Action:        "access.approve",
		ObjectType:    "access_request",
		ObjectID:      requestIDValue,
		Result:        "success",
		RequestID:     requestIDHeader,
		Detail:        fmt.Sprintf("grant=%d delivery=%d quota=%d", grant.ID, delivery.ID, grant.GrantedQuota),
		CorrelationID: requestIDHeader,
		CreatedAt:     now,
	}); err != nil {
		return ApprovalResult{}, fmt.Errorf("audit access approval: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return ApprovalResult{}, fmt.Errorf("commit access approval: %w", err)
	}
	committed = true
	return ApprovalResult{Grant: grant, Delivery: delivery}, nil
}

func (s *Service) Reject(ctx context.Context, actor domain.Principal, id, version int64, reason, requestID string) (domain.AccessRequest, error) {
	if !actor.Is(domain.RoleSteward) {
		return domain.AccessRequest{}, apperror.New(apperror.ErrForbidden, "only a steward can reject access")
	}
	reason = strings.TrimSpace(reason)
	if len(reason) < 8 {
		return domain.AccessRequest{}, apperror.New(apperror.ErrInvalid, "a meaningful rejection reason is required")
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return domain.AccessRequest{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	request, err := s.store.RejectAccessRequestTx(ctx, tx, id, version, actor.UserID, reason, requestID, s.clock.Now())
	if err != nil {
		return domain.AccessRequest{}, err
	}
	if err := s.store.AppendAudit(ctx, tx, domain.AuditEvent{
		ActorID:       actor.UserID,
		Organization:  request.ConsumerOrgID,
		Action:        "access.reject",
		ObjectType:    "access_request",
		ObjectID:      request.ID,
		Result:        "success",
		RequestID:     requestID,
		Detail:        reason,
		CorrelationID: requestID,
		CreatedAt:     s.clock.Now(),
	}); err != nil {
		return domain.AccessRequest{}, fmt.Errorf("audit access rejection: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return domain.AccessRequest{}, fmt.Errorf("commit access rejection: %w", err)
	}
	committed = true
	return request, nil
}

func (s *Service) GetRequest(ctx context.Context, actor domain.Principal, id int64) (domain.AccessRequest, error) {
	request, err := s.store.GetAccessRequest(ctx, id)
	if err != nil {
		return domain.AccessRequest{}, err
	}
	if !actor.Is(domain.RoleSteward) && actor.Organization != request.ConsumerOrgID {
		return domain.AccessRequest{}, apperror.New(apperror.ErrForbidden, "access request belongs to another organization")
	}
	return request, nil
}

func (s *Service) GetGrant(ctx context.Context, actor domain.Principal, id int64) (domain.Grant, error) {
	grant, err := s.store.GetGrant(ctx, id)
	if err != nil {
		return domain.Grant{}, err
	}
	if !actor.Is(domain.RoleSteward) && actor.Organization != grant.ConsumerOrgID {
		return domain.Grant{}, apperror.New(apperror.ErrForbidden, "grant belongs to another organization")
	}
	return grant, nil
}
