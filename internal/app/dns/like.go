package dns

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxSearchedPlaceholders bounds a part of a pattern that has placeholders and
// that can start anywhere in the text. Finding one takes its length times the
// length of the text.
const maxSearchedPlaceholders = 255

// like is SQL LIKE without regard to case: % stands for any text and _ for one
// character. A list calls it for every row while the service is locked, so it
// reads no more of a long pattern than the text can hold.
func like(text, pattern string) bool {
	text = foldCase(text)
	first, rest, wildcard := strings.Cut(pattern, "%")
	text, matched := afterPrefix(text, first)
	if !wildcard {
		return matched && text == ""
	}
	for matched {
		part, following, more := strings.Cut(rest, "%")
		if !more {
			return hasSuffix(text, part)
		}
		text, matched = afterFirst(text, part)
		rest = following
	}
	return false
}

// tooLong reports a part that has more characters than the text has bytes.
func tooLong(part, text string) bool { return len(part) > utf8.UTFMax*len(text) }

func afterPrefix(text, part string) (string, bool) {
	if tooLong(part, text) {
		return "", false
	}
	return cutPrefix(text, foldCase(part))
}

func afterFirst(text, part string) (string, bool) {
	if tooLong(part, text) {
		return "", false
	}
	part = foldCase(part)
	if !strings.Contains(part, "_") {
		_, rest, found := strings.Cut(text, part)
		return rest, found
	}
	if utf8.RuneCountInString(part) > maxSearchedPlaceholders {
		return "", false
	}
	for text != "" {
		if rest, matched := cutPrefix(text, part); matched {
			return rest, true
		}
		_, size := utf8.DecodeRuneInString(text)
		text = text[size:]
	}
	return "", false
}

func hasSuffix(text, part string) bool {
	if tooLong(part, text) {
		return false
	}
	part = foldCase(part)
	start := len(text)
	for range utf8.RuneCountInString(part) {
		_, size := utf8.DecodeLastRuneInString(text[:start])
		start -= size
	}
	rest, matched := cutPrefix(text[start:], part)
	return matched && rest == ""
}

func cutPrefix(text, part string) (string, bool) {
	for part != "" {
		wanted, wantedSize := utf8.DecodeRuneInString(part)
		actual, actualSize := utf8.DecodeRuneInString(text)
		if text == "" || (wanted != '_' && wanted != actual) {
			return "", false
		}
		text, part = text[actualSize:], part[wantedSize:]
	}
	return text, true
}

// foldCase maps all characters that differ only in case to the same one.
func foldCase(text string) string {
	return strings.Map(func(r rune) rune {
		lowest := r
		for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
			lowest = min(lowest, folded)
		}
		return lowest
	}, text)
}
