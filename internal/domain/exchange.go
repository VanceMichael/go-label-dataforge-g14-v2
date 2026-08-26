package domain

import (
	"fmt"
	"strings"
	"time"
)

type AccessStatus string

const (
	AccessPending   AccessStatus = "pending"
	AccessApproved  AccessStatus = "approved"
	AccessRejected  AccessStatus = "rejected"
	AccessCancelled AccessStatus = "cancelled"
)

type AccessRequest struct {
	ID             int64        `json:"id"`
	DatasetID      int64        `json:"dataset_id"`
	ConsumerOrgID  int64        `json:"consumer_organization_id"`
	RequestedBy    int64        `json:"requested_by"`
	Purpose        string       `json:"purpose"`
	RequestedQuota int64        `json:"requested_quota"`
	ValidFrom      time.Time    `json:"valid_from"`
	ValidUntil     time.Time    `json:"valid_until"`
	Status         AccessStatus `json:"status"`
	DecisionReason string       `json:"decision_reason,omitempty"`
	Version        int64        `json:"version"`
	CreatedAt      time.Time    `json:"created_at"`
	UpdatedAt      time.Time    `json:"updated_at"`
}

func NewAccessRequest(datasetID, orgID, actorID, quota int64, purpose string, from, until, now time.Time) (AccessRequest, error) {
	purpose = strings.TrimSpace(purpose)
	if datasetID <= 0 || orgID <= 0 || actorID <= 0 || quota <= 0 || purpose == "" {
		return AccessRequest{}, fmt.Errorf("request fields and positive quota are required")
	}
	if !until.After(from) || from.Before(now.Add(-time.Minute)) {
		return AccessRequest{}, fmt.Errorf("validity window is invalid")
	}
	if until.Sub(from) > 366*24*time.Hour {
		return AccessRequest{}, fmt.Errorf("validity window exceeds one year")
	}
	return AccessRequest{
		DatasetID:      datasetID,
		ConsumerOrgID:  orgID,
		RequestedBy:    actorID,
		Purpose:        purpose,
		RequestedQuota: quota,
		ValidFrom:      from.UTC(),
		ValidUntil:     until.UTC(),
		Status:         AccessPending,
		Version:        1,
		CreatedAt:      now.UTC(),
		UpdatedAt:      now.UTC(),
	}, nil
}

type Grant struct {
	ID            int64     `json:"id"`
	RequestID     int64     `json:"request_id"`
	DatasetID     int64     `json:"dataset_id"`
	ConsumerOrgID int64     `json:"consumer_organization_id"`
	GrantedQuota  int64     `json:"granted_quota"`
	ConsumedQuota int64     `json:"consumed_quota"`
	ValidFrom     time.Time `json:"valid_from"`
	ValidUntil    time.Time `json:"valid_until"`
	CreatedAt     time.Time `json:"created_at"`
}

func (g Grant) Remaining() int64 {
	remaining := g.GrantedQuota - g.ConsumedQuota
	if remaining < 0 {
		return 0
	}
	return remaining
}

type DeliveryStatus string

const (
	DeliveryQueued    DeliveryStatus = "queued"
	DeliveryRunning   DeliveryStatus = "running"
	DeliverySucceeded DeliveryStatus = "succeeded"
	DeliveryRetryWait DeliveryStatus = "retry_wait"
	DeliveryDead      DeliveryStatus = "dead"
)

type DeliveryJob struct {
	ID          int64          `json:"id"`
	GrantID     int64          `json:"grant_id"`
	Amount      int64          `json:"amount"`
	Status      DeliveryStatus `json:"status"`
	Attempts    int            `json:"attempts"`
	AvailableAt time.Time      `json:"available_at"`
	LeaseOwner  string         `json:"lease_owner,omitempty"`
	LeaseUntil  *time.Time     `json:"lease_until,omitempty"`
	LastError   string         `json:"last_error,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

func (j DeliveryJob) RetryDelay() time.Duration {
	attempt := j.Attempts
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 8 {
		attempt = 8
	}
	return time.Duration(1<<uint(attempt-1)) * time.Second
}
