package web

import (
	"testing"
	"time"

	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/store"
)

func TestStatusBoardPutsProblemsFirst(t *testing.T) {
	off := false
	job := func(name string) store.JobRecord { return store.JobRecord{Config: &config.JobConfig{Name: name}} }
	paused, invalid := job("b-paused"), job("e-invalid")
	paused.Config.Enabled = &off
	invalid.Problem = "unknown timezone"

	board := newStatusBoard(
		[]store.JobRecord{job("a-ok"), paused, job("c-never"), job("d-failed"), invalid, job("f-partial"), job("g-running")},
		map[string]store.RunSummary{
			"a-ok": {Status: store.RunSuccess}, "b-paused": {Status: store.RunFailed},
			"d-failed": {Status: store.RunFailed, Error: "no primary"}, "e-invalid": {Status: store.RunSuccess},
			"f-partial": {Status: store.RunPartial}, "g-running": {Status: store.RunRunning},
		},
		[]store.ConfigHealth{{ConfigName: "d-failed", FailuresSince: 3}},
		nil, map[string]bool{"g-running": true}, map[string]time.Time{})

	want := []struct{ name, state string }{
		{"d-failed", "Failed"}, {"e-invalid", "Invalid"}, {"f-partial", "Partial"},
		{"g-running", "Running"}, {"a-ok", "Healthy"}, {"b-paused", "Paused"}, {"c-never", "Never run"},
	}
	for i, w := range want {
		if got := board.Rows[i]; got.Config.Name != w.name || got.State != w.state {
			t.Errorf("row %d is %s %q, want %s %q", i, got.Config.Name, got.State, w.name, w.state)
		}
	}
	if first := board.Rows[0]; first.Streak != 3 || first.Error != "no primary" {
		t.Errorf("failed row: streak %d, error %q", first.Streak, first.Error)
	}
	if board.Enabled != 6 || board.Healthy != 2 || board.Attention != 3 {
		t.Errorf("%d enabled, %d healthy, %d need attention; want 6, 2, 3", board.Enabled, board.Healthy, board.Attention)
	}
}

func TestBoardCellsTakeTheWorstRunOfTheDay(t *testing.T) {
	cells := boardCells([]store.ConfigDay{{}, {Runs: 2}, {Runs: 2, Partial: 1}, {Runs: 3, Partial: 1, Failed: 1}}, time.Time{})
	for i, want := range []string{"", "good", "warn", "bad"} {
		if cells[i].Tone != want {
			t.Errorf("day %d is %q, want %q", i, cells[i].Tone, want)
		}
	}
}

// Days before a config existed are not days it missed. An imported config can
// have runs from before it was created here; after the first of them, a day
// without a run is just that.
func TestBoardCellsMarkTheDaysBeforeAConfigExisted(t *testing.T) {
	first := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	days := func(runs ...int64) []store.ConfigDay {
		out := make([]store.ConfigDay, len(runs))
		for i, n := range runs {
			out[i] = store.ConfigDay{Day: first.AddDate(0, 0, i), Runs: n}
		}
		return out
	}
	created := first.AddDate(0, 0, 2).Add(9 * time.Hour)
	for name, tc := range map[string]struct {
		days []store.ConfigDay
		want []string
	}{
		"created on the third day": {days(0, 0, 0, 1), []string{"before", "before", "", "good"}},
		"imported with a history":  {days(0, 1, 0, 0), []string{"before", "good", "", ""}},
	} {
		for i, cell := range boardCells(tc.days, created) {
			if cell.Tone != tc.want[i] {
				t.Errorf("%s: day %d is %q, want %q", name, i, cell.Tone, tc.want[i])
			}
		}
	}
}
