// Package httpdate parses dates using CPython 3.14.10's email date grammar,
// then normalizes the result to UTC as oslo.utils does.
//
// Portions derived from CPython Lib/email/_parseaddr.py and Lib/email/utils.py.
// Copyright (C) 2001, 2002 Python Software Foundation. See PSF-LICENSE.txt.
package httpdate

import (
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// ErrOverflow identifies a valid local date whose UTC normalization leaves
// Python datetime's supported year range. Invalid local dates and timezone
// offsets use ordinary parse errors, including offsets whose timedelta
// overflow is caught and converted to ValueError by parsedate_to_datetime.
var ErrOverflow = errors.New("HTTP date UTC normalization overflow")

var errInvalid = errors.New("invalid HTTP date")

var monthNames = [...]string{
	"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec",
	"january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december",
}

var timezoneOffsets = map[string]int{
	"UT": 0, "UTC": 0, "GMT": 0, "Z": 0,
	"AST": -400, "ADT": -300, "EST": -500, "EDT": -400,
	"CST": -600, "CDT": -500, "MST": -700, "MDT": -600,
	"PST": -800, "PDT": -700,
}

// Parse follows email.utils.parsedate_to_datetime in CPython v3.14.10,
// including RFC850 and ctime rearrangement, dot-separated clocks, two-digit
// years, fixed US timezone abbreviations, and unknown zones as naive UTC.
func Parse(value string) (time.Time, error) {
	fields := strings.FieldsFunc(value, pythontext.IsSpace)
	if len(fields) == 0 {
		return time.Time{}, errInvalid
	}
	if strings.HasSuffix(fields[0], ",") || isWeekday(fields[0]) {
		fields = fields[1:]
	} else if comma := strings.LastIndexByte(fields[0], ','); comma >= 0 {
		fields[0] = fields[0][comma+1:]
	}
	if len(fields) == 3 {
		if parts := strings.Split(fields[0], "-"); len(parts) == 3 {
			fields = append(parts, fields[1:]...)
		}
	}
	if len(fields) == 4 {
		clock := fields[3]
		position := strings.IndexByte(clock, '+')
		if position < 0 {
			position = strings.IndexByte(clock, '-')
		}
		if position > 0 {
			fields[3] = clock[:position]
			fields = append(fields, clock[position:])
		} else {
			fields = append(fields, "")
		}
	}
	if len(fields) < 5 {
		return time.Time{}, errInvalid
	}
	day, month, year, clock, zone := fields[0], fields[1], fields[2], fields[3], fields[4]
	if day == "" || month == "" || year == "" {
		return time.Time{}, errInvalid
	}
	monthNumber := monthIndex(month)
	if monthNumber == 0 {
		day, month = month, day
		monthNumber = monthIndex(month)
		if monthNumber == 0 {
			return time.Time{}, errInvalid
		}
	}
	day = strings.TrimSuffix(day, ",")
	if strings.IndexByte(year, ':') > 0 {
		year, clock = clock, year
	}
	year = strings.TrimSuffix(year, ",")
	if year == "" {
		return time.Time{}, errInvalid
	}
	first, _ := utf8.DecodeRuneInString(year)
	if isOtherDigit(first) {
		// Native isdigit leaves this year in place, then int rejects it.
		return time.Time{}, errInvalid
	}
	if _, decimal := integers.NormalizeDecimalDigits(string(first)); !decimal {
		year, zone = zone, year
	}
	clock = strings.TrimSuffix(clock, ",")
	clockParts := strings.Split(clock, ":")
	if len(clockParts) == 1 && strings.Contains(clockParts[0], ".") {
		clockParts = strings.Split(clockParts[0], ".")
	}
	if len(clockParts) == 2 {
		clockParts = append(clockParts, "0")
	}
	if len(clockParts) != 3 {
		return time.Time{}, errInvalid
	}
	numbers := [5]int64{}
	for i, text := range []string{year, day, clockParts[0], clockParts[1], clockParts[2]} {
		integer, valid := parseInteger(text)
		if !valid {
			return time.Time{}, errInvalid
		}
		number, err := strconv.ParseInt(integer, 10, 64)
		if err != nil {
			return time.Time{}, errInvalid
		}
		numbers[i] = number
	}
	if numbers[0] < 100 {
		if numbers[0] > 68 {
			numbers[0] += 1900
		} else {
			numbers[0] += 2000
		}
	}
	y, d, hour, minute, second := numbers[0], numbers[1], numbers[2], numbers[3], numbers[4]
	if y < 1 || y > 9999 || d < 1 || d > 31 || hour < 0 || hour > 23 ||
		minute < 0 || minute > 59 || second < 0 || second > 59 {
		return time.Time{}, errInvalid
	}
	// Python full uppercase expands these ST ligatures into known zone names
	// such as PST. No other multi-letter case expansion occurs in this map.
	zone = strings.ReplaceAll(strings.ReplaceAll(zone, "\ufb05", "ST"), "\ufb06", "ST")
	zone = strings.ToUpper(zone)
	offset, known := timezoneOffsets[zone]
	if !known {
		if integer, valid := parseInteger(zone); valid {
			number, err := strconv.ParseInt(integer, 10, 64)
			if err != nil || number <= -2400 || number >= 2400 {
				return time.Time{}, errInvalid
			}
			offset = int(number)
		}
	}
	sign := 1
	if offset < 0 {
		sign, offset = -1, -offset
	}
	offset = sign * ((offset/100)*3600 + (offset%100)*60)
	if offset <= -24*60*60 || offset >= 24*60*60 {
		return time.Time{}, errInvalid
	}
	local := time.Date(int(y), time.Month(monthNumber), int(d), int(hour), int(minute), int(second), 0, time.UTC)
	if local.Year() != int(y) || int(local.Month()) != monthNumber || local.Day() != int(d) {
		return time.Time{}, errInvalid
	}
	utc := local.Add(-time.Duration(offset) * time.Second)
	if utc.Year() < 1 || utc.Year() > 9999 {
		return time.Time{}, ErrOverflow
	}
	return utc, nil
}

func isWeekday(value string) bool {
	value, valid := lowerName(value)
	if !valid {
		return false
	}
	switch value {
	case "mon", "tue", "wed", "thu", "fri", "sat", "sun":
		return true
	}
	return false
}

func monthIndex(value string) int {
	value, valid := lowerName(value)
	if !valid {
		return 0
	}
	for i, name := range monthNames {
		if name == value {
			return i%12 + 1
		}
	}
	return 0
}

func lowerName(value string) (string, bool) {
	// Python lower maps capital dotted I to i plus combining dot. Go's simple
	// lower maps it to plain i, which would incorrectly accept APRİL or FRİ.
	if strings.ContainsRune(value, '\u0130') {
		return "", false
	}
	return strings.ToLower(value), true
}

func parseInteger(value string) (string, bool) {
	// CPython's default decimal conversion limit counts digits, including
	// leading zeros, but excludes signs and underscore separators. Here a
	// failure makes numeric timezone text an unknown zone, just as the source.
	digits := 0
	for _, character := range value {
		if character != '+' && character != '-' && character != '_' && !pythontext.IsSpace(character) {
			digits++
		}
	}
	if digits > 4300 {
		return "", false
	}
	return integers.Parse(value)
}
