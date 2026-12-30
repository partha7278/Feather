package web

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/unifers/feather/internal/store"
)

// activityDays is how far back the overview's chart looks.
const activityDays = 30

// activityChart is the overview's bar chart, with every length already worked
// out as a percentage so the template only has to place them.
type activityChart struct {
	Bars    []activityBar
	Top     string // the axis maximum
	Middle  string
	Docs    int64
	Deleted int64
	Bytes   int64
	Failed  int64
	Active  int // days with a run
}

// Today is the last bar, which is still filling up.
func (c *activityChart) Today() time.Time { return c.Bars[len(c.Bars)-1].Day }

type activityBar struct {
	store.DayActivity
	Height  float64 // percent of the plot
	Deleted float64 // the same, for documents deleted from the source
	Tick    bool    // this day gets a label on the axis
	Edge    string  // "start" or "end" where a centred tooltip would leave the card
}

// newActivityChart lays the days out, or returns nil when nothing ran in any
// of them: an empty chart says less than no chart.
func newActivityChart(days []store.DayActivity) *activityChart {
	chart := &activityChart{Bars: make([]activityBar, len(days))}
	var runs, highest int64
	for _, day := range days {
		runs += day.Runs
		if day.Runs > 0 {
			chart.Active++
		}
		highest = max(highest, day.DocsArchived, day.DocsDeleted)
		chart.Docs += day.DocsArchived
		chart.Deleted += day.DocsDeleted
		chart.Bytes += day.BytesStored
		chart.Failed += day.FailedRuns
	}
	if runs == 0 {
		return nil
	}

	top := niceCeiling(highest)
	chart.Top, chart.Middle = compactNumber(top), compactNumber(top/2)
	for i, day := range days {
		bar := activityBar{
			DayActivity: day,
			Height:      float64(day.DocsArchived) / float64(top) * 100,
			Deleted:     float64(day.DocsDeleted) / float64(top) * 100,
		}
		// Counted back from today, so the last bar is always labelled.
		bar.Tick = (len(days)-1-i)%7 == 0
		switch {
		case i < 4:
			bar.Edge = "start"
		case i >= len(days)-4:
			bar.Edge = "end"
		}
		chart.Bars[i] = bar
	}
	return chart
}

// niceCeiling rounds up to 2, 4, 6, 8 or 10 times a power of ten, so the axis
// maximum and its half are both round numbers.
func niceCeiling(n int64) int64 {
	if n <= 2 {
		return 2
	}
	magnitude := int64(math.Pow10(len(strconv.FormatInt(n, 10)) - 1))
	for _, step := range []int64{2, 4, 6, 8} {
		if n <= step*magnitude {
			return step * magnitude
		}
	}
	return 10 * magnitude
}

// compactNumber is a short form for axis labels and headline numbers: 1.5K,
// 40K, 2M. It cuts rather than rounds, so it never claims more than there is:
// 999,999 is 999.9K, not 1M.
func compactNumber(n int64) string {
	for _, unit := range []struct {
		size   int64
		suffix string
	}{{1e12, "T"}, {1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
		if n >= unit.size {
			short := strconv.FormatFloat(math.Floor(float64(n)/float64(unit.size)*10)/10, 'f', 1, 64)
			if whole := short[:len(short)-2]; short == whole+".0" {
				short = whole
			}
			return short + unit.suffix
		}
	}
	return fmt.Sprint(n)
}
