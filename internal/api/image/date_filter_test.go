package image

import (
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageUpdatedAtFilterParsesExplicitDatesAndOperators(t *testing.T) {
	checkpoint := time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC)
	for _, tc := range []struct {
		value      string
		comparison app.DateComparison
	}{
		{"2026-01-02T03:04:05.123456789Z", app.DateEqual},
		{"eq:2026-01-02T12:04:05.123456789+09:00", app.DateEqual},
		{"neq:2026-01-02T03:04:05.123456999Z", app.DateNotEqual},
		{"gt:2026-01-02T03:04:05.123456Z", app.DateGreaterThan},
		{"gte:2026-01-02T03:04:05.123456Z", app.DateGreaterThanOrEqual},
		{"lt:2026-01-02T03:04:05.123456Z", app.DateLessThan},
		{"lte:2026-01-02T03:04:05.123456Z", app.DateLessThanOrEqual},
		{"2026-01-02 03:04:05,1234567890", app.DateEqual},
		{"gte:20260102T030405.123456Z", app.DateGreaterThanOrEqual},
	} {
		t.Run(tc.value, func(t *testing.T) {
			filter, err := parseImageDateFilter("updated_at", tc.value)
			require.NoError(t, err)
			assert.Equal(t, &app.DateFilter{Comparison: tc.comparison, Value: checkpoint}, filter)
		})
	}
	for _, value := range []string{"", "bad", "gt:", "bogus:bad", "202601", "2026-01-02t03:04:05z", "0000-01-01T00:00:00Z", "2026-01-02T03:04:05+24:00", "2026-02-30T03:04:05Z"} {
		filter, err := parseImageDateFilter("updated_at", value)
		assert.Nil(t, filter)
		assert.ErrorIs(t, err, errImageUpdatedAtDate, value)
	}
	for _, value := range []string{"GT:2026-01-02T03:04:05Z", "bogus:2026-01-02T03:04:05Z", ":2026-01-02T03:04:05Z", " gte:2026-01-02T03:04:05Z"} {
		_, err := parseImageDateFilter("updated_at", value)
		assert.ErrorIs(t, err, errImageDateOperator, value)
	}
}

func TestImageDateFilterOverflowIsAServerError(t *testing.T) {
	_, err := parseImageDateFilter("created_at", "gt:9999-12-31T23:59:59-01:00")

	assert.ErrorIs(t, err, errImageServer)
}

func TestImageCreatedAtFilterUsesSharedGrammarAndOwnDateError(t *testing.T) {
	filter, err := parseImageDateFilter("created_at", "gte:2026-01-02T12:04:05.123456999+09:00")
	require.NoError(t, err)
	assert.Equal(t, &app.DateFilter{
		Comparison: app.DateGreaterThanOrEqual,
		Value:      time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC),
	}, filter)
	for _, value := range []string{"", "bad", "unknown:bad", "2026-01-02T03:04:05+24:00"} {
		_, err := parseImageDateFilter("created_at", value)
		assert.ErrorIs(t, err, errImageCreatedAtDate, value)
	}
	_, err = parseImageDateFilter("created_at", "unknown:2026-01-02T03:04:05Z")
	assert.ErrorIs(t, err, errImageDateOperator)
}
