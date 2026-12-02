package integers_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

func TestParseIntegerFilterUsesDecimalQueryGrammar(t *testing.T) {
	for _, test := range []struct {
		input string
		want  string
	}{
		{"4", "4"}, {"004", "4"}, {"+004", "4"}, {"-0004", "-4"},
		{"-0", "0"}, {" \t4\r\n", "4"}, {"4_0", "40"},
		{"４", "4"}, {"٤", "4"}, {"𝟜", "4"}, {"٤_４", "44"},
		{"\u2007+０_４\t", "4"}, {"\u00854", "4"},
		{"123456789012345678901234567890", "123456789012345678901234567890"},
	} {
		t.Run(test.input, func(t *testing.T) {
			converted, ok := integers.Parse(test.input)

			require.True(t, ok)
			assert.Equal(t, test.want, converted)
		})
	}
}

func TestParseIntegerFilterRejectsMalformedValues(t *testing.T) {
	for _, input := range []string{
		"", " ", "4.0", "0x4", "_4", "4_", "4__0", "++4", "+ 4",
		"4e0", "four", "²", "Ⅳ", "\x1c4", "4\u200b", "＋4", "-", "+",
	} {
		t.Run(input, func(t *testing.T) {
			_, ok := integers.Parse(input)

			assert.False(t, ok)
		})
	}
}
