package compute

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
)

// maxListPatternSize bounds the work of matching a list filter. Matching takes
// time proportional to the pattern times the text, for every server, while the
// service is locked. A short pattern can stand for a long one through counted
// repetition.
const maxListPatternSize = 10_000

var errListPatternSize = errors.New("the regular expression is too large")

func compileListPattern(value string) (*regexp.Regexp, error) {
	parsed, err := syntax.Parse(value, syntax.Perl)
	if err != nil {
		return nil, err
	}
	if listPatternSize(parsed) > maxListPatternSize {
		return nil, errListPatternSize
	}
	return regexp.Compile(value)
}

// listPatternSize counts the characters and operators of a pattern with its
// counted repetitions written out.
func listPatternSize(pattern *syntax.Regexp) int {
	if pattern.Op == syntax.OpLiteral {
		return len(pattern.Rune)
	}
	size := 0
	for _, part := range pattern.Sub {
		size += listPatternSize(part)
	}
	if pattern.Op == syntax.OpRepeat {
		copies := max(pattern.Min, pattern.Max)
		if pattern.Max < 0 {
			copies = max(pattern.Min, 1)
		}
		size *= copies
	}
	return size + 1
}

func invalidListPattern(field, value string) string {
	return fmt.Sprintf(
		"Invalid input for query parameters %s. Value: %s. %s is not a 'regex'", field, value, pythonRepr(value),
	)
}
