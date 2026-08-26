package exchange_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/catalog"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/exchange"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
)

func TestAccessRequestRequiresPublishedDatasetAndIdempotencyKey(t *testing.T) {
	f := testsupport.New(t)
	draft, err := f.Catalog.Create(context.Background(), f.PublisherP, catalog.CreateInput{Name: "draft", Description: "d", Industry: "i", DailyQuota: 10}, "create")
	if err != nil {
		t.Fatalf("draft: %v", err)
	}
	input := exchange.RequestInput{DatasetID: draft.ID, Purpose: "研究", Quota: 2, ValidFrom: f.Clock.Now().Add(time.Hour), ValidUntil: f.Clock.Now().Add(2 * time.Hour)}
	if _, _, err := f.Exchange.Request(context.Background(), f.ConsumerP, input, "key", "r"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("draft request error=%v", err)
	}
	published := testsupport.PublishedDataset(t, f)
	input.DatasetID = published.ID
	if _, _, err := f.Exchange.Request(context.Background(), f.ConsumerP, input, "", "r"); !errors.Is(err, apperror.ErrInvalid) {
		t.Fatalf("missing idempotency error=%v", err)
	}
	request, replayed, err := f.Exchange.Request(context.Background(), f.ConsumerP, input, "same-key", "r1")
	if err != nil || replayed || request.ID == 0 {
		t.Fatalf("first request=%+v replayed=%v err=%v", request, replayed, err)
	}
	replay, replayed, err := f.Exchange.Request(context.Background(), f.ConsumerP, input, "same-key", "r2")
	if err != nil || !replayed || replay.ID != request.ID {
		t.Fatalf("replay=%+v replayed=%v err=%v", replay, replayed, err)
	}
}

func TestAccessRequestAuthorizationAndValidation(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	input := exchange.RequestInput{DatasetID: dataset.ID, Purpose: " ", Quota: 0, ValidFrom: f.Clock.Now(), ValidUntil: f.Clock.Now().Add(time.Hour)}
	if _, _, err := f.Exchange.Request(context.Background(), f.PublisherP, input, "key", "r"); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("publisher request error=%v", err)
	}
	if _, _, err := f.Exchange.Request(context.Background(), f.ConsumerP, input, "key", "r"); !errors.Is(err, apperror.ErrInvalid) {
		t.Fatalf("invalid request error=%v", err)
	}
}

func TestApprovalAtomicallyCreatesGrantReservationDeliveryAndAudit(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, 40, "approval-key")
	result, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "approve-req")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if result.Grant.ID == 0 || result.Grant.GrantedQuota != 40 || result.Delivery.ID == 0 || result.Delivery.Status != domain.DeliveryQueued {
		t.Fatalf("approval result: %+v", result)
	}
	storedRequest, err := f.Store.GetAccessRequest(context.Background(), request.ID)
	if err != nil {
		t.Fatalf("stored request: %v", err)
	}
	if storedRequest.Status != domain.AccessApproved || storedRequest.Version != request.Version+1 {
		t.Fatalf("stored request: %+v", storedRequest)
	}
	storedDataset, err := f.Store.GetDataset(context.Background(), dataset.ID)
	if err != nil {
		t.Fatalf("stored dataset: %v", err)
	}
	if storedDataset.ReservedQuota != 40 {
		t.Fatalf("reserved quota=%d", storedDataset.ReservedQuota)
	}
	page, err := f.Store.ListAudit(context.Background(), f.Consumer.Organization, 20, 0)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if page.Total < 2 {
		t.Fatalf("expected request and approval audit events: %+v", page)
	}
}

