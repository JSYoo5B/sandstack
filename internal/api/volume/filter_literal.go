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
	literalSequence
	literalOther
)

type filterLiteral struct {
	kind    literalKind
	text    string
	integer int
	number  float64
	items   []filterLiteral
}

var (
	pythonInteger = regexp.MustCompile(`^[+-]?(0+|[1-9][0-9]*)$`)
	pythonFloat   = regexp.MustCompile(`^[+-]?(([0-9]+\.[0-9]*|\.[0-9]+)([eE][+-]?[0-9]+)?|[0-9]+[eE][+-]?[0-9]+)$`)
)

func evalFilterLiteral(raw string) filterLiteral {
	if scalar := evalScalarLiteral(raw); scalar.kind != literalText || scalar.text != raw {
		return scalar
	}
	if sequence, ok := evalSequence(strings.TrimRight(strings.TrimLeft(raw, " \t"), " \t\r\n\f")); ok {
		return sequence
	}
	return filterLiteral{kind: literalText, text: raw}
}

func evalScalarLiteral(raw string) filterLiteral {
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
	return filterLiteral{kind: literalText, text: raw}
}

// evalSequence reads a list, a set, or a tuple with or without parentheses.
// Cinder turns all of them into an IN operator. A dictionary, a nested
// container, and an element outside the scalar grammar match no column.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L3147-L3150
func evalSequence(source string) (filterLiteral, bool) {
	p := metadataLiteral{text: source}
	closing := byte(0)
	if source != "" {
		closing = map[byte]byte{'[': ']', '(': ')', '{': '}'}[source[0]]
	}
	unsupported := filterLiteral{kind: literalOther}
	if closing != 0 {
		p.pos++
	}
	sequence := filterLiteral{kind: literalSequence}
	commas := 0
	for {
		if closing != 0 && p.take(closing) {
			break
		}
		if p.space(); closing == 0 && p.pos == len(p.text) {
			break
		}
		item, ok := p.element()
		if !ok {
			return unsupported, closing != 0
		}
		sequence.items = append(sequence.items, item)
		if p.take(',') {
			commas++
			continue
		}
		if closing != 0 && p.take(closing) {
			break
		}
		if p.space(); closing == 0 && p.pos == len(p.text) {
			break
		}
		return unsupported, closing != 0
	}
	p.space()
	switch {
	case p.pos != len(p.text), closing == '}' && len(sequence.items) == 0:
		return unsupported, closing != 0
	case commas == 0 && closing == 0:
		return filterLiteral{}, false
	case commas == 0 && closing == ')' && len(sequence.items) == 1:
		return sequence.items[0], true
	}
	return sequence, true
}

func (p *metadataLiteral) element() (filterLiteral, bool) {
	p.space()
	if p.pos < len(p.text) && (p.text[p.pos] == '\'' || p.text[p.pos] == '"') {
		text, ok := p.quoted()
		return filterLiteral{kind: literalText, text: text}, ok
	}
	end := len(p.text)
	if offset := strings.IndexAny(p.text[p.pos:], ",:[](){}"); offset >= 0 {
		end = p.pos + offset
	}
	text := strings.TrimRight(p.text[p.pos:end], " \t\r\n\f")
	if text == "" {
		return filterLiteral{}, false
	}
	literal := evalScalarLiteral(text)
	p.pos = end
	return literal, literal.kind != literalText && literal.kind != literalOther
}

func (l filterLiteral) texts() []string {
	texts := []string{}
	for _, item := range l.items {
		switch item.kind {
		case literalText:
			texts = append(texts, item.text)
		case literalInteger:
			texts = append(texts, strconv.Itoa(item.integer))
		}
	}
	return texts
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
