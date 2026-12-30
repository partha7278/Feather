package web

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/unifers/feather/internal/store"
)

// storageChart is the overview's list of destinations, fullest first, each with
// its share of everything held.
type storageChart struct {
	Rows  []storageRow
	Bytes int64
}

type storageRow struct {
	store.DestinationUsage
	Percent float64 // length of the bar
	Share   string  // "42%", "<1%"
}

// newStorageChart works out the shares, or returns nil when no destination has
// been written to.
func newStorageChart(usage []store.DestinationUsage) *storageChart {
	if len(usage) == 0 {
		return nil
	}
	chart := &storageChart{Rows: make([]storageRow, len(usage))}
	for _, destination := range usage {
		chart.Bytes += destination.Bytes
	}
	for i, destination := range usage {
		row := storageRow{DestinationUsage: destination, Share: "0%"}
		if destination.Bytes > 0 {
			row.Percent = float64(destination.Bytes) / float64(chart.Bytes) * 100
			row.Share = shareLabel(row.Percent)
		}
		chart.Rows[i] = row
	}
	slices.SortStableFunc(chart.Rows, func(a, b storageRow) int { return cmp.Compare(b.Bytes, a.Bytes) })
	return chart
}

// shareLabel rounds to a whole percent without ever claiming none or all of
// something that is only nearly so.
func shareLabel(percent float64) string {
	switch {
	case percent < 1:
		return "<1%"
	case percent > 99 && percent < 100:
		return ">99%"
	}
	return fmt.Sprintf("%.0f%%", percent)
}
