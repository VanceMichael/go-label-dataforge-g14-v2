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

type receiptJobFailureStore struct {
	repository.Store
}

func (s *receiptJobFailureStore) CreateReceipt(ctx context.Context, tx repository.Tx, value domain.DeliveryReceipt, requestID string) (domain.DeliveryReceipt, domain.ReceiptReconciliationJob, error) {
	_, _, err := s.Store.CreateReceipt(ctx, tx, value, requestID)
	if err != nil {
		return domain.DeliveryReceipt{}, domain.ReceiptReconciliationJob{}, err
	}
	return domain.DeliveryReceipt{}, domain.ReceiptReconciliationJob{}, errors.New("reconciliation job persistence unavailable")
}

func (s *receiptJobFailureStore) CreateReceiptJob(context.Context, domain.DeliveryReceipt) (domain.ReceiptReconciliationJob, error) {
	return domain.ReceiptReconciliationJob{}, errors.New("reconciliation job persistence unavailable")
}

func TestReceiptSubmissionQueueFailureIsAtomicAndRetryable(t *testing.T) {
	ctx := context.Background()
	fixture := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, fixture)
	request := testsupport.AccessRequest(t, fixture, dataset, 7, "receipt-job-atomic-request")
	approved, err := fixture.Exchange.Approve(ctx, fixture.StewardP, request.ID, request.Version, "receipt-job-atomic-approval")
	if err != nil {
		t.Fatalf("approve delivery: %v", err)
	}
	if err := worker.New(fixture.Store, fixture.Clock, worker.Config{Owner: "receipt-job-atomic-delivery", Lease: time.Minute}).ProcessOnce(ctx); err != nil {
		t.Fatalf("complete delivery: %v", err)
	}

	failingStore := &receiptJobFailureStore{Store: fixture.Store}
	service := receipt.New(failingStore, fixture.Clock)
	input := receipt.SubmitInput{
		DeliveryJobID: approved.Delivery.ID,
		GrantID:       approved.Grant.ID,
		ClaimedAmount: 7,
		Checksum:      "0123456789abcdef0123456789abcdef",
	}
	if _, err := service.Submit(ctx, fixture.ConsumerP, input, "receipt-job-atomic-failure"); err == nil {
		t.Fatal("expected reconciliation job persistence failure")
	}
	if stored, err := fixture.Store.GetReceipt(ctx, 1); !errors.Is(err, apperror.ErrNotFound) {
		t.Errorf("failed submission left orphan receipt: receipt=%+v err=%v", stored, err)
	}
	if job, err := fixture.Store.ClaimReceiptJob(ctx, "receipt-job-atomic-check", fixture.Clock.Now(), fixture.Clock.Now().Add(time.Minute)); !errors.Is(err, apperror.ErrNotFound) {
		t.Errorf("failed submission left reconciliation job: job=%+v err=%v", job, err)
	}

	result, err := fixture.Receipt.Submit(ctx, fixture.ConsumerP, input, "receipt-job-atomic-retry")
	if err != nil {
		t.Fatalf("retry after job storage recovery: %v", err)
	}
	if result.Receipt.ID == 0 || result.Receipt.Status != domain.ReceiptPending || result.Job.ReceiptID != result.Receipt.ID || result.Job.Status != domain.ReceiptJobQueued {
		t.Fatalf("retry did not create one pending receipt and queued job: %+v", result)
	}
	if err := receiptworker.New(fixture.Store, fixture.Clock, receiptworker.Config{Owner: "receipt-job-atomic-reconciler", Lease: time.Minute}).ProcessOnce(ctx); err != nil {
		t.Fatalf("reconcile retried receipt: %v", err)
	}
	verified, err := service.Get(ctx, fixture.ConsumerP, result.Receipt.ID)
	if err != nil || verified.Status != domain.ReceiptVerified {
		t.Fatalf("retried receipt did not complete normal reconciliation: receipt=%+v err=%v", verified, err)
	}
}
