package compute

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListPatternsCountRepetitions(t *testing.T) {
	for _, pattern := range []string{
		"^web-[0-9]+$", "a{1000}", "(ab?){1000,}", strings.Repeat("a", maxListPatternSize),
	} {
		compiled, err := compileListPattern(pattern)

		require.NoError(t, err, "%.40s", pattern)
		assert.Equal(t, pattern, compiled.String())
	}
	for _, pattern := range []string{
		strings.Repeat("a", maxListPatternSize+1), strings.Repeat("(a?){1000}", 10), "((abcdefghijk){100}){10}",
		"(?:" + strings.Repeat("a{1000}", 11) + "){0,}",
	} {
		_, err := compileListPattern(pattern)

		assert.ErrorIs(t, err, errListPatternSize, "%.40s", pattern)
	}
	_, err := compileListPattern("[")
	assert.Error(t, err)
	assert.NotErrorIs(t, err, errListPatternSize)
}
