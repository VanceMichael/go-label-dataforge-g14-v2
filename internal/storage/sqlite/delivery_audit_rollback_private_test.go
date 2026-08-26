package sqlite

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/worker"
)

type deliveryAuditClock struct{ now time.Time }

func (c *deliveryAuditClock) Now() time.Time { return c.now }

func TestDeliveryCompletionAuditFailureRollsBackAllBusinessState(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir()+"/delivery-audit.db")
	if err != nil {
		t.Fatalf("open delivery store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 27, 9, 0, 0, 0, time.UTC)
	statements := []string{
		`INSERT INTO organizations(id, name, region, created_at) VALUES (1, 'provider', 'north', ?), (2, 'consumer', 'south', ?)`,
		`INSERT INTO users(id, organization_id, email, password_hash, role, active, created_at) VALUES (1, 1, 'publisher@example.test', 'hash', 'publisher', 1, ?), (2, 2, 'consumer@example.test', 'hash', 'consumer', 1, ?)`,
		`INSERT INTO datasets(id, organization_id, name, description, industry, status, daily_quota, reserved_quota, version, created_by, created_at, updated_at) VALUES (1, 1, 'delivery dataset', 'fixture', 'energy', 'published', 10, 6, 1, 1, ?, ?)`,
		`INSERT INTO access_requests(id, dataset_id, consumer_organization_id, requested_by, purpose, requested_quota, valid_from, valid_until, status, version, created_at, updated_at) VALUES (1, 1, 2, 2, 'delivery', 6, ?, ?, 'approved', 2, ?, ?)`,
		`INSERT INTO grants(id, request_id, dataset_id, consumer_organization_id, granted_quota, consumed_quota, valid_from, valid_until, created_at) VALUES (1, 1, 1, 2, 6, 0, ?, ?, ?)`,
		`INSERT INTO quota_reservations(id, dataset_id, grant_id, amount, status, created_at, updated_at) VALUES (1, 1, 1, 6, 'reserved', ?, ?)`,
		`INSERT INTO delivery_jobs(id, grant_id, amount, status, attempts, available_at, lease_owner, created_at, updated_at) VALUES (1, 1, 6, 'queued', 0, ?, '', ?, ?)`,
	}
	args := [][]any{
		{now, now}, {now, now}, {now, now},
		{now.Add(time.Minute), now.Add(time.Hour), now, now},
		{now.Add(time.Minute), now.Add(time.Hour), now}, {now, now}, {now, now, now},
	}
	for index, statement := range statements {
		if _, err := store.db.ExecContext(ctx, statement, args[index]...); err != nil {
			t.Fatalf("seed delivery state %d: %v", index, err)
		}
	}
	if _, err := store.db.ExecContext(ctx, `CREATE TRIGGER reject_delivery_complete_audit BEFORE INSERT ON audit_events
		WHEN NEW.action = 'delivery.complete' BEGIN SELECT RAISE(ROLLBACK, 'injected delivery audit failure'); END`); err != nil {
		t.Fatalf("install audit failure trigger: %v", err)
	}

	clock := &deliveryAuditClock{now: now}
	deliveryWorker := worker.New(store, clock, worker.Config{Owner: "audit-worker", Lease: time.Minute, Execute: func(context.Context, domain.DeliveryJob) error { return nil }})
	err = deliveryWorker.ProcessOnce(ctx)
	if err == nil || !strings.Contains(err.Error(), "injected delivery audit failure") {
		t.Fatalf("delivery completion error = %v, want injected audit failure", err)
	}

	var consumed int64
	var reservation, status, owner string
	if err := store.db.QueryRowContext(ctx, `SELECT g.consumed_quota, qr.status, dj.status, dj.lease_owner
		FROM grants g JOIN quota_reservations qr ON qr.grant_id = g.id JOIN delivery_jobs dj ON dj.grant_id = g.id WHERE g.id = 1`).Scan(&consumed, &reservation, &status, &owner); err != nil {
		t.Fatalf("read state after failed audit: %v", err)
	}
	if consumed != 0 || reservation != "reserved" || status != "running" || owner != "audit-worker" {
		t.Fatalf("audit failure left partial business state: consumed=%d reservation=%s job=%s owner=%s", consumed, reservation, status, owner)
	}
	var auditCount int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE action = 'delivery.complete'`).Scan(&auditCount); err != nil {
		t.Fatalf("count failed completion audits: %v", err)
	}
	if auditCount != 0 {
		t.Fatalf("failed completion persisted %d audit events", auditCount)
	}

	if _, err := store.db.ExecContext(ctx, `DROP TRIGGER reject_delivery_complete_audit`); err != nil {
		t.Fatalf("restore audit persistence: %v", err)
	}
	clock.now = now.Add(2 * time.Minute)
	if err := deliveryWorker.ProcessOnce(ctx); err != nil {
		t.Fatalf("retry delivery after audit recovery: %v", err)
	}
	if err := store.db.QueryRowContext(ctx, `SELECT g.consumed_quota, qr.status, dj.status
		FROM grants g JOIN quota_reservations qr ON qr.grant_id = g.id JOIN delivery_jobs dj ON dj.grant_id = g.id WHERE g.id = 1`).Scan(&consumed, &reservation, &status); err != nil {
		t.Fatalf("read state after successful retry: %v", err)
	}
	if consumed != 6 || reservation != "consumed" || status != "succeeded" {
		t.Fatalf("successful retry did not commit business state: consumed=%d reservation=%s job=%s", consumed, reservation, status)
	}
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE action = 'delivery.complete'`).Scan(&auditCount); err != nil {
		t.Fatalf("count successful completion audits: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("successful retry completion audits=%d want 1", auditCount)
	}
}
