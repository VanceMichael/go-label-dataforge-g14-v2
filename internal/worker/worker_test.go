package worker

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
)

func approvedJob(t *testing.T, f *testsupport.Fixture, quota int64) (domain.Grant, domain.DeliveryJob) {
	t.Helper()
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, quota, "worker-key-"+time.Now().Format("150405.000000000"))
	result, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "worker-approval")
	if err != nil {
		t.Fatalf("approve job: %v", err)
	}
	return result.Grant, result.Delivery
}

func TestProcessOnceClaimsAndCompletesDeliveryTransactionally(t *testing.T) {
	f := testsupport.New(t)
	grant, job := approvedJob(t, f, 7)
	var executed atomic.Int32
	w := New(f.Store, f.Clock, Config{Owner: "worker-a", Poll: time.Millisecond, Lease: time.Minute, MaxAttempts: 3, Execute: func(ctx context.Context, got domain.DeliveryJob) error {
		executed.Add(1)
		if got.ID != job.ID || got.Status != domain.DeliveryRunning || got.LeaseOwner != "worker-a" {
			t.Errorf("claimed job: %+v", got)
		}
		return nil
	}})
	if err := w.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("process: %v", err)
	}
	if executed.Load() != 1 {
		t.Fatalf("executed=%d", executed.Load())
	}
	updated, err := f.Store.GetGrant(context.Background(), grant.ID)
	if err != nil {
		t.Fatalf("grant after delivery: %v", err)
	}
	if updated.ConsumedQuota != 7 || updated.Remaining() != 0 {
		t.Fatalf("grant usage: %+v", updated)
	}
	if _, err := f.Store.ClaimDelivery(context.Background(), "other", f.Clock.Now(), f.Clock.Now().Add(time.Minute)); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("completed job remained claimable: %v", err)
	}
	auditPage, err := f.Store.ListAudit(context.Background(), f.Consumer.Organization, 100, 0)
	if err != nil {
		t.Fatalf("list delivery audit: %v", err)
	}
	foundCompletion := false
	for _, event := range auditPage.Items {
		if event.Action == "delivery.complete" && event.ObjectType == "delivery_job" && event.ObjectID == job.ID {
			foundCompletion = true
			break
		}
	}
	if !foundCompletion {
		t.Fatalf("transaction committed without delivery completion audit: %+v", auditPage.Items)
	}
}

func TestRetryBackoffThenSuccessUsesFreshLease(t *testing.T) {
	f := testsupport.New(t)
	grant, job := approvedJob(t, f, 4)
	var attempts atomic.Int32
	w := New(f.Store, f.Clock, Config{Owner: "worker-retry", Lease: time.Minute, MaxAttempts: 3, Execute: func(context.Context, domain.DeliveryJob) error {
		if attempts.Add(1) == 1 {
			return errors.New("temporary upstream timeout")
		}
		return nil
	}})
	if err := w.ProcessOnce(context.Background()); err == nil || err.Error() != "temporary upstream timeout" {
		t.Fatalf("first retry result=%v", err)
	}
	if updated, err := f.Store.GetGrant(context.Background(), grant.ID); err != nil || updated.ConsumedQuota != 0 {
		t.Fatalf("retry consumed quota: %+v err=%v", updated, err)
	}
	if _, err := f.Store.ClaimDelivery(context.Background(), "other", f.Clock.Now(), f.Clock.Now().Add(time.Minute)); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("retry job available before backoff: %v", err)
	}
	f.Clock.Advance(job.RetryDelay() + time.Second)
	if err := w.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("second attempt: %v", err)
	}
	updated, err := f.Store.GetGrant(context.Background(), grant.ID)
	if err != nil || updated.ConsumedQuota != 4 {
		t.Fatalf("grant after retry: %+v err=%v", updated, err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempt count=%d", attempts.Load())
	}
}

