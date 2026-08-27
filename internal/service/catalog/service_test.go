package catalog_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/catalog"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
)

func TestPublisherOwnsDatasetReviewAndStewardControlsPublication(t *testing.T) {
	f := testsupport.New(t)
	ctx := context.Background()
	dataset, err := f.Catalog.Create(ctx, f.PublisherP, catalog.CreateInput{Name: "水资源", Description: "区域水资源指标", Industry: "water", DailyQuota: 50}, "req-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if dataset.Status != domain.DatasetDraft || dataset.Version != 1 {
		t.Fatalf("initial dataset: %+v", dataset)
	}
	if _, err := f.Catalog.Transition(ctx, f.ConsumerP, dataset.ID, dataset.Version, domain.DatasetReview, "req-2"); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("consumer review error=%v", err)
	}
	review, err := f.Catalog.Transition(ctx, f.PublisherP, dataset.ID, dataset.Version, domain.DatasetReview, "req-3")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	if review.Status != domain.DatasetReview || review.Version != 2 {
		t.Fatalf("review result: %+v", review)
	}
	if _, err := f.Catalog.Transition(ctx, f.PublisherP, dataset.ID, review.Version, domain.DatasetPublished, "req-4"); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("publisher publish error=%v", err)
	}
	published, err := f.Catalog.Transition(ctx, f.StewardP, dataset.ID, review.Version, domain.DatasetPublished, "req-5")
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if published.Status != domain.DatasetPublished || published.Version != 3 {
		t.Fatalf("published result: %+v", published)
	}
	if page, err := f.Catalog.List(ctx, f.ConsumerP, domain.DatasetFilter{}); err != nil || page.Total != 1 || page.Items[0].Status != domain.DatasetPublished {
		t.Fatalf("consumer list page=%+v err=%v", page, err)
	}
}

func TestDatasetOwnershipAndVisibilityRules(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	other := domain.Principal{UserID: f.Consumer.ID, Organization: f.Publisher.Organization + 999, Role: domain.RoleConsumer}
	if _, err := f.Catalog.Get(context.Background(), other, dataset.ID); err != nil {
		t.Fatalf("published dataset should be globally visible: %v", err)
	}
	draft, err := f.Catalog.Create(context.Background(), f.PublisherP, catalog.CreateInput{Name: "内部", Description: "内部数据", Industry: "private", DailyQuota: 3}, "req-draft")
	if err != nil {
		t.Fatalf("draft create: %v", err)
	}
	if _, err := f.Catalog.Get(context.Background(), f.ConsumerP, draft.ID); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("consumer saw draft: %v", err)
	}
	if _, err := f.Catalog.Transition(context.Background(), other, dataset.ID, dataset.Version, domain.DatasetSuspended, "req-other"); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("foreign consumer transition error=%v", err)
	}
}

func TestPublisherListIncludesGlobalPublishedAndOnlyOwnedPrivateDatasets(t *testing.T) {
	f := testsupport.New(t)
	ctx := context.Background()
	owned, err := f.Catalog.Create(ctx, f.PublisherP, catalog.CreateInput{Name: "本组织草稿", Description: "仅供给方内部可见", Industry: "private", DailyQuota: 3}, "owned")
	if err != nil {
		t.Fatalf("create owned draft: %v", err)
	}
	organization, err := f.Store.CreateOrganization(ctx, "另一数据供给方", "兰州", f.Clock.Now())
	if err != nil {
		t.Fatalf("create foreign organization: %v", err)
	}
	user, err := f.Store.CreateUser(ctx, domain.User{Organization: organization.ID, Email: "foreign-publisher@example.test", PasswordHash: "test-only-hash", Role: domain.RolePublisher, Active: true, CreatedAt: f.Clock.Now()})
	if err != nil {
		t.Fatalf("create foreign publisher: %v", err)
	}
	foreignPrincipal := domain.Principal{UserID: user.ID, Organization: organization.ID, Role: domain.RolePublisher, SessionExpiry: f.Clock.Now().Add(time.Hour)}
	foreignDraft, err := f.Catalog.Create(ctx, foreignPrincipal, catalog.CreateInput{Name: "外部草稿", Description: "不能泄露给其他供给方", Industry: "private", DailyQuota: 4}, "foreign-draft")
	if err != nil {
		t.Fatalf("create foreign draft: %v", err)
	}
	foreignPublished, err := f.Catalog.Create(ctx, foreignPrincipal, catalog.CreateInput{Name: "外部已发布", Description: "所有组织可发现", Industry: "public", DailyQuota: 5}, "foreign-published")
	if err != nil {
		t.Fatalf("create foreign published draft: %v", err)
	}
	foreignPublished, err = f.Catalog.Transition(ctx, foreignPrincipal, foreignPublished.ID, foreignPublished.Version, domain.DatasetReview, "foreign-review")
	if err != nil {
		t.Fatalf("review foreign dataset: %v", err)
	}
	foreignPublished, err = f.Catalog.Transition(ctx, f.StewardP, foreignPublished.ID, foreignPublished.Version, domain.DatasetPublished, "foreign-publish")
	if err != nil {
		t.Fatalf("publish foreign dataset: %v", err)
	}
	page, err := f.Catalog.List(ctx, f.PublisherP, domain.DatasetFilter{Limit: 100})
	if err != nil {
		t.Fatalf("list publisher datasets: %v", err)
	}
	seen := map[int64]bool{}
	for _, dataset := range page.Items {
		seen[dataset.ID] = true
	}
	if !seen[owned.ID] || !seen[foreignPublished.ID] || seen[foreignDraft.ID] {
		t.Fatalf("publisher visibility owned=%v foreign_published=%v foreign_draft=%v page=%+v", seen[owned.ID], seen[foreignPublished.ID], seen[foreignDraft.ID], page)
	}
}

