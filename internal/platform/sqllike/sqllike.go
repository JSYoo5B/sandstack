package sqllike

import (
	"regexp"
	"strings"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L779-L791
func Substring(text, pattern string) bool {
	var expression strings.Builder
	expression.WriteString("(?is)^.*")
	escaped := false
	for _, char := range pattern {
		switch {
		case escaped:
			expression.WriteString(regexp.QuoteMeta(string(char)))
			escaped = false
		case char == '\\':
			escaped = true
		case char == '%':
			expression.WriteString(".*")
		case char == '_':
			expression.WriteString(".")
		default:
			expression.WriteString(regexp.QuoteMeta(string(char)))
		}
	}
	expression.WriteString(".*$")
	return regexp.MustCompile(expression.String()).MatchString(text)
}
