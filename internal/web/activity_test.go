package web

import (
	"testing"
	"time"

	"github.com/unifers/feather/internal/store"
)

func TestActivityChartIsLeftOutWhenNothingRan(t *testing.T) {
	if chart := newActivityChart(make([]store.DayActivity, activityDays)); chart != nil {
		t.Errorf("got a chart of nothing: %+v", chart)
	}
}

func TestActivityChartScalesToARoundMaximum(t *testing.T) {
	days := make([]store.DayActivity, activityDays)
	days[3] = store.DayActivity{Runs: 1, FailedRuns: 1}
	days[10] = store.DayActivity{Runs: 1, DocsArchived: 150, BytesStored: 7}
	days[29] = store.DayActivity{Runs: 2, DocsArchived: 300, DocsDeleted: 100, BytesStored: 5}

	chart := newActivityChart(days)
	if chart.Top != "400" || chart.Middle != "200" {
		t.Errorf("axis %s / %s, want 400 / 200", chart.Top, chart.Middle)
	}
	if chart.Docs != 450 || chart.Bytes != 12 || chart.Failed != 1 {
		t.Errorf("sums: %d docs, %d bytes, %d failed", chart.Docs, chart.Bytes, chart.Failed)
	}
	if chart.Bars[29].Height != 75 || chart.Bars[0].Height != 0 {
		t.Errorf("heights %v and %v, want 75 and 0", chart.Bars[29].Height, chart.Bars[0].Height)
	}
	if chart.Deleted != 100 || chart.Bars[29].Deleted != 25 {
		t.Errorf("deleted: %d in all, today %v%%, want 100 and 25%%", chart.Deleted, chart.Bars[29].Deleted)
	}
	if !chart.Bars[29].Tick {
		t.Error("today carries no label")
	}
}

// A day of failed runs archives nothing, which must not divide by zero.
func TestActivityChartWithOnlyFailures(t *testing.T) {
	chart := newActivityChart([]store.DayActivity{{Runs: 1, FailedRuns: 1}})
	if chart == nil || chart.Bars[0].Height != 0 {
		t.Errorf("chart = %+v", chart)
	}
}

func TestNiceCeilingAndCompactNumber(t *testing.T) {
	for in, want := range map[int64]int64{0: 2, 1: 2, 3: 4, 9: 10, 10: 20, 21: 40, 61: 80, 99: 100, 485000: 600000} {
		if got := niceCeiling(in); got != want {
			t.Errorf("niceCeiling(%d) = %d, want %d", in, got, want)
		}
	}
	for in, want := range map[int64]string{0: "0", 999: "999", 1000: "1K", 1500: "1.5K", 999999: "999.9K", 40000: "40K", 100000: "100K", 2000000: "2M"} {
		if got := compactNumber(in); got != want {
			t.Errorf("compactNumber(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestRelativeTimesAndStatusLabels(t *testing.T) {
	for elapsed, want := range map[time.Duration]string{
		5 * time.Second:                 "just now",
		57*time.Minute + 26*time.Second: "57m ago",
		2*time.Hour + 5*time.Minute:     "2h ago",
		50 * time.Hour:                  "2d ago",
	} {
		if got := humanSince(time.Now().Add(-elapsed)); got != want {
			t.Errorf("humanSince(-%s) = %q, want %q", elapsed, got, want)
		}
	}
	for in, want := range map[store.RunStatus]string{store.RunSuccess: "Success", store.RunDryRun: "Dry run", "": ""} {
		if got := statusLabel(in); got != want {
			t.Errorf("statusLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
