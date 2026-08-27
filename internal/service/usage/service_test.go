package usage_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/usage"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
)

func approvedGrant(t *testing.T, f *testsupport.Fixture, quota int64) domain.Grant {
	t.Helper()
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, quota, "usage-grant")
	result, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "usage-approve")
	if err != nil {
		t.Fatalf("approve access: %v", err)
	}
	return result.Grant
}

func TestUsageLifecycleConsumesQuotaAndRejectsSecondReview(t *testing.T) {
	f := testsupport.New(t)
	grant := approvedGrant(t, f, 12)
	record, err := f.Usage.Submit(context.Background(), f.ConsumerP, grant.ID, 5, "2026-08", "model training", "usage-submit")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	reviewed, err := f.Usage.Review(context.Background(), f.StewardP, record.ID, true, "evidence accepted", "usage-review")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	if reviewed.Status != domain.UsageAccepted || reviewed.ReviewedAt == nil || reviewed.ReviewedBy == nil || *reviewed.ReviewedBy != f.Steward.ID {
		t.Fatalf("reviewed=%+v", reviewed)
	}
	updatedGrant, err := f.Store.GetGrant(context.Background(), grant.ID)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if updatedGrant.ConsumedQuota != 5 || updatedGrant.Remaining() != 7 {
		t.Fatalf("grant=%+v", updatedGrant)
	}
	if _, err := f.Usage.Review(context.Background(), f.StewardP, record.ID, false, "late rejection", "usage-review-2"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("second review error=%v", err)
	}
}

func TestUsageReviewQuotaFailureLeavesRecordPending(t *testing.T) {
	f := testsupport.New(t)
	grant := approvedGrant(t, f, 10)
	first, err := f.Usage.Submit(context.Background(), f.ConsumerP, grant.ID, 7, "2026-08", "first workload", "usage-first")
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	second, err := f.Usage.Submit(context.Background(), f.ConsumerP, grant.ID, 7, "2026-09", "second workload", "usage-second")
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	if _, err := f.Usage.Review(context.Background(), f.StewardP, first.ID, true, "accepted", "review-first"); err != nil {
		t.Fatalf("first review: %v", err)
	}
	if _, err := f.Usage.Review(context.Background(), f.StewardP, second.ID, true, "accepted", "review-second"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("second review error=%v", err)
	}
	stored, err := f.Store.GetUsage(context.Background(), second.ID)
	if err != nil {
		t.Fatalf("second usage: %v", err)
	}
	if stored.Status != domain.UsagePending || stored.ReviewedAt != nil {
		t.Fatalf("failed review leaked state: %+v", stored)
	}
	updatedGrant, _ := f.Store.GetGrant(context.Background(), grant.ID)
	if updatedGrant.ConsumedQuota != 7 {
		t.Fatalf("consumed quota=%d", updatedGrant.ConsumedQuota)
	}
}

type auditFailStore struct{ repository.Store }

func (s auditFailStore) AppendAudit(context.Context, repository.Tx, domain.AuditEvent) error {
	return errors.New("audit unavailable")
}

func TestUsageSubmissionRollsBackWhenAuditFails(t *testing.T) {
	f := testsupport.New(t)
	grant := approvedGrant(t, f, 10)
	service := usage.New(auditFailStore{Store: f.Store}, f.Clock)
	if _, err := service.Submit(context.Background(), f.ConsumerP, grant.ID, 3, "2026-08", "rollback check", "usage-audit-fail"); err == nil {
		t.Fatal("expected audit failure")
	}
	page, err := f.Store.ListUsage(context.Background(), grant.ID, 20, 0)
	if err != nil {
		t.Fatalf("list usage: %v", err)
	}
	if page.Total != 0 {
		t.Fatalf("usage survived rollback: %+v", page)
	}
}

func TestUsageAuthorizationAndContext(t *testing.T) {
	f := testsupport.New(t)
	grant := approvedGrant(t, f, 10)
	if _, err := f.Usage.Submit(context.Background(), f.PublisherP, grant.ID, 1, "2026-08", "not allowed", "publisher-submit"); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("publisher submit=%v", err)
	}
	record, err := f.Usage.Submit(context.Background(), f.ConsumerP, grant.ID, 1, "2026-08", "context test", "consumer-submit")
	if err != nil {
		t.Fatalf("consumer submit: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Usage.Get(ctx, f.ConsumerP, record.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled get=%v", err)
	}
	other := domain.Principal{UserID: 999, Organization: f.Publisher.Organization, Role: domain.RoleConsumer, SessionExpiry: f.Clock.Now().Add(time.Hour)}
	if _, err := f.Usage.Get(context.Background(), other, record.ID); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("cross-org get=%v", err)
	}
}

func TestConcurrentUsageReviewPreservesGrantQuota(t *testing.T) {
	f := testsupport.New(t)
	grant := approvedGrant(t, f, 10)
	first, err := f.Usage.Submit(context.Background(), f.ConsumerP, grant.ID, 7, "2026-08", "parallel first", "parallel-submit-1")
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	second, err := f.Usage.Submit(context.Background(), f.ConsumerP, grant.ID, 7, "2026-09", "parallel second", "parallel-submit-2")
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for _, id := range []int64{first.ID, second.ID} {
		go func(usageID int64) {
			ready.Done()
			<-start
			_, err := f.Usage.Review(context.Background(), f.StewardP, usageID, true, "parallel review", "parallel-review")
			results <- err
		}(id)
	}
	ready.Wait()
	close(start)
	successes, conflicts := 0, 0
	for range 2 {
		err := <-results
		if err == nil {
			successes++
		} else if errors.Is(err, apperror.ErrConflict) {
			conflicts++
		} else {
			t.Fatalf("unexpected review error: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
	}
	updated, err := f.Store.GetGrant(context.Background(), grant.ID)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if updated.ConsumedQuota != 7 {
		t.Fatalf("consumed quota=%d", updated.ConsumedQuota)
	}
	firstStored, _ := f.Store.GetUsage(context.Background(), first.ID)
	secondStored, _ := f.Store.GetUsage(context.Background(), second.ID)
	statuses := map[domain.UsageStatus]int{firstStored.Status: 1}
	statuses[secondStored.Status]++
	if statuses[domain.UsageAccepted] != 1 || statuses[domain.UsagePending] != 1 {
		t.Fatalf("statuses=%s,%s", firstStored.Status, secondStored.Status)
	}
}
