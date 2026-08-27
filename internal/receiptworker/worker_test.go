package receiptworker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/receipt"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/worker"
)

func queuedReceipt(t *testing.T, f *testsupport.Fixture, claimed int64) domain.DeliveryReceipt {
	t.Helper()
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, 7, "receipt-worker-request")
	approved, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "receipt-worker-approve")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if err := worker.New(f.Store, f.Clock, worker.Config{Owner: "delivery-before-receipt", Lease: time.Minute}).ProcessOnce(context.Background()); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	submitted, err := f.Receipt.Submit(context.Background(), f.ConsumerP, receipt.SubmitInput{DeliveryJobID: approved.Delivery.ID, GrantID: approved.Grant.ID, ClaimedAmount: claimed, Checksum: "0123456789abcdef0123456789abcdef"}, "receipt-worker-submit")
	if err != nil {
		t.Fatalf("submit receipt: %v", err)
	}
	return submitted.Receipt
}

type transientReceiptStore struct {
	repository.Store
	failures atomic.Int32
}

func (s *transientReceiptStore) CompleteReceiptReconciliation(ctx context.Context, tx repository.Tx, jobID int64, owner string, now time.Time) (domain.DeliveryReceipt, *domain.ReconciliationDispute, error) {
	if s.failures.Add(1) == 1 {
		return domain.DeliveryReceipt{}, nil, errors.New("temporary reconciliation dependency failure")
	}
	return s.Store.CompleteReceiptReconciliation(ctx, tx, jobID, owner, now)
}

func TestReceiptWorkerPersistsRetryAndCompletesWithFreshLease(t *testing.T) {
	f := testsupport.New(t)
	receiptRecord := queuedReceipt(t, f, 7)
	store := &transientReceiptStore{Store: f.Store}
	w := New(store, f.Clock, Config{Owner: "retrying-reconciler", Lease: time.Minute, MaxAttempts: 3})
	if err := w.ProcessOnce(context.Background()); err == nil {
		t.Fatal("expected transient reconciliation failure")
	}
	stored, err := f.Store.GetReceipt(context.Background(), receiptRecord.ID)
	if err != nil || stored.Status != domain.ReceiptPending {
		t.Fatalf("failed attempt changed receipt: %+v err=%v", stored, err)
	}
	f.Clock.Advance(2 * time.Second)
	if err := w.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("retry reconciliation: %v", err)
	}
	stored, err = f.Store.GetReceipt(context.Background(), receiptRecord.ID)
	if err != nil || stored.Status != domain.ReceiptVerified {
		t.Fatalf("retry did not verify receipt: %+v err=%v", stored, err)
	}
	if store.failures.Load() != 2 {
		t.Fatalf("completion attempts=%d", store.failures.Load())
	}
}

func TestReceiptWorkerReclaimsExpiredLease(t *testing.T) {
	f := testsupport.New(t)
	queuedReceipt(t, f, 5)
	now := f.Clock.Now()
	claimed, err := f.Store.ClaimReceiptJob(context.Background(), "stalled-worker", now, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("initial claim: %v", err)
	}
	f.Clock.Advance(time.Minute + time.Second)
	reclaimed, err := f.Store.ClaimReceiptJob(context.Background(), "replacement-worker", f.Clock.Now(), f.Clock.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("reclaim expired lease: %v", err)
	}
	if reclaimed.ID != claimed.ID || reclaimed.LeaseOwner != "replacement-worker" || reclaimed.Attempts != claimed.Attempts+1 {
		t.Fatalf("reclaimed job: %+v", reclaimed)
	}
}
