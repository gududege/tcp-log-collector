package ui

import (
	"testing"
	"time"
)

// TestDashboardRefreshesAfterFocusLoss is a regression test: after a focus loss
// triggers one repaint frame, the Dashboard refresh timer must stay re-armed
// (mygo disables an armed timer when no After call happens in the frame), so data updates automatically.
func TestDashboardRefreshesAfterFocusLoss(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db", QueueCap: 1, ReceivedTotal: 1234},
	}
	_, tt, _ := newUIForTest(t, f)
	tt.Frame()
	if !tt.HasText("1,234") {
		t.Fatalf("Dashboard did not show the initial received total: %v", tt.Texts())
	}

	// Change the data and simulate focus loss: the focus-loss frame falls within
	// the 500ms throttle window, so data is not refreshed, but the timer must be re-armed.
	f.mu.Lock()
	f.status.ReceivedTotal = 5678
	f.mu.Unlock()
	tt.SetWindowActive(false)
	tt.Frame()
	if tt.HasText("5,678") {
		t.Fatal("a focus-loss frame should not refresh data immediately")
	}

	// Advance the clock: the re-armed timer fires and makes mygo build a new frame
	// that refreshes the data. Do not call tt.Frame() here: crossing the throttle
	// window itself would trigger a refresh and mask a broken refresh chain.
	tt.Advance(600 * time.Millisecond)
	if !tt.HasText("5,678") {
		t.Fatalf("data did not update automatically after focus loss (refresh chain broken): %v", tt.Texts())
	}
}

// TestDashboardRateHistoryKeepsRecentSamples verifies the receive-rate history
// behind the dashboard sparkline: one sample per status refresh, capped at
// dashRateSamples with the newest sample kept at the end.
func TestDashboardRateHistoryKeepsRecentSamples(t *testing.T) {
	f := &fakeController{
		status: Status{Running: true, DBFile: "logs.db", QueueCap: 100, QueueLen: 50, ReceivedRate: 1},
	}
	app, tt, _ := newUIForTest(t, f)
	tt.Frame()

	total := dashRateSamples + 5
	for i := 1; i <= total; i++ {
		f.mu.Lock()
		f.status.ReceivedRate = float64(i)
		f.mu.Unlock()
		tt.Advance(statusRefreshInterval)
		tt.Frame()
	}

	if got := len(app.dash.rates); got != dashRateSamples {
		t.Fatalf("rate history length = %d, want %d", got, dashRateSamples)
	}
	if got, want := app.dash.rates[len(app.dash.rates)-1], float64(total); got != want {
		t.Errorf("newest rate sample = %v, want %v", got, want)
	}
	if !tt.HasText("50 / 100") {
		t.Errorf("queue backlog is not displayed: %v", tt.Texts())
	}
}
