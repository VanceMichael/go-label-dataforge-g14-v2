package repository

import (
	"context"
	"time"

	"github.com/VanceMichael/go-label-dataforge-g14-v2/internal/domain"
)

type Tx interface {
	Commit() error
	Rollback() error
}

type Beginner interface {
	Begin(ctx context.Context) (Tx, error)
}

type Identity interface {
	CreateOrganization(ctx context.Context, name, region string, now time.Time) (domain.Organization, error)
	CreateUser(ctx context.Context, user domain.User) (domain.User, error)
	FindUserByEmail(ctx context.Context, email string) (domain.User, error)
	CreateSession(ctx context.Context, session domain.Session) (domain.Session, error)
	FindPrincipalByTokenHash(ctx context.Context, tokenHash string, now time.Time) (domain.Principal, error)
	RevokeSession(ctx context.Context, sessionID int64, now time.Time) error
}

type Catalog interface {
	CreateDataset(ctx context.Context, dataset domain.Dataset) (domain.Dataset, error)
	CreateDatasetTx(ctx context.Context, tx Tx, dataset domain.Dataset) (domain.Dataset, error)
	GetDataset(ctx context.Context, id int64) (domain.Dataset, error)
	UpdateDatasetStatus(ctx context.Context, id, expectedVersion int64, next domain.DatasetStatus, now time.Time) (domain.Dataset, error)
	UpdateDatasetStatusTx(ctx context.Context, tx Tx, id, expectedVersion int64, next domain.DatasetStatus, now time.Time) (domain.Dataset, error)
	ListDatasets(ctx context.Context, filter domain.DatasetFilter) (domain.Page[domain.Dataset], error)
}

type Exchange interface {
	CreateAccessRequest(ctx context.Context, request domain.AccessRequest, idempotencyScope, idempotencyKey string) (domain.AccessRequest, bool, error)
	CreateAccessRequestTx(ctx context.Context, tx Tx, request domain.AccessRequest, idempotencyScope, idempotencyKey string) (domain.AccessRequest, bool, error)
	GetAccessRequest(ctx context.Context, id int64) (domain.AccessRequest, error)
	ApproveAccessRequest(ctx context.Context, tx Tx, requestID, expectedVersion, actorID int64, requestIDHeader string, now time.Time) (domain.Grant, domain.DeliveryJob, error)
	RejectAccessRequest(ctx context.Context, requestID, expectedVersion, actorID int64, reason, requestIDHeader string, now time.Time) (domain.AccessRequest, error)
	RejectAccessRequestTx(ctx context.Context, tx Tx, requestID, expectedVersion, actorID int64, reason, requestIDHeader string, now time.Time) (domain.AccessRequest, error)
	ClaimDelivery(ctx context.Context, owner string, now, leaseUntil time.Time) (domain.DeliveryJob, error)
	CompleteDelivery(ctx context.Context, tx Tx, jobID int64, owner string, now time.Time) error
	RetryDelivery(ctx context.Context, jobID int64, owner, message string, availableAt, now time.Time) error
	FailDelivery(ctx context.Context, jobID int64, owner, message string, now time.Time) error
	GetGrant(ctx context.Context, id int64) (domain.Grant, error)
}

type Usage interface {
	CreateUsage(ctx context.Context, usage domain.UsageRecord) (domain.UsageRecord, error)
	CreateUsageTx(ctx context.Context, tx Tx, usage domain.UsageRecord) (domain.UsageRecord, error)
	GetUsage(ctx context.Context, id int64) (domain.UsageRecord, error)
	ReviewUsage(ctx context.Context, tx Tx, id int64, reviewerID int64, accept bool, note string, now time.Time) (domain.UsageRecord, error)
	ListUsage(ctx context.Context, grantID int64, limit, offset int) (domain.Page[domain.UsageRecord], error)
}

type Audit interface {
	AppendAudit(ctx context.Context, tx Tx, event domain.AuditEvent) error
	ListAudit(ctx context.Context, organization int64, limit, offset int) (domain.Page[domain.AuditEvent], error)
}

type Store interface {
	Beginner
	Identity
	Catalog
	Exchange
	Usage
	Audit
	Ping(ctx context.Context) error
	Close() error
}
