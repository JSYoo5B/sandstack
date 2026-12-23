package volume

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Cinder evaluates metadata using ast.literal_eval, then requires a dictionary.
// This parser supports ordinary quoted string dictionaries, not Python's full
// literal grammar. Nil means unrestricted; a nonnil empty map matches nothing.
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/volume/api.py#L2366-L2374
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3099-L3138
func parseVolumeMetadataFilter(raw string) map[string]string {
	invalid := map[string]string{}
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return invalid
	}
	raw = strings.Trim(raw, " \t")
	if len(raw) < 2 || raw[0] != '{' || raw[len(raw)-1] != '}' {
		return invalid
	}
	p := metadataLiteral{text: raw}
	if !p.take('{') {
		return invalid
	}
	values := map[string]string{}
	if !p.take('}') {
		for {
			key, ok := p.quoted()
			if !ok || !p.take(':') {
				return invalid
			}
			value, ok := p.quoted()
			if !ok {
				return invalid
			}
			values[key] = value
			if p.take('}') {
				break
			}
			if !p.take(',') {
				return invalid
			}
			if p.take('}') {
				break
			}
		}
	}
	p.space()
	if p.pos != len(p.text) {
		return invalid
	}
	if len(values) == 0 {
		return nil
	}
	return values
}

// isFilledDictionary reports a dictionary literal with string keys and at least
// one scalar value. Cinder's type list fails on every other extra_specs value,
// including an empty dictionary.
func isFilledDictionary(raw string) bool {
	p := metadataLiteral{text: strings.Trim(raw, " \t")}
	if !p.take('{') {
		return false
	}
	for entries := 0; ; entries++ {
		if p.take('}') {
			p.space()
			return entries > 0 && p.pos == len(p.text)
		}
		if _, ok := p.quoted(); !ok || !p.take(':') || !p.scalar() {
			return false
		}
		if !p.take(',') && (p.pos == len(p.text) || p.text[p.pos] != '}') {
			return false
		}
	}
}

func (p *metadataLiteral) scalar() bool {
	p.space()
	if p.pos < len(p.text) && (p.text[p.pos] == '\'' || p.text[p.pos] == '"') {
		_, ok := p.quoted()
		return ok
	}
	end := p.pos + strings.IndexAny(p.text[p.pos:]+"}", ",}")
	literal := evalFilterLiteral(p.text[p.pos:end])
	p.pos = end
	return literal.kind != literalText && literal.kind != literalOther
}

type metadataLiteral struct {
	text string
	pos  int
}

func (p *metadataLiteral) space() {
	for p.pos < len(p.text) && strings.ContainsRune(" \t\r\n\f", rune(p.text[p.pos])) {
		p.pos++
	}
}

func (p *metadataLiteral) take(character byte) bool {
	p.space()
	if p.pos == len(p.text) || p.text[p.pos] != character {
		return false
	}
	p.pos++
	return true
}

func (p *metadataLiteral) quoted() (string, bool) {
	p.space()
	if p.pos == len(p.text) || (p.text[p.pos] != '\'' && p.text[p.pos] != '"') {
		return "", false
	}
	quote := p.text[p.pos]
	p.pos++
	var value strings.Builder
	for p.pos < len(p.text) {
		character := p.text[p.pos]
		p.pos++
		switch character {
		case quote:
			return value.String(), true
		case '\r', '\n':
			return "", false
		case '\\':
			if !p.escape(&value) {
				return "", false
			}
		default:
			value.WriteByte(character)
		}
	}
	return "", false
}

func (p *metadataLiteral) escape(value *strings.Builder) bool {
	if p.pos == len(p.text) {
		return false
	}
	character := p.text[p.pos]
	p.pos++
	switch character {
	case '\\', '\'', '"':
		value.WriteByte(character)
	case 'a', 'b', 'f', 'n', 'r', 't', 'v':
		value.WriteByte(map[byte]byte{'a': '\a', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v'}[character])
	case '\n':
	case '\r':
		if p.pos < len(p.text) && p.text[p.pos] == '\n' {
			p.pos++
		}
	case 'x', 'u', 'U':
		digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}[character]
		if p.pos+digits > len(p.text) {
			return false
		}
		hex := p.text[p.pos : p.pos+digits]
		for _, digit := range hex {
			if !strings.ContainsRune("0123456789abcdefABCDEF", digit) {
				return false
			}
		}
		decoded, err := strconv.ParseUint(hex, 16, 32)
		if err != nil || !utf8.ValidRune(rune(decoded)) {
			return false
		}
		value.WriteRune(rune(decoded))
		p.pos += digits
	case 'N':
		return false // Named Unicode escapes are outside the supported grammar.
	default:
		if character >= '0' && character <= '7' {
			start := p.pos - 1
			for p.pos < len(p.text) && p.pos-start < 3 && p.text[p.pos] >= '0' && p.text[p.pos] <= '7' {
				p.pos++
			}
			decoded, _ := strconv.ParseUint(p.text[start:p.pos], 8, 16)
			value.WriteRune(rune(decoded))
		} else {
			value.WriteByte('\\')
			value.WriteByte(character)
		}
	}
	return true
}
