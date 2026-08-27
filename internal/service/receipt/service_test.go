package receipt_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/receiptworker"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/receipt"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/worker"
)

func completedDelivery(t *testing.T, f *testsupport.Fixture, quota int64, key string) (domain.Grant, domain.DeliveryJob) {
	t.Helper()
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, quota, key)
	approved, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "receipt-approval")
	if err != nil {
		t.Fatalf("approve delivery: %v", err)
	}
	deliveryWorker := worker.New(f.Store, f.Clock, worker.Config{Owner: "receipt-delivery", Lease: time.Minute})
	if err := deliveryWorker.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("complete delivery: %v", err)
	}
	return approved.Grant, approved.Delivery
}

func TestReceiptVerificationAndOwnershipLifecycle(t *testing.T) {
	f := testsupport.New(t)
	grant, delivery := completedDelivery(t, f, 9, "receipt-verified")
	result, err := f.Receipt.Submit(context.Background(), f.ConsumerP, receipt.SubmitInput{DeliveryJobID: delivery.ID, GrantID: grant.ID, ClaimedAmount: 9, Checksum: "0123456789abcdef0123456789abcdef"}, "receipt-submit")
	if err != nil {
		t.Fatalf("submit receipt: %v", err)
	}
	if result.Receipt.Status != domain.ReceiptPending || result.Job.Status != domain.ReceiptJobQueued {
		t.Fatalf("submitted lifecycle: %+v", result)
	}
	reconciler := receiptworker.New(f.Store, f.Clock, receiptworker.Config{Owner: "receipt-checker", Lease: time.Minute})
	if err := reconciler.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	verified, err := f.Receipt.Get(context.Background(), f.ConsumerP, result.Receipt.ID)
	if err != nil {
		t.Fatalf("get verified receipt: %v", err)
	}
	if verified.Status != domain.ReceiptVerified || verified.Version != 2 {
		t.Fatalf("verified receipt: %+v", verified)
	}
	other := domain.Principal{UserID: 999, Organization: f.Publisher.Organization, Role: domain.RoleConsumer}
	if _, err := f.Receipt.Get(context.Background(), other, verified.ID); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("cross-organization receipt read: %v", err)
	}
	if _, err := f.Receipt.Submit(context.Background(), f.ConsumerP, receipt.SubmitInput{DeliveryJobID: delivery.ID, GrantID: grant.ID, ClaimedAmount: 9, Checksum: "fedcba9876543210fedcba9876543210"}, "duplicate"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("duplicate receipt: %v", err)
	}
}

func TestReceiptMismatchOpensAndResolvesDisputeAtomically(t *testing.T) {
	f := testsupport.New(t)
	grant, delivery := completedDelivery(t, f, 8, "receipt-dispute")
	result, err := f.Receipt.Submit(context.Background(), f.ConsumerP, receipt.SubmitInput{DeliveryJobID: delivery.ID, GrantID: grant.ID, ClaimedAmount: 6, Checksum: "abcdef0123456789abcdef0123456789"}, "receipt-mismatch")
	if err != nil {
		t.Fatalf("submit mismatched receipt: %v", err)
	}
	if err := receiptworker.New(f.Store, f.Clock, receiptworker.Config{Owner: "dispute-checker", Lease: time.Minute}).ProcessOnce(context.Background()); err != nil {
		t.Fatalf("reconcile mismatch: %v", err)
	}
	dispute, err := f.Store.GetDispute(context.Background(), 1)
	if err != nil {
		t.Fatalf("load dispute: %v", err)
	}
	if dispute.ReceiptID != result.Receipt.ID || dispute.ExpectedAmount != 8 || dispute.ClaimedAmount != 6 || dispute.Status != domain.DisputeOpen {
		t.Fatalf("opened dispute: %+v", dispute)
	}
	if _, err := f.Receipt.Resolve(context.Background(), f.ConsumerP, dispute.ID, dispute.Version, true, "consumer cannot resolve", "bad-resolution"); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("consumer resolution: %v", err)
	}
	resolved, err := f.Receipt.Resolve(context.Background(), f.StewardP, dispute.ID, dispute.Version, true, "依据交付侧复核记录确认短收并完成补偿", "resolve-dispute")
	if err != nil {
		t.Fatalf("resolve dispute: %v", err)
	}
	if resolved.Dispute.Status != domain.DisputeResolved || resolved.Receipt.Status != domain.ReceiptResolved || resolved.Dispute.ResolvedAt == nil {
		t.Fatalf("resolved lifecycle: %+v", resolved)
	}
	if _, err := f.Receipt.Resolve(context.Background(), f.StewardP, dispute.ID, dispute.Version, false, "重复处理应当被拒绝", "resolve-again"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("second resolution: %v", err)
	}
}

