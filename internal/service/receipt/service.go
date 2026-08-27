package receipt

import (
	"context"
	"fmt"
	"strings"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/clock"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
)

type Service struct {
	store repository.Store
	clock clock.Clock
}

type SubmitInput struct {
	DeliveryJobID int64  `json:"delivery_job_id"`
	GrantID       int64  `json:"grant_id"`
	ClaimedAmount int64  `json:"claimed_amount"`
	Checksum      string `json:"checksum"`
}

type SubmitResult struct {
	Receipt domain.DeliveryReceipt          `json:"receipt"`
	Job     domain.ReceiptReconciliationJob `json:"reconciliation_job"`
}

type ResolutionResult struct {
	Dispute domain.ReconciliationDispute `json:"dispute"`
	Receipt domain.DeliveryReceipt       `json:"receipt"`
}

func New(store repository.Store, source clock.Clock) *Service {
	return &Service{store: store, clock: source}
}

func (s *Service) Submit(ctx context.Context, actor domain.Principal, input SubmitInput, requestID string) (SubmitResult, error) {
	if !actor.Is(domain.RoleConsumer) {
		return SubmitResult{}, apperror.New(apperror.ErrForbidden, "only a consumer can submit a delivery receipt")
	}
	grant, err := s.store.GetGrant(ctx, input.GrantID)
	if err != nil {
		return SubmitResult{}, err
	}
	if grant.ConsumerOrgID != actor.Organization {
		return SubmitResult{}, apperror.New(apperror.ErrForbidden, "grant belongs to another organization")
	}
	receipt, err := domain.NewDeliveryReceipt(input.DeliveryJobID, input.GrantID, actor.Organization, actor.UserID, input.ClaimedAmount, input.Checksum, s.clock.Now())
	if err != nil {
		return SubmitResult{}, apperror.Wrap(apperror.ErrInvalid, "delivery receipt is invalid", err)
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return SubmitResult{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	created, err := s.store.CreateReceiptOnly(ctx, tx, receipt, requestID)
	if err != nil {
		return SubmitResult{}, err
	}
	if err := s.store.AppendAudit(ctx, tx, domain.AuditEvent{ActorID: actor.UserID, Organization: actor.Organization, Action: "delivery.receipt.submit",
		ObjectType: "delivery_receipt", ObjectID: created.ID, Result: "pending", RequestID: requestID,
		Detail: fmt.Sprintf("delivery=%d grant=%d claimed_amount=%d", created.DeliveryJobID, created.GrantID, created.ClaimedAmount), CorrelationID: requestID, CreatedAt: s.clock.Now()}); err != nil {
		return SubmitResult{}, fmt.Errorf("audit delivery receipt submission: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return SubmitResult{}, fmt.Errorf("commit delivery receipt submission: %w", err)
	}
	committed = true
	job, err := s.store.CreateReceiptJob(ctx, created)
	if err != nil {
		return SubmitResult{}, fmt.Errorf("schedule receipt reconciliation: %w", err)
	}
	return SubmitResult{Receipt: created, Job: job}, nil
}

func (s *Service) Get(ctx context.Context, actor domain.Principal, id int64) (domain.DeliveryReceipt, error) {
	receipt, err := s.store.GetReceipt(ctx, id)
	if err != nil {
		return domain.DeliveryReceipt{}, err
	}
	if !actor.Is(domain.RoleSteward) && receipt.ConsumerOrgID != actor.Organization {
		return domain.DeliveryReceipt{}, apperror.New(apperror.ErrForbidden, "delivery receipt belongs to another organization")
	}
	return receipt, nil
}

func (s *Service) Resolve(ctx context.Context, actor domain.Principal, disputeID, expectedVersion int64, acceptReceipt bool, resolution, requestID string) (ResolutionResult, error) {
	if !actor.Is(domain.RoleSteward) {
		return ResolutionResult{}, apperror.New(apperror.ErrForbidden, "only a steward can resolve reconciliation disputes")
	}
	resolution = strings.TrimSpace(resolution)
	if len(resolution) < 8 || len(resolution) > 1000 {
		return ResolutionResult{}, apperror.New(apperror.ErrInvalid, "a resolution of 8 to 1000 characters is required")
	}
	dispute, err := s.store.GetDispute(ctx, disputeID)
	if err != nil {
		return ResolutionResult{}, err
	}
	receipt, err := s.store.GetReceipt(ctx, dispute.ReceiptID)
	if err != nil {
		return ResolutionResult{}, err
	}
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return ResolutionResult{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	resolved, updatedReceipt, err := s.store.ResolveDispute(ctx, tx, disputeID, expectedVersion, actor.UserID, acceptReceipt, resolution, requestID, s.clock.Now())
	if err != nil {
		return ResolutionResult{}, err
	}
	if err := s.store.AppendAudit(ctx, tx, domain.AuditEvent{ActorID: actor.UserID, Organization: receipt.ConsumerOrgID, Action: "delivery.reconciliation.resolve",
		ObjectType: "reconciliation_dispute", ObjectID: resolved.ID, Result: string(resolved.Status), RequestID: requestID,
		Detail: fmt.Sprintf("receipt=%d accepted=%t resolution=%s", receipt.ID, acceptReceipt, resolution), CorrelationID: requestID, CreatedAt: s.clock.Now()}); err != nil {
		return ResolutionResult{}, fmt.Errorf("audit reconciliation dispute resolution: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return ResolutionResult{}, fmt.Errorf("commit reconciliation dispute resolution: %w", err)
	}
	committed = true
	return ResolutionResult{Dispute: resolved, Receipt: updatedReceipt}, nil
}
