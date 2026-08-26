package domain

import (
	"strings"
	"testing"
	"time"
)

func TestDatasetLifecycleRejectsIllegalTransitions(t *testing.T) {
	now := time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC)
	dataset, err := NewDataset(1, 2, "产品", "说明", "energy", 10, now)
	if err != nil {
		t.Fatalf("new dataset: %v", err)
	}
	cases := []struct {
		next    DatasetStatus
		allowed bool
	}{{DatasetReview, true}, {DatasetPublished, false}, {DatasetSuspended, false}, {DatasetRetired, false}}
	for _, tc := range cases {
		if got := dataset.CanTransition(tc.next); got != tc.allowed {
			t.Errorf("from draft to %s: got %v want %v", tc.next, got, tc.allowed)
		}
	}
	if err := dataset.Transition(DatasetPublished, now); err == nil {
		t.Fatal("draft must not publish directly")
	}
	if dataset.Version != 1 || dataset.Status != DatasetDraft {
		t.Fatalf("illegal transition mutated dataset: %+v", dataset)
	}
	if err := dataset.Transition(DatasetReview, now.Add(time.Hour)); err != nil {
		t.Fatalf("review transition: %v", err)
	}
	if dataset.Version != 2 || !dataset.UpdatedAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("review metadata: %+v", dataset)
	}
	if err := dataset.Transition(DatasetPublished, now.Add(2*time.Hour)); err != nil {
		t.Fatalf("publish transition: %v", err)
	}
	if dataset.Status != DatasetPublished || dataset.Version != 3 {
		t.Fatalf("published state: %+v", dataset)
	}
	if err := dataset.Transition(DatasetDraft, now.Add(3*time.Hour)); err == nil {
		t.Fatal("published must not return to draft")
	}
	if err := dataset.Transition(DatasetSuspended, now.Add(4*time.Hour)); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if err := dataset.Transition(DatasetPublished, now.Add(5*time.Hour)); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if err := dataset.Transition(DatasetRetired, now.Add(6*time.Hour)); err != nil {
		t.Fatalf("retire: %v", err)
	}
	if dataset.CanTransition(DatasetPublished) {
		t.Fatal("retired dataset must be terminal")
	}
}

func TestDatasetConstructionValidatesBusinessFields(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name                           string
		org, actor, quota              int64
		dataset, description, industry string
		wantErr                        bool
	}{
		{"missing organization", 0, 1, 1, "x", "d", "i", true}, {"missing actor", 1, 0, 1, "x", "d", "i", true},
		{"blank name", 1, 1, 1, " ", "d", "i", true}, {"blank description", 1, 1, 1, "x", " ", "i", true},
		{"blank industry", 1, 1, 1, "x", "d", " ", true}, {"zero quota", 1, 1, 0, "x", "d", "i", true},
		{"valid", 1, 1, 20, " x ", " d ", " i ", false},
	}
	for _, tc := range cases {
		dataset, err := NewDataset(tc.org, tc.actor, tc.dataset, tc.description, tc.industry, tc.quota, now)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err=%v wantErr=%v", tc.name, err, tc.wantErr)
		}
		if err == nil && (dataset.Name != "x" || dataset.Description != "d" || dataset.Industry != "i" || dataset.Status != DatasetDraft) {
			t.Errorf("%s: normalization failed: %+v", tc.name, dataset)
		}
	}
}

func TestAccessRequestWindowAndQuotaValidation(t *testing.T) {
	now := time.Date(2026, 8, 26, 9, 0, 0, 0, time.UTC)
	validFrom, validUntil := now.Add(time.Hour), now.Add(24*time.Hour)
	cases := []struct {
		name                       string
		dataset, org, actor, quota int64
		purpose                    string
		from, until                time.Time
		wantErr                    bool
	}{
		{"zero dataset", 0, 1, 1, 1, "use", validFrom, validUntil, true}, {"zero quota", 1, 1, 1, 0, "use", validFrom, validUntil, true},
		{"blank purpose", 1, 1, 1, 1, " ", validFrom, validUntil, true}, {"until before from", 1, 1, 1, 1, "use", validUntil, validFrom, true},
		{"starts too far in past", 1, 1, 1, 1, "use", now.Add(-2 * time.Minute), validUntil, true}, {"exceeds year", 1, 1, 1, 1, "use", validFrom, now.Add(367 * 24 * time.Hour), true},
		{"valid", 1, 1, 1, 10, " use ", validFrom, validUntil, false},
	}
	for _, tc := range cases {
		request, err := NewAccessRequest(tc.dataset, tc.org, tc.actor, tc.quota, tc.purpose, tc.from, tc.until, now)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err=%v wantErr=%v", tc.name, err, tc.wantErr)
		}
		if err == nil && (request.Purpose != "use" || request.Status != AccessPending || request.Version != 1) {
			t.Errorf("%s: request defaults wrong: %+v", tc.name, request)
		}
	}
}

