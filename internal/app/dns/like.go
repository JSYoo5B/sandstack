package dns

import (
	"math/bits"
	"strings"
	"unicode"
	"unicode/utf8"
)

// longPart is the length from which a part of a pattern that has placeholders is
// searched at 64 positions of the text at once. Trying one position after the
// other takes the length of the part times the length of the text.
const longPart = 256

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
	if utf8.RuneCountInString(part) >= longPart {
		return afterLongPart([]rune(text), []rune(part))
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

// afterLongPart keeps one bit for every position at which the part can start. A
// character that is frequent in the text shifts a bit set of its positions, and
// there are at most 64 of those. The positions of a rare one are few enough to
// visit.
func afterLongPart(text, part []rune) (string, bool) {
	starts := len(text) - len(part) + 1
	if starts <= 0 {
		return "", false
	}
	positions := make(map[rune][]int)
	for i, character := range text {
		positions[character] = append(positions[character], i)
	}
	words := len(text)/64 + 1
	frequent := make(map[rune][]uint64)
	candidates, remaining := make([]uint64, words), make([]uint64, words)
	for start := range starts {
		candidates[start/64] |= 1 << (start % 64)
	}
	for offset, character := range part {
		if character == '_' {
			continue
		}
		found := positions[character]
		if len(found) < words {
			clear(remaining)
			for _, position := range found {
				if start := position - offset; start >= 0 {
					remaining[start/64] |= candidates[start/64] & (1 << (start % 64))
				}
			}
			candidates, remaining = remaining, candidates
			continue
		}
		if frequent[character] == nil {
			frequent[character] = make([]uint64, words)
			for _, position := range found {
				frequent[character][position/64] |= 1 << (position % 64)
			}
		}
		andShifted(candidates, frequent[character], offset)
	}
	for i, word := range candidates {
		if word != 0 {
			return string(text[i*64+bits.TrailingZeros64(word)+len(part):]), true
		}
	}
	return "", false
}

// andShifted keeps the candidates whose bit is set in positions after a shift
// to the right.
func andShifted(candidates, positions []uint64, shift int) {
	skipped, shift := shift/64, shift%64
	for i := range candidates {
		var word uint64
		if i+skipped < len(positions) {
			word = positions[i+skipped] >> shift
		}
		if i+skipped+1 < len(positions) {
			word |= positions[i+skipped+1] << (64 - shift)
		}
		candidates[i] &= word
	}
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
