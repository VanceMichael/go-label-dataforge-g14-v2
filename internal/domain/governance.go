package domain

import (
	"fmt"
	"strings"
	"time"
)

type AuthorizationStatus string

const (
	AuthorizationActive           AuthorizationStatus = "active"
	AuthorizationClosureRequested AuthorizationStatus = "closure_requested"
	AuthorizationClosing          AuthorizationStatus = "closing"
	AuthorizationClosed           AuthorizationStatus = "closed"
	AuthorizationArchived         AuthorizationStatus = "archived"
)

type AuthorizationLifecycle struct {
	GrantID        int64               `json:"grant_id"`
	Status         AuthorizationStatus `json:"status"`
	Version        int64               `json:"version"`
	ClosureReason  string              `json:"closure_reason,omitempty"`
	RequestedBy    int64               `json:"requested_by,omitempty"`
	RequestedAt    *time.Time          `json:"requested_at,omitempty"`
	ClosedAt       *time.Time          `json:"closed_at,omitempty"`
	ArchivedAt     *time.Time          `json:"archived_at,omitempty"`
	RetentionUntil *time.Time          `json:"retention_until,omitempty"`
	UpdatedAt      time.Time           `json:"updated_at"`
}

func NewClosureRequest(grantID, actorID int64, reason string, now time.Time) (AuthorizationLifecycle, error) {
	reason = strings.TrimSpace(reason)
	if grantID <= 0 || actorID <= 0 {
		return AuthorizationLifecycle{}, fmt.Errorf("grant and actor are required")
	}
	if len(reason) < 8 || len(reason) > 500 {
		return AuthorizationLifecycle{}, fmt.Errorf("closure reason must contain 8 to 500 characters")
	}
	requested := now.UTC()
	return AuthorizationLifecycle{GrantID: grantID, Status: AuthorizationClosureRequested, Version: 1,
		ClosureReason: reason, RequestedBy: actorID, RequestedAt: &requested, UpdatedAt: requested}, nil
}

type ArchiveJobStatus string

const (
	ArchiveJobQueued    ArchiveJobStatus = "queued"
	ArchiveJobRunning   ArchiveJobStatus = "running"
	ArchiveJobRetryWait ArchiveJobStatus = "retry_wait"
	ArchiveJobSucceeded ArchiveJobStatus = "succeeded"
	ArchiveJobDead      ArchiveJobStatus = "dead"
)

type AuthorizationArchiveJob struct {
	ID          int64            `json:"id"`
	GrantID     int64            `json:"grant_id"`
	Status      ArchiveJobStatus `json:"status"`
	Attempts    int              `json:"attempts"`
	AvailableAt time.Time        `json:"available_at"`
	LeaseOwner  string           `json:"lease_owner,omitempty"`
	LeaseUntil  *time.Time       `json:"lease_until,omitempty"`
	LastError   string           `json:"last_error,omitempty"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
}
