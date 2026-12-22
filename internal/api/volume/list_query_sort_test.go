package volume

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

// Native volume, snapshot, and backup lists default to creation time descending.
// Explicit sort support remains specific to each resource.
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/common.py#L141-L187
func TestDetailListSortDefaultsAndExplicitOrdersStayResourceSpecific(t *testing.T) {
	for _, test := range []struct {
		name     string
		resource string
		query    url.Values
		want     app.SortOrder
	}{
		{"volume nil query", "volume", nil, app.SortCreatedAtDescending},
		{"volume filtered query", "volume", url.Values{"status": {"available"}}, app.SortCreatedAtDescending},
		{"volume explicit ID overrides default", "volume", url.Values{"sort": {"id:asc"}}, app.SortIDAscending},
		{"volume explicit creation order", "volume", url.Values{"sort": {"created_at:desc"}}, app.SortCreatedAtDescending},
		{"volume oldest creation order", "volume", url.Values{"sort": {"created_at:asc"}}, app.SortCreatedAtAscending},
		{"volume name ascending", "volume", url.Values{"sort": {"name:asc"}}, app.SortNameAscending},
		{"volume name descending", "volume", url.Values{"sort": {"name:desc"}}, app.SortNameDescending},
		{"snapshot oldest", "snapshot", url.Values{"sort": {"created_at:asc"}}, app.SortCreatedAtAscending},
		{"snapshot default", "snapshot", nil, app.SortCreatedAtDescending},
		{"snapshot explicit creation order", "snapshot", url.Values{"sort": {"created_at:desc"}}, app.SortCreatedAtDescending},
		{"backup oldest", "backup", url.Values{"sort": {"created_at:asc"}}, app.SortCreatedAtAscending},
		{"backup default", "backup", nil, app.SortCreatedAtDescending},
		{"backup explicit creation order", "backup", url.Values{"sort": {"created_at:desc"}}, app.SortCreatedAtDescending},
		{"snapshot explicit ID", "snapshot", url.Values{"sort": {"id:asc"}}, app.SortIDAscending},
		{"backup explicit ID", "backup", url.Values{"sort": {"id:asc"}}, app.SortIDAscending},
	} {
		t.Run(test.name, func(t *testing.T) {
			options, err := parseDetailListQuery(test.query.Encode(), test.resource, minVersion, false)

			require.NoError(t, err)
			assert.Equal(t, test.want, options.sort)
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshots.py#L144-L146
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/backups.py#L109-L111
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/common/sqlalchemyutils.py#L123-L128
func TestNameSortStartsAtResourceMicroversion(t *testing.T) {
	for _, test := range []struct {
		resource string
		first    Version
	}{
		{"snapshot", Version{Major: 3, Minor: 30}},
		{"backup", Version{Major: 3, Minor: 37}},
	} {
		before := Version{Major: 3, Minor: test.first.Minor - 1}
		for sort, want := range map[string]app.SortOrder{
			"name:asc": app.SortNameAscending, "name:desc": app.SortNameDescending,
		} {
			early, earlyErr := parseDetailListQuery("sort="+sort, test.resource, before, false)
			options, err := parseDetailListQuery("sort="+sort, test.resource, test.first, false)

			require.NoError(t, earlyErr, test.resource)
			assert.Equal(t, "name", early.sort[0].Column, test.resource)
			require.NoError(t, err, test.resource)
			assert.Equal(t, want, options.sort, test.resource)
		}
	}
}
