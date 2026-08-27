package exchange_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/exchange"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
)

type datasetReadBarrierStore struct {
	repository.Store
	datasetID int64
	readOnce  sync.Once
	readDone  chan struct{}
	release   chan struct{}
}

func (s *datasetReadBarrierStore) GetDataset(ctx context.Context, id int64) (domain.Dataset, error) {
	dataset, err := s.Store.GetDataset(ctx, id)
	if err == nil && id == s.datasetID {
		s.readOnce.Do(func() {
			close(s.readDone)
			select {
			case <-s.release:
			case <-ctx.Done():
			}
		})
	}
	return dataset, err
}

func TestRequestCannotCrossPublishedStateTransition(t *testing.T) {
	ctx := context.Background()
	fixture := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, fixture)
	barrierStore := &datasetReadBarrierStore{
		Store:     fixture.Store,
		datasetID: dataset.ID,
		readDone:  make(chan struct{}),
		release:   make(chan struct{}),
	}
	requestService := exchange.New(barrierStore, fixture.Clock)
	input := exchange.RequestInput{
		DatasetID:  dataset.ID,
		Purpose:    "暂停切换窗口访问验证",
		Quota:      4,
		ValidFrom:  fixture.Clock.Now().Add(time.Hour),
		ValidUntil: fixture.Clock.Now().Add(24 * time.Hour),
	}

	requestResult := make(chan error, 1)
	go func() {
		_, _, err := requestService.Request(ctx, fixture.ConsumerP, input, "suspend-window-key", "suspend-window-request")
		requestResult <- err
	}()
	<-barrierStore.readDone
	suspended, err := fixture.Catalog.Transition(ctx, fixture.StewardP, dataset.ID, dataset.Version, domain.DatasetSuspended, "suspend-during-request")
	if err != nil {
		t.Fatalf("suspend dataset after request read: %v", err)
	}
	close(barrierStore.release)
	err = <-requestResult
	if !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("request crossing published-to-suspended transition error=%v", err)
	}
	stored, err := fixture.Store.GetDataset(ctx, dataset.ID)
	if err != nil {
		t.Fatalf("load suspended dataset: %v", err)
	}
	if stored.Status != domain.DatasetSuspended || stored.Version != suspended.Version {
		t.Fatalf("dataset state changed by rejected request: %+v", stored)
	}
	audit, err := fixture.Store.ListAudit(ctx, fixture.Consumer.Organization, 100, 0)
	if err != nil {
		t.Fatalf("list consumer audit: %v", err)
	}
	for _, event := range audit.Items {
		if event.Action == "access.request" && event.RequestID == "suspend-window-request" {
			t.Fatalf("rejected request wrote access audit: %+v", event)
		}
	}
	if _, err := fixture.Store.GetAccessRequest(ctx, 1); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("request crossing suspension was persisted: %v", err)
	}

	published := testsupport.PublishedDataset(t, fixture)
	input.DatasetID = published.ID
	created, replayed, err := fixture.Exchange.Request(ctx, fixture.ConsumerP, input, "published-control-key", "published-control-request")
	if err != nil || replayed || created.Status != domain.AccessPending {
		t.Fatalf("published dataset request=%+v replayed=%v err=%v", created, replayed, err)
	}
}
