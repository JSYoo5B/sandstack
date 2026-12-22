package compute

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseUsageTimeFollowsStrptime(t *testing.T) {
	expected := time.Date(2030, 1, 2, 3, 4, 5, 600_000_000, time.UTC)
	for _, value := range []string{"2030-01-02T03:04:05.6", "2030-1-2t3:4:5.600000", "2030-01-02 03:04:05.6"} {
		parsed, valid := parseUsageTime(value)

		require.True(t, valid, value)
		assert.Equal(t, expected, *parsed, value)
	}
	for _, value := range []string{
		"2030-01-02", "2030-01-02 03:04:05", "2030-01-02T03:04:05Z", "2030-01-02T03:04:05,6",
		"2030-02-30T00:00:00", "2030-01-02T03:04:60", "0000-01-01T00:00:00",
	} {
		_, valid := parseUsageTime(value)

		assert.False(t, valid, value)
	}
}
