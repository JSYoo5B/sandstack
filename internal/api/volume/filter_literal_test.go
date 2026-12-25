package volume

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFilterLiteralReadsContainersAsPythonDoes(t *testing.T) {
	for raw, want := range map[string]literalKind{
		"[]": literalSequence, "()": literalSequence, "(1,)": literalSequence, "1,": literalSequence,
		"{'a',}": literalSequence, "(('a', 'b'))": literalSequence, "[('a')]": literalSequence,
		"((1))": literalInteger, "{}": literalDictionary, "{'a': 1,}": literalDictionary,
		"{'a': ['b']}": literalDictionary, "[1, [2]]": literalOther, "[{}]": literalOther,
		"[nova]": literalText, "['nova'": literalText, "[draft] notes": literalText, "[,]": literalText,
		"(,)": literalText, ",": literalText, "['a']['b']": literalText, "{1: 2, 3}": literalText,
		"[None: 1]": literalText, "[1 2]": literalText, "['a',,]": literalText,
		strings.Repeat("[", 100000): literalText,
	} {
		literal := evalFilterLiteral(raw)

		assert.Equal(t, want, literal.kind, "%.20s", raw)
		if want == literalText {
			assert.Equal(t, raw, literal.text, "%.20s", raw)
		}
	}
}
