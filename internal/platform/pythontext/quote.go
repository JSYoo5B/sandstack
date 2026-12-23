package pythontext

import "strings"

// Quote quotes text as Repr does, but escapes only the quote, the backslash,
// newlines, carriage returns and tabs, passing other characters through.
func Quote(value string) string {
	quote := "'"
	if strings.Contains(value, "'") && !strings.Contains(value, `"`) {
		quote = `"`
	}
	replacer := strings.NewReplacer(`\`, `\\`, quote, `\`+quote, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return quote + replacer.Replace(value) + quote
}
