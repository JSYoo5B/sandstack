package pythontext

import "strings"

// Lower follows CPython 3.14.10 str.lower with Unicode 16 data, including full
// lowercase mappings and the language-independent Final_Sigma context. It does
// not case-fold or apply language-specific Turkish or Lithuanian rules.
func Lower(value string) string {
	ascii, changed := true, false
	for i := range len(value) {
		if value[i] >= 0x80 {
			ascii = false
			break
		}
		changed = changed || (value[i] >= 'A' && value[i] <= 'Z')
	}
	if ascii {
		if !changed {
			return value
		}
		lower := []byte(value)
		for i, character := range lower {
			if character >= 'A' && character <= 'Z' {
				lower[i] = character + ('a' - 'A')
			}
		}
		return string(lower)
	}

	characters := []rune(value)
	var lower strings.Builder
	lower.Grow(len(value))
	for i, character := range characters {
		switch character {
		case '\u0130':
			lower.WriteString("i\u0307")
		case '\u03A3':
			if lowerFinalSigma(characters, i) {
				lower.WriteRune('\u03C2')
			} else {
				lower.WriteRune('\u03C3')
			}
		default:
			lower.WriteRune(lowerSimpleRune(character))
		}
	}
	return lower.String()
}

func lowerSimpleRune(character rune) rune {
	if character < 0x80 {
		if character >= 'A' && character <= 'Z' {
			return character + ('a' - 'A')
		}
		return character
	}
	low, high := 0, len(lowerMappings16)
	for low < high {
		middle := low + (high-low)/2
		mapping := lowerMappings16[middle]
		switch {
		case character < mapping[0]:
			high = middle
		case character > mapping[0]:
			low = middle + 1
		default:
			return mapping[1]
		}
	}
	return character
}

func lowerFinalSigma(characters []rune, index int) bool {
	before := index - 1
	for before >= 0 && lowerRuneInRanges(characters[before], lowerCaseIgnorableRanges16[:]) {
		before--
	}
	if before < 0 || !lowerRuneInRanges(characters[before], lowerCasedRanges16[:]) {
		return false
	}
	after := index + 1
	for after < len(characters) && lowerRuneInRanges(characters[after], lowerCaseIgnorableRanges16[:]) {
		after++
	}
	return after == len(characters) || !lowerRuneInRanges(characters[after], lowerCasedRanges16[:])
}

func lowerRuneInRanges(character rune, ranges [][2]rune) bool {
	low, high := 0, len(ranges)
	for low < high {
		middle := low + (high-low)/2
		interval := ranges[middle]
		switch {
		case character < interval[0]:
			high = middle
		case character > interval[1]:
			low = middle + 1
		default:
			return true
		}
	}
	return false
}
