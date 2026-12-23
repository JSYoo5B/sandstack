package integers

import (
	"math/big"
	"strings"
	"unicode"
)

// ParseASCII follows Python int's decimal string grammar, accepting ASCII
// digits only.
func ParseASCII(value string) (*big.Int, bool) {
	text := strings.TrimFunc(value, unicode.IsSpace)
	digits := strings.TrimLeft(text, "+-")
	if len(text)-len(digits) > 1 || digits == "" || digits[0] == '_' || digits[len(digits)-1] == '_' ||
		strings.Contains(digits, "__") {
		return nil, false
	}
	return new(big.Int).SetString(strings.ReplaceAll(text, "_", ""), 10)
}
