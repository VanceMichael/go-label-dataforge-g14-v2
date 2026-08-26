package exchange_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/repository"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/exchange"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
)

type idempotencyLookupBarrierStore struct {
	repository.Store
	lookups atomic.Int32
	release chan struct{}
	once    sync.Once
}

func (s *idempotencyLookupBarrierStore) FindAccessRequestByIdempotency(ctx context.Context, scope, key string) (domain.AccessRequest, bool, error) {
	request, found, err := s.Store.FindAccessRequestByIdempotency(ctx, scope, key)
	if err != nil || found {
		return request, found, err
	}
	if s.lookups.Add(1) == 2 {
		s.once.Do(func() { close(s.release) })
	}
	select {
	case <-s.release:
		return request, found, nil
	case <-ctx.Done():
		return domain.AccessRequest{}, false, ctx.Err()
	}
}

func TestConcurrentIdempotentRequestsPublishOneResource(t *testing.T) {
	f := testsupport.New(t)
	dataset := testsupport.PublishedDataset(t, f)
	store := &idempotencyLookupBarrierStore{Store: f.Store, release: make(chan struct{})}
	service := exchange.New(store, f.Clock)
	input := exchange.RequestInput{
		DatasetID:  dataset.ID,
		Purpose:    "同一份工业数据的并发访问申请",
		Quota:      8,
		ValidFrom:  f.Clock.Now().Add(time.Minute),
		ValidUntil: f.Clock.Now().Add(2 * time.Hour),
	}
	type outcome struct {
		request  domain.AccessRequest
		replayed bool
		err      error
	}
	results := make(chan outcome, 2)
	var workers sync.WaitGroup
	for i := 0; i < 2; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			request, replayed, err := service.Request(context.Background(), f.ConsumerP, input, "same-concurrent-key", "request-concurrent")
			results <- outcome{request: request, replayed: replayed, err: err}
		}()
	}
	workers.Wait()
	close(results)
	var firstID int64
	for result := range results {
		if result.err != nil {
			if errors.Is(result.err, apperror.ErrConflict) {
				t.Fatalf("same idempotency request returned conflict: %v", result.err)
			}
			t.Fatalf("concurrent request failed: %v", result.err)
		}
		if result.request.ID == 0 {
			t.Fatalf("successful request has no persistent id")
		}
		if firstID == 0 {
			firstID = result.request.ID
		} else if result.request.ID != firstID {
			t.Fatalf("same idempotency key created request ids %d and %d", firstID, result.request.ID)
		}
	}
	replayed, isReplay, err := service.Request(context.Background(), f.ConsumerP, input, "same-concurrent-key", "request-replay")
	if err != nil || !isReplay {
		t.Fatalf("subsequent replay err=%v replayed=%v", err, isReplay)
	}
	if replayed.ID != firstID {
		t.Fatalf("replay id=%d want original id=%d", replayed.ID, firstID)
	}
	audits, err := store.ListAudit(context.Background(), f.ConsumerP.Organization, 100, 0)
	if err != nil {
		t.Fatalf("list consumer audit: %v", err)
	}
	requestAudits := 0
	for _, audit := range audits.Items {
		if audit.Action != "access.request" {
			continue
		}
		requestAudits++
		if audit.ObjectID != firstID {
			t.Fatalf("audit points to request id=%d want unique id=%d", audit.ObjectID, firstID)
		}
	}
	if requestAudits != 1 {
		t.Fatalf("audit records for idempotent request=%d want 1", requestAudits)
	}
	other, replayedOther, err := service.Request(context.Background(), f.ConsumerP, input, "different-key", "request-other")
	if err != nil || replayedOther || other.ID == firstID {
		t.Fatalf("different idempotency key result id=%d replayed=%v err=%v", other.ID, replayedOther, err)
	}
}