func TestApprovalRejectsNonStewardStaleVersionAndInsufficientQuota(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, 60, "quota-key")
	if _, err := f.Exchange.Approve(context.Background(), f.ConsumerP, request.ID, request.Version, "bad"); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("consumer approval error=%v", err)
	}
	if _, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version+1, "stale"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("stale approval error=%v", err)
	}
	result, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "good")
	if err != nil {
		t.Fatalf("approval: %v", err)
	}
	if result.Grant.GrantedQuota != 60 {
		t.Fatalf("grant: %+v", result.Grant)
	}
	second := testsupport.AccessRequest(t, f, dataset, 50, "quota-key-2")
	if _, err := f.Exchange.Approve(context.Background(), f.StewardP, second.ID, second.Version, "over"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("over quota error=%v", err)
	}
	unchanged, err := f.Store.GetAccessRequest(context.Background(), second.ID)
	if err != nil {
		t.Fatalf("second request: %v", err)
	}
	if unchanged.Status != domain.AccessPending {
		t.Fatalf("failed approval changed request: %+v", unchanged)
	}
}

func TestApprovalRollbackLeavesNoPartialRowsWhenAuditFails(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, 10, "rollback-key")
	failing := exchange.New(auditFailStore{Store: f.Store}, f.Clock)
	if _, err := failing.Approve(context.Background(), f.StewardP, request.ID, request.Version, "audit-failure"); err == nil || !strings.Contains(err.Error(), "audit access approval") {
		t.Fatalf("audit failure was not returned: %v", err)
	}
	stored, err := f.Store.GetAccessRequest(context.Background(), request.ID)
	if err != nil {
		t.Fatalf("request after rollback: %v", err)
	}
	if stored.Status != domain.AccessPending || stored.Version != request.Version {
		t.Fatalf("request was partially committed: %+v", stored)
	}
	ds, err := f.Store.GetDataset(context.Background(), dataset.ID)
	if err != nil {
		t.Fatalf("dataset after rollback: %v", err)
	}
	if ds.ReservedQuota != 0 {
		t.Fatalf("quota reservation survived rollback: %d", ds.ReservedQuota)
	}
}

func TestRequestAndRejectionAuditFailuresRollBackBusinessState(t *testing.T) {
	f := testsupport.New(t)
	ctx := context.Background()
	dataset := testsupport.PublishedDataset(t, f)
	failing := exchange.New(auditFailStore{Store: f.Store}, f.Clock)
	input := exchange.RequestInput{DatasetID: dataset.ID, Purpose: "审计原子性验证", Quota: 3, ValidFrom: f.Clock.Now().Add(time.Hour), ValidUntil: f.Clock.Now().Add(2 * time.Hour)}
	if _, _, err := failing.Request(ctx, f.ConsumerP, input, "audit-request-key", "audit-request"); err == nil || !strings.Contains(err.Error(), "audit access request") {
		t.Fatalf("request audit failure was not returned: %v", err)
	}
	request, replayed, err := f.Exchange.Request(ctx, f.ConsumerP, input, "audit-request-key", "request-retry")
	if err != nil {
		t.Fatalf("request retry after audit rollback: %v", err)
	}
	if replayed || request.ID == 0 {
		t.Fatalf("failed request left resource or idempotency residue: request=%+v replayed=%v", request, replayed)
	}
	if _, err := failing.Reject(ctx, f.StewardP, request.ID, request.Version, "审计失败时拒绝状态必须回滚", "audit-reject"); err == nil || !strings.Contains(err.Error(), "audit access rejection") {
		t.Fatalf("rejection audit failure was not returned: %v", err)
	}
	stored, err := f.Store.GetAccessRequest(ctx, request.ID)
	if err != nil {
		t.Fatalf("read request after rejected audit: %v", err)
	}
	if stored.Status != domain.AccessPending || stored.Version != request.Version || stored.DecisionReason != "" {
		t.Fatalf("failed rejection changed persisted request: %+v", stored)
	}
}

type auditFailStore struct{ repository.Store }

func (s auditFailStore) AppendAudit(ctx context.Context, tx repository.Tx, event domain.AuditEvent) error {
	if tx != nil {
		return errors.New("injected audit persistence failure")
	}
	return s.Store.AppendAudit(ctx, tx, event)
}

