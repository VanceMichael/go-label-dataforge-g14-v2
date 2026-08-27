package domain

import (
	"testing"
	"time"
)

func TestNewUsageRecordValidation(t *testing.T) {
	now := time.Date(2026, 8, 26, 9, 0, 0, 0, time.UTC)
	record, err := NewUsageRecord(1, 2, 3, 4, 10, "2026-08", "training allocation", now)
	if err != nil {
		t.Fatalf("new usage: %v", err)
	}
	if record.Status != UsagePending || record.Amount != 10 || record.CreatedAt != now {
		t.Fatalf("record=%+v", record)
	}
	for _, tc := range []struct {
		name   string
		amount int64
		period string
	}{{"zero amount", 0, "2026-08"}, {"bad period", 1, "202608"}} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewUsageRecord(1, 2, 3, 4, tc.amount, tc.period, "purpose", now); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
