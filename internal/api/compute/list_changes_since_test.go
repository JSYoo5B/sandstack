package compute

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServerCheckpointNormalizesOffsetsAndTruncatesFractionalMicroseconds(t *testing.T) {
	want := time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC)
	for _, raw := range []string{
		"2026-01-02T03:04:05.123456Z",
		"2026-01-02T03:04:05.123456789Z",
		"2026-01-02T12:04:05.123456999+09:00",
		"2026-01-01T22:04:05.123456-05:00",
		"2026-01-02T03:04:05.123456",
		"2026-01-02 03:04:05,1234567890",
		"20260102T030405.123456+00",
	} {
		checkpoint, fault := parseServerChangesSince(raw)

		require.Empty(t, fault)
		assert.Equal(t, want, checkpoint)
	}
	for _, raw := range []string{
		"", "bad", "202601", "2026-01-02t03:04:05z",
		"2026-02-30T03:04:05Z", "0000-01-01T00:00:00Z",
		"2026-01-02T03:04:05+24:00", "0001-01-01T00:00:00+01:00",
	} {
		_, fault := parseServerChangesSince(raw)
		assert.NotEmpty(t, fault, raw)
	}
	for _, raw := range []string{"2026", "2026-01", "2026-1-1", "2026-01-01", "2026-01-01T00", "2026-01-01T00:00"} {
		checkpoint, fault := parseServerChangesSince(raw)

		require.Empty(t, fault, raw)
		assert.Equal(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), checkpoint, raw)
	}
	zero, fault := parseServerChangesSince("0001-01-01T00:00:00Z")
	require.Empty(t, fault)
	assert.True(t, zero.IsZero(), "year-one checkpoint is valid even though zero UpdatedAt represents NULL")
}