func TestPermanentFailureMarksJobDeadAfterConfiguredAttempts(t *testing.T) {
	f := testsupport.New(t)
	grant, _ := approvedJob(t, f, 3)
	var attempts atomic.Int32
	w := New(f.Store, f.Clock, Config{Owner: "worker-dead", Lease: time.Minute, MaxAttempts: 2, Execute: func(context.Context, domain.DeliveryJob) error {
		attempts.Add(1)
		return errors.New("permanent validation failure")
	}})
	if err := w.ProcessOnce(context.Background()); err == nil {
		t.Fatal("first permanent error missing")
	}
	f.Clock.Advance(10 * time.Second)
	if err := w.ProcessOnce(context.Background()); err == nil {
		t.Fatal("second permanent error missing")
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempt count=%d", attempts.Load())
	}
	if _, err := f.Store.GetGrant(context.Background(), grant.ID); err != nil {
		t.Fatalf("grant disappeared: %v", err)
	}
	if _, err := f.Store.ClaimDelivery(context.Background(), "again", f.Clock.Now().Add(time.Hour), f.Clock.Now().Add(2*time.Hour)); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("dead job remained claimable: %v", err)
	}
}

func TestExecutionCancellationSchedulesRetryAndRunStopsOnContext(t *testing.T) {
	f := testsupport.New(t)
	_, job := approvedJob(t, f, 2)
	ctx, cancel := context.WithCancel(context.Background())
	called := make(chan struct{})
	w := New(f.Store, f.Clock, Config{Owner: "worker-cancel", Poll: 5 * time.Millisecond, Lease: time.Minute, MaxAttempts: 3, Execute: func(ctx context.Context, got domain.DeliveryJob) error {
		close(called)
		<-ctx.Done()
		return ctx.Err()
	}})
	runErr := make(chan error, 1)
	go func() { runErr <- w.Run(ctx) }()
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("worker did not start executor")
	}
	cancel()
	select {
	case err := <-runErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
	if _, err := f.Store.ClaimDelivery(context.Background(), "other", f.Clock.Now(), f.Clock.Now().Add(time.Minute)); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("cancelled retry became immediately claimable: %v", err)
	}
	f.Clock.Advance(job.RetryDelay() + time.Second)
	reclaimed, err := f.Store.ClaimDelivery(context.Background(), "replacement", f.Clock.Now(), f.Clock.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("cancelled job did not enter retry lifecycle: %v", err)
	}
	if reclaimed.ID != job.ID || reclaimed.LeaseOwner != "replacement" || reclaimed.Attempts != 2 || !strings.Contains(reclaimed.LastError, "delivery execution cancelled") {
		t.Fatalf("cancelled retry state was not persisted: %+v", reclaimed)
	}
}

func TestExpiredLeaseCanBeReclaimedByAnotherWorker(t *testing.T) {
	f := testsupport.New(t)
	_, job := approvedJob(t, f, 2)
	now := f.Clock.Now()
	claimed, err := f.Store.ClaimDelivery(context.Background(), "old-owner", now, now.Add(time.Minute))
	if err != nil || claimed.ID != job.ID {
		t.Fatalf("initial claim=%+v err=%v", claimed, err)
	}
	if _, err := f.Store.ClaimDelivery(context.Background(), "new-owner", now, now.Add(time.Minute)); !errors.Is(err, apperror.ErrNotFound) && !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("unexpired lease claim=%v", err)
	}
	f.Clock.Advance(time.Minute + time.Second)
	reclaimed, err := f.Store.ClaimDelivery(context.Background(), "new-owner", f.Clock.Now(), f.Clock.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if reclaimed.ID != job.ID || reclaimed.LeaseOwner != "new-owner" || reclaimed.Attempts != 2 {
		t.Fatalf("reclaimed job: %+v", reclaimed)
	}
}

func TestBackoffHelperHandlesBounds(t *testing.T) {
	if got := boundedBackoff(1, time.Second, 10*time.Second); got != time.Second {
		t.Fatalf("first backoff=%v", got)
	}
	if got := boundedBackoff(4, time.Second, 10*time.Second); got != 8*time.Second {
		t.Fatalf("fourth backoff=%v", got)
	}
	if got := boundedBackoff(10, time.Second, 10*time.Second); got != 10*time.Second {
		t.Fatalf("bounded backoff=%v", got)
	}
	if got := boundedBackoff(1, 10*time.Second, time.Second); got != 10*time.Second {
		t.Fatalf("minimum bound=%v", got)
	}
}
