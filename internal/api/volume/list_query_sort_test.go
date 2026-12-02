package volume

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

// Native volume requests default to creation time descending; applying the
// default at this boundary keeps unrelated collections' existing order intact.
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
		{"snapshot default", "snapshot", nil, app.SortIDAscending},
		{"backup default", "backup", nil, app.SortIDAscending},
		{"snapshot explicit ID", "snapshot", url.Values{"sort": {"id:asc"}}, app.SortIDAscending},
		{"backup explicit ID", "backup", url.Values{"sort": {"id:asc"}}, app.SortIDAscending},
	} {
		t.Run(test.name, func(t *testing.T) {
			options, err := parseDetailListQuery(test.query, test.resource)

			require.NoError(t, err)
			assert.Equal(t, test.want, options.sort)
		})
	}
	for _, resource := range []string{"snapshot", "backup"} {
		_, err := parseDetailListQuery(url.Values{"sort": {"created_at:desc"}}, resource)
		assert.Error(t, err, resource)
	}
}
