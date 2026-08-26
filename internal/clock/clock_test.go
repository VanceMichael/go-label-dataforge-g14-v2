package clock

import (
	"testing"
	"time"
)

func TestSystemClockReturnsUTCAndMovesForward(t *testing.T) {
	source := System{}
	first := source.Now()
	second := source.Now()
	if first.Location() != time.UTC || second.Location() != time.UTC {
		t.Fatalf("clock locations: %v %v", first.Location(), second.Location())
	}
	if second.Before(first) {
		t.Fatalf("clock moved backwards: first=%v second=%v", first, second)
	}
	if first.IsZero() || second.IsZero() {
		t.Fatal("system clock returned zero")
	}
}

func TestClockInterfaceSupportsDeterministicBusinessTime(t *testing.T) {
	wanted := time.Date(2026, 8, 26, 12, 34, 56, 0, time.FixedZone("CST", 8*60*60))
	var source Clock = fixedClock{value: wanted}
	got := source.Now()
	if !got.Equal(wanted) {
		t.Fatalf("deterministic time=%v want %v", got, wanted)
	}
	if got.Location() != wanted.Location() {
		t.Fatalf("location changed from %v to %v", wanted.Location(), got.Location())
	}
}

func TestFixedClockPreservesRepeatedReads(t *testing.T) {
	wanted := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	source := fixedClock{value: wanted}
	for i := 0; i < 5; i++ {
		if got := source.Now(); !got.Equal(wanted) {
			t.Fatalf("read %d=%v want %v", i, got, wanted)
		}
	}
}

func TestFixedClockCanRepresentDeadlineBoundary(t *testing.T) {
	deadline := time.Date(2026, 8, 26, 13, 0, 0, 0, time.UTC)
	source := fixedClock{value: deadline.Add(-time.Nanosecond)}
	if !source.Now().Before(deadline) {
		t.Fatal("clock should be before deadline")
	}
	if source.Now().IsZero() {
		t.Fatal("deadline clock returned zero")
	}
}

type fixedClock struct{ value time.Time }

func (c fixedClock) Now() time.Time { return c.value }
