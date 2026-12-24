package volume

import (
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const cinderPatternEnd = 0xFFFF

// Cinder writes the printable ranges of the Basic Multilingual Plane into the
// pattern when it starts, so its text follows Python's Unicode version.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/validation/parameter_types.py#L28-L117
var printablePatternRepr = sync.OnceValue(func() string {
	var ranges strings.Builder
	for char := rune(0); char < cinderPatternEnd; char++ {
		if isOutsideCinderPrintable(char) {
			continue
		}
		first := char
		for !isOutsideCinderPrintable(char + 1) {
			char++
		}
		ranges.WriteString(escapeRangeEnd(first))
		if char != first {
			ranges.WriteString("-" + escapeRangeEnd(char))
		}
	}
	return pythontext.Repr("^[" + ranges.String() + "]*$")
})

func escapeRangeEnd(char rune) string {
	if char == ' ' || char == '~' {
		return `\` + string(char)
	}
	return regexp.QuoteMeta(string(char))
}

func printableText(node schemaNode) *schemaFault {
	if node.value.kind != kindString || !hasUnprintableText(node.value.text) {
		return nil
	}
	return node.fault(node.repr() + unprintableTextReason())
}

func unprintableTextReason() string {
	return " does not match " + printablePatternRepr()
}

func hasUnprintableText(text string) bool {
	return strings.ContainsFunc(strings.TrimSuffix(text, "\n"), isOutsideCinderPrintable)
}

func isOutsideCinderPrintable(char rune) bool {
	return char >= cinderPatternEnd || !pythontext.IsPrint(char) && !unicode.Is(unicode.Zs, char)
}
