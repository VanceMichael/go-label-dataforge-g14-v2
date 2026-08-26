package domain

import (
	"fmt"
	"strings"
	"time"
)

type ReceiptStatus string

const (
	ReceiptPending  ReceiptStatus = "pending"
	ReceiptVerified ReceiptStatus = "verified"
	ReceiptDisputed ReceiptStatus = "disputed"
	ReceiptResolved ReceiptStatus = "resolved"
)

type DeliveryReceipt struct {
	ID            int64         `json:"id"`
	DeliveryJobID int64         `json:"delivery_job_id"`
	GrantID       int64         `json:"grant_id"`
	ConsumerOrgID int64         `json:"consumer_organization_id"`
	ReceivedBy    int64         `json:"received_by"`
	ClaimedAmount int64         `json:"claimed_amount"`
	Checksum      string        `json:"checksum"`
	Status        ReceiptStatus `json:"status"`
	Version       int64         `json:"version"`
	CreatedAt     time.Time     `json:"created_at"`
	UpdatedAt     time.Time     `json:"updated_at"`
}

func NewDeliveryReceipt(jobID, grantID, organizationID, actorID, claimedAmount int64, checksum string, now time.Time) (DeliveryReceipt, error) {
	checksum = strings.ToLower(strings.TrimSpace(checksum))
	if jobID <= 0 || grantID <= 0 || organizationID <= 0 || actorID <= 0 || claimedAmount <= 0 {
		return DeliveryReceipt{}, fmt.Errorf("receipt references and claimed amount must be positive")
	}
	if len(checksum) < 16 || len(checksum) > 128 {
		return DeliveryReceipt{}, fmt.Errorf("receipt checksum length is invalid")
	}
	return DeliveryReceipt{DeliveryJobID: jobID, GrantID: grantID, ConsumerOrgID: organizationID, ReceivedBy: actorID,
		ClaimedAmount: claimedAmount, Checksum: checksum, Status: ReceiptPending, Version: 1, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}, nil
}

type DisputeStatus string

const (
	DisputeOpen          DisputeStatus = "open"
	DisputeInvestigating DisputeStatus = "investigating"
	DisputeResolved      DisputeStatus = "resolved"
	DisputeDismissed     DisputeStatus = "dismissed"
)

type ReconciliationDispute struct {
	ID             int64         `json:"id"`
	ReceiptID      int64         `json:"receipt_id"`
	ExpectedAmount int64         `json:"expected_amount"`
	ClaimedAmount  int64         `json:"claimed_amount"`
	Status         DisputeStatus `json:"status"`
	Resolution     string        `json:"resolution,omitempty"`
	Version        int64         `json:"version"`
	OpenedAt       time.Time     `json:"opened_at"`
	ResolvedAt     *time.Time    `json:"resolved_at,omitempty"`
}

type ReceiptJobStatus string

const (
	ReceiptJobQueued    ReceiptJobStatus = "queued"
	ReceiptJobRunning   ReceiptJobStatus = "running"
	ReceiptJobRetryWait ReceiptJobStatus = "retry_wait"
	ReceiptJobSucceeded ReceiptJobStatus = "succeeded"
	ReceiptJobDead      ReceiptJobStatus = "dead"
)

type ReceiptReconciliationJob struct {
	ID          int64            `json:"id"`
	ReceiptID   int64            `json:"receipt_id"`
	Status      ReceiptJobStatus `json:"status"`
	Attempts    int              `json:"attempts"`
	AvailableAt time.Time        `json:"available_at"`
	LeaseOwner  string           `json:"lease_owner,omitempty"`
	LeaseUntil  *time.Time       `json:"lease_until,omitempty"`
	LastError   string           `json:"last_error,omitempty"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
}
