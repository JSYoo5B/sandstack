package pythontext

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestIsPrintPinnedUnicode16Boundaries(t *testing.T) {
	for _, test := range []struct {
		character rune
		printable bool
	}{
		{' ', true}, {'\n', false}, {'\u00a0', false}, {'\u2000', false},
		{'한', true}, {'\U00010d40', true}, {'\U0001e5f1', true},
		{'\U00011de0', false}, {'\u0378', false}, {0xd800, false},
		{'\ue000', false}, {-1, false}, {utf8.MaxRune + 1, false},
	} {
		assert.Equal(t, test.printable, IsPrint(test.character), "U+%04X", test.character)
	}
}

// The expected digest comes from CPython 3.14.10 str.isprintable over every
// Unicode code point, not from the Go implementation or generated intervals.
func TestIsPrintMatchesFullCPythonUnicode16Oracle(t *testing.T) {
	flags := make([]byte, utf8.MaxRune+1)
	for character := rune(0); character <= utf8.MaxRune; character++ {
		if IsPrint(character) {
			flags[character] = 1
		}
	}
	digest := sha256.Sum256(flags)
	assert.Equal(t, "88d55a36f9cfaa0fb3f843f787cc267686953939f2e295f7b3156d63d184adb4", hex.EncodeToString(digest[:]))
}
