package web

import (
	"testing"
	"time"

	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/store"
)

func TestScheduleLabel(t *testing.T) {
	cron := func(expression string) config.Schedule { return config.Schedule{Cron: expression} }
	for _, tc := range []struct {
		schedule config.Schedule
		want     string
	}{
		{cron("0 13 * * *"), "Daily at 13:00"},
		{cron("5 2 * * 0"), "Sundays at 02:05"},
		{cron("0 6 * * 1-5"), "Weekdays at 06:00"},
		{cron("0 23 1 * *"), "Monthly on the 1st at 23:00"},
		{cron("30 4 12 * *"), "Monthly on the 12th at 04:30"},
		{cron("15 * * * *"), "Hourly at :15"},
		{cron("*/15 * * * *"), "Every 15 minutes"},
		{cron("*/1 * * * *"), "Every minute"},

		// Not one of the shapes above, so shown exactly as written.
		{cron("*/25 * * * *"), "*/25 * * * *"},
		{cron("0 2 1 * 1"), "0 2 1 * 1"},
		{cron("0 2 * 6 *"), "0 2 * 6 *"},
		{cron("0 2,14 * * *"), "0 2,14 * * *"},
		{cron("0 2 * * 7"), "0 2 * * 7"},
		{cron("60 2 * * *"), "60 2 * * *"},
		{cron("@daily"), "@daily"},

		{config.Schedule{Every: "2d", At: "02:30"}, "Every 2 days at 02:30"},
		{config.Schedule{Every: "1d", At: "02:30"}, "Every day at 02:30"},
		{config.Schedule{Every: "30m"}, "Every 30 minutes"},
		{config.Schedule{Every: "1h30m"}, "Every 1h30m"},
		{config.Schedule{}, ""},
	} {
		if got := scheduleLabel(tc.schedule); got != tc.want {
			t.Errorf("scheduleLabel(%+v) = %q, want %q", tc.schedule, got, tc.want)
		}
	}
}

func TestDayLabelUsesTheReadersDay(t *testing.T) {
	india := time.FixedZone("IST", 5*60*60+30*60)
	now := time.Date(2026, 3, 1, 1, 0, 0, 0, india)
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		// 20:00 UTC on the 28th is already the 1st in India.
		{time.Date(2026, 2, 28, 20, 0, 0, 0, time.UTC), "Today"},
		{time.Date(2026, 2, 28, 12, 0, 0, 0, india), "Yesterday"},
		{time.Date(2026, 2, 26, 12, 0, 0, 0, india), "Thursday 26 February"},
		{time.Date(2025, 12, 31, 12, 0, 0, 0, india), "Wednesday 31 December 2025"},
	} {
		if got := dayLabelAt(tc.at, now); got != tc.want {
			t.Errorf("dayLabelAt(%s) = %q, want %q", tc.at, got, tc.want)
		}
	}
}

func TestUpcomingIsTheSoonestScheduledConfig(t *testing.T) {
	now := time.Now()
	named := func(name string, next time.Time) boardRow {
		return boardRow{JobRecord: store.JobRecord{Config: &config.JobConfig{Name: name}}, Next: next}
	}
	board := &statusBoard{Rows: []boardRow{
		named("unscheduled", time.Time{}), named("later", now.Add(5*time.Hour)), named("sooner", now.Add(time.Hour)),
	}}
	if got := board.Upcoming(); got == nil || got.Config.Name != "sooner" {
		t.Errorf("Upcoming() = %+v, want sooner", got)
	}
	if got := (&statusBoard{Rows: board.Rows[:1]}).Upcoming(); got != nil {
		t.Errorf("Upcoming() = %+v with nothing scheduled, want nil", got)
	}
}
