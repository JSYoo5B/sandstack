package integers

import (
	"slices"
	"strings"
)

// NormalizeDecimalDigits converts a nonempty string of Unicode 16 decimal
// digits to ASCII, preserving leading zeros. Signs, underscores, whitespace,
// and non-decimal Digit characters are rejected. The repertoire matches
// CPython 3.14's Unicode 16 data independently of the Go runtime's Unicode data.
func NormalizeDecimalDigits(value string) (string, bool) {
	if value == "" {
		return "", false
	}
	firstNonASCII := len(value)
	for index := 0; index < len(value); index++ {
		if value[index] >= 0x80 {
			firstNonASCII = index
			break
		}
		if value[index] < '0' || value[index] > '9' {
			return "", false
		}
	}
	if firstNonASCII == len(value) {
		return value, true
	}
	var normalized strings.Builder
	normalized.Grow(len(value))
	normalized.WriteString(value[:firstNonASCII])
	for _, character := range value[firstNonASCII:] {
		digit, valid := decimalDigit(character)
		if !valid {
			return "", false
		}
		normalized.WriteByte(digit)
	}
	return normalized.String(), true
}

func decimalDigit(character rune) (byte, bool) {
	if character >= '0' && character <= '9' {
		return byte(character), true
	}
	low, high := 0, len(decimalRanges16)
	for low < high {
		middle := low + (high-low)/2
		interval := decimalRanges16[middle]
		switch {
		case character < interval[0]:
			high = middle
		case character > interval[1]:
			low = middle + 1
		default:
			return '0' + byte((character-interval[0])%10), true
		}
	}
	return 0, false
}

func DecimalRanges() [][2]rune {
	return slices.Clone(decimalRanges16[:])
}
