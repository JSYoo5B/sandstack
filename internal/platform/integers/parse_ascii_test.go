package integers

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseASCII(t *testing.T) {
	value, ok := ParseASCII(" -1_000 ")

	require.True(t, ok)
	assert.Equal(t, "-1000", value.String())
	for _, text := range []string{"", "+-1", "_1", "1_", "1__0", "1.0", "١"} {
		_, ok := ParseASCII(text)

		assert.False(t, ok, text)
	}
}
