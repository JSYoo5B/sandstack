package volume

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L44-L53
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshots.py#L77-L120
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/backups.py#L84-L95
func TestLegacyListFiltersFollowUpstreamVersionTables(t *testing.T) {
	v := func(minor int) Version { return Version{Major: 3, Minor: minor} }

	assert.Equal(t, []string{
		"name", "status", "metadata", "bootable", "migration_status", "availability_zone",
		"group_id", "size",
		"created_at", "updated_at", "consumes_quota",
	}, legacyListFilters("volume"))
	assert.Equal(t, []string{"status", "volume_id", "name", "metadata"}, legacyListFilters("snapshot"))
	assert.Equal(t, []string{"name", "status", "volume_id"}, legacyListFilters("backup"))
	assert.Contains(t, versionGatedFilters("volume", v(9)), "group_id")
	assert.NotContains(t, versionGatedFilters("volume", v(10)), "group_id")
	assert.Contains(t, versionGatedFilters("snapshot", v(21)), "metadata")
	assert.NotContains(t, versionGatedFilters("snapshot", v(22)), "metadata")
	assert.Empty(t, versionGatedFilters("backup", v(0)))
}

func TestSelectListFiltersDropsBelow331AndRejectsFrom331(t *testing.T) {
	params := orderedQuery("bogus=1&name=a&all_tenants=1")

	legacy, legacyErr := selectListFilters(params, "volume", Version{Major: 3, Minor: 9})
	_, currentErr := selectListFilters(params, "volume", Version{Major: 3, Minor: 31})
	accepted, acceptedErr := selectListFilters(orderedQuery("name=a&all_tenants=1"), "volume", Version{Major: 3, Minor: 31})

	require.NoError(t, legacyErr)
	assert.Equal(t, []queryParam{{key: "name", value: "a"}}, legacy)
	assert.EqualError(t, currentErr, "Invalid filters bogus are found in query options.")
	require.NoError(t, acceptedErr)
	assert.Equal(t, []queryParam{{key: "name", value: "a"}}, accepted)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2345-L2373
func TestEvalFilterLiteralCoversScalarPythonLiterals(t *testing.T) {
	for raw, want := range map[string]filterLiteral{
		"available":   {kind: literalText, text: "available"},
		" available":  {kind: literalText, text: " available"},
		"'available'": {kind: literalText, text: "available"},
		`"a b" `:      {kind: literalText, text: "a b"},
		"None":        {kind: literalNone},
		"True":        {kind: literalBool, integer: 1},
		" 2":          {kind: literalInteger, integer: 2},
		"01":          {kind: literalText, text: "01"},
		"2.0":         {kind: literalFloat, number: 2},
		"1e1":         {kind: literalFloat, number: 10},
		"[[1]]":       {kind: literalOther},
	} {
		assert.Equal(t, want, evalFilterLiteral(raw), raw)
	}
	size, whole := evalFilterLiteral("2.5").wholeNumber()
	assert.False(t, whole)
	assert.Zero(t, size)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L124-L152
func TestParseTimeComparisonsFollowsCinderOperatorsAndISOParsing(t *testing.T) {
	filter, err := parseTimeComparisons("gt:2024-01-02T03:04:05Z,lte:2024-01-02 03:04:05.5+09:00,gt:2024")

	require.NoError(t, err)
	assert.Equal(t, app.TimeFilter{
		{Operator: app.TimeGreater, Time: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)},
		{Operator: app.TimeLessOrEqual, Time: time.Date(2024, 1, 1, 18, 4, 5, 500000000, time.UTC)},
	}, normalizeTimes(filter))

	for value, message := range map[string]string{
		"":                 "Invalid  operator",
		"after:2024-01-01": "Invalid after operator",
		"gt":               "Invalid gt value",
		"gt:202401":        "Invalid 202401 value",
		"gt:2024-02-30":    "Invalid 2024-02-30 value",
		"eq:2024-01-01T24": "Invalid 2024-01-01T24 value",
	} {
		_, err := parseTimeComparisons(value)
		assert.EqualError(t, err, message, value)
	}
}

func normalizeTimes(filter app.TimeFilter) app.TimeFilter {
	for i := range filter {
		filter[i].Time = filter[i].Time.UTC()
	}
	return filter
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L2376-L2414
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/utils.py#L571-L580
func TestBooleanFilterParsingByMicroversion(t *testing.T) {
	strict, strictErr := applyVolumeFilters(map[string]string{"bootable": " Yes "}, Version{Major: 3, Minor: 2})
	_, invalidErr := applyVolumeFilters(map[string]string{"bootable": "maybe"}, Version{Major: 3, Minor: 2})
	lax, laxErr := applyVolumeFilters(map[string]string{"bootable": "maybe"}, Version{Major: 3, Minor: 1})
	legacyQuota, legacyQuotaErr := applyVolumeFilters(map[string]string{"consumes_quota": "true"}, Version{Major: 3, Minor: 30})
	_, spacedQuotaErr := applyVolumeFilters(map[string]string{"consumes_quota": " true"}, Version{Major: 3, Minor: 31})

	require.NoError(t, strictErr)
	assert.Equal(t, true, *strict.Bootable)
	assert.EqualError(t, invalidErr, "Invalid input received: 'bootable = maybe'")
	require.NoError(t, laxErr)
	assert.Equal(t, true, *lax.Bootable)
	require.NoError(t, legacyQuotaErr)
	assert.True(t, legacyQuota.MatchNothing)
	assert.EqualError(t, spacedQuotaErr, "Value ' true' for 'use_quota' is not a boolean.")
}