func TestDatasetVersionConflictPreservesStoredState(t *testing.T) {
	f := testsupport.New(t)
	dataset, err := f.Catalog.Create(context.Background(), f.PublisherP, catalog.CreateInput{Name: "交通", Description: "交通流量", Industry: "mobility", DailyQuota: 20}, "req")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := f.Catalog.Transition(context.Background(), f.PublisherP, dataset.ID, dataset.Version, domain.DatasetReview, "req-review"); err != nil {
		t.Fatalf("review: %v", err)
	}
	if _, err := f.Catalog.Transition(context.Background(), f.StewardP, dataset.ID, dataset.Version, domain.DatasetPublished, "req-stale"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("stale version error=%v", err)
	}
	stored, err := f.Store.GetDataset(context.Background(), dataset.ID)
	if err != nil {
		t.Fatalf("stored: %v", err)
	}
	if stored.Status != domain.DatasetReview || stored.Version != 2 {
		t.Fatalf("stale update mutated state: %+v", stored)
	}
}

type catalogAuditFailStore struct{ repository.Store }

func (s catalogAuditFailStore) AppendAudit(ctx context.Context, tx repository.Tx, event domain.AuditEvent) error {
	if event.Action == "dataset.create" || event.Action == "dataset.transition" {
		return errors.New("injected catalog audit failure")
	}
	return s.Store.AppendAudit(ctx, tx, event)
}

func TestCatalogAuditFailureRollsBackCreationAndStateTransition(t *testing.T) {
	f := testsupport.New(t)
	ctx := context.Background()
	failing := catalog.New(catalogAuditFailStore{Store: f.Store}, f.Clock)
	if _, err := failing.Create(ctx, f.PublisherP, catalog.CreateInput{Name: "失败创建", Description: "审计失败不得落库", Industry: "governance", DailyQuota: 7}, "audit-create"); err == nil {
		t.Fatal("dataset creation unexpectedly succeeded when audit failed")
	}
	page, err := f.Store.ListDatasets(ctx, domain.DatasetFilter{Query: "失败创建", Limit: 10})
	if err != nil {
		t.Fatalf("list after failed creation: %v", err)
	}
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("failed creation left a dataset row: %+v", page)
	}
	dataset, err := f.Catalog.Create(ctx, f.PublisherP, catalog.CreateInput{Name: "待审核", Description: "状态迁移需要审计", Industry: "governance", DailyQuota: 8}, "create-ok")
	if err != nil {
		t.Fatalf("create transition fixture: %v", err)
	}
	if _, err := failing.Transition(ctx, f.PublisherP, dataset.ID, dataset.Version, domain.DatasetReview, "audit-transition"); err == nil {
		t.Fatal("dataset transition unexpectedly succeeded when audit failed")
	}
	stored, err := f.Store.GetDataset(ctx, dataset.ID)
	if err != nil {
		t.Fatalf("read dataset after failed transition: %v", err)
	}
	if stored.Status != domain.DatasetDraft || stored.Version != dataset.Version {
		t.Fatalf("failed transition changed persisted state: %+v", stored)
	}
}

func TestDatasetListFiltersSortsAndPaginates(t *testing.T) {
	f := testsupport.New(t)
	inputs := []catalog.CreateInput{{Name: "Beta", Description: "第二产品", Industry: "energy", DailyQuota: 10}, {Name: "Alpha", Description: "第一产品", Industry: "water", DailyQuota: 20}, {Name: "Gamma", Description: "能源研究", Industry: "energy", DailyQuota: 30}}
	for _, input := range inputs {
		if _, err := f.Catalog.Create(context.Background(), f.PublisherP, input, input.Name); err != nil {
			t.Fatalf("create %s: %v", input.Name, err)
		}
	}
	page, err := f.Catalog.List(context.Background(), f.PublisherP, domain.DatasetFilter{Industry: "energy", Sort: "name", Limit: 1, Offset: 0})
	if err != nil {
		t.Fatalf("energy page: %v", err)
	}
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].Name != "Beta" {
		t.Fatalf("energy page: %+v", page)
	}
	page, err = f.Catalog.List(context.Background(), f.PublisherP, domain.DatasetFilter{Query: "研究", Limit: 10})
	if err != nil || page.Total != 1 || page.Items[0].Name != "Gamma" {
		t.Fatalf("query page=%+v err=%v", page, err)
	}
	page, err = f.Catalog.List(context.Background(), f.PublisherP, domain.DatasetFilter{Sort: "name", Limit: 2, Offset: 1})
	if err != nil || page.Total != 3 || len(page.Items) != 2 || page.Items[0].Name != "Beta" {
		t.Fatalf("sorted page=%+v err=%v", page, err)
	}
}

func TestDatasetCreateRejectsInvalidInputAndDuplicateName(t *testing.T) {
	f := testsupport.New(t)
	if _, err := f.Catalog.Create(context.Background(), f.ConsumerP, catalog.CreateInput{Name: "x", Description: "d", Industry: "i", DailyQuota: 1}, "r"); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("consumer create error=%v", err)
	}
	if _, err := f.Catalog.Create(context.Background(), f.PublisherP, catalog.CreateInput{Name: " ", Description: "d", Industry: "i", DailyQuota: 1}, "r"); !errors.Is(err, apperror.ErrInvalid) {
		t.Fatalf("invalid create error=%v", err)
	}
	input := catalog.CreateInput{Name: "唯一", Description: "说明", Industry: "i", DailyQuota: 1}
	if _, err := f.Catalog.Create(context.Background(), f.PublisherP, input, "r1"); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if _, err := f.Catalog.Create(context.Background(), f.PublisherP, input, "r2"); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("duplicate create error=%v", err)
	}
}
