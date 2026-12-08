package httpdate_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/platform/httpdate"
)

func TestVerifiedCPythonSourceVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/source_vectors.json")
	require.NoError(t, err)
	var fixture struct {
		PythonVersion string `json:"python_version"`
		CPythonTag    string `json:"cpython_tag"`
		Cases         []struct {
			Input    string `json:"input"`
			UTC      string `json:"utc"`
			Invalid  bool   `json:"invalid"`
			Overflow bool   `json:"overflow"`
		} `json:"cases"`
		LargeZoneCases []struct {
			Digit   string `json:"digit"`
			Count   int    `json:"count"`
			Sign    string `json:"sign"`
			UTC     string `json:"utc"`
			Invalid bool   `json:"invalid"`
		} `json:"large_zone_cases"`
	}
	require.NoError(t, json.Unmarshal(data, &fixture))
	require.Equal(t, "3.14.10", fixture.PythonVersion)
	require.Equal(t, "v3.14.10", fixture.CPythonTag)
	require.Len(t, fixture.Cases, 300)
	for _, test := range fixture.Cases {
		t.Run(test.Input, func(t *testing.T) {
			parsed, err := httpdate.Parse(test.Input)

			switch {
			case test.Overflow:
				assert.ErrorIs(t, err, httpdate.ErrOverflow)
			case test.Invalid:
				require.Error(t, err)
				assert.NotErrorIs(t, err, httpdate.ErrOverflow)
			default:
				require.NoError(t, err)
				expected, err := time.Parse(time.RFC3339Nano, test.UTC)
				require.NoError(t, err)
				assert.Equal(t, expected, parsed)
				assert.Same(t, time.UTC, parsed.Location())
			}
		})
	}
	for _, test := range fixture.LargeZoneCases {
		t.Run(fmt.Sprintf("large_zone_%s_%d", test.Digit, test.Count), func(t *testing.T) {
			value := "02 Jan 2030 03:04:05 " + test.Sign + strings.Repeat(test.Digit, test.Count)

			parsed, err := httpdate.Parse(value)

			if test.Invalid {
				require.Error(t, err)
				assert.NotErrorIs(t, err, httpdate.ErrOverflow,
					"parsedate_to_datetime wraps timedelta overflow as ValueError")
			} else {
				require.NoError(t, err)
				assert.Equal(t, test.UTC, parsed.Format("2006-01-02T15:04:05.000000Z"))
			}
		})
	}
}

func TestNamedZonesAndCtimeRegressions(t *testing.T) {
	for _, test := range []struct{ input, utc string }{
		{"Wed, 02 Jan 2030 03:04:05 PST", "2030-01-02T11:04:05Z"},
		{"Wed Jan  2 03:04:05 2030", "2030-01-02T03:04:05Z"},
	} {
		t.Run(test.input, func(t *testing.T) {
			parsed, err := httpdate.Parse(test.input)

			require.NoError(t, err)
			assert.Equal(t, test.utc, parsed.Format(time.RFC3339Nano))
		})
	}
	_, err := httpdate.Parse("Wed, 02 Jan 2030 03:04:05.5 GMT")
	require.Error(t, err, "native clock components pass through int, so fractional seconds fail")
}

func TestYearDigitAndVocabularyCaseBranches(t *testing.T) {
	for _, value := range []string{
		"2 Jan ²030 03:04:05 2099", "2 Jan ①030 03:04:05 2099",
		"2 APRİL 2030 03:04:05 GMT", "FRİ 2 Jan 2030 03:04:05 GMT",
	} {
		_, err := httpdate.Parse(value)

		require.Error(t, err, "input %q must retain Python's digit/case branch", value)
	}
	for _, test := range []struct{ input, utc string }{
		{"2 Jan Ⅻ030 03:04:05 2099", "2099-01-02T03:04:05Z"},
		{"2 Jan 2030 03:04:05 Pﬅ", "2030-01-02T11:04:05Z"},
		{"2 Jan 2030 03:04:05 Pﬆ", "2030-01-02T11:04:05Z"},
	} {
		parsed, err := httpdate.Parse(test.input)

		require.NoError(t, err)
		assert.Equal(t, test.utc, parsed.Format(time.RFC3339Nano))
	}
}
