package governance_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/archiveworker"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/governance"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/worker"
)

func deliveredGrant(t *testing.T, f *testsupport.Fixture, quota int64, key string) domain.Grant {
	t.Helper()
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, quota, key)
	result, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "governance-approval")
	if err != nil {
		t.Fatalf("approve grant: %v", err)
	}
	if err := worker.New(f.Store, f.Clock, worker.Config{Owner: "governance-delivery", Lease: time.Minute}).ProcessOnce(context.Background()); err != nil {
		t.Fatalf("complete grant delivery: %v", err)
	}
	return result.Grant
}

func TestAuthorizationClosureWorkerAndRetentionArchiveLifecycle(t *testing.T) {
	f := testsupport.New(t)
	grant := deliveredGrant(t, f, 7, "governance-close")
	requested, err := f.Governance.RequestClosure(context.Background(), f.ConsumerP, grant.ID, "项目结束后关闭数据使用授权", "closure-request")
	if err != nil {
		t.Fatalf("request closure: %v", err)
	}
	if requested.Lifecycle.Status != domain.AuthorizationClosureRequested || requested.Job.Status != domain.ArchiveJobQueued {
		t.Fatalf("requested lifecycle: %+v", requested)
	}
	retention := 48 * time.Hour
	closer := archiveworker.New(f.Store, f.Clock, archiveworker.Config{Owner: "closure-worker", Lease: time.Minute, Retention: retention})
	if err := closer.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("close authorization: %v", err)
	}
	closed, err := f.Governance.Get(context.Background(), f.ConsumerP, grant.ID)
	if err != nil {
		t.Fatalf("get closed lifecycle: %v", err)
	}
	if closed.Status != domain.AuthorizationClosed || closed.ClosedAt == nil || closed.RetentionUntil == nil || closed.Version != 4 {
		t.Fatalf("closed lifecycle: %+v", closed)
	}
	if _, err := f.Governance.Archive(context.Background(), f.StewardP, grant.ID, closed.Version, "archive-too-early"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("archive before retention: %v", err)
	}
	f.Clock.Advance(retention + time.Second)
	archived, err := f.Governance.Archive(context.Background(), f.StewardP, grant.ID, closed.Version, "archive-after-retention")
	if err != nil {
		t.Fatalf("archive authorization: %v", err)
	}
	if archived.Status != domain.AuthorizationArchived || archived.ArchivedAt == nil || archived.Version != closed.Version+1 {
		t.Fatalf("archived lifecycle: %+v", archived)
	}
	if _, err := f.Governance.Archive(context.Background(), f.ConsumerP, grant.ID, archived.Version, "consumer-archive"); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("consumer archive: %v", err)
	}
}

func TestAuthorizationClosureRejectsActiveDeliveryAndPendingUsage(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	request := testsupport.AccessRequest(t, f, dataset, 10, "governance-blocked")
	approved, err := f.Exchange.Approve(context.Background(), f.StewardP, request.ID, request.Version, "blocked-approval")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	active, err := f.Governance.Get(context.Background(), f.ConsumerP, approved.Grant.ID)
	if err != nil || active.Status != domain.AuthorizationActive || active.Version != 1 {
		t.Fatalf("new grant lifecycle: %+v err=%v", active, err)
	}
	if _, err := f.Governance.RequestClosure(context.Background(), f.ConsumerP, approved.Grant.ID, "交付尚未完成时尝试关闭授权", "active-delivery"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("active delivery closure: %v", err)
	}
	if err := worker.New(f.Store, f.Clock, worker.Config{Owner: "blocked-delivery", Lease: time.Minute}).ProcessOnce(context.Background()); err != nil {
		t.Fatalf("complete delivery: %v", err)
	}
	usage, err := f.Usage.Submit(context.Background(), f.ConsumerP, approved.Grant.ID, 1, "2026-08", "close blocker", "pending-usage")
	if err != nil {
		t.Fatalf("submit usage: %v", err)
	}
	if _, err := f.Governance.RequestClosure(context.Background(), f.ConsumerP, approved.Grant.ID, "存在待审核用量时尝试关闭授权", "pending-usage-close"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("pending usage closure: %v", err)
	}
	if _, err := f.Usage.Review(context.Background(), f.StewardP, usage.ID, false, "用量证据不足予以拒绝", "reject-usage"); err != nil {
		t.Fatalf("resolve pending usage: %v", err)
	}
	if _, err := f.Governance.RequestClosure(context.Background(), f.ConsumerP, approved.Grant.ID, "所有待处理义务完成后关闭授权", "closure-ready"); err != nil {
		t.Fatalf("closure after blockers resolved: %v", err)
	}
}

func TestAuthorizationLifecycleOwnershipAndCancelledContext(t *testing.T) {
	f := testsupport.New(t)
	grant := deliveredGrant(t, f, 4, "governance-context")
	other := domain.Principal{UserID: 999, Organization: f.Publisher.Organization, Role: domain.RoleConsumer}
	if _, err := f.Governance.RequestClosure(context.Background(), other, grant.ID, "其它组织不能关闭此授权", "cross-org"); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("cross-organization closure: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Governance.RequestClosure(ctx, f.ConsumerP, grant.ID, "取消的请求不能继续写入状态", "cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled closure: %v", err)
	}
}

type auditFailStore struct{ repository.Store }

func (auditFailStore) AppendAudit(context.Context, repository.Tx, domain.AuditEvent) error {
	return errors.New("audit unavailable")
}

func TestClosureRequestRollsBackLifecycleAndJobWhenAuditFails(t *testing.T) {
	f := testsupport.New(t)
	grant := deliveredGrant(t, f, 5, "governance-audit")
	failing := governance.New(auditFailStore{Store: f.Store}, f.Clock)
	if _, err := failing.RequestClosure(context.Background(), f.ConsumerP, grant.ID, "审计不可用时关闭申请必须整体回滚", "closure-audit-fail"); err == nil {
		t.Fatal("expected closure audit failure")
	}
	if _, err := f.Governance.RequestClosure(context.Background(), f.ConsumerP, grant.ID, "审计恢复后可以重新提交关闭申请", "closure-audit-retry"); err != nil {
		t.Fatalf("audit rollback left lifecycle or job residue: %v", err)
	}
}
