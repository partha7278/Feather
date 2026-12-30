package web

import (
	"cmp"
	"slices"
	"time"

	"github.com/unifers/feather/internal/store"
)

// statusBoard is the overview's main view: is any config broken, and since
// when. One row per config, the ones needing attention first.
type statusBoard struct {
	Rows      []boardRow
	Enabled   int
	Healthy   int
	Attention int
	Days      int
}

type boardRow struct {
	store.JobRecord
	State  string // the word on the pill
	Tone   string // good, warn, bad, busy or muted, as statusTone has them
	Error  string
	Last   *store.RunSummary // the latest real run, nil when there is none
	Streak int64             // failures in a row, up to and including the last run
	Next   time.Time
	Cells  []boardCell
	Failed int64 // failed and partial runs in the window
	Runs   int64
}

// Attention reports whether somebody has to do something about this config.
func (r boardRow) Attention() bool { return r.Tone == "bad" || r.Tone == "warn" }

// Upcoming is the config that runs next, or nil when nothing is scheduled.
func (b *statusBoard) Upcoming() *boardRow {
	var soonest *boardRow
	for i := range b.Rows {
		row := &b.Rows[i]
		if !row.Next.IsZero() && (soonest == nil || row.Next.Before(soonest.Next)) {
			soonest = row
		}
	}
	return soonest
}

type boardCell struct {
	store.ConfigDay
	Tone string // "" for a day without a run, "before" for one before the config
	Edge string // "start" or "end" where a centred tooltip would leave the card
}

// boardOrder sorts the rows: what is broken, then what is moving, then the rest.
var boardOrder = map[string]int{"bad": 0, "warn": 1, "busy": 2, "good": 3, "muted": 4}

func newStatusBoard(jobs []store.JobRecord, latest map[string]store.RunSummary, health []store.ConfigHealth,
	history map[string][]store.ConfigDay, running map[string]bool, next map[string]time.Time) *statusBoard {
	streaks := make(map[string]int64, len(health))
	for _, h := range health {
		streaks[h.ConfigName] = h.FailuresSince
	}

	board := &statusBoard{Rows: make([]boardRow, 0, len(jobs)), Days: activityDays}
	for _, job := range jobs {
		name := job.Config.Name
		row := boardRow{JobRecord: job, Next: next[name], Cells: boardCells(history[name], job.CreatedAt)}
		if run, ok := latest[name]; ok {
			row.Last = &run
		}
		for _, cell := range row.Cells {
			row.Runs += cell.Runs
			row.Failed += cell.Failed + cell.Partial
		}

		switch {
		case !job.Config.IsEnabled():
			row.State, row.Tone = "Paused", "muted"
		case job.Broken():
			// Never scheduled until somebody fixes it, whatever its last run did.
			row.State, row.Tone, row.Error = "Invalid", "bad", job.Problem
		case running[name]:
			row.State, row.Tone = "Running", "busy"
		case row.Last == nil:
			row.State, row.Tone = "Never run", "muted"
		case row.Last.Status == store.RunFailed, row.Last.Status == store.RunPartial:
			row.State, row.Tone = statusLabel(row.Last.Status), statusTone(row.Last.Status)
			row.Error, row.Streak = row.Last.Error, streaks[name]
		case row.Last.Status == store.RunSuccess:
			row.State, row.Tone = "Healthy", "good"
		default:
			row.State, row.Tone = statusLabel(row.Last.Status), "muted"
		}

		if job.Config.IsEnabled() {
			board.Enabled++
			switch {
			case row.Attention():
				board.Attention++
			case row.Tone == "good" || row.Tone == "busy":
				board.Healthy++
			}
		}
		board.Rows = append(board.Rows, row)
	}
	// Stable, so configs in the same state stay in name order.
	slices.SortStableFunc(board.Rows, func(a, b boardRow) int {
		return cmp.Compare(boardOrder[a.Tone], boardOrder[b.Tone])
	})
	return board
}

// boardCells colours one config's days by their worst run. A day that was over
// before the config was created is marked as such: no run was missed on it. A
// config that was imported can have runs older than itself, so its history
// starts at whichever came first.
func boardCells(days []store.ConfigDay, created time.Time) []boardCell {
	cells := make([]boardCell, len(days))
	started := false
	for i, day := range days {
		started = started || day.Runs > 0
		cell := boardCell{ConfigDay: day}
		switch {
		case day.Failed > 0:
			cell.Tone = "bad"
		case day.Partial > 0:
			cell.Tone = "warn"
		case day.Runs > 0:
			cell.Tone = "good"
		case !started && !day.Day.AddDate(0, 0, 1).After(created):
			cell.Tone = "before"
		}
		switch {
		case i < 6:
			cell.Edge = "start"
		case i >= len(days)-6:
			cell.Edge = "end"
		}
		cells[i] = cell
	}
	return cells
}
