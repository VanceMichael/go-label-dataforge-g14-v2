package testsupport

import (
	"context"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/auth"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/catalog"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/exchange"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/governance"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/receipt"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/usage"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/storage/sqlite"
	"golang.org/x/crypto/bcrypt"
)

type MutableClock struct{ Value time.Time }

func (c *MutableClock) Now() time.Time              { return c.Value.UTC() }
func (c *MutableClock) Advance(delta time.Duration) { c.Value = c.Value.Add(delta) }

type Fixture struct {
	Store      *sqlite.Store
	Clock      *MutableClock
	Auth       *auth.Service
	Catalog    *catalog.Service
	Exchange   *exchange.Service
	Usage      *usage.Service
	Receipt    *receipt.Service
	Governance *governance.Service
	Steward    domain.User
	Publisher  domain.User
	Consumer   domain.User
	StewardP   domain.Principal
	PublisherP domain.Principal
	ConsumerP  domain.Principal
}

func New(t *testing.T) *Fixture {
	t.Helper()
	ctx := context.Background()
	clockSource := &MutableClock{Value: time.Date(2026, 8, 26, 8, 0, 0, 0, time.UTC)}
	store, err := sqlite.Open(ctx, t.TempDir()+"/fixture.db")
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	authService := auth.New(store, clockSource, 2*time.Hour)
	if err := authService.BootstrapSteward(ctx, "steward@example.test", "correct-horse-battery"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	steward, err := store.FindUserByEmail(ctx, "steward@example.test")
	if err != nil {
		t.Fatalf("load steward: %v", err)
	}
	publisherOrg, err := store.CreateOrganization(ctx, "供给企业", "兰州", clockSource.Now())
	if err != nil {
		t.Fatalf("publisher org: %v", err)
	}
	consumerOrg, err := store.CreateOrganization(ctx, "使用企业", "天水", clockSource.Now())
	if err != nil {
		t.Fatalf("consumer org: %v", err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("publisher-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("publisher hash: %v", err)
	}
	publisher, err := store.CreateUser(ctx, domain.User{Organization: publisherOrg.ID, Email: "publisher@example.test", PasswordHash: string(hash), Role: domain.RolePublisher, Active: true, CreatedAt: clockSource.Now()})
	if err != nil {
		t.Fatalf("publisher user: %v", err)
	}
	hash, err = bcrypt.GenerateFromPassword([]byte("consumer-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("consumer hash: %v", err)
	}
	consumer, err := store.CreateUser(ctx, domain.User{Organization: consumerOrg.ID, Email: "consumer@example.test", PasswordHash: string(hash), Role: domain.RoleConsumer, Active: true, CreatedAt: clockSource.Now()})
	if err != nil {
		t.Fatalf("consumer user: %v", err)
	}
	return &Fixture{Store: store, Clock: clockSource, Auth: authService, Catalog: catalog.New(store, clockSource), Exchange: exchange.New(store, clockSource), Usage: usage.New(store, clockSource), Receipt: receipt.New(store, clockSource), Governance: governance.New(store, clockSource), Steward: steward, Publisher: publisher, Consumer: consumer,
		StewardP: domain.Principal{UserID: steward.ID, Organization: steward.Organization, Role: steward.Role}, PublisherP: domain.Principal{UserID: publisher.ID, Organization: publisher.Organization, Role: publisher.Role}, ConsumerP: domain.Principal{UserID: consumer.ID, Organization: consumer.Organization, Role: consumer.Role}}
}

func PublishedDataset(t *testing.T, f *Fixture) domain.Dataset {
	t.Helper()
	dataset, err := f.Catalog.Create(context.Background(), f.PublisherP, catalog.CreateInput{Name: "工业能耗数据", Description: "经过治理的行业数据产品", Industry: "energy", DailyQuota: 100}, "fixture-create")
	if err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	dataset, err = f.Catalog.Transition(context.Background(), f.PublisherP, dataset.ID, dataset.Version, domain.DatasetReview, "fixture-review")
	if err != nil {
		t.Fatalf("submit dataset: %v", err)
	}
	dataset, err = f.Catalog.Transition(context.Background(), f.StewardP, dataset.ID, dataset.Version, domain.DatasetPublished, "fixture-publish")
	if err != nil {
		t.Fatalf("publish dataset: %v", err)
	}
	return dataset
}

func AccessRequest(t *testing.T, f *Fixture, dataset domain.Dataset, quota int64, key string) domain.AccessRequest {
	t.Helper()
	request, _, err := f.Exchange.Request(context.Background(), f.ConsumerP, exchange.RequestInput{DatasetID: dataset.ID, Purpose: "能源效率研究", Quota: quota, ValidFrom: f.Clock.Now().Add(time.Minute), ValidUntil: f.Clock.Now().Add(24 * time.Hour)}, key, "fixture-request")
	if err != nil {
		t.Fatalf("create access request: %v", err)
	}
	return request
}
