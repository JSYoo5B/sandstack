package pythontext

import (
	"fmt"
	"strings"
)

// Repr follows CPython's str.__repr__: single quotes unless the text contains
// a single quote and no double quote, with non-printable characters escaped.
func Repr(value string) string {
	quote := '\''
	if strings.ContainsRune(value, '\'') && !strings.ContainsRune(value, '"') {
		quote = '"'
	}
	var out strings.Builder
	out.WriteRune(quote)
	for _, character := range value {
		switch {
		case character == quote || character == '\\':
			out.WriteRune('\\')
			out.WriteRune(character)
		case character == '\t':
			out.WriteString(`\t`)
		case character == '\n':
			out.WriteString(`\n`)
		case character == '\r':
			out.WriteString(`\r`)
		case character < ' ' || character == 0x7f:
			fmt.Fprintf(&out, `\x%02x`, character)
		case character < 0x7f || IsPrint(character):
			out.WriteRune(character)
		case character <= 0xff:
			fmt.Fprintf(&out, `\x%02x`, character)
		case character <= 0xffff:
			fmt.Fprintf(&out, `\u%04x`, character)
		default:
			fmt.Fprintf(&out, `\U%08x`, character)
		}
	}
	out.WriteRune(quote)
	return out.String()
}

func InvalidIntLiteral(value string) string {
	quoted := []rune(Repr(value))
	return "invalid literal for int() with base 10: " + string(quoted[:min(len(quoted), 200)])
}
