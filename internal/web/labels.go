package web

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/unifers/feather/internal/config"
)

// scheduleLabel says when a config runs in words: "Daily at 13:00" rather than
// "0 13 * * *". A cron expression outside the few everyday shapes is returned
// as it was written, because a wrong paraphrase of a schedule that deletes
// things is worse than no paraphrase. The timezone is left to the caller.
func scheduleLabel(s config.Schedule) string {
	if s.Cron != "" {
		if label := cronLabel(s.Cron); label != "" {
			return label
		}
		return s.Cron
	}
	if s.Every == "" {
		return ""
	}
	label := "Every " + everyLabel(s.Every)
	if s.At != "" {
		label += " at " + s.At
	}
	return label
}

// everyLabel spells out a single-unit interval: "2d" is "2 days", "1h" is
// "hour". Anything else, such as "1h30m", is returned unchanged.
func everyLabel(every string) string {
	units := map[string]string{"m": "minute", "h": "hour", "d": "day", "w": "week"}
	if len(every) < 2 {
		return every
	}
	unit, known := units[every[len(every)-1:]]
	n, err := strconv.Atoi(every[:len(every)-1])
	if !known || err != nil || n < 1 {
		return every
	}
	if n == 1 {
		return unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// cronLabel covers daily, weekly and monthly times, a fixed minute of every
// hour, and every N minutes. It returns "" for everything else.
func cronLabel(expression string) string {
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		return ""
	}
	minute, hour, dayOfMonth, month, dayOfWeek := fields[0], fields[1], fields[2], fields[3], fields[4]
	if month != "*" {
		return ""
	}
	everyDay := dayOfMonth == "*" && dayOfWeek == "*"

	if step, ok := strings.CutPrefix(minute, "*/"); ok {
		// Only a step that divides the hour is really "every N minutes": */25
		// fires at :00, :25 and :50, then ten minutes later.
		n, err := strconv.Atoi(step)
		if hour != "*" || !everyDay || err != nil || n < 1 || 60%n != 0 {
			return ""
		}
		return "Every " + everyLabel(step+"m")
	}

	m, ok := cronNumber(minute, 0, 59)
	if !ok {
		return ""
	}
	if hour == "*" && everyDay {
		return fmt.Sprintf("Hourly at :%02d", m)
	}
	h, ok := cronNumber(hour, 0, 23)
	if !ok {
		return ""
	}
	at := fmt.Sprintf(" at %02d:%02d", h, m)

	switch {
	case everyDay:
		return "Daily" + at
	case dayOfMonth == "*":
		switch strings.ToUpper(dayOfWeek) {
		case "1-5", "MON-FRI":
			return "Weekdays" + at
		}
		if day, ok := cronNumber(dayOfWeek, 0, 6); ok {
			return time.Weekday(day).String() + "s" + at
		}
	case dayOfWeek == "*":
		if day, ok := cronNumber(dayOfMonth, 1, 31); ok {
			return "Monthly on the " + ordinal(day) + at
		}
	}
	return ""
}

func cronNumber(field string, low, high int) (int, bool) {
	n, err := strconv.Atoi(field)
	return n, err == nil && n >= low && n <= high
}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

// dayLabel names the server-local day t falls on, for lists grouped by day.
func dayLabel(t time.Time) string { return dayLabelAt(t, time.Now()) }

func dayLabelAt(t, now time.Time) string {
	t = t.In(now.Location())
	switch t.Format(time.DateOnly) {
	case now.Format(time.DateOnly):
		return "Today"
	case now.AddDate(0, 0, -1).Format(time.DateOnly):
		return "Yesterday"
	}
	if t.Year() == now.Year() {
		return t.Format("Monday 2 January")
	}
	return t.Format("Monday 2 January 2006")
}

// clockTime is the time of day alone, for a row whose day is already named.
func clockTime(t time.Time) string { return t.Local().Format("15:04") }
