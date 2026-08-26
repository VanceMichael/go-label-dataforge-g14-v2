package audit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/service/audit"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/testsupport"
)

func TestAuditListDefaultsToActorOrganizationAndPaginates(t *testing.T) {
	f := testsupport.New(t)
	service := audit.New(f.Store)
	dataset := testsupport.PublishedDataset(t, f)
	if dataset.ID == 0 {
		t.Fatal("dataset was not created")
	}
	page, err := service.List(context.Background(), f.PublisherP, 0, 1, 0)
	if err != nil {
		t.Fatalf("publisher audit: %v", err)
	}
	if page.Total < 3 || len(page.Items) != 1 || page.Limit != 1 || page.Offset != 0 {
		t.Fatalf("publisher page: %+v", page)
	}
	if page.Items[0].Organization != f.Publisher.Organization || page.Items[0].RequestID == "" || page.Items[0].CorrelationID == "" {
		t.Fatalf("audit linkage: %+v", page.Items[0])
	}
	page, err = service.List(context.Background(), f.PublisherP, f.Publisher.Organization, 100, 1)
	if err != nil {
		t.Fatalf("offset audit: %v", err)
	}
	if page.Offset != 1 || len(page.Items) != int(page.Total)-1 {
		t.Fatalf("offset page: %+v", page)
	}
}

func TestAuditServicePreventsCrossOrganizationReads(t *testing.T) {
	f := testsupport.New(t)
	service := audit.New(f.Store)
	if _, err := service.List(context.Background(), f.PublisherP, f.Consumer.Organization, 10, 0); !errors.Is(err, apperror.ErrForbidden) {
		t.Fatalf("cross organization audit error=%v", err)
	}
	if _, err := service.List(context.Background(), f.StewardP, f.Consumer.Organization, 10, 0); err != nil {
		t.Fatalf("steward audit access: %v", err)
	}
}

func TestAuditRowsCaptureActorObjectResultAndOrdering(t *testing.T) {
	f := testsupport.New(t)
	now := f.Clock.Now()
	for i, action := range []string{"first", "second", "third"} {
		err := f.Store.AppendAudit(context.Background(), nil, domain.AuditEvent{ActorID: f.Publisher.ID, Organization: f.Publisher.Organization, Action: action, ObjectType: "dataset", ObjectID: int64(i + 1), Result: "success", RequestID: "req-" + action, Detail: "detail", CorrelationID: "corr-" + action, CreatedAt: now.Add(time.Duration(i) * time.Minute)})
		if err != nil {
			t.Fatalf("append %s: %v", action, err)
		}
	}
	page, err := audit.New(f.Store).List(context.Background(), f.PublisherP, f.Publisher.Organization, 10, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Total != 3 || len(page.Items) != 3 {
		t.Fatalf("audit count: %+v", page)
	}
	if page.Items[0].Action != "third" || page.Items[2].Action != "first" {
		t.Fatalf("audit ordering: %+v", page.Items)
	}
	if page.Items[0].ActorID != f.Publisher.ID || page.Items[0].ObjectType != "dataset" || page.Items[0].Result != "success" {
		t.Fatalf("audit fields: %+v", page.Items[0])
	}
}
