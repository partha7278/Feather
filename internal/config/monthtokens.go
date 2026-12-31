package config

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"
)

// monthTokenRe matches a calendar token and the day of month written after it:
//
//	{{nowMonth}}-31     day 31 of the current month
//	{{nowMonth-1}}-01   the 1st of last month
//	{{nowMonth-1}}-end      the last day of last month
//	{{nowMonth-1}}-end-1d   the day before that
//	{{nowMonth-1d}}     yesterday's date
//
// Without a "d" the offset counts months and the token stands for YYYY-MM, so
// the operator picks the day. With one it counts days and is already a full
// date. The day is part of the match, rather than left as literal text, so that
// it can be checked against the length of the month it lands in.
var monthTokenRe = regexp.MustCompile(`\{\{\s*nowMonth\s*(?:([-+])\s*([0-9]{1,4})(d?)\s*)?\}\}(?:-(?:([0-9]+)|(end)([-+][0-9]*[a-z]*)?))?`)

// endOffsetRe is the only offset allowed after "-end". monthTokenRe matches more
// loosely so that a slip such as -end-1 is refused, not left behind as text.
var endOffsetRe = regexp.MustCompile(`^-([0-9]{1,4})d$`)

// plainDateRe finds a $date holding only a calendar date or month. MongoDB
// Extended JSON insists on a full timestamp there.
var plainDateRe = regexp.MustCompile(`("\$date"\s*:\s*")([0-9]{4}-[0-9]{2})(-[0-9]{2})?"`)

const supportedTokens = "supported: {{now}}, {{now-90d}}, {{now+12h}}, {{nowMonth}}-31, {{nowMonth-1}}-01, {{nowMonth-1}}-end, {{nowMonth-1}}-end-1d, {{nowMonth-1d}}"

const dateLayout = "2006-01-02"

// resolveMonthToken evaluates one token matched by monthTokenRe, returning
// YYYY-MM-DD, or YYYY-MM when no day was given. "Now" is read in now's own
// location: at 02:30 on the 1st in Kolkata it is still last month in UTC.
func resolveMonthToken(token string, now time.Time) (text string, hasDay bool, err error) {
	groups := monthTokenRe.FindStringSubmatch(token)
	if groups == nil || groups[0] != token {
		return "", false, fmt.Errorf("unrecognised template token %q (%s)", token, supportedTokens)
	}
	sign, amount, unit, dayText := groups[1], groups[2], groups[3], groups[4]
	atEnd, endOffset := groups[5] != "", groups[6]

	offset := 0
	if amount != "" {
		if offset, err = strconv.Atoi(amount); err != nil {
			return "", false, fmt.Errorf("token %q: %w", token, err)
		}
		if sign == "-" {
			offset = -offset
		}
	}

	year, month, today := now.Date()
	if unit == "d" {
		if dayText != "" || atEnd {
			return "", false, fmt.Errorf("token %q: an offset in days is already a full date — remove the day after it", token)
		}
		return time.Date(year, month, today+offset, 0, 0, 0, 0, time.UTC).Format(dateLayout), true, nil
	}

	// Counted from the 1st: a month back from 31 December must be November, not
	// the "31 November" that normalises to 1 December.
	first := time.Date(year, month+time.Month(offset), 1, 0, 0, 0, 0, time.UTC)
	if atEnd {
		back := 0
		if endOffset != "" {
			m := endOffsetRe.FindStringSubmatch(endOffset)
			if m == nil {
				return "", false, fmt.Errorf("token %q: after -end only a number of days back is allowed, as in {{nowMonth-1}}-end-1d", token)
			}
			if back, err = strconv.Atoi(m[1]); err != nil {
				return "", false, fmt.Errorf("token %q: %w", token, err)
			}
		}
		return first.AddDate(0, 1, -1-back).Format(dateLayout), true, nil
	}
	if dayText == "" {
		return first.Format("2006-01"), false, nil
	}
	day, err := strconv.Atoi(dayText)
	if err != nil || day < 1 || day > 31 {
		return "", false, fmt.Errorf("token %q: the day must be between 01 and 31", token)
	}
	// A day the month does not have means its last day, so {{nowMonth}}-31 is
	// the end of every month instead of failing in the shorter ones.
	if last := first.AddDate(0, 1, -1).Day(); day > last {
		day = last
	}
	return first.AddDate(0, 0, day-1).Format(dateLayout), true, nil
}

// expandPlainDates turns a date-only $date into midnight UTC. A date anywhere
// else is left alone: the field may well store dates as plain strings.
func expandPlainDates(raw []byte) ([]byte, error) {
	for _, m := range plainDateRe.FindAllSubmatch(raw, -1) {
		if len(m[3]) == 0 {
			return nil, errors.New("a $date needs a day as well as a month — write {{nowMonth}}-01")
		}
	}
	return plainDateRe.ReplaceAll(raw, []byte(`${1}${2}${3}T00:00:00.000Z"`)), nil
}
