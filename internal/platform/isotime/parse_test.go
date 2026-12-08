package isotime

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPinnedPyISO8601SourceVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/source_vectors.json")
	require.NoError(t, err)
	var fixture struct {
		Version string `json:"version"`
		Cases   []struct {
			Input    string `json:"input"`
			UTC      string `json:"utc"`
			Invalid  bool   `json:"invalid"`
			Overflow bool   `json:"overflow"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(data, &fixture))
	require.Equal(t, "2.1.0", fixture.Version)
	require.Greater(t, len(fixture.Cases), 180)
	for _, test := range fixture.Cases {
		t.Run(test.Input, func(t *testing.T) {
			parsed, err := Parse(test.Input)

			switch {
			case test.Overflow:
				assert.ErrorIs(t, err, ErrUTCOverflow)
			case test.Invalid:
				require.Error(t, err)
				assert.NotErrorIs(t, err, ErrUTCOverflow)
			default:
				require.NoError(t, err)
				expected, err := time.Parse(time.RFC3339Nano, test.UTC)
				require.NoError(t, err)
				assert.Equal(t, expected, parsed)
				assert.Same(t, time.UTC, parsed.Location())
			}
		})
	}
}

func TestNativeFormsBeyondRFC3339(t *testing.T) {
	for _, test := range []struct{ input, utc string }{
		{"2026", "2026-01-01T00:00:00Z"},
		{"2026-1-2", "2026-01-02T00:00:00Z"},
		{"20260102T030405Z", "2026-01-02T03:04:05Z"},
		{"2026-01-02T03Z", "2026-01-02T03:00:00Z"},
		{"2026-01-02T03:04:05+00:99", "2026-01-02T01:25:05Z"},
	} {
		t.Run(test.input, func(t *testing.T) {
			parsed, err := Parse(test.input)

			require.NoError(t, err)
			assert.Equal(t, test.utc, parsed.Format(time.RFC3339Nano))
		})
	}
}

func TestFractionUsesNativeDecimalRoundingBeforeIntegerTruncation(t *testing.T) {
	for _, test := range []struct {
		fraction string
		micros   int
	}{
		{"123456789", 123456},
		{"12345699999999999999999999995", 123457},
		{"00000099999999999999999999999999995", 1},
	} {
		parsed, err := Parse("2026-01-02T03:04:05." + test.fraction + "Z")

		require.NoError(t, err)
		assert.Equal(t, test.micros*1000, parsed.Nanosecond())
	}
	_, err := Parse("2026-01-02T03:04:05.99999999999999999999999999995Z")
	require.Error(t, err, "native Decimal rounds this to an invalid microsecond=1000000")
}