func TestGrantRemainingNeverGoesNegative(t *testing.T) {
	cases := []struct{ granted, consumed, want int64 }{{10, 0, 10}, {10, 3, 7}, {10, 10, 0}, {10, 11, 0}}
	for _, tc := range cases {
		if got := (Grant{GrantedQuota: tc.granted, ConsumedQuota: tc.consumed}).Remaining(); got != tc.want {
			t.Errorf("remaining(%d,%d)=%d want %d", tc.granted, tc.consumed, got, tc.want)
		}
	}
}

func TestDeliveryRetryDelayIsExponentialAndBounded(t *testing.T) {
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}
	for i, expected := range want {
		if got := (DeliveryJob{Attempts: i + 1}).RetryDelay(); got != expected {
			t.Errorf("attempt %d delay=%v want %v", i+1, got, expected)
		}
	}
	if got := (DeliveryJob{Attempts: 0}).RetryDelay(); got != time.Second {
		t.Errorf("zero attempt delay=%v", got)
	}
	if got := (DeliveryJob{Attempts: 20}).RetryDelay(); got != 128*time.Second {
		t.Errorf("bounded delay=%v", got)
	}
}

func TestNormalizePageAppliesStableLimits(t *testing.T) {
	cases := []struct{ limit, offset, wantLimit, wantOffset int }{{0, -1, 20, 0}, {-4, 3, 20, 3}, {10, 2, 10, 2}, {101, 4, 100, 4}}
	for _, tc := range cases {
		limit, offset := NormalizePage(tc.limit, tc.offset)
		if limit != tc.wantLimit || offset != tc.wantOffset {
			t.Errorf("NormalizePage(%d,%d)=(%d,%d)", tc.limit, tc.offset, limit, offset)
		}
	}
}

func TestRolesEmailAndStateErrors(t *testing.T) {
	for _, role := range []Role{RolePublisher, RoleConsumer, RoleSteward} {
		if !role.Valid() {
			t.Errorf("role %q should be valid", role)
		}
	}
	if Role("unknown").Valid() {
		t.Fatal("unknown role accepted")
	}
	if got := NormalizeEmail("  User@Example.TEST "); got != "user@example.test" {
		t.Fatalf("normalized email=%q", got)
	}
	principal := Principal{Role: RoleConsumer}
	if !principal.Is(RoleConsumer) || principal.Is(RoleSteward) {
		t.Fatal("principal role comparison failed")
	}
	dataset := Dataset{Status: DatasetRetired, Version: 4}
	err := dataset.Transition(DatasetDraft, time.Now())
	if err == nil || !strings.Contains(err.Error(), "retired") || !strings.Contains(err.Error(), "draft") {
		t.Fatalf("state error lacks context: %v", err)
	}
}

func TestReceiptAndAuthorizationDomainValidation(t *testing.T) {
	now := time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)
	receipt, err := NewDeliveryReceipt(1, 2, 3, 4, 5, "ABCDEF0123456789", now)
	if err != nil {
		t.Fatalf("receipt: %v", err)
	}
	if receipt.Status != ReceiptPending || receipt.Version != 1 || receipt.Checksum != "abcdef0123456789" {
		t.Fatalf("receipt defaults: %+v", receipt)
	}
	if _, err := NewDeliveryReceipt(1, 2, 3, 4, 0, "short", now); err == nil {
		t.Fatal("invalid receipt accepted")
	}
	lifecycle, err := NewClosureRequest(9, 7, "项目结束后关闭数据授权", now)
	if err != nil {
		t.Fatalf("closure request: %v", err)
	}
	if lifecycle.Status != AuthorizationClosureRequested || lifecycle.RequestedAt == nil || lifecycle.Version != 1 {
		t.Fatalf("closure defaults: %+v", lifecycle)
	}
	if _, err := NewClosureRequest(9, 7, "短", now); err == nil {
		t.Fatal("short closure reason accepted")
	}
}
