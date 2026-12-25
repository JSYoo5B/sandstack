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
	literalDictionary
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
	digitText     = regexp.MustCompile(`^[+-]?[0-9]+$`)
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

const maxLiteralDepth = 200

// evalSequence reads a list, a set, a dictionary, or a tuple with or without
// parentheses. Cinder turns a sequence into an IN operator and keeps text that
// Python cannot evaluate. A dictionary or a nested container matches no column.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2366-L2374
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L3147-L3150
func evalSequence(source string) (filterLiteral, bool) {
	p := metadataLiteral{text: source}
	literal, ok := p.sequence(0, 0)
	return literal, ok && p.pos == len(p.text)
}

func (p *metadataLiteral) sequence(closing byte, depth int) (filterLiteral, bool) {
	sequence := filterLiteral{kind: literalSequence}
	commas, pairs, nested := 0, 0, false
	for !p.ends(closing) {
		if len(sequence.items) > commas {
			return filterLiteral{}, false
		}
		item, ok := p.element(depth)
		if !ok {
			return filterLiteral{}, false
		}
		if closing == '}' && p.take(':') {
			if _, ok := p.element(depth); !ok {
				return filterLiteral{}, false
			}
			pairs++
		}
		nested = nested || item.kind >= literalSequence
		sequence.items = append(sequence.items, item)
		if p.take(',') {
			commas++
		}
	}
	switch {
	case pairs > 0 && pairs != len(sequence.items), closing == 0 && len(sequence.items) == 0:
		return filterLiteral{}, false
	case commas == 0 && len(sequence.items) == 1 && (closing == 0 || closing == ')'):
		return sequence.items[0], true
	case closing == '}' && pairs == len(sequence.items):
		sequence.kind = literalDictionary
	case nested:
		return filterLiteral{kind: literalOther}, true
	}
	return sequence, true
}

func (p *metadataLiteral) ends(closing byte) bool {
	if closing != 0 {
		return p.take(closing)
	}
	p.space()
	return p.pos == len(p.text)
}

func (p *metadataLiteral) element(depth int) (filterLiteral, bool) {
	p.space()
	if p.pos == len(p.text) {
		return filterLiteral{}, false
	}
	switch opening := p.text[p.pos]; opening {
	case '\'', '"':
		text, ok := p.quoted()
		return filterLiteral{kind: literalText, text: text}, ok
	case '[', '(', '{':
		if depth == maxLiteralDepth {
			return filterLiteral{}, false
		}
		p.pos++
		return p.sequence(map[byte]byte{'[': ']', '(': ')', '{': '}'}[opening], depth+1)
	}
	end := len(p.text)
	if offset := strings.IndexAny(p.text[p.pos:], ",:[](){}"); offset >= 0 {
		end = p.pos + offset
	}
	literal := evalScalarLiteral(strings.TrimRight(p.text[p.pos:end], " \t\r\n\f"))
	p.pos = end
	return literal, literal.kind != literalText
}

// falsy reports Python's truth value testing.
func (l filterLiteral) falsy() bool {
	switch l.kind {
	case literalNone:
		return true
	case literalBool, literalInteger:
		return l.integer == 0
	case literalFloat:
		return l.number == 0
	case literalSequence, literalDictionary:
		return len(l.items) == 0
	}
	return l.kind == literalText && l.text == ""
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

// wholeNumber reads the value as an integer column compares it. SQLAlchemy binds
// text as text there, and each database reads decimal digits as the number.
//
// https://github.com/sqlalchemy/sqlalchemy/blob/2f22510e534e46d6260074955fa6bbc3701dcf80/lib/sqlalchemy/sql/type_api.py#L1110-L1138
func (l filterLiteral) wholeNumber() (int, bool) {
	switch l.kind {
	case literalText:
		if digitText.MatchString(l.text) {
			number, err := strconv.Atoi(l.text)
			return number, err == nil
		}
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
