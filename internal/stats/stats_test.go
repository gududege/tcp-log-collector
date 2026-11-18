package stats

import (
	"testing"
	"time"
)

// The rate uses exponential smoothing with a ~2s time constant: the first
// snapshot is 0, then it approaches the instantaneous rate, decays smoothly
// when there is no traffic, and changes in the sampling interval do not affect
// the meaning of the smoothing.
func TestSnapshotSmoothsReceiveRate(t *testing.T) {
	c := New()
	if got := c.Snapshot().ReceivedRate; got != 0 {
		t.Fatalf("first snapshot rate = %v, want 0", got)
	}

	c.ReceivedTotal.Add(100)
	time.Sleep(100 * time.Millisecond)
	first := c.Snapshot().ReceivedRate
	if first <= 0 || first >= 1000 {
		t.Fatalf("smoothed rate = %v, want 0 < rate < 1000 (instantaneous 1000/s)", first)
	}

	// No new traffic: the smoothed value should decay strictly and stay non-negative.
	time.Sleep(100 * time.Millisecond)
	second := c.Snapshot().ReceivedRate
	if second < 0 || second >= first {
		t.Fatalf("rate should decay without traffic: first=%v second=%v", first, second)
	}
}
