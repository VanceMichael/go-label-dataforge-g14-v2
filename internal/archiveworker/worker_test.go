package archiveworker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/worker"
)

func queuedClosure(t *testing.T, f *testsupport.Fixture) int64 {
	t.Helper()
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, 6, "archive-worker-request")
	approved, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "archive-worker-approve")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if err := worker.New(f.Store, f.Clock, worker.Config{Owner: "delivery-before-close", Lease: time.Minute}).ProcessOnce(context.Background()); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if _, err := f.Governance.RequestClosure(context.Background(), f.ConsumerP, approved.Grant.ID, "数据合作结束后进入授权关闭流程", "archive-worker-close"); err != nil {
		t.Fatalf("request closure: %v", err)
	}
	return approved.Grant.ID
}

type transientArchiveStore struct {
	repository.Store
	failures atomic.Int32
}

func (s *transientArchiveStore) CompleteAuthorizationClosure(ctx context.Context, tx repository.Tx, jobID int64, owner string, retentionUntil, now time.Time) (domain.AuthorizationLifecycle, error) {
	if s.failures.Add(1) == 1 {
		return domain.AuthorizationLifecycle{}, errors.New("temporary archival storage failure")
	}
	return s.Store.CompleteAuthorizationClosure(ctx, tx, jobID, owner, retentionUntil, now)
}

func TestArchiveWorkerRestoresClosureStateBeforeRetry(t *testing.T) {
	f := testsupport.New(t)
	grantID := queuedClosure(t, f)
	store := &transientArchiveStore{Store: f.Store}
	w := New(store, f.Clock, Config{Owner: "retrying-closer", Lease: time.Minute, Retention: 24 * time.Hour, MaxAttempts: 3})
	if err := w.ProcessOnce(context.Background()); err == nil {
		t.Fatal("expected transient closure failure")
	}
	lifecycle, err := f.Store.GetAuthorizationLifecycle(context.Background(), grantID)
	if err != nil || lifecycle.Status != domain.AuthorizationClosureRequested {
		t.Fatalf("retry did not restore request state: %+v err=%v", lifecycle, err)
	}
	f.Clock.Advance(2 * time.Second)
	if err := w.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("retry closure: %v", err)
	}
	lifecycle, err = f.Store.GetAuthorizationLifecycle(context.Background(), grantID)
	if err != nil || lifecycle.Status != domain.AuthorizationClosed || lifecycle.RetentionUntil == nil {
		t.Fatalf("retry did not close authorization: %+v err=%v", lifecycle, err)
	}
}

func TestArchiveWorkerReclaimsExpiredLeaseAndPreservesOwnership(t *testing.T) {
	f := testsupport.New(t)
	grantID := queuedClosure(t, f)
	now := f.Clock.Now()
	claimed, err := f.Store.ClaimArchiveJob(context.Background(), "stalled-closer", now, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("initial claim: %v", err)
	}
	f.Clock.Advance(time.Minute + time.Second)
	reclaimed, err := f.Store.ClaimArchiveJob(context.Background(), "replacement-closer", f.Clock.Now(), f.Clock.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("reclaim expired lease: %v", err)
	}
	if reclaimed.ID != claimed.ID || reclaimed.GrantID != grantID || reclaimed.LeaseOwner != "replacement-closer" || reclaimed.Attempts != claimed.Attempts+1 {
		t.Fatalf("reclaimed archive job: %+v", reclaimed)
	}
}
