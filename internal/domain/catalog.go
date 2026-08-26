package domain

import (
	"fmt"
	"strings"
	"time"
)

type DatasetStatus string

const (
	DatasetDraft     DatasetStatus = "draft"
	DatasetReview    DatasetStatus = "review"
	DatasetPublished DatasetStatus = "published"
	DatasetSuspended DatasetStatus = "suspended"
	DatasetRetired   DatasetStatus = "retired"
)

type Dataset struct {
	ID             int64         `json:"id"`
	OrganizationID int64         `json:"organization_id"`
	Name           string        `json:"name"`
	Description    string        `json:"description"`
	Industry       string        `json:"industry"`
	Status         DatasetStatus `json:"status"`
	DailyQuota     int64         `json:"daily_quota"`
	ReservedQuota  int64         `json:"reserved_quota"`
	Version        int64         `json:"version"`
	CreatedBy      int64         `json:"created_by"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

func NewDataset(orgID, actorID int64, name, description, industry string, quota int64, now time.Time) (Dataset, error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	industry = strings.TrimSpace(industry)
	if orgID <= 0 || actorID <= 0 || name == "" || description == "" || industry == "" || quota <= 0 {
		return Dataset{}, fmt.Errorf("dataset fields and positive quota are required")
	}
	return Dataset{
		OrganizationID: orgID,
		Name:           name,
		Description:    description,
		Industry:       industry,
		Status:         DatasetDraft,
		DailyQuota:     quota,
		Version:        1,
		CreatedBy:      actorID,
		CreatedAt:      now.UTC(),
		UpdatedAt:      now.UTC(),
	}, nil
}

func (d Dataset) CanTransition(next DatasetStatus) bool {
	switch d.Status {
	case DatasetDraft:
		return next == DatasetReview
	case DatasetReview:
		return next == DatasetDraft || next == DatasetPublished
	case DatasetPublished:
		return next == DatasetSuspended || next == DatasetRetired
	case DatasetSuspended:
		return next == DatasetPublished || next == DatasetRetired
	default:
		return false
	}
}

func (d *Dataset) Transition(next DatasetStatus, now time.Time) error {
	if !d.CanTransition(next) {
		return fmt.Errorf("dataset cannot transition from %s to %s", d.Status, next)
	}
	d.Status = next
	d.Version++
	d.UpdatedAt = now.UTC()
	return nil
}

type DatasetFilter struct {
	Industry              string
	Status                DatasetStatus
	VisibleToOrganization int64
	Query                 string
	Limit                 int
	Offset                int
	Sort                  string
}