type auditFailStore struct{ repository.Store }

func (auditFailStore) AppendAudit(context.Context, repository.Tx, domain.AuditEvent) error {
	return errors.New("audit unavailable")
}

func TestReceiptSubmissionRollsBackReceiptAndWorkerJobWhenAuditFails(t *testing.T) {
	f := testsupport.New(t)
	grant, delivery := completedDelivery(t, f, 5, "receipt-audit")
	failing := receipt.New(auditFailStore{Store: f.Store}, f.Clock)
	input := receipt.SubmitInput{DeliveryJobID: delivery.ID, GrantID: grant.ID, ClaimedAmount: 5, Checksum: "00112233445566778899aabbccddeeff"}
	if _, err := failing.Submit(context.Background(), f.ConsumerP, input, "receipt-audit-fail"); err == nil {
		t.Fatal("expected audit failure")
	}
	if _, err := f.Receipt.Submit(context.Background(), f.ConsumerP, input, "receipt-audit-retry"); err != nil {
		t.Fatalf("rollback left receipt or job residue: %v", err)
	}
}

type jobFailStore struct {
	repository.Store
}

func (s *jobFailStore) CreateReceiptJob(ctx context.Context, receipt domain.DeliveryReceipt) (domain.ReceiptReconciliationJob, error) {
	return domain.ReceiptReconciliationJob{}, errors.New("temporary reconciliation scheduler failure")
}

func (s *jobFailStore) CreateReceipt(ctx context.Context, tx repository.Tx, receipt domain.DeliveryReceipt, requestID string) (domain.DeliveryReceipt, domain.ReceiptReconciliationJob, error) {
	created, err := s.Store.CreateReceiptOnly(ctx, tx, receipt, requestID)
	if err != nil {
		return domain.DeliveryReceipt{}, domain.ReceiptReconciliationJob{}, err
	}
	if _, err := s.CreateReceiptJob(ctx, created); err != nil {
		return domain.DeliveryReceipt{}, domain.ReceiptReconciliationJob{}, err
	}
	return created, domain.ReceiptReconciliationJob{}, nil
}

func TestReceiptSubmissionRollsBackReceiptWhenJobSchedulingFails(t *testing.T) {
	f := testsupport.New(t)
	grant, delivery := completedDelivery(t, f, 5, "receipt-job-fail")
	failing := receipt.New(&jobFailStore{Store: f.Store}, f.Clock)
	input := receipt.SubmitInput{DeliveryJobID: delivery.ID, GrantID: grant.ID, ClaimedAmount: 5, Checksum: "00112233445566778899aabbccddeeff"}
	if _, err := failing.Submit(context.Background(), f.ConsumerP, input, "receipt-job-fail"); err == nil {
		t.Fatal("expected reconciliation job scheduling failure")
	}
	result, err := f.Receipt.Submit(context.Background(), f.ConsumerP, input, "receipt-job-retry")
	if err != nil {
		t.Fatalf("resubmit after failed scheduling: %v", err)
	}
	if result.Receipt.Status != domain.ReceiptPending || result.Job.Status != domain.ReceiptJobQueued {
		t.Fatalf("resubmitted lifecycle: %+v", result)
	}
	reconciler := receiptworker.New(f.Store, f.Clock, receiptworker.Config{Owner: "job-fail-reconciler", Lease: time.Minute})
	if err := reconciler.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("reconcile recovered receipt: %v", err)
	}
	verified, err := f.Receipt.Get(context.Background(), f.ConsumerP, result.Receipt.ID)
	if err != nil || verified.Status != domain.ReceiptVerified {
		t.Fatalf("recovered receipt: %+v err=%v", verified, err)
	}
	// A second full submit of the same delivery must still report a duplicate,
	// proving exactly one receipt remains for this delivery job.
	if _, err := f.Receipt.Submit(context.Background(), f.ConsumerP, input, "receipt-job-duplicate"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("duplicate after recovery: %v", err)
	}
}
