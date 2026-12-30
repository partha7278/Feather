package web

import (
	"testing"

	"github.com/unifers/feather/internal/store"
)

func TestStorageChartIsLeftOutWithNoDestinations(t *testing.T) {
	if chart := newStorageChart(nil); chart != nil {
		t.Errorf("got a chart of nothing: %+v", chart)
	}
}

func TestStorageChartRanksByShare(t *testing.T) {
	chart := newStorageChart([]store.DestinationUsage{{Alias: "b", Bytes: 250}, {Alias: "c"}, {Alias: "a", Bytes: 750}})
	if chart.Bytes != 1000 {
		t.Errorf("total is %d bytes", chart.Bytes)
	}
	for i, want := range []struct {
		alias, share string
		percent      float64
	}{{"a", "75%", 75}, {"b", "25%", 25}, {"c", "0%", 0}} {
		if got := chart.Rows[i]; got.Alias != want.alias || got.Share != want.share || got.Percent != want.percent {
			t.Errorf("row %d is %+v, want %+v", i, got, want)
		}
	}
}

// One holding only failed copies must not divide by zero.
func TestStorageChartEdges(t *testing.T) {
	if empty := newStorageChart([]store.DestinationUsage{{Failed: 2}}).Rows[0]; empty.Percent != 0 || empty.Share != "0%" {
		t.Errorf("nothing stored: %+v", empty)
	}
	for in, want := range map[float64]string{0.2: "<1%", 99.7: ">99%", 100: "100%"} {
		if got := shareLabel(in); got != want {
			t.Errorf("shareLabel(%v) = %q, want %q", in, got, want)
		}
	}
}
