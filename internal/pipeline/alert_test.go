package pipeline

import (
	"testing"
)

// TestAlertStoreAggregatesByKind verifies that unacknowledged alerts of the
// same kind aggregate into one entry with an incremented count, so they do not
// grow without bound under a persistent failure.
func TestAlertStoreAggregatesByKind(t *testing.T) {
	s := NewAlertStore()

	first := s.Add(AlertWriteDiscard, "first failure")
	second := s.Add(AlertWriteDiscard, "second failure")
	third := s.Add(AlertKind("rotate_failed"), "rotation failed")

	if list := s.List(); len(list) != 2 {
		t.Fatalf("alerts of the same kind should aggregate; list length = %d, want 2", len(list))
	}
	if first.ID != second.ID {
		t.Errorf("ID should stay unchanged after aggregation: %d vs %d", first.ID, second.ID)
	}
	if second.Count != 2 || second.Key != "second failure" {
		t.Errorf("after aggregation Count = %d, Key = %q", second.Count, second.Key)
	}
	if third.Count != 1 {
		t.Errorf("different kinds should not merge: Count = %d", third.Count)
	}

	// After acknowledgement, a new alert of the same kind should appear as a
	// new entry.
	if !s.Ack(second.ID) {
		t.Fatalf("Ack did not find the target alert")
	}
	fourth := s.Add(AlertWriteDiscard, "third failure")
	if fourth.ID == second.ID {
		t.Errorf("alerting again for an acknowledged kind should create a new entry")
	}
	if list := s.List(); len(list) != 2 {
		t.Errorf("list length after acknowledgement = %d, want 2", len(list))
	}
}

// TestAlertStoreAckRemovesItems verifies that acknowledged entries are removed
// from memory.
func TestAlertStoreAckRemovesItems(t *testing.T) {
	s := NewAlertStore()
	s.Add(AlertWriteDiscard, "a")
	s.Add(AlertKind("rotate_failed"), "b")
	s.Add(AlertWriteDiscard, "c")

	if n := s.AckAll(); n != 2 {
		t.Errorf("AckAll = %d, want 2", n)
	}
	if list := s.List(); len(list) != 0 {
		t.Errorf("list should be empty after AckAll, got %d entries", len(list))
	}
	// Idempotent: repeated acknowledgement is harmless.
	if n := s.AckAll(); n != 0 {
		t.Errorf("repeated AckAll = %d, want 0", n)
	}
	if s.Ack(999) {
		t.Errorf("Ack of a nonexistent ID should return false")
	}
}
