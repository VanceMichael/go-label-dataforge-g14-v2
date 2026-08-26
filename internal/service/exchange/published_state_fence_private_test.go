package exchange_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/catalog"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/exchange"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
)

type datasetReadGate struct {
	repository.Store
	loaded  chan struct{}
	release chan struct{}
	once    chan struct{}
}

func (s *datasetReadGate) GetDataset(ctx context.Context, id int64) (domain.Dataset, error) {
	dataset, err := s.Store.GetDataset(ctx, id)
	select {
	case <-s.once:
	default:
		close(s.once)
		close(s.loaded)
		<-s.release
	}
	return dataset, err
}

func TestRequestCannotCrossConcurrentDatasetSuspension(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	gate := &datasetReadGate{Store: f.Store, loaded: make(chan struct{}), release: make(chan struct{}), once: make(chan struct{})}
	service := exchange.New(gate, f.Clock)
	input := exchange.RequestInput{
		DatasetID:  dataset.ID,
		Purpose:    "暂停窗口中的研究申请",
		Quota:      4,
		ValidFrom:  f.Clock.Now().Add(time.Hour),
		ValidUntil: f.Clock.Now().Add(2 * time.Hour),
	}
	type requestResult struct {
		request domain.AccessRequest
		err     error
	}
	resultCh := make(chan requestResult, 1)
	go func() {
		request, _, err := service.Request(context.Background(), f.ConsumerP, input, "suspension-key", "request-suspension")
		resultCh <- requestResult{request: request, err: err}
	}()
	<-gate.loaded
	if _, err := f.Catalog.Transition(context.Background(), f.StewardP, dataset.ID, dataset.Version, domain.DatasetSuspended, "suspend-dataset"); err != nil {
		t.Fatalf("suspend dataset: %v", err)
	}
	close(gate.release)
	result := <-resultCh
	if result.err == nil || !errors.Is(result.err, apperror.ErrConflict) {
		t.Fatalf("request crossed suspension: request=%+v err=%v", result.request, result.err)
	}
	if _, err := f.Store.GetAccessRequest(context.Background(), 1); !errors.Is(err, apperror.ErrNotFound) {
		t.Fatalf("suspended dataset received a pending request: err=%v", err)
	}

	published, err := f.Catalog.Create(context.Background(), f.PublisherP, catalog.CreateInput{Name: "另一发布数据集", Description: "正常申请路径", Industry: "water", DailyQuota: 20}, "create-second")
	if err != nil {
		t.Fatalf("create second dataset: %v", err)
	}
	published, err = f.Catalog.Transition(context.Background(), f.PublisherP, published.ID, published.Version, domain.DatasetReview, "review-second")
	if err != nil {
		t.Fatalf("review second dataset: %v", err)
	}
	published, err = f.Catalog.Transition(context.Background(), f.StewardP, published.ID, published.Version, domain.DatasetPublished, "publish-second")
	if err != nil {
		t.Fatalf("publish second dataset: %v", err)
	}
	validInput := exchange.RequestInput{DatasetID: published.ID, Purpose: "正常发布数据集申请", Quota: 2, ValidFrom: f.Clock.Now().Add(time.Hour), ValidUntil: f.Clock.Now().Add(2 * time.Hour)}
	request, replayed, err := service.Request(context.Background(), f.ConsumerP, validInput, "published-key", "request-published")
	if err != nil || replayed || request.ID == 0 {
		t.Fatalf("published dataset request failed: request=%+v replayed=%v err=%v", request, replayed, err)
	}
}
