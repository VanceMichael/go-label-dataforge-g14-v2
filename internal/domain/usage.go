package domain

import (
	"fmt"
	"strings"
	"time"
)

type UsageStatus string

const (
	UsagePending  UsageStatus = "pending"
	UsageAccepted UsageStatus = "accepted"
	UsageRejected UsageStatus = "rejected"
)

type UsageRecord struct {
	ID          int64       `json:"id"`
	GrantID     int64       `json:"grant_id"`
	DatasetID   int64       `json:"dataset_id"`
	ConsumerOrg int64       `json:"consumer_organization_id"`
	SubmittedBy int64       `json:"submitted_by"`
	Amount      int64       `json:"amount"`
	Period      string      `json:"period"`
	Purpose     string      `json:"purpose"`
	Status      UsageStatus `json:"status"`
	ReviewNote  string      `json:"review_note,omitempty"`
	ReviewedBy  *int64      `json:"reviewed_by,omitempty"`
	CreatedAt   time.Time   `json:"created_at"`
	ReviewedAt  *time.Time  `json:"reviewed_at,omitempty"`
}

func NewUsageRecord(grantID, datasetID, orgID, actorID, amount int64, period, purpose string, now time.Time) (UsageRecord, error) {
	period = strings.TrimSpace(period)
	purpose = strings.TrimSpace(purpose)
	if grantID <= 0 || datasetID <= 0 || orgID <= 0 || actorID <= 0 || amount <= 0 || period == "" || purpose == "" {
		return UsageRecord{}, fmt.Errorf("usage fields and positive amount are required")
	}
	if _, err := time.Parse("2006-01", period); err != nil {
		return UsageRecord{}, fmt.Errorf("period must use YYYY-MM format")
	}
	return UsageRecord{GrantID: grantID, DatasetID: datasetID, ConsumerOrg: orgID, SubmittedBy: actorID, Amount: amount, Period: period, Purpose: purpose, Status: UsagePending, CreatedAt: now.UTC()}, nil
}
