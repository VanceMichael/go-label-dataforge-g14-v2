package domain

import "time"

type AuditEvent struct {
	ID            int64     `json:"id"`
	ActorID       int64     `json:"actor_id"`
	Organization  int64     `json:"organization_id"`
	Action        string    `json:"action"`
	ObjectType    string    `json:"object_type"`
	ObjectID      int64     `json:"object_id"`
	Result        string    `json:"result"`
	RequestID     string    `json:"request_id"`
	Detail        string    `json:"detail"`
	CorrelationID string    `json:"correlation_id"`
	CreatedAt     time.Time `json:"created_at"`
}

type Page[T any] struct {
	Items  []T   `json:"items"`
	Total  int64 `json:"total"`
	Limit  int   `json:"limit"`
	Offset int   `json:"offset"`
}

func NormalizePage(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}
