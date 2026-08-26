package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/apperror"
	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
)

func TestMigrationsAreVersionedIdempotentAndRecoverAfterRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "restart.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open first: %v", err)
	}
	now := time.Date(2026, 8, 26, 10, 0, 0, 0, time.UTC)
	org, err := store.CreateOrganization(ctx, "组织", "兰州", now)
	if err != nil {
		t.Fatalf("organization: %v", err)
	}
	user, err := store.CreateUser(ctx, domain.User{Organization: org.ID, Email: "one@example.test", PasswordHash: "hash", Role: domain.RolePublisher, Active: true, CreatedAt: now})
	if err != nil {
		t.Fatalf("user: %v", err)
	}
	dataset, err := domain.NewDataset(org.ID, user.ID, "持久化产品", "可重启恢复", "energy", 10, now)
	if err != nil {
		t.Fatalf("dataset value: %v", err)
	}
	if _, err := store.CreateDataset(ctx, dataset); err != nil {
		t.Fatalf("dataset: %v", err)
	}
	var migrationCount int
	if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&migrationCount); err != nil {
		t.Fatalf("migration count: %v", err)
	}
	if migrationCount != 3 {
		t.Fatalf("migration count=%d", migrationCount)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("repeat migrate: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	store, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store.Close()
	recovered, err := store.GetDataset(ctx, 1)
	if err != nil {
		t.Fatalf("recovered dataset: %v", err)
	}
	if recovered.Name != "持久化产品" || recovered.Status != domain.DatasetDraft {
		t.Fatalf("recovered data: %+v", recovered)
	}
}

func TestMigrationNameConflictStopsStartup(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "conflict.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := store.db.ExecContext(ctx, "UPDATE schema_migrations SET name = 'tampered' WHERE version = 1"); err != nil {
		t.Fatalf("tamper migration: %v", err)
	}
	if err := store.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "name conflict") {
		t.Fatalf("expected migration conflict, got %v", err)
	}
	store.Close()
}

func TestForeignKeysAndUniqueConstraintsProtectRelationships(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	now := time.Now().UTC()
	if _, err := store.CreateUser(ctx, domain.User{Organization: 999, Email: "orphan@example.test", PasswordHash: "hash", Role: domain.RoleConsumer, Active: true, CreatedAt: now}); err == nil {
		t.Fatal("foreign key allowed orphan user")
	}
	org, err := store.CreateOrganization(ctx, "同名", "甘肃", now)
	if err != nil {
		t.Fatalf("organization: %v", err)
	}
	if _, err := store.CreateOrganization(ctx, "同名", "甘肃", now); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("duplicate organization error=%v", err)
	}
	user, err := store.CreateUser(ctx, domain.User{Organization: org.ID, Email: "unique@example.test", PasswordHash: "hash", Role: domain.RoleConsumer, Active: true, CreatedAt: now})
	if err != nil {
		t.Fatalf("user: %v", err)
	}
	if _, err := store.CreateUser(ctx, domain.User{Organization: org.ID, Email: "UNIQUE@example.test", PasswordHash: "hash", Role: domain.RoleConsumer, Active: true, CreatedAt: now}); !errors.Is(err, apperror.ErrConflict) {
		t.Fatalf("duplicate email error=%v", err)
	}
	if user.ID <= 0 {
		t.Fatal("user id not assigned")
	}
}

func TestClosedTransactionCannotBeReused(t *testing.T) {
	store, err := Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	tx, err := store.Begin(context.Background())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := tx.Rollback(); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("rollback closed tx=%v", err)
	}
	if err := tx.Commit(); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("commit closed tx=%v", err)
	}
}
