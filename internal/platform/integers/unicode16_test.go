package integers

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePinnedUnicode16Availability(t *testing.T) {
	garay := "\U00010d44\U00010d40\U00010d47\U00010d40\U00010d49" +
		"\U00010d40\U00010d48\U00010d48\U00010d40\U00010d40"
	tolong := "\U00011de4\U00011de0\U00011de7\U00011de0\U00011de9" +
		"\U00011de0\U00011de8\U00011de8\U00011de0\U00011de0"

	value, valid := Parse(garay)

	assert.True(t, valid, "Garay decimal digits are present in native Unicode 16")
	assert.Equal(t, "4070908800", value)
	_, valid = Parse(tolong)
	assert.False(t, valid, "Tolong Siki digits were added after native Unicode 16")
}

func TestUnicode16PythonSourceVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/unicode16_vectors.json")
	require.NoError(t, err)
	var fixture struct {
		PythonVersion  string `json:"python_version"`
		UnicodeVersion string `json:"unicode_version"`
		Cases          []struct {
			Input          string `json:"input"`
			IsDigit        bool   `json:"isdigit"`
			IsDecimal      bool   `json:"isdecimal"`
			Normalized     string `json:"normalized"`
			Integer        string `json:"integer"`
			InvalidInteger bool   `json:"invalid_integer"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(data, &fixture))
	require.Equal(t, "3.14.10", fixture.PythonVersion)
	require.Equal(t, "16.0.0", fixture.UnicodeVersion)
	require.Len(t, fixture.Cases, 958)
	for _, test := range fixture.Cases {
		t.Run(test.Input, func(t *testing.T) {
			normalized, decimal := NormalizeDecimalDigits(test.Input)
			integer, converted := Parse(test.Input)

			assert.Equal(t, test.IsDecimal, decimal)
			assert.Equal(t, test.Normalized, normalized)
			assert.Equal(t, !test.InvalidInteger, converted)
			assert.Equal(t, test.Integer, integer)
		})
	}
}

func TestNormalizeDecimalDigitsHasStrictGrammarAndPreservesZeros(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"0", "0"}, {"00012", "00012"}, {"００１٢۳", "00123"},
		{"\U000116D0\U000116DA\U000116E3", "009"},
		{"\U0001D7CE\U0001D7D8\U0001D7FF", "009"},
		{"\U0001E5F1\U0001E5FA", "09"},
	} {
		normalized, valid := NormalizeDecimalDigits(test.input)

		require.True(t, valid)
		assert.Equal(t, test.want, normalized)
	}
	for _, input := range []string{
		"", "+12", "-12", "1_2", " 12", "12\t", "²", "①", "Ⅻ", "四", "１²",
		string([]byte{'1', 0xff}), "\U00011DE0", "\U00011DE9",
	} {
		_, valid := NormalizeDecimalDigits(input)

		assert.False(t, valid, "input %q is not a nonempty Unicode16 decimal string", input)
	}
}
