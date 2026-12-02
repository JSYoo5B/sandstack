package pythontext_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func TestTrimSpacePreservesContentBetweenPythonWhitespace(t *testing.T) {
	for _, test := range []struct {
		value string
		want  string
	}{
		{"\x1c\x1dtext\x1e\x1f", "text"},
		{" \t\r\n\f\v\u0085\u2007text\u2028\u3000", "text"},
		{"\x1ctext\x1dinside\x1f", "text\x1dinside"},
		{"\u200btext\u200b", "\u200btext\u200b"},
		{"\x1c \u2007\x1f", ""},
		{"", ""},
	} {
		assert.Equal(t, test.want, pythontext.TrimSpace(test.value))
	}
}
