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
			options, err := parseDetailListQuery(test.query, test.resource, minVersion)

			require.NoError(t, err)
			assert.Equal(t, test.want, options.sort)
		})
	}
	for _, resource := range []string{"snapshot", "backup"} {
		for _, sort := range []string{"name:asc", "name:desc"} {
			_, err := parseDetailListQuery(url.Values{"sort": {sort}}, resource, minVersion)
			assert.Error(t, err, resource)
		}
	}
}
