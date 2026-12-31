package config

import (
	"encoding/json"
	"testing"
	"time"
)

func TestMonthTokens(t *testing.T) {
	dec30 := time.Date(2026, 12, 30, 15, 30, 0, 0, time.UTC)
	dec31 := time.Date(2026, 12, 31, 15, 30, 0, 0, time.UTC)
	jan1 := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	leap := time.Date(2028, 2, 10, 0, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		now      time.Time
		in, want string
	}{
		{dec30, `{{nowMonth-1}}-01`, `2026-11-01`},
		{dec30, `{{nowMonth}}-31`, `2026-12-31`},
		{dec30, `{{nowMonth-1d}}`, `2026-12-29`},
		{dec30, `{{ nowMonth - 1 }}-15`, `2026-11-15`},
		{dec30, `{{nowMonth+1}}-01`, `2027-01-01`},
		{dec30, `{{nowMonth-12}}-01`, `2025-12-01`},
		{dec30, `{{nowMonth}}`, `2026-12`},
		{dec31, `{{nowMonth-1}}-01`, `2026-11-01`},
		{dec31, `{{nowMonth-1}}-31`, `2026-11-30`},
		{jan1, `{{nowMonth-1}}-01`, `2026-12-01`},
		{jan1, `{{nowMonth-1d}}`, `2026-12-31`},
		{leap, `{{nowMonth}}-31`, `2028-02-29`},
		{dec31, `{{nowMonth-1}}-end`, `2026-11-30`},
		{dec31, `{{nowMonth-1}}-end-1d`, `2026-11-29`},
		{dec31, `{{nowMonth-1}}-end-30d`, `2026-10-31`},
		{jan1, `{{nowMonth-1}}-end-1d`, `2026-12-30`},
		{time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC), `{{nowMonth-1}}-end-1d`, `2027-02-27`},
		{leap, `{{nowMonth}}-end-1d`, `2028-02-28`},
	} {
		// A string field keeps the plain date.
		got, err := ResolveTimeTokens(json.RawMessage(`{"day":"`+tc.in+`"}`), tc.now)
		if want := `{"day":"` + tc.want + `"}`; err != nil || string(got) != want {
			t.Errorf("%s: got %s, %v; want %s", tc.in, got, err, want)
		}
		sql, err := ResolveSQLTimeTokens(`day < '`+tc.in+`'`, tc.now)
		if want := `day < '` + tc.want + `'`; err != nil || sql != want {
			t.Errorf("%s: got %s, %v; want %s", tc.in, sql, err, want)
		}
	}
}

func TestMonthTokensBecomeTimestamps(t *testing.T) {
	now := time.Date(2026, 12, 30, 15, 30, 0, 0, time.UTC)

	got, err := ResolveTimeTokens(json.RawMessage(`{"at":{"$gte":{"$date":"{{nowMonth-1}}-01"},"$lt":{"$date":"{{nowMonth}}-01T06:00:00Z"}}}`), now)
	want := `{"at":{"$gte":{"$date":"2026-11-01T00:00:00.000Z"},"$lt":{"$date":"2026-12-01T06:00:00Z"}}}`
	if err != nil || string(got) != want {
		t.Errorf("got %s, %v\nwant %s", got, err, want)
	}

	sql, err := ResolveSQLTimeTokens(`(at >= {{nowMonth-1}}-01) AND at < {{nowMonth-1d}}`, now)
	want = `(at >= TIMESTAMPTZ '2026-11-01T00:00:00.000Z') AND at < TIMESTAMPTZ '2026-12-29T00:00:00.000Z'`
	if err != nil || sql != want {
		t.Errorf("got %s, %v\nwant %s", sql, err, want)
	}
}

func TestMonthEndTokensBecomeTimestamps(t *testing.T) {
	now := time.Date(2026, 12, 31, 15, 30, 0, 0, time.UTC)

	got, err := ResolveTimeTokens(json.RawMessage(`{"a":{"$date":"{{nowMonth-1}}-end-1d"},"b":{"$date":"{{nowMonth-1}}-end-1dT06:00:00Z"}}`), now)
	want := `{"a":{"$date":"2026-11-29T00:00:00.000Z"},"b":{"$date":"2026-11-29T06:00:00Z"}}`
	if err != nil || string(got) != want {
		t.Errorf("got %s, %v\nwant %s", got, err, want)
	}

	sql, err := ResolveSQLTimeTokens(`(at < {{nowMonth-1}}-end-1d)`, now)
	want = `(at < TIMESTAMPTZ '2026-11-29T00:00:00.000Z')`
	if err != nil || sql != want {
		t.Errorf("got %s, %v\nwant %s", sql, err, want)
	}
}

func TestBadMonthTokensAreRefused(t *testing.T) {
	now := time.Date(2026, 12, 30, 15, 30, 0, 0, time.UTC)
	for _, token := range []string{
		`{{nowMonth}}`, // no day, so not a point in time
		`{{nowMonth}}-00`,
		`{{nowMonth}}-32`,
		`{{nowMonth}}-311`,
		`{{nowMonth-1d}}-01`,
		`{{nowMonth-1y}}-01`,
		`{{nowMonth-1d}}-end`,
		`{{nowMonth-1}}-end-1`,
		`{{nowMonth-1}}-end-1m`,
		`{{nowMonth-1}}-end+1d`,
		`{{nowMonth-1-1d}}`,
		`{{nowMonth-99999}}-01`,
		`{{nowMonht}}-01`,
	} {
		if got, err := ResolveTimeTokens(json.RawMessage(`{"at":{"$date":"`+token+`"}}`), now); err == nil {
			t.Errorf("JSON %s resolved to %s", token, got)
		}
		if got, err := ResolveSQLTimeTokens(`at < `+token, now); err == nil {
			t.Errorf("SQL %s resolved to %s", token, got)
		}
	}
}

func TestMonthTokensFollowTheScheduleTimezone(t *testing.T) {
	// 02:30 on 1 December in Kolkata, still 30 November in UTC.
	now := time.Date(2026, 11, 30, 21, 0, 0, 0, time.UTC)
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		schedule Schedule
		want     string
	}{
		{Schedule{Location: kolkata}, `d < '2026-11-01'`},
		{Schedule{}, `d < '2026-10-01'`},
	} {
		got, err := ResolveSQLTimeTokens(`d < '{{nowMonth-1}}-01'`, tc.schedule.LocalTime(now))
		if err != nil || got != tc.want {
			t.Errorf("got %s, %v; want %s", got, err, tc.want)
		}
	}
}
