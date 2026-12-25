package pythontext

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxFormatWidth bounds the padding that one conversion may ask for.
const MaxFormatWidth = 1 << 16

var (
	ErrFormat = errors.New("text does not format as Python's % operator does")

	mappingConversion = regexp.MustCompile(`^%\(([^()]*)\)([-+ #0]*)([0-9]*)(?:(\.)([0-9]*))?[hlL]?([sra])`)
)

// FormatMapping applies Python's % operator with a mapping of texts and None.
// Numeric conversions refuse such values, and a conversion without a key has no
// value to take.
func FormatMapping(template string, lookup func(key string) (any, error)) (string, error) {
	var out strings.Builder
	for {
		start := strings.IndexByte(template, '%')
		if start < 0 {
			out.WriteString(template)
			return out.String(), nil
		}
		out.WriteString(template[:start])
		template = template[start:]
		if strings.HasPrefix(template, "%%") {
			out.WriteByte('%')
			template = template[2:]
			continue
		}
		parts := mappingConversion.FindStringSubmatch(template)
		if parts == nil {
			return "", ErrFormat
		}
		value, err := lookup(parts[1])
		if err != nil {
			return "", err
		}
		text := conversionText(value, parts[6])
		if parts[4] != "" {
			text = truncateRunes(text, parts[5])
		}
		width := 0
		if parts[3] != "" {
			if width, err = strconv.Atoi(parts[3]); err != nil || width > MaxFormatWidth {
				return "", ErrFormat
			}
		}
		padding := strings.Repeat(" ", max(0, width-utf8.RuneCountInString(text)))
		if strings.Contains(parts[2], "-") {
			out.WriteString(text + padding)
		} else {
			out.WriteString(padding + text)
		}
		template = template[len(parts[0]):]
	}
}

func conversionText(value any, conversion string) string {
	if text, isText := value.(string); isText && conversion == "s" {
		return text
	}
	text := ValueRepr(value)
	if conversion != "a" {
		return text
	}
	var escaped strings.Builder
	for _, character := range text {
		switch {
		case character < utf8.RuneSelf:
			escaped.WriteRune(character)
		case character <= 0xff:
			fmt.Fprintf(&escaped, `\x%02x`, character)
		case character <= 0xffff:
			fmt.Fprintf(&escaped, `\u%04x`, character)
		default:
			fmt.Fprintf(&escaped, `\U%08x`, character)
		}
	}
	return escaped.String()
}

func truncateRunes(text, precision string) string {
	limit := 0
	if precision != "" {
		var err error
		if limit, err = strconv.Atoi(precision); err != nil {
			return text
		}
	}
	runes := []rune(text)
	return string(runes[:min(limit, len(runes))])
}
