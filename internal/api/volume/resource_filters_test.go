package volume

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResourceFiltersFollowUpstreamDefaultFile(t *testing.T) {
	resources := make([]string, len(resourceFilters))
	for i, entry := range resourceFilters {
		resources[i] = entry.resource
	}

	assert.Equal(t, []string{
		"volume", "backup", "snapshot", "group", "group_snapshot",
		"attachment", "message", "pool", "volume_type",
	}, resources)
	assert.Equal(t, []string{
		"name", "status", "metadata", "bootable", "migration_status", "availability_zone",
		"group_id", "size", "created_at", "updated_at", "consumes_quota",
	}, enabledResourceFilters("volume"))
	assert.Equal(t, []string{"name", "status", "volume_id"}, enabledResourceFilters("backup"))
	assert.Equal(t, []string{
		"name", "status", "volume_id", "metadata", "availability_zone", "consumes_quota",
	}, enabledResourceFilters("snapshot"))
	assert.Equal(t, []string{"volume_id", "status", "instance_id", "attach_status"},
		enabledResourceFilters("attachment"))
	assert.Nil(t, enabledResourceFilters("transfer"))
}

func TestOrderedQueryKeepsOrderDuplicatesAndBlankValues(t *testing.T) {
	params := orderedQuery("name=a+b&&status&name=%41%zz&k%C3%A9y=%2x&=v")

	assert.Equal(t, []queryParam{
		{key: "name", value: "a b"},
		{key: "status", value: ""},
		{key: "name", value: "A%zz"},
		{key: "kéy", value: "%2x"},
		{key: "", value: "v"},
	}, params)
	assert.Empty(t, orderedQuery(""))
}

func TestGeneralFiltersRemoveOneOccurrenceOfListControls(t *testing.T) {
	params := orderedQuery("marker=m&name=a&limit=1&limit=2&offset=0&sort=name:asc&with_count=true")

	filters := generalFilters(params)

	assert.Equal(t, []queryParam{
		{key: "name", value: "a"},
		{key: "limit", value: "2"},
		{key: "with_count", value: "true"},
	}, filters)
	assert.Len(t, params, 7)
}

func TestGeneralFiltersRemoveSortKeyAndDirection(t *testing.T) {
	params := orderedQuery("sort_key=name&status=available&sort_dir=asc")

	filters := generalFilters(params)

	assert.Equal(t, []queryParam{{key: "status", value: "available"}}, filters)
}

func TestDetailListQueryTreatsWithCountAsControlFromVersion345(t *testing.T) {
	for _, test := range []struct {
		name      string
		version   Version
		query     string
		withCount bool
		err       string
	}{
		{"filter before 3.45", Version{Major: 3, Minor: 44}, "with_count=true&name=a", false,
			"Invalid filters with_count are found in query options."},
		{"control from 3.45", Version{Major: 3, Minor: 45}, "with_count=true&name=a", true, ""},
		{"false value", Version{Major: 3, Minor: 45}, "with_count=No", false, ""},
		{"last value", Version{Major: 3, Minor: 45}, "with_count=x&with_count=on", false,
			"Invalid filters with_count are found in query options."},
		{"invalid value", Version{Major: 3, Minor: 45}, "with_count=x", false,
			"Value 'x' for 'with_count' is not a boolean."},
	} {
		t.Run(test.name, func(t *testing.T) {
			options, err := parseDetailListQuery(test.query, "snapshot", test.version, false)

			if test.err != "" {
				assert.EqualError(t, err, test.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.withCount, options.withCount)
		})
	}
}

func TestGeneralFiltersKeepWithCountForOtherLists(t *testing.T) {
	params := orderedQuery("with_count=true&name=a")

	filters := generalFilters(params)

	assert.Equal(t, params, filters)
}

func TestRejectInvalidFiltersAcceptsConfiguredFilters(t *testing.T) {
	filters := orderedQuery("name=a&status=available&name=b&metadata={}")

	accepted, err := rejectInvalidFilters(filters, "volume")

	require.NoError(t, err)
	assert.Equal(t, filters, accepted)
}

func TestRejectInvalidFiltersListsInvalidKeysInRequestOrder(t *testing.T) {
	for _, test := range []struct {
		name     string
		query    string
		resource string
		message  string
	}{
		{"single", "foo=1&name=a", "volume",
			"Invalid filters foo are found in query options."},
		{"ordered duplicates", "zeta=1&name=a&alpha=2&zeta=3", "volume",
			"Invalid filters zeta,alpha,zeta are found in query options."},
		{"resource specific", "volume_id=v&bootable=true", "backup",
			"Invalid filters bootable are found in query options."},
		{"unknown resource", "name=a", "transfer",
			"Invalid filters name are found in query options."},
		{"all_tenants is not reported", "all_tenants=1&foo=1", "volume",
			"Invalid filters foo are found in query options."},
		{"repeated all_tenants", "all_tenants=1&all_tenants=1", "volume",
			"Invalid filters all_tenants are found in query options."},
		{"with_count before 3.45", "with_count=true", "volume",
			"Invalid filters with_count are found in query options."},
		{"non-ASCII key first", "foo=1&n%C3%A4me=a", "volume",
			"Filter keys can only contain ASCII characters."},
		{"non-ASCII value allowed", "foo=%C3%A4", "volume",
			"Invalid filters foo are found in query options."},
	} {
		t.Run(test.name, func(t *testing.T) {
			filters := generalFilters(orderedQuery(test.query))

			_, err := rejectInvalidFilters(filters, test.resource)

			require.Error(t, err)
			assert.Equal(t, test.message, err.Error())
		})
	}
}

func TestRejectInvalidFiltersDropsOneAllTenants(t *testing.T) {
	filters := orderedQuery("name=a&all_tenants=1&status=available")

	accepted, err := rejectInvalidFilters(filters, "volume")

	require.NoError(t, err)
	assert.Equal(t, []queryParam{
		{key: "name", value: "a"},
		{key: "status", value: "available"},
	}, accepted)
	assert.Len(t, filters, 3)
}