func TestRejectRequiresReasonAndUsesOptimisticVersion(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, 5, "reject-key")
	if _, err := f.Exchange.Reject(context.Background(), f.StewardP, request.ID, request.Version, "short", "r"); !errors.Is(err, apperror.ErrInvalid) {
		t.Fatalf("short reason error=%v", err)
	}
	rejected, err := f.Exchange.Reject(context.Background(), f.StewardP, request.ID, request.Version, "not approved for this purpose", "r2")
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if rejected.Status != domain.AccessRejected || rejected.DecisionReason == "" || rejected.Version != 2 {
		t.Fatalf("rejected request: %+v", rejected)
	}
	if _, err := f.Exchange.Reject(context.Background(), f.StewardP, request.ID, request.Version, "second decision", "r3"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("second reject error=%v", err)
	}
}

func TestConcurrentApprovalsAllowOnlyOneDecisionAndRespectQuota(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	requests := make([]domain.AccessRequest, 0, 2)
	for i := 0; i < 2; i++ {
		requests = append(requests, testsupport.AccessRequest(t, f, dataset, 60, "concurrent-"+string(rune('a'+i))))
	}
	barrier := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, request := range requests {
		request := request
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-barrier
			_, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "concurrent")
			results <- err
		}()
	}
	close(barrier)
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, apperror.ErrConflict) {
			conflicts++
		} else {
			t.Errorf("unexpected concurrent error: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
	}
	ds, err := f.Store.GetDataset(context.Background(), dataset.ID)
	if err != nil {
		t.Fatalf("dataset: %v", err)
	}
	if ds.ReservedQuota != 60 {
		t.Fatalf("quota exceeded under contention: %d", ds.ReservedQuota)
	}
}

func TestGrantOwnershipAndNotFoundErrors(t *testing.T) {
	f := testsupport.New(t)
	if _, err := f.Exchange.GetRequest(context.Background(), f.ConsumerP, 9999); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("missing request error=%v", err)
	}
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, 2, "grant-key")
	approved, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "approve")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	foreign := domain.Principal{UserID: f.Publisher.ID, Organization: f.Publisher.Organization, Role: domain.RolePublisher}
	if _, err := f.Exchange.GetGrant(context.Background(), foreign, approved.Grant.ID); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("foreign grant error=%v", err)
	}
	grant, err := f.Exchange.GetGrant(context.Background(), f.ConsumerP, approved.Grant.ID)
	if err != nil || grant.Remaining() != 2 {
		t.Fatalf("grant=%+v err=%v", grant, err)
	}
}

func TestRequestContextCancellationDoesNotCreateRow(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := f.Exchange.Request(ctx, f.ConsumerP, exchange.RequestInput{DatasetID: dataset.ID, Purpose: "取消测试", Quota: 1, ValidFrom: f.Clock.Now().Add(time.Hour), ValidUntil: f.Clock.Now().Add(2 * time.Hour)}, "cancel-key", "cancel")
	if err == nil {
		t.Fatal("cancelled request succeeded")
	}
	if _, _, err := f.Exchange.Request(context.Background(), f.ConsumerP, exchange.RequestInput{DatasetID: dataset.ID, Purpose: "取消测试", Quota: 1, ValidFrom: f.Clock.Now().Add(time.Hour), ValidUntil: f.Clock.Now().Add(2 * time.Hour)}, "cancel-key", "retry"); err != nil {
		t.Fatalf("idempotency key persisted after cancelled request: %v", err)
	}
}

func TestApprovalErrorChainPreservesConflictSentinel(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, 101, "chain-key")
	_, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "chain")
	if !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("error chain lost conflict: %v", err)
	}
	if !strings.Contains(err.Error(), "quota") {
		t.Fatalf("error lacks quota context: %v", err)
	}
}
