package pythontext

import (
	"strings"
	"unicode"
)

// TrimSpace follows Python str.strip's whitespace definition, which includes
// the four information-separator characters in addition to Unicode whitespace.
func TrimSpace(value string) string {
	return strings.TrimFunc(value, IsSpace)
}

func IsSpace(character rune) bool {
	return unicode.IsSpace(character) || (character >= '\x1c' && character <= '\x1f')
}
