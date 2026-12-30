package store

import (
	"context"
	"time"
)

// DayActivity is what every config did on one calendar day.
type DayActivity struct {
	Day          time.Time // midnight, in the location it was asked for in
	Runs         int64
	FailedRuns   int64 // failed or partial
	DocsArchived int64
	DocsDeleted  int64
	BytesStored  int64
}

// DailyActivity totals runs per calendar day for the given number of days,
// ending with the day now falls in, oldest first. Every day is present, so a
// day on which nothing ran reads as zero rather than going missing.
//
// Days are now's own: timestamps are stored in UTC, and grouping them there
// would file an early-morning run in India under the day before. Dry runs are
// left out, because they archive nothing.
func (s *Store) DailyActivity(ctx context.Context, now time.Time, days int) ([]DayActivity, error) {
	if days <= 0 {
		return nil, nil
	}
	loc := now.Location()
	dates, index := calendarDays(now, days)
	out := make([]DayActivity, days)
	for i := range out {
		out[i].Day = dates[i]
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT started_at, status, docs_archived, docs_deleted, bytes_compressed
		FROM feather_runs
		WHERE started_at >= ? AND dry_run = 0`, timeText(out[0].Day))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			startedAt, status        string
			archived, deleted, bytes int64
		)
		if err := rows.Scan(&startedAt, &status, &archived, &deleted, &bytes); err != nil {
			return nil, err
		}
		started, err := parseTime(startedAt)
		if err != nil {
			return nil, err
		}
		i, ok := index[started.In(loc).Format(time.DateOnly)]
		if !ok {
			continue // started after now, on a clock that has since moved back
		}
		out[i].Runs++
		if status == string(RunFailed) || status == string(RunPartial) {
			out[i].FailedRuns++
		}
		out[i].DocsArchived += archived
		out[i].DocsDeleted += deleted
		out[i].BytesStored += bytes
	}
	return out, rows.Err()
}

// calendarDays lists the given number of days ending with the one now falls in,
// oldest first, and maps each date to its place in the list.
func calendarDays(now time.Time, days int) ([]time.Time, map[string]int) {
	year, month, day := now.Date()
	dates := make([]time.Time, days)
	index := make(map[string]int, days)
	for i := range dates {
		// time.Date normalises the day, so this is right across month ends and
		// across daylight saving changes, where adding 24 hours is not.
		dates[i] = time.Date(year, month, day-(days-1-i), 0, 0, 0, 0, now.Location())
		index[dates[i].Format(time.DateOnly)] = i
	}
	return dates, index
}
