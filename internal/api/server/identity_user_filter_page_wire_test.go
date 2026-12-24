package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The SQL driver cuts the page before the controller applies the filter.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/identity/backends/sql.py#L209-L248
func TestKeystoneCutsUsersBeforeCaseSensitiveDomainFilters(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/domains", `{"domain":{"name":"other"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct{ Domain struct{ ID string } }
	require.NoError(t, json.Unmarshal(data, &created))
	status, data = keystoneRequest(t, instance, admin, http.MethodPost, "/users",
		`{"user":{"name":"stranger","domain_id":"`+created.Domain.ID+`"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	list := func(query string) limitedCollection {
		t.Helper()
		status, data := keystoneRequest(t, instance, admin, http.MethodGet, "/users?"+query, "")
		require.Equal(t, http.StatusOK, status, "%s", data)
		return readLimitedCollection(t, data, "users")
	}

	stored := list("limit=1000").records
	var matched []string
	marker := ""
	for _, user := range stored {
		page := list("limit=1&domain_id__startswith=" + created.Domain.ID + marker)
		assert.True(t, page.truncated)
		for _, record := range page.records {
			assert.Equal(t, user.ID, record.ID)
			matched = append(matched, record.ID)
		}
		marker = "&marker=" + user.ID
	}
	satisfied := list("limit=1&domain_id__istartswith=" + created.Domain.ID)

	assert.Len(t, matched, 1)
	assert.Len(t, satisfied.records, 1)
}
