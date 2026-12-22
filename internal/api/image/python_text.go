package image

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const pythonPrettyWidth = 72

func pythonStringRepr(value string) string {
	quote := '\''
	if strings.ContainsRune(value, '\'') && !strings.ContainsRune(value, '"') {
		quote = '"'
	}
	var builder strings.Builder
	builder.WriteRune(quote)
	for _, r := range value {
		switch {
		case r == quote, r == '\\':
			builder.WriteRune('\\')
			builder.WriteRune(r)
		case r == '\n':
			builder.WriteString(`\n`)
		case r == '\r':
			builder.WriteString(`\r`)
		case r == '\t':
			builder.WriteString(`\t`)
		case r == utf8.RuneError || unicode.IsPrint(r):
			builder.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&builder, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&builder, `\u%04x`, r)
		default:
			fmt.Fprintf(&builder, `\U%08x`, r)
		}
	}
	builder.WriteRune(quote)
	return builder.String()
}

func pythonPrettyString(value string) string {
	return pythonPrettyStringAt(value, 0, 0, true)
}

func pythonPrettyStringAt(value string, indent, allowance int, top bool) string {
	whole := pythonStringRepr(value)
	if value == "" || utf8.RuneCountInString(whole) <= pythonPrettyWidth-indent-allowance {
		return whole
	}
	if top {
		indent++
		allowance++
	}
	lines := pythonSplitLines(value)
	var chunks []string
	lineWidth, partWidth := pythonPrettyWidth-indent, pythonPrettyWidth-indent
	for i, line := range lines {
		last := i == len(lines)-1
		if last {
			lineWidth -= allowance
		}
		if utf8.RuneCountInString(pythonStringRepr(line)) <= lineWidth {
			chunks = append(chunks, pythonStringRepr(line))
			continue
		}
		parts := pythonWordParts(line)
		current := ""
		for j, part := range parts {
			candidate := current + part
			if j == len(parts)-1 && last {
				partWidth -= allowance
			}
			if utf8.RuneCountInString(pythonStringRepr(candidate)) > partWidth {
				if current != "" {
					chunks = append(chunks, pythonStringRepr(current))
				}
				current = part
			} else {
				current = candidate
			}
		}
		if current != "" {
			chunks = append(chunks, pythonStringRepr(current))
		}
	}
	if len(chunks) == 1 {
		return pythonStringRepr(lines[len(lines)-1])
	}
	joined := strings.Join(chunks, "\n"+strings.Repeat(" ", indent))
	if top {
		return "(" + joined + ")"
	}
	return joined
}

func pythonSplitLines(value string) []string {
	var lines []string
	start := 0
	runes := []rune(value)
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case '\r':
			if i+1 < len(runes) && runes[i+1] == '\n' {
				i++
			}
		case '\n', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		default:
			continue
		}
		lines = append(lines, string(runes[start:i+1]))
		start = i + 1
	}
	if start < len(runes) {
		lines = append(lines, string(runes[start:]))
	}
	return lines
}

func pythonWordParts(line string) []string {
	var parts []string
	runes := []rune(line)
	for i := 0; i < len(runes); {
		start := i
		for i < len(runes) && !pythonSpace(runes[i]) {
			i++
		}
		for i < len(runes) && pythonSpace(runes[i]) {
			i++
		}
		parts = append(parts, string(runes[start:i]))
	}
	return parts
}

func pythonSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}
