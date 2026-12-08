// Package isotime parses the ISO 8601 forms accepted by pyiso8601 2.1.0 and
// normalizes them as oslo.utils timeutils.normalize_time does.
package isotime

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrUTCOverflow identifies a valid local date whose UTC normalization leaves
// Python datetime's year range. Native normalize_time raises OverflowError,
// separately from the ValueError category used for invalid ISO date strings.
var ErrUTCOverflow = errors.New("ISO 8601 UTC normalization overflow")

var errInvalid = errors.New("invalid ISO 8601 date")

// This is the source ISO8601_REGEX, with its verbose grouping removed. RE2
// lacks the source's (?!$) after a compact month, so Parse checks that rule.
var datePattern = regexp.MustCompile(
	`^(?P<year>[0-9]{4})` +
		`(?:(?:-(?P<monthdash>[0-9]{1,2})|(?P<month>[0-9]{2}))` +
		`(?:(?:-(?P<daydash>[0-9]{1,2})|(?P<day>[0-9]{2}))` +
		`(?:[ T](?P<hour>[0-9]{2})(?::?(?P<minute>[0-9]{2}))?` +
		`(?::?(?P<second>[0-9]{1,2})(?:[.,](?P<fraction>[0-9]+))?)?` +
		`(?P<timezone>Z|(?P<sign>[-+])(?P<tz_hour>[0-9]{2}):?(?P<tz_minute>[0-9]{2})?)?` +
		`)?)?)?$`,
)

// Parse follows pyiso8601 2.1.0 parse_date with its default UTC timezone,
// then normalizes to UTC. Missing month/day default to one; missing clock
// fields default to zero. Fractional seconds use the native Decimal context
// (28 significant digits, half-even rounding) before microsecond truncation.
func Parse(value string) (time.Time, error) {
	// Python's $ anchor also matches immediately before one final newline.
	value = strings.TrimSuffix(value, "\n")
	match := datePattern.FindStringSubmatch(value)
	if match == nil {
		return time.Time{}, errInvalid
	}
	fields := make(map[string]string, len(match))
	for i, name := range datePattern.SubexpNames() {
		if name != "" {
			fields[name] = match[i]
		}
	}
	if fields["month"] != "" && fields["day"] == "" && fields["daydash"] == "" {
		return time.Time{}, errInvalid
	}
	number := func(name string, fallback int) int {
		if fields[name] == "" {
			return fallback
		}
		number, _ := strconv.Atoi(fields[name])
		return number
	}
	year := number("year", 0)
	month := number("month", number("monthdash", 1))
	day := number("day", number("daydash", 1))
	hour, minute, second := number("hour", 0), number("minute", 0), number("second", 0)
	micros := fractionMicroseconds(fields["fraction"])
	if year < 1 || year > 9999 || month < 1 || month > 12 || day < 1 || day > 31 ||
		hour > 23 || minute > 59 || second > 59 || micros >= 1_000_000 {
		return time.Time{}, errInvalid
	}
	offset := (number("tz_hour", 0)*60 + number("tz_minute", 0)) * 60
	if offset >= 24*60*60 {
		return time.Time{}, errInvalid
	}
	if fields["sign"] == "-" {
		offset = -offset
	}
	local := time.Date(year, time.Month(month), day, hour, minute, second, micros*1000, time.UTC)
	if local.Year() != year || int(local.Month()) != month || local.Day() != day {
		return time.Time{}, errInvalid
	}
	utc := local.Add(-time.Duration(offset) * time.Second)
	if utc.Year() < 1 || utc.Year() > 9999 {
		return time.Time{}, ErrUTCOverflow
	}
	return utc, nil
}

func fractionMicroseconds(digits string) int {
	first := strings.IndexFunc(digits, func(character rune) bool { return character != '0' })
	if first < 0 {
		return 0
	}
	if len(digits)-first > 28 {
		cut := first + 28
		kept := []byte(digits[:cut])
		roundUp := digits[cut] > '5' || (digits[cut] == '5' &&
			(strings.IndexFunc(digits[cut+1:], func(character rune) bool { return character != '0' }) >= 0 ||
				(kept[len(kept)-1]-'0')%2 == 1))
		if roundUp {
			position := len(kept) - 1
			for position >= 0 && kept[position] == '9' {
				kept[position] = '0'
				position--
			}
			if position < 0 {
				return 1_000_000
			}
			kept[position]++
		}
		digits = string(kept)
	}
	if len(digits) < 6 {
		digits += strings.Repeat("0", 6-len(digits))
	}
	micros, _ := strconv.Atoi(digits[:6])
	return micros
}
