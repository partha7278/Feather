package store

import (
	"context"
	"time"
)

// ConfigDay is how one config's runs went on one calendar day.
type ConfigDay struct {
	Day          time.Time // midnight, in the location it was asked for in
	Runs         int64
	Failed       int64
	Partial      int64
	DocsArchived int64
}

// ConfigActivity is DailyActivity split by config: for every config that ran in
// the window, one entry per day, oldest first, with no day missing. Dry runs
// are left out here too.
func (s *Store) ConfigActivity(ctx context.Context, now time.Time, days int) (map[string][]ConfigDay, error) {
	out := map[string][]ConfigDay{}
	if days <= 0 {
		return out, nil
	}
	loc := now.Location()
	dates, index := calendarDays(now, days)

	rows, err := s.db.QueryContext(ctx, `
		SELECT config_name, started_at, status, docs_archived
		FROM feather_runs
		WHERE started_at >= ? AND dry_run = 0`, timeText(dates[0]))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			name, startedAt, status string
			archived                int64
		)
		if err := rows.Scan(&name, &startedAt, &status, &archived); err != nil {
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
		history := out[name]
		if history == nil {
			history = make([]ConfigDay, days)
			for d := range history {
				history[d].Day = dates[d]
			}
			out[name] = history
		}
		history[i].Runs++
		history[i].DocsArchived += archived
		switch RunStatus(status) {
		case RunFailed:
			history[i].Failed++
		case RunPartial:
			history[i].Partial++
		}
	}
	return out, rows.Err()
}

// LatestArchiveRuns is LatestRuns without dry runs, so trying a failing config
// out does not hide that its last real run failed.
func (s *Store) LatestArchiveRuns(ctx context.Context) (map[string]RunSummary, error) {
	return s.latestRuns(ctx, "AND r2.dry_run = 0")
}
