package image

import (
	"strings"
	"unicode"
)

func trimImageSortValue(value string) string {
	return strings.TrimFunc(value, func(character rune) bool {
		return unicode.IsSpace(character) || (character >= '\x1c' && character <= '\x1f')
	})
}
