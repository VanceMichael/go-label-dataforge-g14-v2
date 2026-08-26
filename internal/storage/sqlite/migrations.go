package sqlite

import (
	"context"
	"database/sql"
	"fmt"
)

type migration struct {
	version    int
	name       string
	statements []string
}

var migrations = []migration{
	{
		version: 1,
		name:    "identity_and_catalog",
		statements: []string{
			`CREATE TABLE organizations (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name TEXT NOT NULL,
				region TEXT NOT NULL,
				created_at TIMESTAMP NOT NULL,
				UNIQUE(name, region)
			)`,
			`CREATE TABLE users (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				organization_id INTEGER NOT NULL REFERENCES organizations(id),
				email TEXT NOT NULL UNIQUE,
				password_hash TEXT NOT NULL,
				role TEXT NOT NULL CHECK(role IN ('publisher','consumer','steward')),
				active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1)),
				created_at TIMESTAMP NOT NULL
			)`,
			`CREATE INDEX users_org_role_idx ON users(organization_id, role)`,
			`CREATE TABLE sessions (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				user_id INTEGER NOT NULL REFERENCES users(id),
				token_hash TEXT NOT NULL UNIQUE,
				expires_at TIMESTAMP NOT NULL,
				revoked_at TIMESTAMP,
				created_at TIMESTAMP NOT NULL
			)`,
			`CREATE INDEX sessions_active_idx ON sessions(token_hash, expires_at, revoked_at)`,
			`CREATE TABLE datasets (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				organization_id INTEGER NOT NULL REFERENCES organizations(id),
				name TEXT NOT NULL,
				description TEXT NOT NULL,
				industry TEXT NOT NULL,
				status TEXT NOT NULL CHECK(status IN ('draft','review','published','suspended','retired')),
				daily_quota INTEGER NOT NULL CHECK(daily_quota > 0),
				reserved_quota INTEGER NOT NULL DEFAULT 0 CHECK(reserved_quota >= 0),
				version INTEGER NOT NULL DEFAULT 1 CHECK(version > 0),
				created_by INTEGER NOT NULL REFERENCES users(id),
				created_at TIMESTAMP NOT NULL,
				updated_at TIMESTAMP NOT NULL,
				UNIQUE(organization_id, name)
			)`,
			`CREATE INDEX datasets_discovery_idx ON datasets(status, industry, updated_at DESC)`,
		},
	},
	{
		version: 2,
		name:    "exchange_and_delivery",
		statements: []string{
			`CREATE TABLE access_requests (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				dataset_id INTEGER NOT NULL REFERENCES datasets(id),
				consumer_organization_id INTEGER NOT NULL REFERENCES organizations(id),
				requested_by INTEGER NOT NULL REFERENCES users(id),
				purpose TEXT NOT NULL,
				requested_quota INTEGER NOT NULL CHECK(requested_quota > 0),
				valid_from TIMESTAMP NOT NULL,
				valid_until TIMESTAMP NOT NULL,
				status TEXT NOT NULL CHECK(status IN ('pending','approved','rejected','cancelled')),
				decision_reason TEXT NOT NULL DEFAULT '',
				version INTEGER NOT NULL DEFAULT 1,
				created_at TIMESTAMP NOT NULL,
				updated_at TIMESTAMP NOT NULL,
				CHECK(valid_until > valid_from)
			)`,
			`CREATE INDEX access_requests_queue_idx ON access_requests(status, created_at)`,
			`CREATE TABLE grants (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				request_id INTEGER NOT NULL UNIQUE REFERENCES access_requests(id),
				dataset_id INTEGER NOT NULL REFERENCES datasets(id),
				consumer_organization_id INTEGER NOT NULL REFERENCES organizations(id),
				granted_quota INTEGER NOT NULL CHECK(granted_quota > 0),
				consumed_quota INTEGER NOT NULL DEFAULT 0 CHECK(consumed_quota >= 0),
				valid_from TIMESTAMP NOT NULL,
				valid_until TIMESTAMP NOT NULL,
				created_at TIMESTAMP NOT NULL,
				CHECK(consumed_quota <= granted_quota)
			)`,
			`CREATE INDEX grants_consumer_idx ON grants(consumer_organization_id, valid_until)`,
			`CREATE TABLE quota_reservations (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				dataset_id INTEGER NOT NULL REFERENCES datasets(id),
				grant_id INTEGER NOT NULL UNIQUE REFERENCES grants(id),
				amount INTEGER NOT NULL CHECK(amount > 0),
				status TEXT NOT NULL CHECK(status IN ('reserved','consumed','released')),
				created_at TIMESTAMP NOT NULL,
				updated_at TIMESTAMP NOT NULL
			)`,
			`CREATE INDEX quota_reservations_dataset_idx ON quota_reservations(dataset_id, status)`,
			`CREATE TABLE delivery_jobs (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				grant_id INTEGER NOT NULL REFERENCES grants(id),
				amount INTEGER NOT NULL CHECK(amount > 0),
				status TEXT NOT NULL CHECK(status IN ('queued','running','succeeded','retry_wait','dead')),
				attempts INTEGER NOT NULL DEFAULT 0,
				available_at TIMESTAMP NOT NULL,
				lease_owner TEXT NOT NULL DEFAULT '',
				lease_until TIMESTAMP,
				last_error TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMP NOT NULL,
				updated_at TIMESTAMP NOT NULL
			)`,
			`CREATE INDEX delivery_claim_idx ON delivery_jobs(status, available_at, lease_until)`,
			`CREATE TABLE idempotency_keys (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				scope TEXT NOT NULL,
				key TEXT NOT NULL,
				resource_type TEXT NOT NULL,
				resource_id INTEGER NOT NULL,
				created_at TIMESTAMP NOT NULL,
				UNIQUE(scope, key)
			)`,
		},
	},
	{
		version: 3,
		name:    "durable_audit",
		statements: []string{
			`CREATE TABLE audit_events (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				actor_id INTEGER NOT NULL REFERENCES users(id),
				organization_id INTEGER NOT NULL REFERENCES organizations(id),
				action TEXT NOT NULL,
				object_type TEXT NOT NULL,
				object_id INTEGER NOT NULL,
				result TEXT NOT NULL,
				request_id TEXT NOT NULL,
				detail TEXT NOT NULL,
				correlation_id TEXT NOT NULL,
				created_at TIMESTAMP NOT NULL
			)`,
			`CREATE INDEX audit_org_time_idx ON audit_events(organization_id, created_at DESC, id DESC)`,
			`CREATE INDEX audit_correlation_idx ON audit_events(correlation_id)`,
		},
	},
	{
		version: 4,
		name:    "usage_review",
		statements: []string{
			`CREATE TABLE usage_records (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				grant_id INTEGER NOT NULL REFERENCES grants(id),
				dataset_id INTEGER NOT NULL REFERENCES datasets(id),
				consumer_organization_id INTEGER NOT NULL REFERENCES organizations(id),
				submitted_by INTEGER NOT NULL REFERENCES users(id),
				amount INTEGER NOT NULL CHECK(amount > 0),
				period TEXT NOT NULL,
				purpose TEXT NOT NULL,
				status TEXT NOT NULL CHECK(status IN ('pending','accepted','rejected')),
				review_note TEXT NOT NULL DEFAULT '',
				reviewed_by INTEGER REFERENCES users(id),
				created_at TIMESTAMP NOT NULL,
				reviewed_at TIMESTAMP
			)`,
			`CREATE INDEX usage_grant_period_idx ON usage_records(grant_id, period, created_at DESC)`,
			`CREATE INDEX usage_review_queue_idx ON usage_records(status, created_at)`,
		},
	},
	{
		version: 5,
		name:    "delivery_receipts_and_reconciliation",
		statements: []string{
			`CREATE TABLE delivery_receipts (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				delivery_job_id INTEGER NOT NULL UNIQUE REFERENCES delivery_jobs(id),
				grant_id INTEGER NOT NULL REFERENCES grants(id),
				consumer_organization_id INTEGER NOT NULL REFERENCES organizations(id),
				received_by INTEGER NOT NULL REFERENCES users(id),
				claimed_amount INTEGER NOT NULL CHECK(claimed_amount > 0),
				checksum TEXT NOT NULL,
				status TEXT NOT NULL CHECK(status IN ('pending','verified','disputed','resolved')),
				version INTEGER NOT NULL DEFAULT 1 CHECK(version > 0),
				created_at TIMESTAMP NOT NULL,
				updated_at TIMESTAMP NOT NULL
			)`,
			`CREATE INDEX delivery_receipts_org_status_idx ON delivery_receipts(consumer_organization_id, status, created_at DESC)`,
			`CREATE TABLE reconciliation_disputes (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				receipt_id INTEGER NOT NULL UNIQUE REFERENCES delivery_receipts(id),
				expected_amount INTEGER NOT NULL CHECK(expected_amount > 0),
				claimed_amount INTEGER NOT NULL CHECK(claimed_amount > 0),
				status TEXT NOT NULL CHECK(status IN ('open','investigating','resolved','dismissed')),
				resolution TEXT NOT NULL DEFAULT '',
				version INTEGER NOT NULL DEFAULT 1 CHECK(version > 0),
				opened_at TIMESTAMP NOT NULL,
				resolved_at TIMESTAMP
			)`,
			`CREATE INDEX reconciliation_disputes_status_idx ON reconciliation_disputes(status, opened_at)`,
			`CREATE TABLE receipt_reconciliation_jobs (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				receipt_id INTEGER NOT NULL UNIQUE REFERENCES delivery_receipts(id),
				status TEXT NOT NULL CHECK(status IN ('queued','running','retry_wait','succeeded','dead')),
				attempts INTEGER NOT NULL DEFAULT 0,
				available_at TIMESTAMP NOT NULL,
				lease_owner TEXT NOT NULL DEFAULT '',
				lease_until TIMESTAMP,
				last_error TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMP NOT NULL,
				updated_at TIMESTAMP NOT NULL
			)`,
			`CREATE INDEX receipt_reconciliation_claim_idx ON receipt_reconciliation_jobs(status, available_at, lease_until)`,
		},
	},
	{
		version: 6,
		name:    "authorization_closure_and_archival",
		statements: []string{
			`CREATE TABLE authorization_lifecycles (
				grant_id INTEGER PRIMARY KEY REFERENCES grants(id),
				status TEXT NOT NULL CHECK(status IN ('active','closure_requested','closing','closed','archived')),
				version INTEGER NOT NULL DEFAULT 1 CHECK(version > 0),
				closure_reason TEXT NOT NULL DEFAULT '',
				requested_by INTEGER REFERENCES users(id),
				requested_at TIMESTAMP,
				closed_at TIMESTAMP,
				archived_at TIMESTAMP,
				retention_until TIMESTAMP,
				updated_at TIMESTAMP NOT NULL
			)`,
			`CREATE INDEX authorization_lifecycle_status_idx ON authorization_lifecycles(status, retention_until)`,
			`INSERT INTO authorization_lifecycles(grant_id, status, version, updated_at)
				SELECT id, 'active', 1, created_at FROM grants`,
			`CREATE TABLE authorization_archive_jobs (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				grant_id INTEGER NOT NULL UNIQUE REFERENCES grants(id),
				status TEXT NOT NULL CHECK(status IN ('queued','running','retry_wait','succeeded','dead')),
				attempts INTEGER NOT NULL DEFAULT 0,
				available_at TIMESTAMP NOT NULL,
				lease_owner TEXT NOT NULL DEFAULT '',
				lease_until TIMESTAMP,
				last_error TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMP NOT NULL,
				updated_at TIMESTAMP NOT NULL
			)`,
			`CREATE INDEX authorization_archive_claim_idx ON authorization_archive_jobs(status, available_at, lease_until)`,
		},
	},
}

func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		return fmt.Errorf("create migration table: %w", err)
	}
	for _, item := range migrations {
		var name string
		err := s.db.QueryRowContext(ctx, `SELECT name FROM schema_migrations WHERE version = ?`, item.version).Scan(&name)
		if err == nil {
			if name != item.name {
				return fmt.Errorf("migration %d name conflict: database=%q code=%q", item.version, name, item.name)
			}
			continue
		}
		if err != sql.ErrNoRows {
			return fmt.Errorf("read migration %d: %w", item.version, err)
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", item.version, err)
		}
		for _, statement := range item.statements {
			if _, err = tx.ExecContext(ctx, statement); err != nil {
				tx.Rollback()
				return fmt.Errorf("apply migration %d %s: %w", item.version, item.name, err)
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, name) VALUES (?, ?)`, item.version, item.name); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %d: %w", item.version, err)
		}
		if err = tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", item.version, err)
		}
	}
	return nil
}
