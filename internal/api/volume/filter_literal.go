package volume

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type literalKind uint8

const (
	literalText literalKind = iota
	literalNone
	literalBool
	literalInteger
	literalFloat
	literalOther
)

type filterLiteral struct {
	kind    literalKind
	text    string
	integer int
	number  float64
}

var (
	pythonInteger = regexp.MustCompile(`^[+-]?(0+|[1-9][0-9]*)$`)
	pythonFloat   = regexp.MustCompile(`^[+-]?(([0-9]+\.[0-9]*|\.[0-9]+)([eE][+-]?[0-9]+)?|[0-9]+[eE][+-]?[0-9]+)$`)
)

func evalFilterLiteral(raw string) filterLiteral {
	source := strings.TrimRight(strings.TrimLeft(raw, " \t"), " \t\r\n\f")
	switch source {
	case "None":
		return filterLiteral{kind: literalNone}
	case "True":
		return filterLiteral{kind: literalBool, integer: 1}
	case "False":
		return filterLiteral{kind: literalBool}
	}
	if pythonInteger.MatchString(source) {
		if value, err := strconv.Atoi(source); err == nil {
			return filterLiteral{kind: literalInteger, integer: value}
		}
		return filterLiteral{kind: literalOther}
	}
	if pythonFloat.MatchString(source) {
		if value, err := strconv.ParseFloat(source, 64); err == nil {
			return filterLiteral{kind: literalFloat, number: value}
		}
		return filterLiteral{kind: literalOther}
	}
	if source != "" && (source[0] == '\'' || source[0] == '"') {
		p := metadataLiteral{text: source}
		if text, ok := p.quoted(); ok {
			p.space()
			if p.pos == len(p.text) {
				return filterLiteral{kind: literalText, text: text}
			}
		}
	}
	if source != "" && strings.ContainsRune("{[(", rune(source[0])) {
		return filterLiteral{kind: literalOther}
	}
	return filterLiteral{kind: literalText, text: raw}
}

func (l filterLiteral) wholeNumber() (int, bool) {
	switch l.kind {
	case literalBool, literalInteger:
		return l.integer, true
	case literalFloat:
		if l.number == math.Trunc(l.number) && math.Abs(l.number) <= math.MaxInt32 {
			return int(l.number), true
		}
	}
	return 0, false
}

var isoTimePattern = regexp.MustCompile(`^([0-9]{4})` +
	`((-([0-9]{1,2})|([0-9]{2}))` +
	`((-([0-9]{1,2})|([0-9]{2}))` +
	`([ T]([0-9]{2})(:?([0-9]{2}))?(:?([0-9]{1,2})([.,]([0-9]+))?)?` +
	`(Z|([-+])([0-9]{2}):?([0-9]{2})?)?)?)?)?$`)

func parseISOTime(text string) (time.Time, bool) {
	match := isoTimePattern.FindStringSubmatch(text)
	if match == nil || (match[5] != "" && match[6] == "") {
		return time.Time{}, false
	}
	number := func(index, fallback int) int {
		if match[index] == "" {
			return fallback
		}
		value, _ := strconv.Atoi(match[index])
		return value
	}
	year := number(1, 0)
	month := number(4, number(5, 1))
	day := number(8, number(9, 1))
	hour, minute, second := number(11, 0), number(13, 0), number(15, 0)
	var nanos int
	if fraction := match[17]; fraction != "" {
		value, _ := strconv.ParseFloat("0."+fraction, 64)
		nanos = int(value*1e6) * 1000
	}
	location := time.UTC
	if match[19] != "" {
		offset := number(20, 0)*3600 + number(21, 0)*60
		if match[19] == "-" {
			offset = -offset
		}
		location = time.FixedZone("", offset)
	}
	if year < 1 || month < 1 || month > 12 || hour > 23 || minute > 59 || second > 59 {
		return time.Time{}, false
	}
	parsed := time.Date(year, time.Month(month), day, hour, minute, second, nanos, location)
	if parsed.Day() != day || day < 1 {
		return time.Time{}, false
	}
	return parsed, true
}
